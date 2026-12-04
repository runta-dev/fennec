package threadscheduler

import (
	"reflect"
	"strings"
	"testing"

	"fennec/internal/board"
)

// FEN-145: the composer's model and effort reach the agent's command line;
// FEN-743: so does a model a thread was filed with, for Kimi Code too, and a
// model that can't run is an error instead of another model.
func TestLaunchArgumentsUseTheComposerChoice(t *testing.T) {
	p := board.Project{Workers: []board.Worker{{Agent: "claude", Model: "sonnet", On: true}, {Agent: "cursor", Model: "auto", On: true}}}
	for _, tc := range []struct {
		request   board.Request
		agent     string
		want      []string
		model     string
		wantError string
	}{
		{request: board.Request{Agent: "claude", Model: "opus", Effort: "xhigh"}, agent: "claude", want: []string{"--model", "opus", "--effort", "xhigh"}, model: "opus"},
		{request: board.Request{Agent: "claude", Effort: "low"}, agent: "claude", want: []string{"--model", "sonnet", "--effort", "low"}, model: "sonnet"},
		{request: board.Request{Agent: "codex", Model: "gpt-6.2-sol", Effort: "high"}, agent: "codex", want: []string{"--model", "gpt-6.2-sol", "-c", "model_reasoning_effort=high"}, model: "gpt-6.2-sol"},
		{request: board.Request{Agent: "kimi", Model: "kimi-code/k3"}, agent: "kimi", want: []string{"--model", "kimi-code/k3"}, model: "kimi-code/k3"},
		// Kimi Code has no effort flag: the model alone.
		{request: board.Request{Agent: "kimi", Model: "kimi-code/k3", Effort: "high"}, agent: "kimi", want: []string{"--model", "kimi-code/k3"}, model: "kimi-code/k3"},
		{request: board.Request{Agent: "kimi"}, agent: "kimi"},
		// Cursor: the model alone (its effort is part of the id), and the
		// thread's model wins over a worker's.
		{request: board.Request{Agent: "cursor", Model: "gemini-4-neon-high", Effort: "high"}, agent: "cursor", want: []string{"--model", "gemini-4-neon-high"}, model: "gemini-4-neon-high"},
		{request: board.Request{Agent: "cursor"}, agent: "cursor", want: []string{"--model", "auto"}, model: "auto"},
		{request: board.Request{Agent: "codex"}, agent: "claude", want: []string{"--model", "sonnet"}, model: "sonnet"},
		{request: board.Request{Agent: "pi"}, agent: "pi"},
		// Never another model than the one asked for.
		{request: board.Request{Agent: "codex", Model: "gpt-6.2-sol"}, agent: "claude", wantError: "would start on claude"},
		{request: board.Request{Agent: "claude", Model: "opus; rm -rf /"}, agent: "claude", wantError: "invalid model"},
		{request: board.Request{Agent: "pi", Model: "x"}, agent: "pi", wantError: "doesn't take a model"},
	} {
		got, model, err := LaunchArguments(p, tc.request, tc.agent)
		if tc.wantError != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("%+v as %s: error %v, want %q", tc.request, tc.agent, err, tc.wantError)
			}
			continue
		}
		if err != nil {
			t.Errorf("%+v as %s: %v", tc.request, tc.agent, err)
			continue
		}
		if model != tc.model {
			t.Errorf("%+v as %s: model %q, want %q", tc.request, tc.agent, model, tc.model)
		}
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v as %s: got %q, want %q", tc.request, tc.agent, got, tc.want)
		}
	}
}
