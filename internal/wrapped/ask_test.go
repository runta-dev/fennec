package wrapped

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type failing struct {
	err    error
	stderr string
}

func fakeRunner(replies map[string]string, fail map[string]failing) (Runner, *[]string, *[][]string) {
	var prompts []string
	var calls [][]string
	return func(ctx context.Context, path string, args []string, dir string) ([]byte, []byte, error) {
		prompts = append(prompts, args[len(args)-1])
		calls = append(calls, args)
		if f, ok := fail[path]; ok {
			if f.err == context.DeadlineExceeded {
				<-ctx.Done()
			}
			return nil, []byte(f.stderr), f.err
		}
		return []byte(replies[path]), nil, nil
	}, &prompts, &calls
}

func TestAgentAskVotesAndFallbacks(t *testing.T) {
	run, prompts, calls := fakeRunner(map[string]string{
		"/c/claude": `{"result":"raccoon_king | Moonlight suits your best work.","usage":{"input_tokens":40,"cache_read_input_tokens":3000,"cache_creation_input_tokens":200,"output_tokens":9}}`,
		"/c/codex":  `{"type":"item.completed","item":{"type":"agent_message","text":"raccoon_king | You and the stars ship together."}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":20238,"cached_input_tokens":15232,"output_tokens":5}}`,
		"/c/cursor": `{"type":"result","result":"wizard | Magic."}`,
	}, nil)
	picker := &AgentAskPicker{Targets: []AskTarget{{"claude", "/c/claude"}, {"codex", "/c/codex"}, {"cursor", "/c/cursor"}}, Run: run, Timeout: time.Second, Fallback: DeterministicPicker{}}
	reg := Stats{Sessions: 3, MessagesFromMe: 10}
	r := Report{Agents: map[string]Stats{"claude": reg, "codex": reg, "cursor": reg}}
	r.ApplyPicker(picker)
	if r.Persona.Persona != "raccoon_king" || r.Persona.Praise != "Moonlight suits your best work." || r.Persona.Fallback {
		t.Fatalf("persona %+v", r.Persona)
	}
	v := r.AgentVotes
	// Cache reads and writes count: Claude reports them apart, Codex inside input.
	if len(v) != 3 || v[0].Source != "agent" || v[0].Tokens != 3249 || *v[0].Usage != (Tokens{Input: 40, CacheRead: 3000, CacheWrite: 200, Output: 9, Total: 3249}) ||
		v[1].Source != "agent" || v[1].Tokens != 20243 || *v[1].Usage != (Tokens{Input: 5006, CacheRead: 15232, Output: 5, Total: 20243}) ||
		v[2].Source != "template" || v[2].Reason != "invalid_unknown_persona" || v[2].Usage != nil {
		t.Fatalf("votes %+v", v)
	}
	if c := cardByID(r, "persona"); c.Vars["persona"] != "raccoon_king" || c.Footnote != "The crew voted." || c.Lines[0] != "Apparently I'm the Raccoon King" {
		t.Fatal("cards not rebuilt")
	}
	for _, p := range *prompts {
		if strings.ContainsAny(p, "/\\@") || !strings.Contains(p, "vampire_ceo (night team chatty)") || strings.Contains(p, "steady_builder") {
			t.Fatalf("prompt %q", p)
		}
	}
	// Tools are off where the CLI allows it.
	c := *calls
	if !slices.Contains(c[0], "--strict-mcp-config") || c[0][slices.Index(c[0], "--tools")+1] != "" || c[0][slices.Index(c[0], "--disallowedTools")+1] != "mcp__*" ||
		!slices.Contains(c[1], "read-only") || c[2][slices.Index(c[2], "--mode")+1] != "ask" || c[2][slices.Index(c[2], "--sandbox")+1] != "enabled" {
		t.Fatalf("args %q", c)
	}
}

func TestAgentAskAllFail(t *testing.T) {
	run, _, _ := fakeRunner(map[string]string{"/c/codex": "Nice job.", "/c/claude": `{"result":"raccoon_king | You wrote 9 lines."}`},
		map[string]failing{
			"/c/cursor": {errors.New("exit status 1"), "Error: Not logged in. Run cursor-agent login (token=abc123secret) for fixture@example.com\nmore"},
			"/c/broken": {errors.New("exit status 2"), "panic: open /Users/fixture/.config/x.json: no such file"},
			"/c/slow":   {context.DeadlineExceeded, ""},
		})
	picker := &AgentAskPicker{Targets: []AskTarget{{"claude", "/c/claude"}, {"codex", "/c/codex"}, {"cursor", "/c/cursor"}, {"codex", "/c/broken"}, {"claude", "/c/slow"}},
		Run: run, Timeout: 10 * time.Millisecond, Fallback: DeterministicPicker{}}
	got := Choose(picker, PersonaInput{})
	if got.Persona != "speedrunner" || !got.Fallback {
		t.Fatalf("persona %+v", got)
	}
	reasons := []string{"invalid_praise_must_not_contain_numbers", "bad_format", "not_signed_in", "command_failed", "timeout"}
	for i, v := range picker.Votes {
		if v.Source != "template" || v.Reason != reasons[i] {
			t.Errorf("vote %d %+v", i, v)
		}
	}
	if d := picker.Votes[2].Detail; d != "Error: Not logged in. Run cursor-agent login (token=<redacted> for <email>" {
		t.Errorf("detail %q", d)
	}
	if d := picker.Votes[3].Detail; d != "panic: open <path> no such file" {
		t.Errorf("detail %q", d)
	}
}

func TestRedact(t *testing.T) {
	cases := map[string]string{
		"Authorization failed: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig": "Authorization failed: bearer <redacted>",
		"key sk-ant-api03-abcdefghijklmnop rejected":                    "key <redacted> rejected",
		"see https://example.com/login?x=1 or ~/.codex/config.toml":     "see <url> or <path>",
		"api_key=abcd1234 and password: hunter2":                        "api_key=<redacted> and password=<redacted>",
		"opaque 0123456789abcdef0123456789abcdef here":                  "opaque <redacted> here",
		"   \n\n  first line  \n second line":                           "first line",
		"C:\\Users\\fixture\\agent.log missing":                         "<path> missing",
		"mail fixture.person+x@sub.example.org now":                     "mail <email> now",
	}
	for in, want := range cases {
		if got := Redact(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	long := Redact(strings.Repeat("word ", 60))
	if n := len([]rune(long)); n != MaxDetail || !strings.HasSuffix(long, "\u2026") {
		t.Errorf("cap %d %q", n, long)
	}
}

func TestParseChoice(t *testing.T) {
	if c, err := parseChoice(" `dungeon_master` | Patience is your superpower. "); err != nil || c.Persona != "dungeon_master" {
		t.Fatalf("%+v %v", c, err)
	}
	for text, want := range map[string]string{"": "empty_reply", "a\nb": "not_one_line", "conductor": "bad_format",
		"conductor | " + strings.Repeat("a", 121): "invalid_praise_too_long", "steady_builder | Old ids are gone.": "invalid_unknown_persona"} {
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
}

func TestAskCostEstimate(t *testing.T) {
	home := t.TempDir()
	prompt := AskPrompt(PersonaInput{Messages: 2531, TimedMessages: 2531, NightMessages: 600, ActiveMinutes: 5154, OverlapMinutes: 1909, Sessions: 149, TopAgentSessions: 82, Agents: 3, MedianUnits: 12})
	// No recorded run: the measured baseline plus the prompt's difference
	// from the measured prompt and the reply allowance.
	c := EstimateAskCost(home, "codex", prompt)
	wantIn := int64(20238) + int64(len(prompt)-len(baselinePrompt))/4
	if !c.Known || c.Input != wantIn || c.Cached != 15232 || c.Output != 5+AskReplyTokens || c.Total != wantIn+5+AskReplyTokens || !strings.Contains(c.Source, "measured") {
		t.Fatalf("codex %+v", c)
	}
	if c := EstimateAskCost(home, "cursor", prompt); c.Known || c.Total != 0 || c.Source != "no measured run" {
		t.Fatalf("cursor %+v", c)
	}
	// A headless run the CLI recorded wins over the baseline.
	write(t, filepath.Join(home, ".codex/sessions/2026/11/01/rollout-e1.jsonl"),
		codexLine("session_meta", "2026-11-01 10:00", `{"id":"e1","originator":"codex_exec"}`),
		codexLine("event_msg", "2026-11-01 10:00", `{"type":"token_count","info":{"last_token_usage":{"input_tokens":9000,"cached_input_tokens":4000,"output_tokens":7}}}`))
	write(t, filepath.Join(home, ".codex/sessions/2026/11/02/rollout-d1.jsonl"),
		codexLine("session_meta", "2026-11-02 10:00", `{"id":"d1","originator":"Codex Desktop"}`),
		codexLine("event_msg", "2026-11-02 10:00", `{"type":"token_count","info":{"last_token_usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}}`))
	c = EstimateAskCost(home, "codex", prompt)
	if c.Input != 9000+int64(len(prompt))/4 || c.Cached != 4000 || c.Output != 7+AskReplyTokens || c.Source != "recorded codex exec run" {
		t.Fatalf("recorded %+v", c)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	write(t, filepath.Join(home, ".claude/projects/p/s.jsonl"),
		`{"type":"assistant","entrypoint":"sdk-cli","timestamp":"`+at("2026-11-03 10:00")+`","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":2500,"cache_creation_input_tokens":300,"output_tokens":4}}}`)
	if c := EstimateAskCost(home, "claude", prompt); !c.Known || c.Input != 2810+int64(len(prompt))/4 || c.Cached != 2500 || c.Source != "recorded claude print run" {
		t.Fatalf("claude %+v", c)
	}
	if regexp.MustCompile(`[/\\@]`).MatchString(prompt) {
		t.Fatal("prompt holds a path or address")
	}
}
