package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"fennec/internal/agentinput"
)

func TestSessionStatusSurfacesInputPending(t *testing.T) {
	for _, test := range []struct {
		name    string
		screen  string
		readErr bool
		want    *bool
		kind    string
		preview string
		absent  bool // input_pending must be omitted
	}{
		{
			name:    "pasted",
			screen:  "→ [Pasted text #1 +35 lines]\n",
			want:    boolPointer(true),
			kind:    agentinput.KindPasted,
			preview: "[Pasted text #1 +35 lines]",
		},
		{
			name:   "idle transcript bubble",
			screen: "  [Pasted text #4 +21 lines]\n\n  Done.\n\n  \u2192 Add a follow-up\n\n  Auto Balance\n",
			want:   boolPointer(false),
		},
		{
			name:    "queued",
			screen:  "┌─ follow-ups ─────────────┐\n│ ○ continue │\n└──\n→ \n",
			want:    boolPointer(true),
			kind:    agentinput.KindQueued,
			preview: "┌─ follow-ups ─",
		},
		{
			name:   "clean",
			screen: "→ \nall clear\n",
			want:   boolPointer(false),
		},
		{
			name:    "unreadable",
			readErr: true,
			absent:  true,
		},
		{
			name:    "draft body never in preview",
			screen:  "secret-token-in-draft\n→ [Pasted text #1 +12 lines]\n",
			want:    boolPointer(true),
			kind:    agentinput.KindPasted,
			preview: "[Pasted text #1 +12 lines]",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			err := runSessionCommand([]string{"status", "--project", "p", "--number", "1", "--json"}, strings.NewReader(""), &output, func(_ context.Context, method string, params map[string]any, into any) error {
				if method == "board.call" {
					return json.Unmarshal([]byte(`{"number":1,"status":"working","session":"sess","runs":[{"id":"sess","session":"sess","state":"running"}],"messages":[{"body":"hi"}]}`), into)
				}
				if method != "sessions.read" || params["session_id"] != "sess" {
					t.Fatalf("unexpected call: %s %v", method, params)
				}
				if test.readErr {
					return errors.New("screen unavailable")
				}
				return json.Unmarshal([]byte(`{"terminal":{"state":"live"},"screen":{"text":`+jsonString(test.screen)+`,"complete":true}}`), into)
			})
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(output.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if _, ok := got["messages"]; !ok || got["status"] != "working" {
				t.Fatalf("existing fields lost: %s", output.String())
			}
			pending, hasPending := got["input_pending"]
			if test.absent {
				if hasPending {
					t.Fatalf("input_pending must be omitted when unreadable: %s", output.String())
				}
				return
			}
			if !hasPending || pending != *test.want {
				t.Fatalf("input_pending=%v want %v in %s", pending, *test.want, output.String())
			}
			if !*test.want {
				if _, ok := got["input_pending_kind"]; ok {
					t.Fatalf("kind present when not pending: %s", output.String())
				}
				return
			}
			if got["input_pending_kind"] != test.kind {
				t.Fatalf("kind=%v want %s", got["input_pending_kind"], test.kind)
			}
			preview, _ := got["input_pending_preview"].(string)
			if preview != test.preview {
				t.Fatalf("preview=%q want %q", preview, test.preview)
			}
			if strings.Contains(preview, "secret-token-in-draft") {
				t.Fatal("preview leaked draft text")
			}
		})
	}
}

func TestSessionStatusOmitsPendingWhenNotActive(t *testing.T) {
	var output bytes.Buffer
	reads := 0
	err := runSessionCommand([]string{"status", "--project", "p", "--number", "1"}, strings.NewReader(""), &output, func(_ context.Context, method string, _ map[string]any, into any) error {
		if method == "sessions.read" {
			reads++
		}
		return json.Unmarshal([]byte(`{"number":1,"status":"review","session":"sess","runs":[{"id":"sess","session":"sess","state":"resolved"}],"related":[{"number":2,"status":"you"}],"messages":[]}`), into)
	})
	if err != nil || reads != 0 {
		t.Fatalf("err=%v reads=%d", err, reads)
	}
	var got map[string]any
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["input_pending"]; ok {
		t.Fatalf("input_pending on inactive thread: %s", output.String())
	}
	if strings.Count(output.String(), `"status":"idle"`) != 2 || !strings.Contains(output.String(), `"state":"idle"`) {
		t.Fatalf("unmapped session state: %s", output.String())
	}
}

func TestSessionHelpMentionsInputPending(t *testing.T) {
	var output bytes.Buffer
	if err := runSessionCommand([]string{"--help"}, strings.NewReader(""), &output, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "input_pending") {
		t.Fatalf("help omitted input_pending: %s", output.String())
	}
}

func jsonString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
