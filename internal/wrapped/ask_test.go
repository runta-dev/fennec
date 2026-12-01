package wrapped

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeRunner(replies map[string]string, fail map[string]error) (Runner, *[]string) {
	var prompts []string
	return func(ctx context.Context, path string, args []string, dir string) ([]byte, error) {
		prompts = append(prompts, args[len(args)-1])
		if err := fail[path]; err != nil {
			if err == context.DeadlineExceeded {
				<-ctx.Done()
			}
			return nil, err
		}
		return []byte(replies[path]), nil
	}, &prompts
}

func TestAgentAskVotesAndFallbacks(t *testing.T) {
	run, prompts := fakeRunner(map[string]string{
		"/c/claude": `{"result":"night_owl | Moonlight suits your best work.","usage":{"input_tokens":40,"output_tokens":9}}`,
		"/c/codex":  `{"type":"item.completed","item":{"type":"agent_message","text":"night_owl | You and the stars ship together."}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":50,"cached_input_tokens":0,"output_tokens":10}}`,
		"/c/cursor": `{"type":"result","result":"wizard | Magic."}`,
	}, nil)
	picker := &AgentAskPicker{Targets: []AskTarget{{"claude", "/c/claude"}, {"codex", "/c/codex"}, {"cursor", "/c/cursor"}}, Run: run, Timeout: time.Second, Fallback: DeterministicPicker{}}
	reg := Stats{Sessions: 3, MessagesFromMe: 10}
	r := Report{Agents: map[string]Stats{"claude": reg, "codex": reg, "cursor": reg}}
	r.ApplyPicker(picker)
	if r.Persona.Persona != "night_owl" || r.Persona.Praise != "Moonlight suits your best work." || r.Persona.Fallback {
		t.Fatalf("persona %+v", r.Persona)
	}
	v := r.AgentVotes
	if len(v) != 3 || v[0].Source != "agent" || v[0].Tokens != 49 || v[1].Source != "agent" || v[1].Tokens != 60 || v[2].Source != "template" || v[2].Reason != "invalid_unknown_persona" || v[2].Persona != "studio_head" {
		t.Fatalf("votes %+v", v)
	}
	if cardByID(r, "persona").Vars["persona"] != "night_owl" || cardByID(r, "persona").Lines[0] != "The crew voted." {
		t.Fatal("cards not rebuilt")
	}
	for _, p := range *prompts {
		if strings.ContainsAny(p, "/\\@") || !strings.Contains(p, "studio_head") {
			t.Fatalf("prompt %q", p)
		}
	}
}

func TestAgentAskAllFail(t *testing.T) {
	run, _ := fakeRunner(map[string]string{"/c/codex": "Nice job.", "/c/claude": `{"result":"night_owl | You wrote 9 lines."}`},
		map[string]error{"/c/cursor": errors.New("not signed in"), "/c/slow": context.DeadlineExceeded})
	picker := &AgentAskPicker{Targets: []AskTarget{{"claude", "/c/claude"}, {"codex", "/c/codex"}, {"cursor", "/c/cursor"}, {"claude", "/c/slow"}},
		Run: run, Timeout: 10 * time.Millisecond, Fallback: DeterministicPicker{}}
	got := Choose(picker, PersonaInput{Agents: 1})
	if got.Persona != "loyal_maestro" || !got.Fallback {
		t.Fatalf("persona %+v", got)
	}
	reasons := []string{"invalid_praise_must_not_contain_numbers", "bad_format", "command_failed", "timeout"}
	for i, v := range picker.Votes {
		if v.Source != "template" || v.Reason != reasons[i] {
			t.Errorf("vote %d %+v", i, v)
		}
	}
}

func TestParseChoice(t *testing.T) {
	if c, err := parseChoice(" `deep_diver` | Patience is your superpower. "); err != nil || c.Persona != "deep_diver" {
		t.Fatalf("%+v %v", c, err)
	}
	for text, want := range map[string]string{"": "empty_reply", "a\nb": "not_one_line", "deep_diver": "bad_format", "deep_diver | " + strings.Repeat("a", 121): "invalid_praise_too_long"} {
		if _, err := parseChoice(text); err == nil || err.Error() != want {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestFindAskTargetsSkipsShims(t *testing.T) {
	root := t.TempDir()
	shims, bin := filepath.Join(root, "fennec/shims"), filepath.Join(root, "bin")
	for _, f := range []string{filepath.Join(shims, "codex"), filepath.Join(bin, "codex"), filepath.Join(bin, "cursor-agent"), filepath.Join(bin, "claude.txt")} {
		write(t, f, "#!/bin/sh")
		os.Chmod(f, 0755)
	}
	got := FindAskTargets(shims + string(os.PathListSeparator) + bin)
	if len(got) != 2 || got[0] != (AskTarget{"codex", filepath.Join(bin, "codex")}) || got[1].Agent != "cursor" {
		t.Fatalf("targets %+v", got)
	}
	if EstimateTokens(AskPrompt(PersonaInput{})) > 400 {
		t.Fatal("prompt too large")
	}
}
