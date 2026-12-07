package threadrunner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// FEN-1162: a long prompt is put beside the terminal and only a one-line
// reference is typed; a short one is typed as it is; a failed put falls back
// to typing the prompt.
func TestStagePrompt(t *testing.T) {
	var put map[string]any
	query := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "terminal.put" {
			t.Fatalf("unexpected %s", method)
		}
		put = params.(map[string]any)
		n := len(put["data"].([]byte))
		return json.Marshal(map[string]any{"path": "/state/files/t1/fennec-prompt-7.md", "bytes": n})
	}
	if got := stagePrompt(context.Background(), query, "t1", "fennec-prompt-7.md", "short"); got != "short" || put != nil {
		t.Fatalf("a short prompt was staged: %q", got)
	}
	long := strings.Repeat("x", InlinePromptLimit+1)
	got := stagePrompt(context.Background(), query, "t1", "fennec-prompt-7.md", long)
	if !strings.Contains(got, "/state/files/t1/fennec-prompt-7.md") || len(got) > 300 || put["name"] != "fennec-prompt-7.md" || string(put["data"].([]byte)) != long {
		t.Fatalf("got %q, put %v", got, put["name"])
	}
	failing := func(context.Context, string, any) (json.RawMessage, error) { return nil, errors.New("no put") }
	if got := stagePrompt(context.Background(), failing, "t1", "p.md", long); got != long {
		t.Fatalf("a failed put did not fall back to the prompt")
	}
}
