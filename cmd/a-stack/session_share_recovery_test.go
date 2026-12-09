package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// afterResponse runs after once, when the first successful response to path
// arrives.
type afterResponse struct {
	base  http.RoundTripper
	path  string
	after func()
}

func (s *afterResponse) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := s.base.RoundTrip(r)
	if err == nil && r.URL.Path == s.path && response.StatusCode == http.StatusOK && s.after != nil {
		after := s.after
		s.after = nil
		after()
	}

	return response, err
}

// shareFixture prepares a session share from a new team to a second one,
// and calls after once the destination answers path. It returns the
// arguments of the share and the source team.
func shareFixture(t *testing.T, path string, after func(local *stack.Client, source *team)) []string {
	t.Helper()

	source, dest := newTeam(t), newTeam(t)
	linkTestHome(t)
	t.Chdir(source.project)

	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@example.com:team/project.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}

	local, err := stack.NewClient(source.state, "", stack.OperatorCapability)
	if err != nil {
		t.Fatal(err)
	}

	destination, err := stack.NewClient(dest.state, "", stack.OperatorCapability)
	if err != nil {
		t.Fatal(err)
	}

	destination.RemoteName = "team"

	base := destination.HTTP.Transport
	if base == nil {
		base = http.DefaultTransport
	}

	destination.HTTP.Transport = &afterResponse{base: base, path: path, after: func() { after(local, source) }}
	original := sharingRemoteClient
	sharingRemoteClient = func(context.Context, string, string, stack.CapabilityKind) (*stack.Client, error) {
		return destination, nil
	}
	t.Cleanup(func() { sharingRemoteClient = original })

	manifest := filepath.Join(t.TempDir(), "agents.json")
	data, _ := json.Marshal(map[string]string{source.orch: source.orchFile, source.worker: source.workerFile})
	if err = os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatal(err)
	}

	return []string{"session", "share", "--state-dir", source.state, "--remote", "team", "--credential-file", filepath.Join(dest.state, "operator.json"), "--agent-files", manifest}
}

func TestShareSupersededJournalGuidance(t *testing.T) {
	args := shareFixture(t, "/v1/session/transfer/import", func(local *stack.Client, source *team) {
		_, err := local.Do(context.Background(), "POST", "/v1/session/transfer/export", stack.TransferExportRequest{Context: stack.Context{WorkspaceID: source.workspace, SessionID: source.session}, TransferID: randomToken(32), Repository: "example.com/team/project"})
		if err != nil {
			t.Fatal(err)
		}
	})
	for range 2 {
		var out, stderr bytes.Buffer
		if run(args, &out, &stderr) == 0 || !strings.Contains(stderr.String(), "recovery journal") || !strings.Contains(stderr.String(), "remove") {
			t.Fatal("superseded journal has no actionable recovery", stderr.String())
		}
	}

	dir, err := transferDirectory()
	if err != nil {
		t.Fatal(err)
	}

	journals, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(journals) != 1 {
		t.Fatal("ambiguous transfer journal was removed", err)
	}
}

// After activate the Session has moved; a failed hook migration must say
// so and ask for a rerun, not a bare "command failed".
func TestShareHookMigrationFailureAsksForARerun(t *testing.T) {
	args := shareFixture(t, "/v1/session/transfer/activate", func(*stack.Client, *team) {
		// No cache folder: the hook enrollment files cannot be found.
		for _, name := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
			t.Setenv(name, "")
		}
	})

	var out, stderr bytes.Buffer

	var failure struct{ Error struct{ Message string } }
	const rerun = "transfer activated; rerun this command to finish hook migration: "
	if run(args, &out, &stderr) == 0 || json.Unmarshal(stderr.Bytes(), &failure) != nil || !strings.HasPrefix(failure.Error.Message, rerun) || len(failure.Error.Message) == len(rerun) {
		t.Fatal("no rerun guidance with its cause:", stderr.String())
	}
}

func TestHookMigrationErrorKeepsTheCause(t *testing.T) {
	e, ok := hookMigrationError(invalid("unsafe hook settings file")).(*stack.Error)
	if !ok || e.Code != "invalid_input" || e.Retryable || e.Message != "transfer activated; rerun this command to finish hook migration: unsafe hook settings file" {
		t.Fatalf("%#v", e)
	}
}
