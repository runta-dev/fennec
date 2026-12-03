package render

import (
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

func notesReport() wrapped.Report {
	r := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{"claude": {Sessions: 3}, "codex": {Sessions: 2}, "cursor": {Sessions: 1}}}
	_ = r.ApplyPasted(nil)
	return r
}

func notesPage(t *testing.T, r wrapped.Report) string {
	t.Helper()
	page, err := Card(r, pos(r, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	if !strings.Contains(s, `class="card cn"`) {
		t.Fatal("no greeting card")
	}
	return s
}

func TestGreetingCardLayouts(t *testing.T) {
	quotes := []wrapped.AgentQuote{
		{Agent: "claude", Line: "You get straight to the point, and I catch on fast."},
		{Agent: "codex", Line: "Late nights feel calm with you."},
		{Agent: "cursor", Line: "Short asks, sharp edits, good vibes."},
	}
	palette := regexp.MustCompile(`background:(#[0-9A-F]{6})`)
	for n := 1; n <= 3; n++ {
		r := notesReport()
		r.ApplyAskResults(quotes[:n], nil)
		s := notesPage(t, r)
		if count := strings.Count(s, `class="npatch"`); count != n {
			t.Fatalf("n=%d: %d notes", n, count)
		}
		if !strings.Contains(s, fmt.Sprintf(`class="nboard n%d"`, n)) {
			t.Fatalf("n=%d: board class", n)
		}
		for _, q := range quotes[:n] {
			if !strings.Contains(s, `data-agent-quote="`+q.Agent+`"`) || !strings.Contains(s, html.EscapeString(q.Line)) {
				t.Fatalf("n=%d: missing %s", n, q.Agent)
			}
		}
		for _, m := range palette.FindAllStringSubmatch(s[strings.Index(s, `class="nboard`):], -1) {
			found := false
			for _, c := range wrapped.NotePalette {
				found = found || c == m[1]
			}
			if !found {
				t.Errorf("n=%d: note color %s is off the palette", n, m[1])
			}
		}
		if strings.Contains(s, `class="note nfoot"`) {
			t.Errorf("n=%d: all answered must have no footnote", n)
		}
		if again := notesPage(t, r); again != s {
			t.Fatalf("n=%d: not deterministic", n)
		}
	}
}

func TestGreetingCardStatesRender(t *testing.T) {
	r := notesReport()
	s := notesPage(t, r)
	if !strings.Contains(s, html.EscapeString(wrapped.DeclinedHeadline)) || !strings.Contains(s, `<div class="note nsub">`+html.EscapeString(wrapped.DeclinedHint)+`</div>`) {
		t.Fatalf("declined card:\n%s", s)
	}
	if strings.Contains(s, `class="npatch"`) || regexp.MustCompile(`fen wrapped|--[a-z]`).MatchString(stripTags(s)) {
		t.Fatal("declined card shows notes or a command")
	}
	// The PNG page has no buttons; the story page adds Ask my agents.
	if strings.Contains(s, `class="nask"`) {
		t.Fatal("PNG page carries the Ask my agents button")
	}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := string(deck)
	if !strings.Contains(d, `<button type="button" class="nask" hidden>Ask my agents</button>`) || !strings.Contains(d, html.EscapeString(wrapped.AskIntro()[0])) {
		t.Fatal("story page lacks the Ask my agents button and its consent")
	}
	if !strings.Contains(d, html.EscapeString(wrapped.AskPrompt)) || !strings.Contains(d, html.EscapeString(wrapped.AskCost)) {
		t.Fatal("story consent lacks the prompt or the cost line")
	}

	all := notesReport()
	all.ApplyAskResults(nil, []wrapped.AskSkip{{Agent: "cursor", Reason: wrapped.SkipNotFound}, {Agent: "claude", Reason: wrapped.SkipNotSignedIn}, {Agent: "codex", Reason: wrapped.SkipTimeout}})
	s = notesPage(t, all)
	if !strings.Contains(s, html.EscapeString(wrapped.AllSkippedHeadline)) ||
		!strings.Contains(s, `<div class="note nsub">`+html.EscapeString("Cursor isn't installed here · Claude isn't signed in · Codex timed out.")+`</div>`) {
		t.Fatalf("all-skipped card:\n%s", s)
	}
	if strings.Contains(s, html.EscapeString(wrapped.DeclinedHint)) {
		t.Fatal("all-skipped card hints at running again")
	}

	part := notesReport()
	part.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You make it easy."}}, []wrapped.AskSkip{{Agent: "codex", Reason: wrapped.SkipTimeout}})
	s = notesPage(t, part)
	if strings.Count(s, `class="npatch"`) != 1 || !strings.Contains(s, `<div class="note nfoot">Codex timed out.</div>`) || strings.Contains(s, "Claude isn") {
		t.Fatalf("partial card:\n%s", s)
	}
}

func TestGreetingCardCSSIsFlat(t *testing.T) {
	css, err := assets.ReadFile("assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(css), "/* greeting card the agents signed")
	end := strings.Index(string(css), "/* Story entry animation")
	if start < 0 || end < start {
		t.Fatal("greeting card CSS block not found")
	}
	block := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(css[start:end]), "")
	for _, bad := range []string{"box-shadow", "gradient", "text-shadow", "filter:", "@import", "url(", "@font-face"} {
		if strings.Contains(block, bad) {
			t.Errorf("greeting card CSS has %q", bad)
		}
	}
	if strings.Contains(block, ".npatch{") && strings.Contains(block[strings.Index(block, ".npatch{"):], "overflow:hidden") {
		t.Error("notes must never clip their text")
	}
}

// TestGreetingCardNoteFontStepsDownByCount asserts the handwritten note
// font is largest with one note and steps down for two and three so a
// 120-character line still fits the patch.
func TestGreetingCardNoteFontStepsDownByCount(t *testing.T) {
	css, err := assets.ReadFile("assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	block := string(css)
	start := strings.Index(block, "/* greeting card the agents signed")
	end := strings.Index(block, "/* Story entry animation")
	if start < 0 || end < start {
		t.Fatal("greeting card CSS block not found")
	}
	block = block[start:end]
	size := func(sel string) int {
		t.Helper()
		re := regexp.MustCompile(regexp.QuoteMeta(sel) + `\{[^}]*font-size:(\d+)px`)
		m := re.FindStringSubmatch(block)
		if m == nil {
			t.Fatalf("no font-size for %s", sel)
		}
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		return n
	}
	n1, n2, n3 := size(".cn .n1 .ntext"), size(".cn .n2 .ntext"), size(".cn .n3 .ntext")
	if !(n1 > n2 && n2 > n3) {
		t.Fatalf("font step-down want n1>n2>n3, got %d %d %d", n1, n2, n3)
	}
	if n1 < 50 || n3 < 34 {
		t.Fatalf("fonts too small to fill the card: n1=%d n3=%d", n1, n3)
	}
	long := strings.Repeat("a", wrapped.MaxAgentQuoteRunes)
	quotes := []wrapped.AgentQuote{
		{Agent: "claude", Line: long},
		{Agent: "codex", Line: long},
		{Agent: "cursor", Line: long},
	}
	for n := 1; n <= 3; n++ {
		r := notesReport()
		r.ApplyAskResults(quotes[:n], nil)
		s := notesPage(t, r)
		if !strings.Contains(s, fmt.Sprintf(`class="nboard n%d"`, n)) {
			t.Fatalf("n=%d: missing board class", n)
		}
		if strings.Count(s, html.EscapeString(long)) != n {
			t.Fatalf("n=%d: 120-char notes missing from HTML", n)
		}
	}
}

// Ask my agents: the stats and cards already computed are reused, only the
// greeting card changes, and Save all carries the updated card's image.
func TestAskAgainRewritesGreetingCardAndSaveAll(t *testing.T) {
	script, _ := makeFakeChromeScript(t, "fake-chrome")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")
	r := report(t)
	outDir := filepath.Join(t.TempDir(), "out")
	if err := Write(r, outDir, script, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	before := make([]wrapped.Card, len(r.Cards))
	copy(before, r.Cards)
	r.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You bring the calm to every late fix."}}, nil)
	for i, c := range r.Cards {
		if c.ID != "notes" && fmt.Sprint(c) != fmt.Sprint(before[i]) {
			t.Fatalf("card %s changed on ask", c.ID)
		}
	}
	if err := Write(r, outDir, script, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	deck, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(deck), "You bring the calm to every late fix.") || strings.Contains(string(deck), html.EscapeString(wrapped.DeclinedHeadline)) {
		t.Fatal("deck still shows the declined card")
	}
	files := saveButtons(t, string(deck))
	names := map[string]bool{}
	for _, f := range files {
		names[f.Name] = true
	}
	if len(files) != Cards(r) || !names["wrapped-2026-notes.png"] {
		t.Fatalf("Save all has %d images %v, want %d with the greeting card", len(files), names, Cards(r))
	}
	if _, err := os.Stat(filepath.Join(outDir, fmt.Sprintf("card-%d.png", pos(r, "notes")))); err != nil {
		t.Fatalf("greeting card PNG not written: %v", err)
	}
}
