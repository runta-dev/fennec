package render

import (
	"html"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCoverYearLabel(t *testing.T) {
	if got := CoverYearLabel(""); got != "Your year" {
		t.Fatalf("blank: %q", got)
	}
	if got := CoverYearLabel("  "); got != "Your year" {
		t.Fatalf("whitespace: %q", got)
	}
	if got := CoverYearLabel("Alex"); got != "Alex"+yearApostrophe+"s year" {
		t.Fatalf("Alex: %q", got)
	}
	if got := CoverYearLabel("James"); got != "James"+yearApostrophe+" year" {
		t.Fatalf("James: %q", got)
	}
	if got := CoverYearLabel("james"); got != "james"+yearApostrophe+" year" {
		t.Fatalf("james: %q", got)
	}
	long := strings.Repeat("A", coverNameMax+8)
	got := CoverYearLabel(long)
	if !strings.Contains(got, nameEllipsis) || strings.Contains(got, "\n") {
		t.Fatalf("long name: %q", got)
	}
	if utf8.RuneCountInString(strings.TrimSuffix(strings.TrimSuffix(got, " year"), yearApostrophe+"s")) > coverNameMax {
		t.Fatalf("not truncated: %q", got)
	}
}

func TestPersonaWhoAndLead(t *testing.T) {
	if PersonaWho("") != "" || PersonaLeadText("") != "You're the" {
		t.Fatal("blank persona copy")
	}
	if PersonaWho("Alex") != "Alex," || PersonaLeadText("Alex") != "you're the" {
		t.Fatal("named persona copy")
	}
	long := strings.Repeat("B", personaNameMax+5)
	who := PersonaWho(long)
	if !strings.HasSuffix(who, ",") || !strings.Contains(who, nameEllipsis) {
		t.Fatalf("long who %q", who)
	}
	if utf8.RuneCountInString(strings.TrimSuffix(who, ",")) > personaNameMax {
		t.Fatalf("who too long %q", who)
	}
}

func TestCoverAndPersonaMarkup(t *testing.T) {
	r := report(t)
	deck, err := Deck(r, Options{Name: "Alex"})
	if err != nil {
		t.Fatal(err)
	}
	page := string(deck)
	if strings.Contains(page, "Sharing as") {
		t.Fatal("Sharing as still present")
	}
	if !strings.Contains(page, "Who&#39;s behind the mask?") || !strings.Contains(page, `placeholder="Your name (optional)"`) {
		t.Fatal("cover prompt/placeholder missing")
	}
	if !strings.Contains(page, `<div class="label">Alex`+yearApostrophe+`s year</div>`) {
		t.Fatalf("eyebrow not personalized: %s", coverLabel(page))
	}
	if !strings.Contains(page, `<span class="who">Alex,</span> you&#39;re the`) {
		t.Fatal("persona lede missing dark name span")
	}
	if strings.Contains(page, `<label class="nmf"><span>Sharing as`) || !strings.Contains(page, `<div class="hero"><img class="sil"`) {
		t.Fatal("name field not under silhouette")
	}
	// Blank name: eyebrow and lede unchanged.
	blank, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := string(blank)
	b = b[strings.Index(b, "<body"):]
	if !strings.Contains(b, `<div class="label">Your year</div>`) {
		t.Fatal("blank eyebrow")
	}
	if strings.Contains(b, `<span class="who">`) || !strings.Contains(b, `<span class="rev-lede">You&#39;re the</span>`) {
		t.Fatal("blank persona lede must stay gray You're the with no who span")
	}
}

func TestPersonaCardOptsUsesName(t *testing.T) {
	r := report(t)
	n := pos(r, "persona")
	page, err := CardOpts(r, n, Options{Name: "Alex"})
	if err != nil {
		t.Fatal(err)
	}
	body := string(page)
	body = body[strings.Index(body, "<body"):]
	if !strings.Contains(body, `<span class="who">Alex,</span> you&#39;re the`) || !strings.Contains(body, `class="hero h o persona-name`) {
		t.Fatal("single-card persona missing named lede")
	}
	if strings.Contains(body, "pre-lede") {
		t.Fatal("single-card must stay revealed")
	}
	long := strings.Repeat("Z", 40)
	longPage, err := CardOpts(r, n, Options{Name: long})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(longPage), nameEllipsis+",") {
		t.Fatal("long name not truncated on persona card")
	}
	start, err := StartCard(r, "Alex")
	if err != nil {
		t.Fatal(err)
	}
	s := string(start)
	if !strings.Contains(s, `body class="single"`) || !strings.Contains(s, `<div class="label">Alex`+yearApostrophe+`s year</div>`) {
		t.Fatal("StartCard missing baked eyebrow")
	}
	if !strings.Contains(s, `id="nm" value="Alex"`) || strings.Contains(s, "Sharing as") {
		t.Fatal("StartCard name field")
	}
}

func TestNameEscapedInHTML(t *testing.T) {
	r := report(t)
	evil := `<script>alert(1)</script>&"'`
	page, err := Deck(r, Options{Name: evil})
	if err != nil {
		t.Fatal(err)
	}
	htmlPage := string(page)
	if strings.Contains(htmlPage, "<script>alert") {
		t.Fatal("raw script broke out of the name field")
	}
	if !strings.Contains(htmlPage, `value="`+html.EscapeString(evil)+`"`) {
		t.Fatal("input value not escaped")
	}
	who := PersonaWho(evil)
	if !strings.Contains(htmlPage, html.EscapeString(who)) {
		t.Fatal("who span not escaped")
	}
	if strings.Contains(htmlPage, `"</span><script`) || strings.Contains(htmlPage, "Sharing as") {
		t.Fatal("injection or old label")
	}
}

func coverLabel(page string) string {
	i := strings.Index(page, `id="start"`)
	if i < 0 {
		return ""
	}
	frag := page[i:]
	j := strings.Index(frag, `class="label"`)
	if j < 0 {
		return ""
	}
	frag = frag[j:]
	k := strings.Index(frag, "</div>")
	if k < 0 {
		return frag
	}
	return frag[:k+6]
}

func TestStartCardHelpersDocumented(t *testing.T) {
	// Coordinator review captures: StartCard(r, name) for cover; CardOpts(r, personaN, Options{Name: name})
	// for persona; both are body.single at 1080x1920 for chrome Screenshot.
	r := report(t)
	if _, err := StartCard(r, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := CardOpts(r, pos(r, "persona"), Options{Name: "Alex"}); err != nil {
		t.Fatal(err)
	}
}

// story.js builds the live eyebrow and lede with textContent, never innerHTML,
// so a typed name cannot inject markup.
func TestStoryJSSetsNameWithTextContent(t *testing.T) {
	js, err := assets.ReadFile("assets/story.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	for _, want := range []string{`label.textContent=yearLabel(who)`, `span.textContent=trunc(who,LEDE_MAX)+','`, `createTextNode(" you're the")`, `\u2019`} {
		if !strings.Contains(src, want) {
			t.Errorf("story.js lacks %q", want)
		}
	}
	i := strings.Index(src, "function yearLabel")
	j := strings.Index(src, "if(nm){")
	if i < 0 || j < i || strings.Contains(src[i:j], "innerHTML") {
		t.Fatal("name helpers must not use innerHTML")
	}
	if strings.Contains(src, "Sharing as") {
		t.Fatal("Sharing as in story.js")
	}
}
