package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/board"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebhookCLI(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	p, err := store.CreateProject(board.Project{Name: "CLI"})
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err = os.WriteFile(secret, []byte("private-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var tested string
	call := func(ctx context.Context, method string, params map[string]any, into any) error {
		if method != "board.call" {
			t.Fatalf("unexpected method %s", method)
		}
		path := params["path"].(string)
		if strings.HasSuffix(path, "/test") && params["method"] == "POST" {
			tested = path
			return json.Unmarshal([]byte(`{"delivered":true}`), into)
		}
		body, _ := json.Marshal(params["body"])
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(params["method"].(string), path, bytes.NewReader(body))
		req.Host = "board.fennec"
		store.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("board status %d", rec.Code)
		}
		return json.Unmarshal(rec.Body.Bytes(), into)
	}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		var err error
		if args[0] == "session" {
			err = runSessionCommand(args[1:], strings.NewReader(""), &out, call)
		} else {
			err = runWebhookCommand(args, &out, call)
		}
		if err != nil || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "private-") {
			t.Fatalf("invalid or unsafe CLI response: %v", err)
		}
		return strings.TrimSpace(out.String())
	}
	const endpoint = "https://example.org/private-path"
	added := run("add", "--url", endpoint, "--secret-file", secret, "--workspace", p.ID, "--events", "idle,working,failed", "--json")
	var h struct{ ID, Auth string }
	if json.Unmarshal([]byte(added), &h) != nil || h.ID == "" || h.Auth != "hmac" || !strings.Contains(run("list"), h.ID) || !strings.Contains(added, `"events":["idle","working","failed"]`) {
		t.Fatal("missing registration")
	}
	run("test", h.ID)
	if tested != "/v1/webhooks/"+h.ID+"/test" {
		t.Fatal("test route")
	}
	run("rm", h.ID)
	if run("list") != "[]" {
		t.Fatal("failed to remove")
	}
	run("session", "create", "--workspace", p.ID, "--title", "Test", "--body", "Work", "--local", "--webhook-url", endpoint, "--webhook-auth", "bearer", "--webhook-secret-file", secret, "--webhook-events", "failed,needs-you")
	if list := run("list"); !strings.Contains(list, `"number":1`) || !strings.Contains(list, "bearer") || !strings.Contains(list, `"events":["failed","idle"]`) {
		t.Fatal("missing one-shot")
	}
	if added := run("add", "--url", endpoint); !strings.Contains(added, `"events":["idle","failed","stopped"]`) {
		t.Fatal("incorrect webhook defaults")
	}
	run("session", "status", "--workspace", p.ID, "--number", "1", "--summary")
	for _, args := range [][]string{{"add", "--url", "http://example.org"}, {"add", "--url", endpoint, "--auth", "bearer"}, {"add", "--url", endpoint, "--secret", "private-token", "--secret-file", secret}, {"add", "--url", endpoint, "--events", "unknown"}} {
		if err := runWebhookCommand(args, io.Discard, nil); err == nil || strings.Contains(err.Error(), "private-") {
			t.Fatal("invalid arguments accepted or echoed")
		}
	}
}
