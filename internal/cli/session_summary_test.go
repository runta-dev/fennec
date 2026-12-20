package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestSessionStatusSummary(t *testing.T) {
	var out bytes.Buffer
	args := []string{"status", "--workspace", "demo", "--number", "7", "--summary", "--json", "--timeout", "1s"}
	reads := 0
	err := runSessionCommand(args, nil, &out, func(_ context.Context, method string, params map[string]any, into any) error {
		if method != "board.call" || params["method"] != "GET" || params["path"] != "/v1/projects/demo/requests/7?view=summary" {
			t.Fatalf("unexpected read: %s %v", method, params)
		}
		reads++
		return json.Unmarshal([]byte(`{"status":"you","session":"abc","question":{"id":"q"},"messages":[{"agent":"codex","run_id":"xyz","body":"old"},{"agent":"codex","run_id":"abc","body":"Which file?"}],"related":[{"status":"review"}]}`), into)
	})
	const want = `{"question":{"id":"q"},"session":"abc","status":"idle","summary":"Which file?"}`
	if err != nil || reads != 1 || strings.TrimSpace(out.String()) != want {
		t.Fatalf("%v: %v reads=%d %s", args, err, reads, &out)
	}
}

func TestSessionEffortValidatedBeforeCreate(t *testing.T) {
	for _, level := range []string{"ultra", "high"} {
		created := false
		err := runSessionCommand([]string{"create", "--workspace", "demo", "--cloud", "--title", "T", "--body", "B", "--agent", "codex", "--model", "gpt-test", "--effort", level, "--json"}, nil, io.Discard, func(_ context.Context, method string, p map[string]any, into any) error {
			if method == "model.get" {
				return json.Unmarshal([]byte(`{"agent":"codex","models":[{"id":"gpt-other","efforts":["high"]},{"id":"gpt-test","efforts":["ultra"]}]}`), into)
			}
			if method != "board.call" || p["body"].(map[string]any)["effort"] != level {
				t.Fatal(method, p)
			}
			created = true
			return json.Unmarshal([]byte(`{"number":1}`), into)
		})
		if level == "ultra" && (err != nil || !created) || level == "high" && (created || ExitCode(err) != 2 || !strings.Contains(err.Error(), board.ModelRefused)) {
			t.Fatalf("%s: created %v, %v", level, created, err)
		}
	}
}

func TestActiveProjectsAndSessionHelp(t *testing.T) {
	const all = `[{"id":"a","extra":1},{"id":"b","archived":true}]`
	for active, want := range map[bool]string{false: all, true: `[{"id":"a","extra":1}]`} {
		var out bytes.Buffer
		if err := encodeProjects(json.RawMessage(all), active, &out); err != nil || strings.TrimSpace(out.String()) != want {
			t.Fatal(err, out.String())
		}
	}
	for _, key := range []string{"workspace threads", "Raw terminal sessions", "--active", "codex --refresh"} {
		if !strings.Contains(fenControlHelp, key) {
			t.Fatal(key)
		}
	}
	if strings.Contains(sessionHelp, "~/.fen/<session>") || !strings.Contains(sessionHelp, "--effort") {
		t.Fatal(sessionHelp)
	}
	for _, help := range []string{fenControlHelp, sessionHelp, webhookHelp} {
		for _, state := range []string{"working", "idle", "failed", "stopped"} {
			if !strings.Contains(help, state) {
				t.Fatalf("missing %s in help: %s", state, help)
			}
		}
		for _, legacy := range []string{"|done", "  done ", "needs-you", "resolved"} {
			if strings.Contains(help, legacy) {
				t.Fatalf("found %q in help: %s", legacy, help)
			}
		}
	}
}
