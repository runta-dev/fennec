package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	"fennec/internal/board"
)

func TestSessionWaitAndSummary(t *testing.T) {
	for _, test := range []struct {
		action, timeout string
		exit, reads     int
	}{
		{"status", "1s", 0, 1}, {"wait", "5s", 0, 2}, {"wait", "20ms", 5, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			var out bytes.Buffer
			args := []string{test.action, "--workspace", "demo", "--number", "7", "--json", "--timeout", test.timeout}
			if test.action == "status" {
				args = append(args, "--summary")
			}
			reads := 0
			err := runSessionCommand(args, nil, &out, func(_ context.Context, method string, p map[string]any, into any) error {
				if method != "board.call" || p["method"] != "GET" || p["path"] != "/v1/projects/demo/requests/7?view=summary" {
					t.Fatalf("unexpected read: %s %v", method, p)
				}
				reads++
				if reads == 1 {
					return json.Unmarshal([]byte(`{"status":"working","session":"abc","messages":[{"body":"large"}]}`), into)
				}
				return json.Unmarshal([]byte(`{"status":"you","question":{"id":"q"},"messages":[]}`), into)
			})
			if ExitCode(err) != test.exit || reads != test.reads || strings.Contains(out.String(), "messages") || !json.Valid(out.Bytes()) {
				t.Fatalf("%v: %v reads=%d %s", args, err, reads, &out)
			}
			if reads == 2 && !strings.Contains(out.String(), `"question":{"id":"q"}`) {
				t.Fatal(out.String())
			}
			if test.exit == 5 && (!strings.Contains(err.Error(), `"code":"timeout"`) || !strings.Contains(out.String(), "working")) {
				t.Fatal(err, out.String())
			}
		})
	}
	for _, status := range []string{"you", "review", "resolved", "failed", "unknown", "stopped", "done"} {
		if !sessionActionable(board.Request{Status: status}) {
			t.Fatal(status)
		}
	}
	if sessionActionable(board.Request{Status: board.NeedsYou, Runs: []board.Run{{State: "asking"}}, Question: &board.Question{}, Answer: &board.Answer{}}) {
		t.Fatal("question already answered")
	}
	if !sessionActionable(board.Request{Status: "working", Question: &board.Question{}}) || !sessionActionable(board.Request{Status: "working", Runs: []board.Run{{State: "stopped"}}}) {
		t.Fatal("missed question or stop")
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
}
