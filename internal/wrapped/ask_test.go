package wrapped

import (
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRankAskCandidates(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour

	cases := []struct {
		name   string
		agents map[string]Stats
		want   []string
	}{
		{
			name: "recent window beats higher session count",
			agents: map[string]Stats{
				"claude": {Sessions: 500, Tokens: &Tokens{Total: 9_000_000}, LastUsed: now.Add(-AskRecentWindow - time.Second)},
				"codex":  {Sessions: 2, Tokens: &Tokens{Total: 100}, LastUsed: now.Add(-5 * day)},
				"pi":     {Sessions: 1, LastUsed: now.Add(-AskRecentWindow)}, // inclusive boundary
			},
			want: []string{"codex", "pi", "claude"},
		},
		{
			name: "session count then tokens then last-used then name",
			agents: map[string]Stats{
				"cursor": {Sessions: 10, Tokens: &Tokens{Total: 500}, LastUsed: now.Add(-2 * day)},
				"codex":  {Sessions: 10, Tokens: &Tokens{Total: 500}, LastUsed: now.Add(-1 * day)},
				"claude": {Sessions: 10, Tokens: &Tokens{Total: 900}, LastUsed: now.Add(-10 * day)},
				"pi":     {Sessions: 20, Tokens: nil, LastUsed: now.Add(-20 * day)},
				"grok":   {Sessions: 10, Tokens: &Tokens{Total: 500}, LastUsed: now.Add(-1 * day)},
				"agy":    {Sessions: 10, Tokens: &Tokens{Total: 500}, LastUsed: now.Add(-1 * day)},
			},
			want: []string{"pi", "claude", "agy", "codex", "grok", "cursor"},
		},
		{
			name: "nil tokens loses to positive tokens on session tie",
			agents: map[string]Stats{
				"kimi":   {Sessions: 8, Tokens: nil, LastUsed: now.Add(-1 * day)},
				"claude": {Sessions: 8, Tokens: &Tokens{Total: 1}, LastUsed: now.Add(-2 * day)},
			},
			want: []string{"claude", "kimi"},
		},
		{
			name: "same tie-breaks apply outside recent window",
			agents: map[string]Stats{
				"grok":   {Sessions: 15, Tokens: &Tokens{Total: 100}, LastUsed: now.Add(-90 * day)},
				"codex":  {Sessions: 15, Tokens: &Tokens{Total: 200}, LastUsed: now.Add(-120 * day)},
				"claude": {Sessions: 30, Tokens: &Tokens{Total: 50}, LastUsed: now.Add(-150 * day)},
				"pi":     {Sessions: 15, Tokens: &Tokens{Total: 100}, LastUsed: now.Add(-90 * day)},
			},
			want: []string{"claude", "codex", "grok", "pi"},
		},
		{
			name: "zero-usage agents are excluded and LastDate acts as fallback",
			agents: map[string]Stats{
				"claude": {Sessions: 0, Tokens: &Tokens{Total: 999}, LastUsed: now},
				"codex":  {Sessions: 4, LastDate: now.Add(-3 * day).Format(time.DateOnly)},
				"pi":     {Sessions: 9, LastDate: now.Add(-60 * day).Format(time.DateOnly)},
			},
			want: []string{"codex", "pi"},
		},
		{
			name: "determinism across identical entries",
			agents: map[string]Stats{
				"pi":     {Sessions: 5, Tokens: &Tokens{Total: 1000}, LastUsed: now.Add(-2 * day)},
				"claude": {Sessions: 5, Tokens: &Tokens{Total: 1000}, LastUsed: now.Add(-2 * day)},
				"codex":  {Sessions: 5, Tokens: &Tokens{Total: 1000}, LastUsed: now.Add(-2 * day)},
				"cursor": {Sessions: 5, Tokens: &Tokens{Total: 1000}, LastUsed: now.Add(-2 * day)},
			},
			want: []string{"claude", "codex", "cursor", "pi"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for run := 0; run < 20; run++ {
				got := RankAskCandidates(tc.agents, now)
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("run %d: got %v, want %v", run, got, tc.want)
				}
			}
		})
	}
}

func TestAskAgentArgs(t *testing.T) {
	prompt := "[fen-wrapped-ask]\nhello"
	supported := map[string][]string{
		"codex":  {"exec", "--skip-git-repo-check", "--sandbox", "read-only", prompt},
		"claude": {"-p", "--tools", "", "--no-session-persistence", "--", prompt},
		"pi":     {"--print", "--no-session", "--no-tools", "--no-extensions", "--no-mcp", prompt},
		"cursor": {"-p", "--mode", "ask", "--output-format", "text", "--trust", prompt},
	}
	for agent, want := range supported {
		got, ok := AskAgentArgs(agent, prompt)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("AskAgentArgs(%q) = (%v, %v), want (%v, true)", agent, got, ok, want)
		}
	}
	for _, skipped := range []string{"grokbot", "grok", "kimi", "agy", "unknown", ""} {
		if got, ok := AskAgentArgs(skipped, prompt); ok || got != nil {
			t.Errorf("AskAgentArgs(%q) = (%v, %v), want (nil, false)", skipped, got, ok)
		}
	}
}

func TestBuildAskPromptStatsOnly(t *testing.T) {
	r := Report{
		Year: 2026,
		Persona: PersonaResult{
			Persona: "conductor",
			Title:   "Conductor",
		},
		Total: Stats{
			Sessions:            42,
			ActiveDays:          19,
			MessagesFromMe:      310,
			WordsFromMe:         4800,
			TotalRunMinutes:     275,
			LongestFocusMinutes: 95,
			LongestBackAndForth: 18,
			BusiestWeekday:      "Wednesday",
			BusiestHour:         14,
			BusiestMonth:        "October",
			Tokens:              &Tokens{Total: 1_500_000},
		},
		Agents: map[string]Stats{
			"claude": {Sessions: 25, MessagesFromMe: 180, TotalRunMinutes: 160},
			"codex":  {Sessions: 17, MessagesFromMe: 130, TotalRunMinutes: 115},
		},
	}
	prompt := BuildAskPrompt(r, "claude")
	if !strings.HasPrefix(prompt, AskPromptMarker+"\n") {
		t.Fatalf("prompt does not start with marker: %q", prompt)
	}
	for _, want := range []string{
		"You are Claude Code",
		"Title: Conductor",
		"42 sessions across 19 active days, 310 messages, 4,800 words",
		"4h 35m total run time",
		"1h 35m longest focus",
		"18 turns longest thread",
		"busiest Wednesday at 2 PM in October",
		"1.5 million total",
		"Claude Code (25 sessions, 180 messages)",
		"Your stats (Claude Code): 25 sessions, 180 messages, 2h 40m total run time",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	for _, bad := range []string{"/Users/", "/home/", ".jsonl", "sk-", "Bearer "} {
		if strings.Contains(prompt, bad) {
			t.Errorf("prompt unexpectedly contains %q", bad)
		}
	}
}

func TestCleanAgentQuote(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"   \n\t  ", ""},
		{"\"You keep every thread moving.\"\n\nExtra paragraph ignored.", "You keep every thread moving."},
		{"\u201cShort prompts, big momentum.\u201d", "Short prompts, big momentum."},
		{"`Line one\nline two`", "Line one line two"},
	}
	for _, tc := range cases {
		if got := CleanAgentQuote(tc.in); got != tc.want {
			t.Errorf("CleanAgentQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	long := strings.Repeat("word ", 80)
	got := CleanAgentQuote(long)
	if utf8.RuneCountInString(got) > MaxAgentQuoteRunes || !strings.HasSuffix(got, "...") {
		t.Fatalf("long quote not bounded: len=%d %q", utf8.RuneCountInString(got), got)
	}
}

func TestApplyAgentQuotes(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/repo/s1.jsonl"),
		`{"type":"user","uuid":"u1","timestamp":"2026-09-01T14:00:00Z","message":{"role":"user","content":"alpha bravo"}}`)
	r, _ := collect(t, home)
	r.ApplyAgentQuotes([]AgentQuote{
		{Agent: "claude", Line: `"Clean prompts every day."`},
		{Agent: "claude", Line: "duplicate ignored"},
		{Agent: "unknown", Line: "unknown ignored"},
		{Agent: "codex", Line: "   "},
		{Agent: "codex", Line: "Fast fixes and calm handoffs."},
		{Agent: "cursor", Line: "Always shipping by dinner."},
		{Agent: "pi", Line: "Fourth agent capped."},
	})
	if len(r.AgentQuotes) != 3 {
		t.Fatalf("got %d quotes: %+v", len(r.AgentQuotes), r.AgentQuotes)
	}
	if r.AgentQuotes[0] != (AgentQuote{Agent: "claude", Line: "Clean prompts every day."}) ||
		r.AgentQuotes[1].Agent != "codex" || r.AgentQuotes[2].Agent != "cursor" {
		t.Fatalf("unexpected quotes: %+v", r.AgentQuotes)
	}
	var persona *Card
	for i := range r.Cards {
		if r.Cards[i].ID == "persona" {
			persona = &r.Cards[i]
		}
	}
	if persona == nil {
		t.Fatal("missing persona card")
	}
	qs, ok := persona.Vars["agent_quotes"].([]AgentQuote)
	if !ok || len(qs) != 3 {
		t.Fatalf("persona card agent_quotes = %#v", persona.Vars["agent_quotes"])
	}
}

func TestOwnSessionExclusionAllCollectors(t *testing.T) {
	home := t.TempDir()
	askPrompt := AskPromptMarker + "\nYou are testing exclusion."
	mentionPrompt := "Can you explain how " + AskPromptMarker + " works in wrapped?"

	// 1. Claude: 1 real session mentioning marker mid-sentence + 2 ask sessions (cwd-encoded dir & prompt marker).
	write(t, filepath.Join(home, ".claude/projects/-Users-dev-app/real.jsonl"),
		`{"type":"user","uuid":"cu1","cwd":"/Users/dev/app","timestamp":"2026-06-01T10:00:00Z","message":{"role":"user","content":"`+mentionPrompt+`"}}`,
		`{"type":"assistant","uuid":"ca1","requestId":"cr1","timestamp":"2026-06-01T10:01:00Z","message":{"id":"cm1","model":"claude-sonnet-4","content":[{"type":"text","text":"sure"}],"usage":{"input_tokens":100,"output_tokens":50}}}`)
	write(t, filepath.Join(home, ".claude/projects/-tmp-"+AskTempDirPrefix+"111/ask-dir.jsonl"),
		`{"type":"user","uuid":"cu2","cwd":"/tmp/`+AskTempDirPrefix+`111","timestamp":"2026-06-02T10:00:00Z","message":{"role":"user","content":"hello"}}`,
		`{"type":"assistant","uuid":"ca2","requestId":"cr2","timestamp":"2026-06-02T10:01:00Z","message":{"id":"cm2","model":"claude-opus-4","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":500,"output_tokens":200}}}`)
	write(t, filepath.Join(home, ".claude/projects/-Users-dev-other/ask-prompt.jsonl"),
		`{"type":"user","uuid":"cu3","cwd":"/Users/dev/other","timestamp":"2026-06-03T10:00:00Z","message":{"role":"user","content":"`+AskPromptMarker+`\nstats"}}`,
		`{"type":"assistant","uuid":"ca3","requestId":"cr3","timestamp":"2026-06-03T10:01:00Z","message":{"id":"cm3","model":"claude-opus-4","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":900,"output_tokens":300}}}`)

	// 2. Codex: 1 real rollout + 1 ask rollout (cwd) + 1 ask rollout (marker) with tokens.
	write(t, filepath.Join(home, ".codex/sessions/2026/06/01/rollout-real.jsonl"),
		`{"timestamp":"2026-06-01T10:00:00Z","type":"session_meta","payload":{"id":"codex-real","cwd":"/Users/dev/app"}}`,
		`{"timestamp":"2026-06-01T10:00:01Z","type":"turn_context","payload":{"model":"gpt-5.3"}}`,
		`{"timestamp":"2026-06-01T10:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+mentionPrompt+`"}]}}`,
		`{"timestamp":"2026-06-01T10:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":200,"cached_input_tokens":0,"output_tokens":40,"total_tokens":240}}}}`)
	write(t, filepath.Join(home, ".codex/sessions/2026/06/02/rollout-ask-cwd.jsonl"),
		`{"timestamp":"2026-06-02T10:00:00Z","type":"session_meta","payload":{"id":"codex-ask-1","cwd":"/tmp/`+AskTempDirPrefix+`222"}}`,
		`{"timestamp":"2026-06-02T10:00:01Z","type":"turn_context","payload":{"model":"gpt-5.3"}}`,
		`{"timestamp":"2026-06-02T10:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`,
		`{"timestamp":"2026-06-02T10:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":999,"cached_input_tokens":0,"output_tokens":1,"total_tokens":1000}}}}`)
	write(t, filepath.Join(home, ".codex/sessions/2026/06/03/rollout-ask-marker.jsonl"),
		`{"timestamp":"2026-06-03T10:00:00Z","type":"session_meta","payload":{"id":"codex-ask-2","cwd":"/Users/dev/app"}}`,
		`{"timestamp":"2026-06-03T10:00:02Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+AskPromptMarker+`\nstats"}]}}`,
		`{"timestamp":"2026-06-03T10:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":800,"cached_input_tokens":0,"output_tokens":50,"total_tokens":850}}}}`)

	// 3. Cursor CLI (store.db) + IDE (state.vscdb): 1 real CLI + 1 ask CLI + 1 real IDE + 1 ask IDE.
	tReal := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/Users/dev/app", cursorCLIFixture{
		id: "cur-cli-real", createdAt: tReal, model: "claude-4",
		messages: []any{
			map[string]any{"id": "m1", "role": "user", "content": mentionPrompt, "timestamp": tReal},
			map[string]any{"id": "m2", "role": "assistant", "content": "ok", "timestamp": tReal + 1000, "usage": map[string]any{"input_tokens": 50, "output_tokens": 20}},
		},
	})
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/tmp/"+AskTempDirPrefix+"333", cursorCLIFixture{
		id: "cur-cli-ask", createdAt: tReal + 60_000, model: "claude-4",
		messages: []any{
			map[string]any{"id": "m3", "role": "user", "content": askPrompt, "timestamp": tReal + 60_000},
			map[string]any{"id": "m4", "role": "assistant", "content": "quote", "timestamp": tReal + 61_000, "usage": map[string]any{"input_tokens": 500, "output_tokens": 200}},
		},
	})
	cursorStore(t, home, map[string]string{
		"composerData:ide-real": `{"createdAt":1780308000000}`,
		"bubbleId:ide-real:b1":  `{"type":1,"createdAt":"2026-06-01T11:00:00Z","text":"real ide prompt"}`,
		"composerData:ide-ask":  `{"createdAt":1780308060000}`,
		"bubbleId:ide-ask:b1":   `{"type":1,"createdAt":"2026-06-01T11:01:00Z","text":"` + AskPromptMarker + `\nstats"}`,
	})

	// 4. Grok CLI: 1 real + 1 ask by bucket/cwd + 1 ask by prompt marker (with usage.json).
	write(t, filepath.Join(home, ".grok/sessions/app/g-real/summary.json"),
		`{"created_at":"2026-06-01T10:00:00Z","current_model_id":"grok-4","cwd":"/Users/dev/app"}`)
	write(t, filepath.Join(home, ".grok/sessions/app/g-real/chat_history.jsonl"),
		`{"role":"user","content":"`+mentionPrompt+`"}`, `{"role":"assistant","content":"ok"}`)
	write(t, filepath.Join(home, ".grok/sessions/app/g-real/usage.json"),
		`{"input_tokens":60,"output_tokens":30}`)
	write(t, filepath.Join(home, ".grok/sessions/%2Ftmp%2F"+AskTempDirPrefix+"444/g-ask-dir/summary.json"),
		`{"created_at":"2026-06-02T10:00:00Z","current_model_id":"grok-4","cwd":"/tmp/`+AskTempDirPrefix+`444"}`)
	write(t, filepath.Join(home, ".grok/sessions/%2Ftmp%2F"+AskTempDirPrefix+"444/g-ask-dir/chat_history.jsonl"),
		`{"role":"user","content":"hello"}`)
	write(t, filepath.Join(home, ".grok/sessions/%2Ftmp%2F"+AskTempDirPrefix+"444/g-ask-dir/usage.json"),
		`{"input_tokens":900,"output_tokens":100}`)
	write(t, filepath.Join(home, ".grok/sessions/other/g-ask-msg/summary.json"),
		`{"created_at":"2026-06-03T10:00:00Z","current_model_id":"grok-4"}`)
	write(t, filepath.Join(home, ".grok/sessions/other/g-ask-msg/chat_history.jsonl"),
		`{"role":"user","content":"`+AskPromptMarker+`\nstats"}`)
	write(t, filepath.Join(home, ".grok/sessions/other/g-ask-msg/usage.json"),
		`{"input_tokens":800,"output_tokens":200}`)

	// 5. Grok Bot: 1 real + 1 ask by workspacePaths + 1 ask by first user prompt.
	grokBase := filepath.Join(home, ".grok")
	writeGrokBotSession(t, grokBase, "gb-real",
		map[string]any{"sessionId": "gb-real", "createdAtMs": tReal, "workspacePaths": []string{"/Users/dev/app"}},
		[]grokBotRow{{table: "cursorDiskKV", key: "agentKv:1", value: []byte(`{"id":"1","role":"user","content":"real grokbot prompt"}`)}}, false)
	writeGrokBotSession(t, grokBase, "gb-ask-ws",
		map[string]any{"sessionId": "gb-ask-ws", "createdAtMs": tReal + 1000, "workspacePaths": []string{"/tmp/" + AskTempDirPrefix + "555"}},
		[]grokBotRow{{table: "cursorDiskKV", key: "agentKv:1", value: []byte(`{"id":"1","role":"user","content":"hello"}`)}}, false)
	writeGrokBotSession(t, grokBase, "gb-ask-msg",
		map[string]any{"sessionId": "gb-ask-msg", "createdAtMs": tReal + 2000, "workspacePaths": []string{"/Users/dev/app"}},
		[]grokBotRow{{table: "cursorDiskKV", key: "agentKv:1", value: []byte(`{"id":"1","role":"user","content":"` + AskPromptMarker + `\nstats"}`)}}, false)

	// 6. Pi: 1 real + 1 ask by encoded dir + 1 ask by session cwd + 1 ask by prompt marker (with tokens).
	write(t, filepath.Join(home, ".pi/agent/sessions/--Users-dev-app--/real.jsonl"),
		`{"type":"session","id":"ps1","cwd":"/Users/dev/app","timestamp":"2026-06-01T10:00:00Z"}`,
		`{"type":"message","id":"pm1","timestamp":"2026-06-01T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"`+mentionPrompt+`"}]}}`,
		`{"type":"message","id":"pm2","timestamp":"2026-06-01T10:00:02Z","message":{"role":"assistant","model":"pi-model","content":[{"type":"text","text":"ok"}],"usage":{"input":70,"output":30}}}`)
	write(t, filepath.Join(home, ".pi/agent/sessions/--tmp-"+AskTempDirPrefix+"666--/ask-dir.jsonl"),
		`{"type":"session","id":"ps2","cwd":"/tmp/`+AskTempDirPrefix+`666","timestamp":"2026-06-02T10:00:00Z"}`,
		`{"type":"message","id":"pm3","timestamp":"2026-06-02T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}`,
		`{"type":"message","id":"pm4","timestamp":"2026-06-02T10:00:02Z","message":{"role":"assistant","model":"pi-model","content":[{"type":"text","text":"ok"}],"usage":{"input":900,"output":100}}}`)
	write(t, filepath.Join(home, ".pi/agent/sessions/--Users-dev-other--/ask-msg.jsonl"),
		`{"type":"session","id":"ps3","cwd":"/Users/dev/other","timestamp":"2026-06-03T10:00:00Z"}`,
		`{"type":"message","id":"pm5","timestamp":"2026-06-03T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"`+AskPromptMarker+`\nstats"}]}}`,
		`{"type":"message","id":"pm6","timestamp":"2026-06-03T10:00:02Z","message":{"role":"assistant","model":"pi-model","content":[{"type":"text","text":"ok"}],"usage":{"input":800,"output":200}}}`)

	// 7. Kimi: 1 real + 1 ask by prompt marker.
	kimiUser := func(ms int64, text string) string {
		return `{"type":"context.append_message","agentId":"main","message":{"role":"user","content":[{"type":"text","text":"` + text + `"}],"origin":{"kind":"user"}},"time":` + strconv.FormatInt(ms, 10) + `}`
	}
	write(t, filepath.Join(home, ".kimi-code/sessions/ws/session_real/agents/main/wire.jsonl"),
		kimiUser(tReal, mentionPrompt))
	write(t, filepath.Join(home, ".kimi-code/sessions/ws/session_ask/agents/main/wire.jsonl"),
		kimiUser(tReal+60_000, AskPromptMarker+`\nstats`))

	// 8. Agy: 1 real + 1 ask by prompt marker (real Antigravity USER_INPUT schema).
	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/real/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-06-01T10:00:00Z","content":"<USER_REQUEST>\n`+mentionPrompt+`\n</USER_REQUEST>"}`)
	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/ask/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-06-02T10:00:00Z","content":"<USER_REQUEST>\n`+AskPromptMarker+`\nstats\n</USER_REQUEST>"}`)

	r, _ := collect(t, home)

	wantSessions := map[string]int{
		"claude":  1,
		"codex":   1,
		"cursor":  2, // 1 CLI + 1 IDE real
		"grok":    1,
		"grokbot": 1,
		"pi":      1,
		"kimi":    1,
		"agy":     1,
	}
	for agent, want := range wantSessions {
		if got := r.Agents[agent].Sessions; got != want {
			t.Errorf("%s sessions = %d, want %d", agent, got, want)
		}
	}
	wantTokens := map[string]int64{
		"claude": 150,
		"codex":  240,
		"cursor": 70,
		"grok":   90,
		"pi":     100,
	}
	for agent, want := range wantTokens {
		got := int64(0)
		if r.Agents[agent].Tokens != nil {
			got = r.Agents[agent].Tokens.Total
		}
		if got != want {
			t.Errorf("%s tokens = %d, want %d (ask session tokens leaked)", agent, got, want)
		}
	}
}
