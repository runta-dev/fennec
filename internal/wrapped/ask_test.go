package wrapped

import (
	"path/filepath"
	"reflect"
	"regexp"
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
	const p, ws = "PROMPT", "/tmp/fen-wrapped-ask-1"
	want := map[string][]string{
		"codex":  {"exec", "--skip-git-repo-check", "--sandbox", "read-only", "--", p},
		"claude": {"-p", "--tools=", "--strict-mcp-config", "--no-session-persistence", "--", p},
		"pi":     {"--print", "--no-session", "--no-tools", "--no-extensions", "--no-mcp", p},
		"cursor": {"--workspace", ws, "-p", "--mode", "ask", "--output-format", "text", "--trust", "--", p},
	}
	for agent, w := range want {
		got, ok := AskAgentArgs(agent, p, ws)
		if !ok || !reflect.DeepEqual(got, w) {
			t.Errorf("%s: %q %v, want %q", agent, got, ok, w)
		}
		for i, arg := range got {
			if arg == "" {
				t.Errorf("%s: empty argv element at %d in %q", agent, i, got)
			}
		}
		if !Askable(agent) {
			t.Errorf("%s not askable", agent)
		}
	}
	for _, agent := range []string{"grokbot", "grok", "kimi", "agy", "nope"} {
		if args, ok := AskAgentArgs(agent, p, ws); ok || args != nil || Askable(agent) {
			t.Errorf("%s should have no ask mode: %q", agent, args)
		}
	}
}

func TestAskPromptIsExactAndCarriesNoStats(t *testing.T) {
	want := "You're writing a short note for this user's Year with Agents card, like signing a friend's greeting card.\n" +
		"Say how it feels to work with them, in 1-2 warm sentences (at most 120 characters).\n" +
		"Keep it general: no dates, numbers, project names, or code. Don't run tools or read files.\n" +
		`Plain text, one line, no quotes or markdown. Say "agent", never "AI".`
	if AskPrompt != want {
		t.Fatalf("AskPrompt =\n%s\nwant\n%s", AskPrompt, want)
	}
	// The only digits are the prompt's own length rules.
	if digits := regexp.MustCompile(`\d+`).FindAllString(AskPrompt, -1); !reflect.DeepEqual(digits, []string{"1", "2", "120"}) {
		t.Fatalf("prompt digits %v", digits)
	}
	for _, leak := range []string{"Persona", "Traits", "session", "token", "Sprinter", AskPromptMarker} {
		if strings.Contains(AskPrompt, leak) {
			t.Errorf("prompt carries %q", leak)
		}
	}
	got := AskConsent()
	if got[len(got)-1] != AskCost || strings.Join(got[2:len(got)-1], "\n") != AskPrompt || !reflect.DeepEqual(got[:2], AskIntro()) {
		t.Fatalf("AskConsent = %q", got)
	}
	if want := []string{"We'll ask up to 3 of your agents for a short note about working with you.", "This is the prompt we'll send:"}; !reflect.DeepEqual(AskIntro(), want) {
		t.Fatalf("intro %q", AskIntro())
	}
	if AskQuestion != "Ask your agents to write you a note? Uses your installed agent CLIs and makes model calls. [y/N]" {
		t.Fatalf("question %q", AskQuestion)
	}
	if AskCost != "Each agent uses a small amount of its own quota (a few thousand tokens)." {
		t.Fatalf("cost %q", AskCost)
	}
	if Title != "Your Year with Agents" || Subtitle != "Look back on how you worked with agents" {
		t.Fatalf("title %q subtitle %q", Title, Subtitle)
	}
}

func TestCleanAgentQuote(t *testing.T) {
	cases := map[string]string{
		`"Working with you feels easy."`:            "Working with you feels easy.",
		"**You** make the hard parts _feel_ light.": "You make the hard parts feel light.",
		"- `Calm`, clear and kind.":                 "Calm, clear and kind.",
		"\u201cYou keep me honest.\u201d":           "You keep me honest.",
		"  ":                                        "",
		"> # Quick asks, quick wins.":               "Quick asks, quick wins.",
	}
	for in, want := range cases {
		if got := CleanAgentQuote(in); got != want {
			t.Errorf("CleanAgentQuote(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("warm words ", 30)
	got := CleanAgentQuote(long)
	if n := utf8.RuneCountInString(got); n > MaxAgentQuoteRunes || n < 100 {
		t.Fatalf("len %d: %q", n, got)
	}
	if !strings.HasSuffix(got, "\u2026") || strings.HasSuffix(strings.TrimSuffix(got, "\u2026"), " ") {
		t.Fatalf("not cut at a word boundary: %q", got)
	}
	body := strings.TrimSuffix(got, "\u2026")
	if !strings.HasPrefix(long, body) || long[len(body)] != ' ' {
		t.Fatalf("cut inside a word: %q", got)
	}
	if TruncateQuote("short", 120) != "short" {
		t.Fatal("short text changed")
	}
}

func TestQuoteFromReply(t *testing.T) {
	cases := []struct {
		raw      string
		want     string
		rejected bool
	}{
		{"You make every late fix feel calm.\n", "You make every late fix feel calm.", false},
		{"\n\n\"Straight to the point, and I love it.\"\nsecond line\n", "Straight to the point, and I love it.", false},
		{"We shipped 42 fixes together.\nYou always bring the clear ask.", "You always bring the clear ask.", false},
		{"See you in March!\nTwelve sessions in a row.\nOn Monday we hit fen/app.", "", true},
		{"You are my favorite AI user.", "", true},
		{"Your notes in ~/code are great.", "", true},
		{"", "", false},
		{"   \n  \n", "", false},
	}
	for _, c := range cases {
		got, rejected := QuoteFromReply(c.raw, nil)
		if got != c.want || rejected != c.rejected {
			t.Errorf("QuoteFromReply(%q) = %q %v, want %q %v", c.raw, got, rejected, c.want, c.rejected)
		}
	}
	if line, _ := QuoteFromReply("Working on fennec with you is fun.", []string{"Fennec"}); line != "" {
		t.Fatalf("project name kept: %q", line)
	}
}

func TestSkipFootnoteIsFriendly(t *testing.T) {
	skips := []AskSkip{{Agent: "cursor", Reason: SkipNotSignedIn}, {Agent: "codex", Reason: SkipTimeout}}
	want := "Cursor isn't signed in, try `cursor-agent login` \u00b7 Codex timed out, rerun. " + skipRerunHint
	got := SkipFootnote(skips)
	if got != want {
		t.Fatalf("footnote %q", got)
	}
	if !strings.Contains(got, " \u00b7 ") || !strings.HasSuffix(got, skipRerunHint) {
		t.Fatalf("missing separator or rerun line: %q", got)
	}
	for _, leak := range []string{"/Applications", "stderr", "Bearer", "token=", "sk-"} {
		if strings.Contains(got, leak) {
			t.Errorf("footnote leaks %q: %q", leak, got)
		}
	}
	if SkipFootnote(nil) != "" {
		t.Fatal("empty footnote")
	}
}

func TestSkipDesktopHintNeverSendsThePersonToTheCLI(t *testing.T) {
	for _, bad := range []string{"rerun", "fen year", "`"} {
		if strings.Contains(strings.ToLower(SkipDesktopHint), bad) {
			t.Fatalf("desktop hint %q mentions %q", SkipDesktopHint, bad)
		}
	}
	if SkipDesktopHint != "Then come back and click Regenerate." {
		t.Fatalf("desktop hint %q", SkipDesktopHint)
	}
	// The terminal footnote keeps the rerun line.
	if got := SkipFootnote([]AskSkip{{Agent: "cursor", Reason: SkipNotSignedIn}}); !strings.HasSuffix(got, "Then rerun `fen year`.") {
		t.Fatalf("CLI footnote %q", got)
	}
}

func TestSkipHintRowsReasonTable(t *testing.T) {
	cases := []struct {
		agent, reason, detail, err, action string
		chip                               bool
	}{
		{"claude", SkipNotSignedIn, "", "Not signed in", "claude auth login --claudeai", true},
		{"cursor", SkipNotSignedIn, "", "Not signed in", "cursor-agent login", true},
		{"codex", SkipNotSignedIn, "", "Not signed in", "codex login --device-auth", true},
		{"pi", SkipNotSignedIn, "", "Not signed in", "sign in", false},
		{"codex", SkipBrokenInstall, "", "Codex install is broken, reinstall it", "", false},
		{"claude", SkipBrokenInstall, "", "Claude install is broken, reinstall it", "", false},
		{"claude", SkipRateLimited, "", "Rate limited or out of quota", "rerun", false},
		{"claude", SkipModelUnavailable, "", "Model unavailable", "rerun", false},
		{"claude", SkipNetwork, "", "Network error", "rerun", false},
		{"claude", SkipTimeout, "", "Timed out", "rerun", false},
		{"claude", SkipCLITooOld, "", "CLI too old, update it", "", false},
		{"claude", SkipNotFound, "", "CLI not found", "rerun", false},
		{"claude", SkipEmpty, "", "Nothing to say", "rerun", false},
		{"claude", SkipRejected, "", "Note didn't fit", "rerun", false},
		{"claude", SkipFailed, "", "Couldn't answer", "rerun", false},
		{"claude", SkipFailed, "Error: sandbox failed to start", "Error: sandbox failed to start", "rerun", false},
		{"claude", "other", "", "Couldn't answer", "rerun", false},
	}
	for _, tc := range cases {
		rows := SkipHintRows([]AskSkip{{Agent: tc.agent, Reason: tc.reason, Detail: tc.detail}})
		if len(rows) != 1 {
			t.Fatalf("%s/%s: len=%d", tc.agent, tc.reason, len(rows))
		}
		r := rows[0]
		if r.Agent != tc.agent || r.Error != tc.err || r.Action != tc.action || r.Chip != tc.chip {
			t.Fatalf("%s/%s: %+v", tc.agent, tc.reason, r)
		}
		if tc.reason != SkipBrokenInstall && tc.detail == "" && SkipErrorLabel(tc.reason) != tc.err {
			t.Fatalf("label %s: %q", tc.reason, SkipErrorLabel(tc.reason))
		}
		action, chip := SkipAction(AskSkip{Agent: tc.agent, Reason: tc.reason, Detail: tc.detail})
		if action != tc.action || chip != tc.chip {
			t.Fatalf("action %s/%s: %q chip=%v", tc.agent, tc.reason, action, chip)
		}
	}
	if SkipHintRows(nil) != nil || SkipRerunCommand != "fen year" {
		t.Fatal("nil rows / rerun command")
	}
}

// TestFriendlySkipAskableCLIFailures covers every askable CLI × failure reason.
// Missing CLIs are not asked, so not_found is omitted from this matrix.
func TestFriendlySkipAskableCLIFailures(t *testing.T) {
	agents := []string{"claude", "codex", "cursor", "pi"}
	for _, agent := range agents {
		if !Askable(agent) {
			t.Fatalf("%s should be askable", agent)
		}
	}
	reasons := []string{SkipNotSignedIn, SkipTimeout, SkipEmpty, SkipRejected, SkipFailed}
	for _, agent := range agents {
		for _, reason := range reasons {
			got := FriendlySkip(AskSkip{Agent: agent, Reason: reason})
			name := AgentName(agent)
			if got == "" || strings.Contains(got, "/Applications") || strings.Contains(got, "stderr") {
				t.Fatalf("%s/%s: %q", agent, reason, got)
			}
			switch reason {
			case SkipNotSignedIn:
				if cmd := AskLoginCommand(agent); cmd != "" {
					want := name + " isn't signed in, try `" + cmd + "`"
					if got != want {
						t.Errorf("%s/%s: got %q want %q", agent, reason, got, want)
					}
				} else if got != "sign in to "+name {
					t.Errorf("%s/%s flagged generic: got %q", agent, reason, got)
				}
			case SkipTimeout:
				if got != name+" timed out, rerun" {
					t.Errorf("%s/%s: %q", agent, reason, got)
				}
			case SkipEmpty:
				if got != name+" had nothing to say, rerun" {
					t.Errorf("%s/%s: %q", agent, reason, got)
				}
			case SkipRejected:
				if got != name+"'s note didn't fit the card, rerun" {
					t.Errorf("%s/%s: %q", agent, reason, got)
				}
			case SkipFailed:
				if got != name+" couldn't answer, rerun" {
					t.Errorf("%s/%s: %q", agent, reason, got)
				}
			}
		}
	}
	if AskLoginCommand("pi") != "" {
		t.Fatal("pi has no login subcommand in NativeLoginCommand; AskLoginCommand must stay empty")
	}
	if got := FriendlySkip(AskSkip{Agent: "pi", Reason: SkipNotSignedIn}); got != "sign in to Pi" {
		t.Fatalf("pi not_signed_in flagged generic: %q", got)
	}
}

func notesOf(t *testing.T, r Report) Card {
	t.Helper()
	for _, c := range r.Cards {
		if c.ID == "notes" {
			return c
		}
	}
	t.Fatalf("no notes card in %v", r.Cards)
	return Card{}
}

func askReport() Report {
	r := Report{Year: 2026, Agents: map[string]Stats{"claude": {Sessions: 3}, "codex": {Sessions: 2}, "cursor": {Sessions: 1}}}
	r.Cards = buildCards(r)
	return r
}

func hasNotesCard(r Report) bool {
	for _, c := range r.Cards {
		if c.ID == "notes" {
			return true
		}
	}
	return false
}

func TestGreetingCardStates(t *testing.T) {
	r := askReport()
	if hasNotesCard(r) {
		t.Fatal("declined ask must omit the greeting card")
	}
	base := len(r.Cards)

	all := askReport()
	all.ApplyAskResults(nil, []AskSkip{{Agent: "claude", Reason: SkipNotSignedIn}, {Agent: "codex", Reason: SkipTimeout}})
	c := notesOf(t, all)
	wantFoot := SkipFootnote([]AskSkip{{Agent: "claude", Reason: SkipNotSignedIn}, {Agent: "codex", Reason: SkipTimeout}})
	if c.Vars["state"] != "skipped" || c.Lines[0] != AllSkippedHeadline || c.Lines[1] != AllSkippedSubline || c.Footnote != wantFoot {
		t.Fatalf("all-skipped card %+v", c)
	}
	if AllSkippedHeadline != "Your agents are warming up their pens." || AllSkippedSubline != "One quick step and they'll leave you a note." {
		t.Fatal("all-skipped copy changed")
	}
	if !strings.Contains(c.Footnote, skipRerunHint) {
		t.Fatal("all-skipped card missing rerun hint")
	}
	if len(all.Cards) != base+1 {
		t.Fatalf("all-skipped card count %d, want %d", len(all.Cards), base+1)
	}

	part := askReport()
	part.ApplyAskResults([]AgentQuote{{"claude", "You keep things calm."}}, []AskSkip{{Agent: "codex", Reason: SkipTimeout}})
	c = notesOf(t, part)
	notes, _ := c.Vars["notes"].([]NoteLayout)
	wantPart := SkipFootnote([]AskSkip{{Agent: "codex", Reason: SkipTimeout}})
	if c.Vars["state"] != "notes" || len(notes) != 1 || notes[0].Line != "You keep things calm." || c.Footnote != wantPart {
		t.Fatalf("partial card %+v", c)
	}
	if len(part.Cards) != base+1 {
		t.Fatalf("notes card count %d, want %d", len(part.Cards), base+1)
	}

	full := askReport()
	full.ApplyAskResults([]AgentQuote{{"claude", "One."}, {"codex", "Two."}, {"cursor", "Three."}, {"pi", "Four."}}, nil)
	c = notesOf(t, full)
	notes, _ = c.Vars["notes"].([]NoteLayout)
	if len(notes) != MaxAskAgents || c.Footnote != "" || len(full.AgentQuotes) != MaxAskAgents {
		t.Fatalf("all-answered card %+v", c)
	}
}

func TestApplyAskResultsKeepsOtherCards(t *testing.T) {
	r := askReport()
	before := make([]Card, len(r.Cards))
	copy(before, r.Cards)
	r.ApplyAskResults([]AgentQuote{{"claude", "Hi there."}}, nil)
	if len(r.Cards) != len(before)+1 {
		t.Fatalf("cards %d -> %d, want +1 greeting card", len(before), len(r.Cards))
	}
	byID := map[string]Card{}
	for _, c := range r.Cards {
		byID[c.ID] = c
	}
	for _, c := range before {
		if !reflect.DeepEqual(byID[c.ID], c) {
			t.Errorf("card %s changed", c.ID)
		}
	}
	if byID["notes"].Vars["state"] != "notes" {
		t.Fatalf("greeting card %+v", byID["notes"])
	}
}

func TestLayoutSignedNotes(t *testing.T) {
	agents := []string{"claude", "codex", "cursor"}
	lines := []string{
		"You make the late nights feel like a calm, steady jam session.",
		strings.Repeat("Warm and clear, ", 7) + "always.",
		"Short asks, sharp edits, and a good laugh along the way.",
	}
	wantTint := map[string]string{
		"claude": NoteTintClaude, "codex": NoteTintCodex, "cursor": NoteTintCursor,
	}
	wantRot := map[int][]float64{
		1: {0},
		2: {-4, 4},
		3: {-5, 3, -2},
	}
	for n := 1; n <= 3; n++ {
		var qs []AgentQuote
		for i := 0; i < n; i++ {
			qs = append(qs, AgentQuote{agents[i], lines[i]})
		}
		got := LayoutSignedNotes(qs)
		if len(got) != n || !reflect.DeepEqual(got, LayoutSignedNotes(qs)) {
			t.Fatalf("n=%d: %d notes or not deterministic", n, len(got))
		}
		for i, a := range got {
			if a.Line != lines[i] || a.Agent != agents[i] {
				t.Errorf("n=%d: note %d is %q", n, i, a.Line)
			}
			if a.Rotate != wantRot[n][i] {
				t.Errorf("n=%d: note %d rotate %v want %v", n, i, a.Rotate, wantRot[n][i])
			}
			if a.Color != wantTint[a.Agent] {
				t.Errorf("n=%d: color %s want %s", n, a.Color, wantTint[a.Agent])
			}
			x0, y0, x1, y1 := NoteBounds(a)
			if x0 < 0 || x1 > NoteCardW || y0 < 420 || y1 > NoteCardH {
				t.Errorf("n=%d: note %d outside the card body: %v %v %v %v", n, i, x0, y0, x1, y1)
			}
		}
		if n == 2 {
			if w := NoteOverlapWidth(got[0], got[1]); w > NoteOverlapMax+0.01 {
				t.Errorf("two-up overlap width %v, want <=%v", w, NoteOverlapMax)
			}
			for i, a := range got {
				x0, _, x1, _ := NoteBounds(a)
				if x0 < NoteMargin-0.5 || x1 > NoteCardW-NoteMargin+0.5 {
					t.Errorf("two-up note %d AABB outside %vpx margin: %v..%v", i, NoteMargin, x0, x1)
				}
			}
			if got[0].FontPx < NoteFontMin2 || got[0].FontPx > NoteFontMax2 {
				t.Errorf("two-up font %d outside %d..%d", got[0].FontPx, NoteFontMin2, NoteFontMax2)
			}
		}
		if n == 1 && (got[0].X != 220 || got[0].W != 640 || got[0].H != 820) {
			t.Errorf("one-up geometry %+v", got[0])
		}
		if got[0].FontPx < 1 {
			t.Errorf("n=%d: missing fitted font", n)
		}
	}
	if LayoutSignedNotes(nil) != nil || len(LayoutSignedNotes([]AgentQuote{{"a", "1"}, {"b", "2"}, {"c", "3"}, {"d", "4"}})) != 3 {
		t.Fatal("bounds")
	}
	if NoteTint("codex") != NoteTintCodex || NoteTab("claude") != NoteTabClaude || NoteEmptyTint != "#F0F1F3" {
		t.Fatalf("tint/tab constants drifted: empty=%s", NoteEmptyTint)
	}
}

func TestOwnSessionPromptMatches(t *testing.T) {
	if !isAskPrompt(AskPrompt) || !isAskPrompt("  "+AskPrompt) || !isAskPrompt(AskPromptMarker+"\nold") {
		t.Fatal("ask prompt not recognized")
	}
	if isAskPrompt("Tell me about my Year with Agents card") {
		t.Fatal("ordinary prompt excluded")
	}
}

func TestCardOrderIncludesNotes(t *testing.T) {
	joined := strings.Join(CardOrder, ",")
	if !strings.Contains(joined, "persona,notes,advice") {
		t.Fatalf("CardOrder = %v", CardOrder)
	}
}

func TestOwnSessionExclusionAllCollectors(t *testing.T) {
	home := t.TempDir()
	askPrompt := AskPromptMarker + "\nYou are testing exclusion."
	mentionPrompt := "Can you explain how " + AskPromptMarker + " works in wrapped?"

	write(t, filepath.Join(home, ".claude/projects/-Users-dev-app/real.jsonl"),
		`{"type":"user","uuid":"cu1","cwd":"/Users/dev/app","timestamp":"2026-06-01T10:00:00Z","message":{"role":"user","content":"`+mentionPrompt+`"}}`,
		`{"type":"assistant","uuid":"ca1","requestId":"cr1","timestamp":"2026-06-01T10:01:00Z","message":{"id":"cm1","model":"claude-sonnet-4","content":[{"type":"text","text":"sure"}],"usage":{"input_tokens":100,"output_tokens":50}}}`)
	write(t, filepath.Join(home, ".claude/projects/-tmp-"+AskTempDirPrefix+"111/ask-dir.jsonl"),
		`{"type":"user","uuid":"cu2","cwd":"/tmp/`+AskTempDirPrefix+`111","timestamp":"2026-06-02T10:00:00Z","message":{"role":"user","content":"hello"}}`,
		`{"type":"assistant","uuid":"ca2","requestId":"cr2","timestamp":"2026-06-02T10:01:00Z","message":{"id":"cm2","model":"claude-opus-4","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":500,"output_tokens":200}}}`)
	write(t, filepath.Join(home, ".claude/projects/-Users-dev-other/ask-prompt.jsonl"),
		`{"type":"user","uuid":"cu3","cwd":"/Users/dev/other","timestamp":"2026-06-03T10:00:00Z","message":{"role":"user","content":"`+AskPromptMarker+`\nstats"}}`,
		`{"type":"assistant","uuid":"ca3","requestId":"cr3","timestamp":"2026-06-03T10:01:00Z","message":{"id":"cm3","model":"claude-opus-4","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":900,"output_tokens":300}}}`)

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

	kimiUser := func(ms int64, text string) string {
		return `{"type":"context.append_message","agentId":"main","message":{"role":"user","content":[{"type":"text","text":"` + text + `"}],"origin":{"kind":"user"}},"time":` + strconv.FormatInt(ms, 10) + `}`
	}
	write(t, filepath.Join(home, ".kimi-code/sessions/ws/session_real/agents/main/wire.jsonl"),
		kimiUser(tReal, mentionPrompt))
	write(t, filepath.Join(home, ".kimi-code/sessions/ws/session_ask/agents/main/wire.jsonl"),
		kimiUser(tReal+60_000, AskPromptMarker+`\nstats`))

	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/real/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-06-01T10:00:00Z","content":"<USER_REQUEST>\n`+mentionPrompt+`\n</USER_REQUEST>"}`)
	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/ask/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-06-02T10:00:00Z","content":"<USER_REQUEST>\n`+AskPromptMarker+`\nstats\n</USER_REQUEST>"}`)

	r, _ := collect(t, home)

	wantSessions := map[string]int{
		"claude":  1,
		"codex":   1,
		"cursor":  2,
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
