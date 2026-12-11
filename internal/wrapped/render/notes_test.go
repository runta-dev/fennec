package render

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	base := Cards(r)
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := string(deck)
	if strings.Contains(d, `class="card cn"`) {
		t.Fatal("declined/no-ask deck must omit the greeting card")
	}
	if strings.Count(d, `<span class="seg">`) != base {
		t.Fatalf("declined/no-ask segs=%d cards=%d", strings.Count(d, `<span class="seg">`), base)
	}
	if strings.Contains(d, `class="nask"`) {
		t.Fatal("omitted greeting card must not leave Ask my agents UI")
	}
	dots := regexp.MustCompile(`(?s)<div class="dots".*?</div>`).FindAllString(d, -1)
	for _, block := range dots {
		if strings.Count(block, `<i`) != base {
			t.Fatalf("dots %d, want %d cards", strings.Count(block, `<i`), base)
		}
	}

	all := notesReport()
	allSkips := []wrapped.AskSkip{{Agent: "claude", Reason: wrapped.SkipNotSignedIn}, {Agent: "codex", Reason: wrapped.SkipTimeout}}
	all.ApplyAskResults(nil, allSkips)
	if Cards(all) != base+1 {
		t.Fatalf("all-skipped card count %d, want %d", Cards(all), base+1)
	}
	s := notesPage(t, all)
	if !strings.Contains(s, html.EscapeString(wrapped.AllSkippedHeadline)) ||
		!strings.Contains(s, html.EscapeString(wrapped.AllSkippedSubline)) {
		t.Fatalf("all-skipped card missing headline/subline:\n%s", s)
	}
	for _, bad := range []string{`class="nempty"`, `nblank`, `class="npen"`, `class="npencil"`, `class="nellip"`, "&#x2026;", "`"} {
		if strings.Contains(s, bad) {
			t.Fatalf("all-skipped card still has %q:\n%s", bad, s)
		}
	}
	assertSkipHintRows(t, s, allSkips)
	if regexp.MustCompile(`(?i)ribbon|\bbow\b|tape strip|nstamp|Your year, stamped|P\.S\. from`).MatchString(s) {
		t.Fatal("all-skipped card has forbidden decoration")
	}
	// CLI footnote still uses the run-on form with backticks.
	if cli := wrapped.SkipFootnote(allSkips); !strings.Contains(cli, "Then rerun `fen year`.") || !strings.Contains(cli, " · ") {
		t.Fatalf("CLI SkipFootnote drifted: %q", cli)
	}
	allDeck, err := Deck(all, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(allDeck), `<span class="seg">`) != Cards(all) {
		t.Fatalf("all-skipped segs %d cards %d", strings.Count(string(allDeck), `<span class="seg">`), Cards(all))
	}

	part := notesReport()
	partSkips := []wrapped.AskSkip{
		{Agent: "claude", Reason: wrapped.SkipNotSignedIn},
		{Agent: "cursor", Reason: wrapped.SkipTimeout},
	}
	part.ApplyAskResults([]wrapped.AgentQuote{{Agent: "codex", Line: "You make it easy."}}, partSkips)
	if Cards(part) != base+1 {
		t.Fatalf("notes card count %d, want %d", Cards(part), base+1)
	}
	s = notesPage(t, part)
	if strings.Count(s, `class="npatch"`) != 1 || !strings.Contains(s, html.EscapeString("You make it easy.")) || strings.Contains(s, "`") {
		t.Fatalf("partial card:\n%s", s)
	}
	if !strings.Contains(s, `class="note nfoot nhints"`) {
		t.Fatalf("partial card missing nfoot nhints:\n%s", s)
	}
	assertSkipHintRows(t, s, partSkips)
	if strings.Count(s, `class="nskip"`) != 2 {
		t.Fatalf("partial card want 2 skip rows, got %d:\n%s", strings.Count(s, `class="nskip"`), s)
	}
}

func assertSkipHintRows(t *testing.T, page string, skips []wrapped.AskSkip) {
	t.Helper()
	if !strings.Contains(page, `nhints"`) {
		t.Fatalf("missing nhints block:\n%s", page)
	}
	if strings.Contains(page, "`") {
		t.Fatalf("hint HTML has backticks:\n%s", page)
	}
	rows := wrapped.SkipHintRows(skips)
	if strings.Count(page, `class="nskip"`) != len(rows) {
		t.Fatalf("nskip rows=%d want %d", strings.Count(page, `class="nskip"`), len(rows))
	}
	for _, row := range rows {
		name := wrapped.AgentName(row.Agent)
		if name == "" {
			name = row.Agent
		}
		if !strings.Contains(page, html.EscapeString(name)) || !strings.Contains(page, html.EscapeString(row.Error)) {
			t.Fatalf("missing name/error for %+v in:\n%s", row, page)
		}
		wantAct := string(skipActionHTML(row.Action, row.Chip))
		if !strings.Contains(page, wantAct) {
			t.Fatalf("missing action %q for %+v", wantAct, row)
		}
	}
	if !strings.Contains(page, `class="nskip-rerun"`) ||
		!strings.Contains(page, `Then rerun <code>fen year</code>`) {
		t.Fatalf("missing Then rerun fen year line:\n%s", page)
	}
}

func TestSkipActionHTMLEscapesCommands(t *testing.T) {
	got := string(skipActionHTML(`evil<script>alert(1)</script> & "x"`, true))
	if strings.Contains(got, "`") {
		t.Fatalf("HTML still has backticks: %s", got)
	}
	if strings.Contains(got, "<script>") || !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("script not escaped: %s", got)
	}
	if !strings.Contains(got, "&amp;") || (!strings.Contains(got, "&#34;") && !strings.Contains(got, "&quot;")) {
		t.Fatalf("amp/quote not escaped: %s", got)
	}
	if !strings.HasPrefix(got, "<code>") || !strings.HasSuffix(got, "</code>") {
		t.Fatalf("missing code tags: %s", got)
	}
	plain := string(skipActionHTML("rerun", false))
	if plain != "rerun" || strings.Contains(plain, "<code>") {
		t.Fatalf("plain action: %q", plain)
	}
}

func TestNotesFontsAreOfflineDataURLs(t *testing.T) {
	r := notesReport()
	r.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You keep things calm."}}, nil)
	pages := []string{notesPage(t, r)}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pages = append(pages, string(deck))
	faceSrc := regexp.MustCompile(`@font-face\s*\{[^}]*src:\s*url\(([^)]+)\)`)
	linkFont := regexp.MustCompile(`(?i)<link[^>]+href=["'][^"']*font`)
	for i, s := range pages {
		if strings.Contains(s, "@import") {
			t.Fatalf("page %d has @import", i)
		}
		if linkFont.MatchString(s) {
			t.Fatalf("page %d has remote font <link>", i)
		}
		for _, m := range faceSrc.FindAllStringSubmatch(s, -1) {
			src := strings.Trim(m[1], `"'`)
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				t.Fatalf("page %d remote @font-face src %s", i, src)
			}
			if !strings.HasPrefix(src, "data:") {
				t.Fatalf("page %d @font-face src must be data: URI, got %s", i, src)
			}
		}
		if !strings.Contains(s, `font-family:"Caveat"`) || !strings.Contains(s, `data:font/woff;base64,`) {
			t.Fatalf("page %d missing Caveat data URL @font-face", i)
		}
		if !strings.Contains(s, `--note-font:"Caveat"`) {
			t.Fatalf("page %d --note-font must lead with Caveat", i)
		}
	}
}

func TestSkipFootnoteHTMLEscapesCommands(t *testing.T) {
	raw := `Agent isn't signed in, try ` + "`" + `evil<script>alert(1)</script> & "x"` + "`" + `. Then rerun ` + "`" + `fen year` + "`" + `.`
	got := string(footnoteWithCodeHTML(raw))
	if strings.Contains(got, "`") {
		t.Fatalf("HTML still has backticks: %s", got)
	}
	if strings.Contains(got, "<script>") || !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("script not escaped: %s", got)
	}
	if !strings.Contains(got, "&amp;") || !strings.Contains(got, "&#34;") && !strings.Contains(got, "&quot;") {
		t.Fatalf("amp/quote not escaped: %s", got)
	}
	if !strings.Contains(got, "<code>") || !strings.Contains(got, "</code>") {
		t.Fatalf("missing code tags: %s", got)
	}
	// CLI plain text unchanged.
	skips := []wrapped.AskSkip{{Agent: "claude", Reason: wrapped.SkipNotSignedIn}}
	cli := wrapped.SkipFootnote(skips)
	if !strings.Contains(cli, "`") || strings.Contains(cli, "<code>") {
		t.Fatalf("CLI footnote must keep backticks, no HTML: %q", cli)
	}
}

func TestGreetingCardCSSRoundedTintedCards(t *testing.T) {
	css, err := assets.ReadFile("assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(css), "/* greeting card the agents signed")
	end := strings.Index(string(css), "/* Story entry animation")
	if start < 0 || end < start {
		t.Fatal("greeting card CSS block not found")
	}
	block := string(css[start:end])
	for _, bad := range []string{"gold", "ribbon", "bow", "tape", "envelope", "botanical", "#d9d2c7", "border-radius:6px"} {
		if strings.Contains(strings.ToLower(block), strings.ToLower(bad)) {
			t.Errorf("greeting card CSS still has forbidden %q", bad)
		}
	}
	wantShadow := "0 0 0 1px rgba(32,32,32,.07),0 1px 2px rgba(32,32,32,.04),0 8px 20px rgba(32,32,32,.06),0 22px 44px rgba(32,32,32,.08),inset 0 1px 0 rgba(255,255,255,.72)"
	if !strings.Contains(block, wantShadow) {
		t.Fatal("missing approved note box-shadow")
	}
	if !strings.Contains(block, "border-radius:22px") || !strings.Contains(block, "overflow:hidden") {
		t.Fatal("notes must be rounded 22px with overflow hidden")
	}
	if !strings.Contains(block, ".nboard{") || !strings.Contains(block[strings.Index(block, ".nboard{"):], "overflow:visible") {
		t.Fatal(".nboard must overflow visible")
	}
	if !strings.Contains(block, ".nacc{") {
		t.Fatal("missing accent tab .nacc")
	}
	ntext := block[strings.Index(block, ".ntext{"):]
	if i := strings.Index(ntext, "}"); i > 0 {
		ntext = ntext[:i]
	}
	if strings.Contains(ntext, "overflow:hidden") {
		t.Fatal(".ntext must not use overflow:hidden to hide overflowing handwriting")
	}
	if !strings.Contains(block, "gap:12px") {
		t.Fatal("signature row must keep icon-to-name gap >= 10px")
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
	if n1 != wrapped.NoteFontMax1 || n2 != wrapped.NoteFontMax2 || n3 != wrapped.NoteFontMax3 {
		t.Fatalf("CSS start sizes want %d/%d/%d, got %d %d %d", wrapped.NoteFontMax1, wrapped.NoteFontMax2, wrapped.NoteFontMax3, n1, n2, n3)
	}
	long := maxNoteLine()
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

type noteBox struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// maxNoteLine is a 120-rune note with word breaks, matching a real card at the cap.
func maxNoteLine() string {
	line := "Wonderful steady work, Wonderful steady work, Wonderful steady work, Wonderful steady work, Wonderful steady work, Wonderful"
	for utf8.RuneCountInString(line) < wrapped.MaxAgentQuoteRunes {
		line += "x"
	}
	return string([]rune(line)[:wrapped.MaxAgentQuoteRunes])
}

// maxNoteToken is a 120-rune note with no spaces (unbroken token) at the cap.
func maxNoteToken() string {
	return strings.Repeat("W", wrapped.MaxAgentQuoteRunes)
}

// TestGreetingCardMaxNotesStayInsidePatches uses real Chrome layout boxes so a
// 120-character note (worded and unbroken) is not clipped, does not run over
// the signature, and every card/signature stays inside 1080x1920 clear of the
// headline and of other notes' rotated boxes.
func TestGreetingCardMaxNotesStayInsidePatches(t *testing.T) {
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome for layout assertion")
	}
	browser, err := startChrome(chrome)
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	defer browser.Close()
	_ = browser.setDeadline(2 * time.Minute)

	agents := []string{"claude", "codex", "cursor"}
	expr := `(function(){
  if (typeof window.fitWrappedNotes === 'function') window.fitWrappedNotes();
  const card=document.querySelector('.cn');
  const q=document.querySelector('.cn .q');
  const cr=card.getBoundingClientRect();
  const qr=q.getBoundingClientRect();
  const patches=[...document.querySelectorAll('.npatch')].map(p=>{
    const textEl=p.querySelector('.ntext');
    const sigEl=p.querySelector('.nsig');
    const iconEl=sigEl.querySelector('.ic');
    const nameEl=sigEl.querySelector('.nname');
    const tabEl=p.querySelector('.nacc');
    const pr=p.getBoundingClientRect();
    const sr=sigEl.getBoundingClientRect();
    const tr=textEl.getBoundingClientRect();
    const ir=iconEl.getBoundingClientRect();
    const nr=nameEl.getBoundingClientRect();
    const tab=tabEl?tabEl.getBoundingClientRect():null;
    const range=document.createRange();
    range.selectNodeContents(textEl);
    const trs=[...range.getClientRects()];
    let ink={x:0,y:0,w:0,h:0};
    if(trs.length){
      let L=Infinity,T=Infinity,R=-Infinity,B=-Infinity;
      for(const r of trs){L=Math.min(L,r.left);T=Math.min(T,r.top);R=Math.max(R,r.right);B=Math.max(B,r.bottom);}
      ink={x:L-cr.left,y:T-cr.top,w:R-L,h:B-T};
    }
    const textBottom=textEl.offsetTop+textEl.offsetHeight;
    const sigTop=sigEl.offsetTop;
    const cs=getComputedStyle(p);
    const padTop=parseFloat(cs.paddingTop)||0;
    const tabH=tabEl?tabEl.offsetHeight:0;
    return {
      patch:{x:pr.left-cr.left,y:pr.top-cr.top,w:pr.width,h:pr.height},
      text:{x:tr.left-cr.left,y:tr.top-cr.top,w:tr.width,h:tr.height},
      ink,
      sig:{x:sr.left-cr.left,y:sr.top-cr.top,w:sr.width,h:sr.height},
      icon:{x:ir.left-cr.left,y:ir.top-cr.top,w:ir.width,h:ir.height},
      name:{x:nr.left-cr.left,y:nr.top-cr.top,w:nr.width,h:nr.height},
      tab:tab?{x:tab.left-cr.left,y:tab.top-cr.top,w:tab.width,h:tab.height}:null,
      scrollH:textEl.scrollHeight,
      clientH:textEl.clientHeight,
      scrollW:textEl.scrollWidth,
      clientW:textEl.clientWidth,
      textBottom,
      sigTop,
      overlapsSig:textBottom>sigTop+0.5,
      padTop,
      tabH,
      iconNameGap:nr.left-ir.right,
      fontPx:parseFloat(getComputedStyle(textEl).fontSize)||0
    };
  });
  return {card:{w:cr.width,h:cr.height},
    headline:{x:qr.left-cr.left,y:qr.top-cr.top,w:qr.width,h:qr.height}, patches};
})()`

	boxHit := func(a, b noteBox) bool {
		return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
	}
	inside := func(inner, outer noteBox, slack float64) bool {
		return inner.X >= outer.X-slack && inner.Y >= outer.Y-slack &&
			inner.X+inner.W <= outer.X+outer.W+slack &&
			inner.Y+inner.H <= outer.Y+outer.H+slack
	}

	type chromePatch struct {
		Patch       noteBox  `json:"patch"`
		Text        noteBox  `json:"text"`
		Ink         noteBox  `json:"ink"`
		Sig         noteBox  `json:"sig"`
		Icon        noteBox  `json:"icon"`
		Name        noteBox  `json:"name"`
		Tab         *noteBox `json:"tab"`
		ScrollH     float64  `json:"scrollH"`
		ClientH     float64  `json:"clientH"`
		ScrollW     float64  `json:"scrollW"`
		ClientW     float64  `json:"clientW"`
		TextBottom  float64  `json:"textBottom"`
		SigTop      float64  `json:"sigTop"`
		OverlapsSig bool     `json:"overlapsSig"`
		PadTop      float64  `json:"padTop"`
		TabH        float64  `json:"tabH"`
		IconNameGap float64  `json:"iconNameGap"`
		FontPx      float64  `json:"fontPx"`
	}

	assertLayout := func(t *testing.T, label string, n int, line string) {
		t.Helper()
		quotes := make([]wrapped.AgentQuote, n)
		for i := 0; i < n; i++ {
			quotes[i] = wrapped.AgentQuote{Agent: agents[i], Line: line}
		}
		r := notesReport()
		r.ApplyAskResults(quotes, nil)
		page, err := Card(r, pos(r, "notes"))
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), fmt.Sprintf("notes-%s-%d.html", label, n))
		if err := os.WriteFile(file, page, 0600); err != nil {
			t.Fatal(err)
		}
		fileURL := (&url.URL{Scheme: "file", Path: file}).String()
		var nav struct {
			LoaderID  string `json:"loaderId"`
			ErrorText string `json:"errorText"`
		}
		var loadEvents []cdpMessage
		onEvent := func(ev cdpMessage) {
			if ev.SessionID != "" && ev.SessionID != browser.session {
				return
			}
			if ev.Method == "Page.lifecycleEvent" || ev.Method == "Page.loadEventFired" {
				loadEvents = append(loadEvents, ev)
			}
		}
		if err := browser.call("Page.navigate", map[string]any{"url": fileURL}, &nav, onEvent); err != nil {
			t.Fatalf("%s n=%d navigate: %v", label, n, err)
		}
		if nav.ErrorText != "" {
			t.Fatalf("%s n=%d navigate: %s", label, n, nav.ErrorText)
		}
		if !hasLoadEvent(loadEvents, nav.LoaderID) {
			for {
				ev, err := browser.readMessage()
				if err != nil {
					t.Fatalf("%s n=%d load: %v", label, n, err)
				}
				if ev.ID != 0 || (ev.SessionID != "" && ev.SessionID != browser.session) {
					continue
				}
				if isLoadEvent(ev, nav.LoaderID) {
					break
				}
			}
		}
		if err := browser.call("Runtime.evaluate", map[string]any{
			"expression": `(async()=>{
  if (document.fonts && document.fonts.load) {
    try { await document.fonts.load('28px "Caveat"'); } catch (e) {}
  }
  await document.fonts.ready;
  if (typeof window.fitWrappedNotes === 'function') window.fitWrappedNotes();
  await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
})()`,
			"awaitPromise": true,
		}, nil, nil); err != nil {
			t.Fatalf("%s n=%d fonts: %v", label, n, err)
		}
		var eval struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		if err := browser.call("Runtime.evaluate", map[string]any{
			"expression":    expr,
			"returnByValue": true,
		}, &eval, nil); err != nil {
			t.Fatalf("%s n=%d evaluate: %v", label, n, err)
		}
		var raw struct {
			Card     noteBox       `json:"card"`
			Headline noteBox       `json:"headline"`
			Patches  []chromePatch `json:"patches"`
		}
		if err := json.Unmarshal(eval.Result.Value, &raw); err != nil {
			t.Fatalf("%s n=%d decode %s: %v", label, n, eval.Result.Value, err)
		}
		if len(raw.Patches) != n {
			t.Fatalf("%s n=%d: %d patches", label, n, len(raw.Patches))
		}
		if raw.Card.W < 1079 || raw.Card.H < 1919 {
			t.Fatalf("%s n=%d: card size %+v", label, n, raw.Card)
		}
		headBottom := raw.Headline.Y + raw.Headline.H
		layouts := wrapped.LayoutSignedNotes(quotes)
		slack := 1.5
		margin := wrapped.NoteMargin
		_, minFont := wrapped.NoteFontRange(n)
		for i, p := range raw.Patches {
			if p.Patch.X < -slack || p.Patch.Y < -slack ||
				p.Patch.X+p.Patch.W > raw.Card.W+slack ||
				p.Patch.Y+p.Patch.H > raw.Card.H+slack {
				t.Fatalf("%s n=%d note %d AABB outside frame: %+v", label, n, i, p.Patch)
			}
			x0, y0, x1, y1 := wrapped.NoteBounds(layouts[i])
			minX, maxX := 0.0, wrapped.NoteCardW
			if n == 2 {
				minX, maxX = margin, wrapped.NoteCardW-margin
			}
			if x0 < minX-0.5 || y0 < -slack || x1 > maxX+0.5 || y1 > wrapped.NoteCardH+slack {
				t.Fatalf("%s n=%d note %d rotated bounds outside frame/margins: %v %v %v %v", label, n, i, x0, y0, x1, y1)
			}
			if p.Patch.Y < headBottom-slack {
				t.Fatalf("%s n=%d note %d covers headline: patch.y=%.1f headBottom=%.1f", label, n, i, p.Patch.Y, headBottom)
			}
			if p.ScrollH > p.ClientH+slack || p.ScrollW > p.ClientW+slack {
				t.Fatalf("%s n=%d note %d text clipped: scroll=%.1fx%.1f client=%.1fx%.1f font=%.0f",
					label, n, i, p.ScrollW, p.ScrollH, p.ClientW, p.ClientH, p.FontPx)
			}
			if p.Ink.W <= 0 || p.Ink.H <= 0 {
				t.Fatalf("%s n=%d note %d missing ink rect", label, n, i)
			}
			if !inside(p.Ink, p.Text, 8) {
				t.Fatalf("%s n=%d note %d ink outside text box: ink=%+v text=%+v", label, n, i, p.Ink, p.Text)
			}
			if !inside(p.Text, p.Patch, slack) {
				t.Fatalf("%s n=%d note %d text box outside card: text=%+v patch=%+v", label, n, i, p.Text, p.Patch)
			}
			// Layout-space check: rotated screen AABBs of ink vs sig false-positive.
			if p.OverlapsSig {
				t.Fatalf("%s n=%d note %d text intersects signature: textBottom=%.1f sigTop=%.1f",
					label, n, i, p.TextBottom, p.SigTop)
			}
			if !inside(p.Sig, p.Patch, slack) {
				t.Fatalf("%s n=%d note %d signature outside card: sig=%+v patch=%+v", label, n, i, p.Sig, p.Patch)
			}
			if boxHit(p.Icon, p.Name) {
				t.Fatalf("%s n=%d note %d icon covers name: icon=%+v name=%+v", label, n, i, p.Icon, p.Name)
			}
			if p.IconNameGap < 10-slack {
				t.Fatalf("%s n=%d note %d icon-name gap %.1f, want >=10", label, n, i, p.IconNameGap)
			}
			if p.PadTop+0.5 < p.TabH+12 {
				t.Fatalf("%s n=%d note %d top padding %.1f must clear tab+12 (tabH=%.1f)", label, n, i, p.PadTop, p.TabH)
			}
			if p.FontPx+0.5 < float64(minFont) {
				t.Fatalf("%s n=%d note %d font %.1f below minimum %d", label, n, i, p.FontPx, minFont)
			}
			for j, other := range raw.Patches {
				if i == j {
					continue
				}
				if boxHit(p.Sig, other.Patch) {
					t.Fatalf("%s n=%d note %d signature intersects note %d: sig=%+v other=%+v", label, n, i, j, p.Sig, other.Patch)
				}
			}
		}
		if !strings.Contains(string(page), `<i class="nacc"`) || !strings.Contains(string(page), "fitWrappedNotes") {
			t.Fatal("missing accent tab or measured-fit script")
		}
	}

	for _, tc := range []struct {
		label string
		line  string
	}{
		{"words", maxNoteLine()},
		{"token", maxNoteToken()},
	} {
		if utf8.RuneCountInString(tc.line) != wrapped.MaxAgentQuoteRunes {
			t.Fatalf("%s: len %d", tc.label, utf8.RuneCountInString(tc.line))
		}
		for n := 1; n <= 3; n++ {
			assertLayout(t, tc.label, n, tc.line)
		}
	}
}

// TestGreetingCardUsesBundledCaveatFont checks that .ntext resolves to Caveat
// (not the Times-like cursive fallback) once the embedded WOFF loads.
func TestGreetingCardUsesBundledCaveatFont(t *testing.T) {
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome for font assertion")
	}
	browser, err := startChrome(chrome)
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	defer browser.Close()
	_ = browser.setDeadline(time.Minute)

	r := notesReport()
	r.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You keep things calm."}}, nil)
	page, err := Card(r, pos(r, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "notes-caveat.html")
	if err := os.WriteFile(file, page, 0o600); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	var nav struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	var loadEvents []cdpMessage
	onEvent := func(ev cdpMessage) {
		if ev.SessionID != "" && ev.SessionID != browser.session {
			return
		}
		if ev.Method == "Page.lifecycleEvent" || ev.Method == "Page.loadEventFired" {
			loadEvents = append(loadEvents, ev)
		}
	}
	if err := browser.call("Page.navigate", map[string]any{"url": fileURL}, &nav, onEvent); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if nav.ErrorText != "" {
		t.Fatalf("navigate: %s", nav.ErrorText)
	}
	if !hasLoadEvent(loadEvents, nav.LoaderID) {
		for {
			ev, err := browser.readMessage()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if ev.ID != 0 || (ev.SessionID != "" && ev.SessionID != browser.session) {
				continue
			}
			if isLoadEvent(ev, nav.LoaderID) {
				break
			}
		}
	}
	if err := browser.call("Runtime.evaluate", map[string]any{
		"expression": `(async()=>{
  if (document.fonts && document.fonts.load) {
    try { await document.fonts.load('28px "Caveat"'); } catch (e) {}
  }
  await document.fonts.ready;
  if (typeof window.fitWrappedNotes === 'function') window.fitWrappedNotes();
  await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
})()`,
		"awaitPromise": true,
	}, nil, nil); err != nil {
		t.Fatalf("fonts: %v", err)
	}
	var eval struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
	}
	expr := `(function(){
  const el=document.querySelector('.cn .ntext');
  if(!el) return {ok:false, reason:'no .ntext'};
  const family=getComputedStyle(el).fontFamily || '';
  const check=document.fonts.check('28px "Caveat"');
  const probe=document.createElement('span');
  probe.textContent='Handwriting Mm Ww 123';
  probe.style.cssText='position:absolute;left:-9999px;top:0;font-size:28px;font-weight:500;white-space:nowrap';
  document.body.appendChild(probe);
  probe.style.fontFamily='"Caveat"';
  const caveatW=probe.getBoundingClientRect().width;
  probe.style.fontFamily='serif';
  const serifW=probe.getBoundingClientRect().width;
  probe.remove();
  return {ok:true, family, check, caveatW, serifW};
})()`
	if err := browser.call("Runtime.evaluate", map[string]any{
		"expression": expr, "returnByValue": true,
	}, &eval, nil); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	var got struct {
		OK      bool    `json:"ok"`
		Reason  string  `json:"reason"`
		Family  string  `json:"family"`
		Check   bool    `json:"check"`
		CaveatW float64 `json:"caveatW"`
		SerifW  float64 `json:"serifW"`
	}
	if err := json.Unmarshal(eval.Result.Value, &got); err != nil {
		t.Fatalf("decode %s: %v", eval.Result.Value, err)
	}
	if !got.OK {
		t.Fatalf("probe failed: %s", got.Reason)
	}
	fam := strings.TrimSpace(got.Family)
	if !strings.HasPrefix(strings.ToLower(fam), "caveat") && !strings.HasPrefix(fam, `"Caveat"`) && !strings.HasPrefix(fam, "Caveat") {
		t.Fatalf("fontFamily=%q want Caveat first", got.Family)
	}
	if !got.Check {
		t.Fatal(`document.fonts.check('28px "Caveat"') is false`)
	}
	if got.CaveatW == 0 || got.SerifW == 0 || got.CaveatW == got.SerifW {
		t.Fatalf("Caveat glyphs look like serif fallback: caveatW=%v serifW=%v", got.CaveatW, got.SerifW)
	}
}

// TestGreetingCardAllFailedNoEmptyCardBounds uses real Chrome boxes so the
// all-failed page has no empty/pen card, and headline, subline, skip rows,
// and footer sit inside 1080x1920 without overlap.
func TestGreetingCardAllFailedNoEmptyCardBounds(t *testing.T) {
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome for layout assertion")
	}
	browser, err := startChrome(chrome)
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	defer browser.Close()
	_ = browser.setDeadline(time.Minute)

	r := notesReport()
	r.ApplyAskResults(nil, []wrapped.AskSkip{
		{Agent: "claude", Reason: wrapped.SkipNotSignedIn},
		{Agent: "codex", Reason: wrapped.SkipTimeout},
		{Agent: "cursor", Reason: wrapped.SkipNotSignedIn},
	})
	page, err := Card(r, pos(r, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	htmlPage := string(page)
	for _, bad := range []string{`class="nempty"`, `nblank`, `class="npen"`, `class="npencil"`, `class="nellip"`} {
		if strings.Contains(htmlPage, bad) {
			t.Fatalf("all-failed HTML still has %q", bad)
		}
	}
	if strings.Count(htmlPage, `class="nskip"`) != 3 || !strings.Contains(htmlPage, `class="nskip-rerun"`) {
		t.Fatalf("want 3 skip rows + rerun line:\n%s", htmlPage)
	}
	file := filepath.Join(t.TempDir(), "notes-all-failed.html")
	if err := os.WriteFile(file, page, 0600); err != nil {
		t.Fatal(err)
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	var nav struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	var loadEvents []cdpMessage
	onEvent := func(ev cdpMessage) {
		if ev.SessionID != "" && ev.SessionID != browser.session {
			return
		}
		if ev.Method == "Page.lifecycleEvent" || ev.Method == "Page.loadEventFired" {
			loadEvents = append(loadEvents, ev)
		}
	}
	if err := browser.call("Page.navigate", map[string]any{"url": fileURL}, &nav, onEvent); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if nav.ErrorText != "" {
		t.Fatalf("navigate: %s", nav.ErrorText)
	}
	if !hasLoadEvent(loadEvents, nav.LoaderID) {
		for {
			ev, err := browser.readMessage()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if ev.ID != 0 || (ev.SessionID != "" && ev.SessionID != browser.session) {
				continue
			}
			if isLoadEvent(ev, nav.LoaderID) {
				break
			}
		}
	}
	if err := browser.call("Runtime.evaluate", map[string]any{
		"expression": `(async()=>{
  if (document.fonts && document.fonts.load) {
    try { await document.fonts.load('28px "Caveat"'); } catch (e) {}
  }
  await document.fonts.ready;
  if (typeof window.fitWrappedNotes === 'function') window.fitWrappedNotes();
  await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
})()`,
		"awaitPromise": true,
	}, nil, nil); err != nil {
		t.Fatalf("fonts: %v", err)
	}
	expr := `(function(){
  const card=document.querySelector('.cn');
  const cr=card.getBoundingClientRect();
  const box=el=>{if(!el)return null;const r=el.getBoundingClientRect();return {x:r.left-cr.left,y:r.top-cr.top,w:r.width,h:r.height};};
  const hit=(a,b)=>a&&b&&a.x<b.x+b.w&&a.x+a.w>b.x&&a.y<b.y+b.h&&a.y+a.h>b.y;
  const inFrame=(b,W,H,s)=>b&&b.x>=-s&&b.y>=-s&&b.x+b.w<=W+s&&b.y+b.h<=H+s;
  const q=box(document.querySelector('.cn .q'));
  const lead=box(document.querySelector('.cn .nlead'));
  const hints=box(document.querySelector('.cn .nhints'));
  const rows=[...document.querySelectorAll('.cn .nskip')].map(box);
  const rerun=box(document.querySelector('.cn .nskip-rerun'));
  const foot=box(document.querySelector('.cn .foot'));
  const empty=document.querySelector('.cn .nempty, .cn .nblank, .cn .npen, .cn .npencil, .cn .nellip');
  return {
    card:{w:cr.width,h:cr.height},
    q, lead, hints, rows, rerun, foot,
    hasEmpty:!!empty, rowCount:rows.length,
    inFrame: [q,lead,hints,rerun,foot].filter(Boolean).concat(rows.filter(Boolean)).every(b=>inFrame(b,cr.width,cr.height,1.5))
  };
})()`
	var eval struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
	}
	if err := browser.call("Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	}, &eval, nil); err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	var raw struct {
		Card     noteBox    `json:"card"`
		Q        *noteBox   `json:"q"`
		Lead     *noteBox   `json:"lead"`
		Hints    *noteBox   `json:"hints"`
		Rows     []*noteBox `json:"rows"`
		Rerun    *noteBox   `json:"rerun"`
		Foot     *noteBox   `json:"foot"`
		HasEmpty bool       `json:"hasEmpty"`
		RowCount int        `json:"rowCount"`
		InFrame  bool       `json:"inFrame"`
		Hits     [][]int    `json:"hits"`
	}
	if err := json.Unmarshal(eval.Result.Value, &raw); err != nil {
		t.Fatalf("decode %s: %v", eval.Result.Value, err)
	}
	if raw.HasEmpty {
		t.Fatal("empty/pen card still present in DOM")
	}
	if raw.Q == nil || raw.Lead == nil || raw.Hints == nil || raw.Rerun == nil || raw.Foot == nil {
		t.Fatalf("missing boxes: %+v raw=%s", raw, eval.Result.Value)
	}
	if raw.Card.W < 1079 || raw.Card.H < 1919 {
		t.Fatalf("card size %+v", raw.Card)
	}
	if raw.RowCount != 3 {
		t.Fatalf("rowCount=%d want 3", raw.RowCount)
	}
	if !raw.InFrame {
		t.Fatalf("element outside 1080x1920: %+v", raw)
	}
	hit := func(a, b *noteBox) bool {
		if a == nil || b == nil {
			return false
		}
		return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
	}
	if hit(raw.Q, raw.Lead) || hit(raw.Q, raw.Hints) || hit(raw.Lead, raw.Hints) ||
		hit(raw.Q, raw.Foot) || hit(raw.Lead, raw.Foot) || hit(raw.Hints, raw.Foot) {
		t.Fatalf("headline/subline/hints/footer overlap: q=%+v lead=%+v hints=%+v foot=%+v", raw.Q, raw.Lead, raw.Hints, raw.Foot)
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
	if Cards(r) != len(before)+1 {
		t.Fatalf("cards %d -> %d, want greeting card inserted", len(before), Cards(r))
	}
	byID := map[string]wrapped.Card{}
	for _, c := range r.Cards {
		byID[c.ID] = c
	}
	for _, c := range before {
		if fmt.Sprint(byID[c.ID]) != fmt.Sprint(c) {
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
	if !strings.Contains(string(deck), "You bring the calm to every late fix.") || !strings.Contains(string(deck), `class="card cn"`) {
		t.Fatal("deck missing the greeting card after ask")
	}
	files := saveButtons(t, string(deck))
	names := map[string]bool{}
	for _, f := range files {
		names[f.Name] = true
	}
	wantNotes := cardExportName(r.Year, pos(r, "notes"), "notes")
	if len(files) != Cards(r) || !names[wantNotes] {
		t.Fatalf("Save all has %d images %v, want %d with the greeting card %q", len(files), names, Cards(r), wantNotes)
	}
	if _, err := os.Stat(filepath.Join(outDir, fmt.Sprintf("card-%d.png", pos(r, "notes")))); err != nil {
		t.Fatalf("greeting card PNG not written: %v", err)
	}
}

// The desktop page ends the skip rows with "Then come back and click
// Regenerate."; the page `fen year` opens in a terminal keeps the rerun line.
func TestSkipRerunLineDesktopVersusCLI(t *testing.T) {
	const cliLine = `Then rerun <code>fen year</code>`
	allSkips := []wrapped.AskSkip{{Agent: "cursor", Reason: wrapped.SkipNotSignedIn}, {Agent: "codex", Reason: wrapped.SkipTimeout}}
	all := notesReport()
	all.ApplyAskResults(nil, allSkips)
	part := notesReport()
	part.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You make it easy."}}, allSkips)
	for name, r := range map[string]wrapped.Report{"all skipped": all, "partial": part} {
		n := pos(r, "notes")
		cli, err := Card(r, n)
		if err != nil {
			t.Fatal(err)
		}
		desk, err := CardOpts(r, n, Options{Desktop: true})
		if err != nil {
			t.Fatal(err)
		}
		cliDeck, err := Deck(r, Options{})
		if err != nil {
			t.Fatal(err)
		}
		deskDeck, err := Deck(r, Options{Desktop: true})
		if err != nil {
			t.Fatal(err)
		}
		for label, page := range map[string][]byte{"cli card": cli, "cli deck": cliDeck} {
			if !strings.Contains(string(page), cliLine) || strings.Contains(string(page), wrapped.SkipDesktopHint) {
				t.Fatalf("%s %s: want the rerun line only", name, label)
			}
		}
		for label, page := range map[string][]byte{"desktop card": desk, "desktop deck": deskDeck} {
			s := string(page)
			if !strings.Contains(s, `<div class="nskip-rerun">`+wrapped.SkipDesktopHint+`</div>`) {
				t.Fatalf("%s %s: missing %q", name, label, wrapped.SkipDesktopHint)
			}
			if strings.Contains(s, "fen year") || strings.Contains(s, "Then rerun") {
				t.Fatalf("%s %s still tells the person to rerun the CLI", name, label)
			}
			if rows := strings.Count(s, `class="nskip"`); rows != len(allSkips) {
				t.Fatalf("%s %s: skip rows %d", name, label, rows)
			}
		}
	}
}

func TestWriteDesktopPageUsesRegenerateLine(t *testing.T) {
	r := notesReport()
	r.ApplyAskResults(nil, []wrapped.AskSkip{{Agent: "cursor", Reason: wrapped.SkipNotSignedIn}})
	for desktop, write := range map[bool]func(wrapped.Report, string, string, string, io.Writer) error{false: Write, true: WriteDesktop} {
		dir := t.TempDir()
		if err := write(r, dir, "", "", io.Discard); err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(page)
		if desktop != strings.Contains(s, wrapped.SkipDesktopHint) || desktop == strings.Contains(s, `Then rerun <code>fen year</code>`) {
			t.Fatalf("desktop=%v page has the wrong closing line", desktop)
		}
	}
}

// A page the CLI wrote carries a notes card picture drawn with "Then rerun
// fen year". When the app reopens it, that picture must not stay reachable
// through Save image or Save all.
func TestReopenedCLIPageDropsStaleNotesImage(t *testing.T) {
	script, _ := makeFakeChromeScript(t, "fake-chrome")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")
	r := notesReport()
	r.ApplyAskResults(nil, []wrapped.AskSkip{{Agent: "cursor", Reason: wrapped.SkipNotSignedIn}})
	dir := t.TempDir()
	if err := Write(r, dir, script, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(dir, "index.html")
	read := func() string {
		b, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	notesFile := cardExportName(r.Year, pos(r, "notes"), "notes")
	has := func(files []saveFile) bool {
		for _, f := range files {
			if f.Name == notesFile {
				return true
			}
		}
		return false
	}
	before := read()
	if !strings.Contains(before, "Then rerun <code>fen year</code>") || !has(saveButtons(t, before)) {
		t.Fatal("setup: CLI page should carry the rerun line and the notes image")
	}
	if err := RefreshStory(page); err != nil {
		t.Fatal(err)
	}
	after := read()
	if strings.Contains(after, "fen year") {
		t.Fatal("reopened page still mentions fen year")
	}
	files := saveButtons(t, after)
	if has(files) {
		t.Fatal("stale notes image is still in Save image / Save all")
	}
	if len(files) != Cards(r)-1 {
		t.Fatalf("other card images: got %d want %d", len(files), Cards(r)-1)
	}
}
