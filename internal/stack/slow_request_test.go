package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSlowRequestsOutliveTheClientTimeout answers later than the client's
// usual timeout: a transfer or backup still gets its answer, other calls do not.
func TestSlowRequestsOutliveTheClientTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		io.WriteString(w, `{"data":{}}`)
	}))
	defer server.Close()

	c := &Client{Discovery: Discovery{URL: server.URL}, Credential: Credential{Token: opaqueID()}, HTTP: &http.Client{Timeout: 100 * time.Millisecond}}
	for _, path := range []string{"/v1/session/transfer/import", "/v1/session/transfer/export", "/v1/storage/backup"} {
		if _, err := c.Do(ctx, "POST", path, struct{}{}); err != nil {
			t.Fatal(path, err)
		}
	}

	_, err := c.Do(ctx, "POST", "/v1/session/list", struct{}{})
	requireCode(t, err, "storage_unavailable")
}

// TestSlowTransferBodyOutlivesTheServerReadTimeout sends an import body more
// slowly than the server's usual read limit allows.
func TestSlowTransferBodyOutlivesTheServerReadTimeout(t *testing.T) {
	dir := privateTestDir(t)
	s, err := Start(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}

	s.server.ReadTimeout = 100 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	defer func() {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if err := s.Close(c); err != nil {
			t.Error(err)
		}

		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	operator, err := ReadCredential(filepath.Join(dir, "operator.json"))
	if err != nil {
		t.Fatal(err)
	}

	body, write := io.Pipe()
	go func() {
		io.WriteString(write, `{"bundle":{"format":1,`)
		time.Sleep(300 * time.Millisecond)
		io.WriteString(write, `"schema":1},"agent_hashes":{}}`)
		write.Close()
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Discovery.URL+"/v1/session/transfer/import", body)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+operator.Token)
	req.Header.Set("X-A-Stack-Instance", s.Discovery.InstanceID)
	req.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	answer, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(answer), "transfer format or schema differs") {
		t.Fatalf("the slow body was cut off: %s", answer)
	}
}

// TestSlowRoutesKeepNormalLimitsForSessionOperators: a Session Operator who
// sends a body slowly to an owner-only slow route is cut off at the usual read
// deadline, not held for the transfer and backup limit.
func TestSlowRoutesKeepNormalLimitsForSessionOperators(t *testing.T) {
	dir := privateTestDir(t)
	s, err := Start(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}

	operator, err := ReadCredential(filepath.Join(dir, "operator.json"))
	if err != nil {
		t.Fatal(err)
	}

	workspace, err := s.Store.CreateWorkspace(ctx, operator.Token, WorkspaceCreateRequest{OperationID: opaqueID(), Path: privateTestDir(t)})
	if err != nil {
		t.Fatal(err)
	}

	session, err := s.Store.CreateSession(ctx, operator.Token, SessionCreateRequest{OperationID: opaqueID(), WorkspaceID: workspace.ResourceID, Name: "shared"})
	if err != nil {
		t.Fatal(err)
	}

	friend := opaqueID()
	execTest(t, s.Store, "INSERT INTO capabilities(token_hash,kind,subject_id,session_id) VALUES(?,'operator',?,'')", tokenHash(friend), opaqueID())
	execTest(t, s.Store, "INSERT INTO session_operators(token_hash,session_id,login) VALUES(?,?,?)", tokenHash(friend), session.ResourceID, "friend@example.com")

	s.server.ReadTimeout = 100 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	defer func() {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if err := s.Close(c); err != nil {
			t.Error(err)
		}

		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	for _, path := range []string{"/v1/storage/backup", "/v1/session/transfer/import", "/v1/session/transfer/export"} {
		conn, err := net.Dial("tcp4", s.listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}

		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-A-Stack-Instance: %s\r\nContent-Type: application/json\r\nContent-Length: 200000\r\n\r\n{", path, s.listener.Addr(), friend, s.Discovery.InstanceID)
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		reply, err := io.ReadAll(conn)
		conn.Close()

		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatalf("%s held a Session Operator's slow body past the usual read limit", path)
		}

		if !strings.HasPrefix(string(reply), "HTTP/1.1 403 ") || !strings.Contains(string(reply), `"forbidden"`) {
			t.Fatalf("%s answered a Session Operator with %q, want 403 forbidden", path, reply)
		}
	}
}
