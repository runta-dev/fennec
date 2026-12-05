package render

import (
	"bytes"
	"encoding/json"
	"html"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

// The persona pre-reveal names the person the same way the reveal does: the
// dark "<Name>," span, then gray "you are...". Blank stays "You are...".
func TestPersonaPreRevealLede(t *testing.T) {
	r := report(t)
	deck, err := Deck(r, Options{Name: "Alex"})
	if err != nil {
		t.Fatal(err)
	}
	page := string(deck)
	if !strings.Contains(page, `<div class="lede"><span class="pre-lede"><span class="who">Alex,</span> you are&hellip;</span><span class="rev-lede"><span class="who">Alex,</span> you&#39;re the</span></div>`) {
		t.Fatalf("named pre-lede missing: %s", ledeOf(page))
	}
	blank, err := Deck(r, Options{Name: "   "})
	if err != nil {
		t.Fatal(err)
	}
	if b := string(blank); !strings.Contains(b, `<div class="lede"><span class="pre-lede">You are&hellip;</span><span class="rev-lede">You&#39;re the</span></div>`) {
		t.Fatalf("blank pre-lede changed: %s", ledeOf(b))
	}
	long := strings.Repeat("Q", personaNameMax+10)
	longDeck, err := Deck(r, Options{Name: long})
	if err != nil {
		t.Fatal(err)
	}
	who := PersonaWho(long)
	if !strings.Contains(who, nameEllipsis) {
		t.Fatalf("who not truncated: %q", who)
	}
	if !strings.Contains(string(longDeck), `<span class="pre-lede"><span class="who">`+who+`</span> you are&hellip;</span><span class="rev-lede"><span class="who">`+who+`</span>`) {
		t.Fatalf("pre-lede and reveal must truncate alike: %s", ledeOf(string(longDeck)))
	}
}

func ledeOf(page string) string {
	i := strings.Index(page, `<div class="lede"><span class="pre-lede">`)
	if i < 0 {
		return "(no story lede)"
	}
	j := strings.Index(page[i:], "</div>")
	return page[i : i+j+6]
}

// The pre-reveal capture is the persona card alone in its first story
// frame: class pre, the named pre-lede, and the CSS that blacks out the art.
func TestPersonaPreRevealCard(t *testing.T) {
	r := report(t)
	page, err := PersonaPreRevealCard(r, "Alex")
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	body := s[strings.Index(s, "<body"):]
	for _, want := range []string{`<body class="single">`, `<section class="card c5 pre"`, `<span class="pre-lede"><span class="who">Alex,</span> you are&hellip;</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("pre-reveal card lacks %q", want)
		}
	}
	for _, want := range []string{`body.single .c5.pre .art{filter:brightness(0)}`, `body.single .c5.pre .pre-lede{display:inline}`, `body.single .c5.pre .rev-lede{display:none}`} {
		if !strings.Contains(s, want) {
			t.Errorf("pre-reveal CSS lacks %q", want)
		}
	}
	blank, err := PersonaPreRevealCard(r, "")
	if err != nil {
		t.Fatal(err)
	}
	if b := string(blank); !strings.Contains(b, `<span class="pre-lede">You are&hellip;</span>`) || strings.Contains(b[strings.Index(b, "<body"):], `class="who"`) {
		t.Fatal("blank pre-reveal card must stay You are... with no name")
	}
	// The revealed capture entry point is unchanged.
	if p, _ := CardOpts(r, pos(r, "persona"), Options{Name: "Alex"}); strings.Contains(string(p)[strings.Index(string(p), "<body"):], "pre-lede") {
		t.Fatal("CardOpts must stay the revealed persona")
	}
}

// story.js rebuilds both persona ledes from the typed name with textContent
// and text nodes only, and never brings back a remembered name.
func TestStoryJSPreLedeUsesTextContent(t *testing.T) {
	js, err := assets.ReadFile("assets/story.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	for _, want := range []string{`function setPre(el,who)`, `createTextNode('You are'+ELL)`, `createTextNode(' you are'+ELL)`, `querySelectorAll('.c5 .pre-lede')`, `setPre(pres[j],who)`} {
		if !strings.Contains(src, want) {
			t.Errorf("story.js lacks %q", want)
		}
	}
	i := strings.Index(src, "function setPre")
	j := strings.Index(src, "if(nm){")
	if i < 0 || j < i || strings.Contains(src[i:j], "innerHTML") {
		t.Fatal("pre-lede helper must not use innerHTML")
	}
	if strings.Contains(src, "fenWrappedName") || strings.Contains(src, "localStorage.getItem('fenWrappedName')") {
		t.Fatal("story.js must not restore a remembered name")
	}
}

// The shipped cover keeps its headline (h1.st from OpeningTitle, .ss from
// OpeningLines) together with the name field, on the story page, the static
// capture.
func TestCoverHeadlineStaysWithNameField(t *testing.T) {
	r := report(t)
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	start, err := StartCard(r, "")
	if err != nil {
		t.Fatal(err)
	}
	var h1, ss strings.Builder
	for _, l := range wrapped.OpeningTitle {
		h1.WriteString("<span>" + html.EscapeString(l) + "</span>")
	}
	for _, l := range wrapped.OpeningLines {
		ss.WriteString("<div>" + html.EscapeString(l) + "</div>")
	}
	for name, page := range map[string][]byte{"deck": deck, "start": start} {
		s := string(page)
		i := strings.Index(s, `<div id="start" class="start">`)
		if i < 0 {
			t.Fatalf("%s: no cover", name)
		}
		cover := s[i:]
		field := strings.Index(cover, `<input id="nm" value=""`)
		head := strings.Index(cover, `<h1 class="st">`+h1.String()+`</h1>`)
		sub := strings.Index(cover, `<div class="ss">`+ss.String()+`</div>`)
		if field < 0 || head < 0 || sub < 0 || !(field < head && head < sub) {
			t.Errorf("%s: field %d, h1.st %d, .ss %d", name, field, head, sub)
		}
	}
}

func chromeForTest(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("real Chrome capture skipped in -short")
	}
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome")
	}
	return chrome
}

func evalString(t *testing.T, b *chromeBrowser, expr string) string {
	t.Helper()
	var res struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := b.call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &res, nil); err != nil {
		t.Fatal(err)
	}
	return res.Result.Value
}

// A capture waits out entry animations: a 600s fade that starts at opacity
// 0 is painted finished, with no help from the page's CSS.
func TestScreenshotFinishesEntryAnimations(t *testing.T) {
	chrome := chromeForTest(t)
	b, err := startChrome(chrome)
	if err != nil {
		t.Skipf("chrome did not start: %v", err)
	}
	defer b.Close()
	page := []byte(`<!doctype html><html><head><style>@keyframes in{from{opacity:0}}body{margin:0;background:#fff}#x{width:1080px;height:1920px;background:#000;animation:in 600s linear 1s both}</style></head><body><div id="x"></div></body></html>`)
	out := filepath.Join(t.TempDir(), "x.png")
	if err := b.Screenshot(page, out); err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, b, `getComputedStyle(document.getElementById('x')).opacity`); got != "1" {
		t.Fatalf("opacity after capture %q", got)
	}
	data, _ := os.ReadFile(out)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, bl, _ := img.At(540, 960).RGBA(); r > 0x1000 || g > 0x1000 || bl > 0x1000 {
		t.Fatalf("animated box not painted: %v", img.At(540, 960))
	}
}

// The static cover paints its fox and headline at once: body.single turns
// the entry animations off, so every one of them is at full opacity.
func TestStartCardCapturePaintsFoxAndHeadline(t *testing.T) {
	chrome := chromeForTest(t)
	b, err := startChrome(chrome)
	if err != nil {
		t.Skipf("chrome did not start: %v", err)
	}
	defer b.Close()
	page, err := StartCard(report(t), "Alex")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Screenshot(page, filepath.Join(t.TempDir(), "start.png")); err != nil {
		t.Fatal(err)
	}
	raw := evalString(t, b, `JSON.stringify({n:document.getAnimations().length,o:[...document.querySelectorAll('.start .first .sil, .start h1.st span, .start .ss div')].map(e=>getComputedStyle(e).opacity),fox:(document.querySelector('.start .sil')||{}).naturalWidth||0})`)
	var got struct {
		N   int      `json:"n"`
		O   []string `json:"o"`
		Fox int      `json:"fox"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("%v: %q", err, raw)
	}
	if got.N != 0 || got.Fox == 0 || len(got.O) != 1+len(wrapped.OpeningTitle)+len(wrapped.OpeningLines) {
		t.Fatalf("cover capture: %+v", got)
	}
	for i, o := range got.O {
		if o != "1" {
			t.Fatalf("element %d at opacity %s", i, o)
		}
	}
}

// The cover name goes in front of each agent note locally; the first letter
// drops to lowercase unless the first word is I, an acronym or a name.
func TestNamedNote(t *testing.T) {
	for _, c := range []struct{ name, note, want string }{
		{"Alex", "Working with you feels easy.", "Alex, working with you feels easy."},
		{"Alex", "working with you feels easy.", "Alex, working with you feels easy."},
		{"Alex", "It's always a good day.", "Alex, it's always a good day."},
		{"Alex", "I love our late fixes.", "Alex, I love our late fixes."},
		{"Alex", "I'm glad we ship together.", "Alex, I'm glad we ship together."},
		{"Alex", "AI pairs well with you.", "Alex, AI pairs well with you."},
		{"Alex", "GitHub knows your name by now.", "Alex, GitHub knows your name by now."},
		{"Alex", "Claude says you keep it calm.", "Alex, Claude says you keep it calm."},
		{"Alex", "\u00c9tonnant how calm you stay.", "Alex, \u00e9tonnant how calm you stay."},
		{"Alex", "\u201cShip it\u201d is your motto.", "Alex, \u201cShip it\u201d is your motto."},
		{"  Alex  ", "You make it easy.", "Alex, you make it easy."},
		{"", "You make it easy.", "You make it easy."},
		{"   ", "You make it easy.", "You make it easy."},
		{strings.Repeat("N", personaNameMax+5), "You rock.", TruncateName(strings.Repeat("N", personaNameMax+5), personaNameMax) + ", you rock."},
	} {
		if got := NamedNote(c.name, c.note); got != c.want {
			t.Errorf("NamedNote(%q, %q) = %q, want %q", c.name, c.note, got, c.want)
		}
	}
}

// The notes card shows the named note in the deck and in the baked card;
// with no name the agent's words are unchanged.
func TestNotesCardPrependsCoverName(t *testing.T) {
	r := notesReport()
	r.ApplyAskResults([]wrapped.AgentQuote{{Agent: "claude", Line: "You keep things calm."}, {Agent: "codex", Line: "I like how you plan."}}, nil)
	n := pos(r, "notes")
	named, err := CardOpts(r, n, Options{Name: "Alex"})
	if err != nil {
		t.Fatal(err)
	}
	deck, err := Deck(r, Options{Name: "Alex"})
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{string(named), string(deck)} {
		if !strings.Contains(page, ">Alex, you keep things calm.</div>") || !strings.Contains(page, ">Alex, I like how you plan.</div>") {
			t.Fatal("notes card lacks the named notes")
		}
	}
	blank := notesPage(t, r)
	if !strings.Contains(blank, ">You keep things calm.</div>") || !strings.Contains(blank, ">I like how you plan.</div>") || strings.Contains(blank, ">Alex,") {
		t.Fatal("blank name must leave the notes unchanged")
	}
	if data, _ := wrapped.Encode(r); strings.Contains(string(data), "Alex, ") {
		t.Fatal("the named note must not reach the JSON report")
	}
}

// The persona kicker carries the typed name on baked exports, escaped by
// html/template; the story page no longer stamps a byline under the footer.
func TestPersonaKickerName(t *testing.T) {
	r := report(t)
	n := personaCard(r)
	card := func(name string) string {
		page, err := CardOpts(r, n, Options{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return string(page)
	}
	if p := card("Alex"); !strings.Contains(p, `<div class="lede"><span class="who">Alex,</span> you&#39;re the</div>`) {
		t.Error("named kicker missing")
	}
	if p := card(""); !strings.Contains(p, `<div class="lede">You&#39;re the</div>`) {
		t.Error("blank kicker missing")
	}
	if p := card("<b>x</b>"); strings.Contains(p, "<b>x</b>") || !strings.Contains(p, `<span class="who">&lt;b&gt;x&lt;/b&gt;,</span>`) {
		t.Error("name not escaped")
	}
	js, err := assets.ReadFile("assets/story.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(js), "fillText(who,540,1882") {
		t.Error("story.js still draws the bottom byline")
	}
}

// Only the persona card's Save and Share carry the kicker box, and the
// story page links runfennec.com/year in a new tab while exports keep plain text.
func TestStoryKickerBoxAndSiteLink(t *testing.T) {
	r := report(t)
	pngs := map[string][]byte{}
	for _, c := range r.Cards {
		pngs[c.ID] = []byte(c.ID)
	}
	d, err := Deck(r, Options{PNG: true, CardPNGs: pngs, PersonaLede: `{"x":96}`})
	if err != nil {
		t.Fatal(err)
	}
	page := string(d)
	if got := strings.Count(page, `data-lede="{&#34;x&#34;:96}"`); got != 2 {
		t.Errorf("want data-lede on persona Save and Share, got %d", got)
	}
	persona := page[strings.Index(page, `<section class="card c5`):]
	persona = persona[:strings.Index(persona, `</section>`)]
	if strings.Count(persona, `data-lede=`) != 2 {
		t.Error("kicker box not on the persona card")
	}
	if !strings.Contains(page, siteLink) {
		t.Error("story page has no runfennec.com/year link")
	}
	if strings.Contains(page, "Save all images") || !strings.Contains(page, ">Save all</button>") {
		t.Error("Save all label")
	}
	c, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c), `<a class="site"`) || !strings.Contains(string(c), `<div class="site">runfennec.com/year</div>`) {
		t.Error("export card links runfennec.com/year")
	}
}
