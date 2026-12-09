package stack

import (
	"context"
	"io"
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
