package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/wrapped"
)

// report builds a report from a synthetic Claude Code log.
func report(t *testing.T, extra ...string) wrapped.Report {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// Keep the fixture hermetic: other agents read their config dir from the environment.
	t.Setenv("GROK_HOME", "")
	t.Setenv("CURSOR_CONFIG_DIR", "")
	home := t.TempDir()
	file := filepath.Join(home, ".claude/projects/fixture/s.jsonl")
	os.MkdirAll(filepath.Dir(file), 0700)
	var lines []string
	for i := 0; i < 12; i++ {
		when := time.Date(2026, 9, 1+i%4, 14, i, 0, 0, time.UTC).Format(time.RFC3339)
		lines = append(lines, `{"type":"user","uuid":"u`+string(rune('a'+i))+`","timestamp":"`+when+`","message":{"role":"user","content":"alpha bravo charlie"}}`)
	}
	lines = append(lines, extra...)
	os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0600)
	return wrapped.Collect(home, wrapped.Options{Year: 2026, Location: time.UTC})
}

var network = regexp.MustCompile(`(?i)(src|href)\s*=\s*"(https?:|//)|url\(\s*['"]?(https?:|//)|@import|fonts\.googleapis`)

// siteLink is the story page's only link out: runfennec.com under the logo,
// a click-to-open new tab that the page never fetches.
const siteLink = `<a class="site" href="https://runfennec.com" target="_blank" rel="noopener">runfennec.com</a>`

func TestDeckIsLocalStory(t *testing.T) {
	page, err := Deck(report(t), Options{PNG: true, Music: true, SharePNG: []byte("\x89PNG")})
	if err != nil {
		t.Fatal(err)
	}
	html := strings.ReplaceAll(string(page), siteLink, "")
	if network.MatchString(html) {
		t.Fatalf("network reference: %q", network.FindString(html))
	}
	// The X post URL appears once, in intent(), never as an attribute; intent()
	// runs only from the Share click handler and its copyAndPost fallback.
	if strings.Count(html, "https://") != 1 || !strings.Contains(html, "share.addEventListener('click'") ||
		!strings.Contains(html, "function intent(text){window.open('https://x.com/intent/post?text=") || strings.Count(html, "intent(") != 3 ||
		!strings.Contains(html, "if(!blob){intent(text);return;}") || !strings.Contains(html, "download(blob);intent(text);") {
		t.Fatal("share intent must be behind the click handler only")
	}
	for _, want := range []string{`class="bars"`, `class="seg"`, "ArrowRight", "ArrowLeft", "touchstart", "touchend", "prefers-reduced-motion",
		`<audio id="music" loop preload="none" src="music.mp3">`, "fenWrappedMuted", `id="go"`, `class="sv" data-png="data:image/png;base64,`, `>Share</button>`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	// Saving uses the in-page PNG as a blob URL; a file:// page may not download a sibling file.
	if regexp.MustCompile(`card-[0-9]+\.png`).MatchString(html) || !strings.Contains(html, "pngBlob(sv,name()).then(function(blob){if(blob){download(blob,") ||
		!strings.Contains(html, "URL.createObjectURL(blob)") || !strings.Contains(html, "URL.revokeObjectURL(u)") {
		t.Fatal("save must use the in-page PNG, never a card file link")
	}
	// The ask consent shows the prompt verbatim, and the prompt says never "AI".
	shown := regexp.MustCompile(`(?s)<pre class="nprompt">.*?</pre>`).ReplaceAllString(html, "")
	if strings.Contains(html, "autoplay") || strings.Contains(html, "alpha") || regexp.MustCompile(`\bAI\b`).MatchString(shown) {
		t.Fatal("autoplay, content or AI in page")
	}
	text := regexp.MustCompile(`(?s)<script>.*?</script>|<style>.*?</style>|<[^>]+>`).ReplaceAllString(html, " ")
	if strings.Contains(text, "%") {
		t.Fatal("percentage in visible text")
	}
}

func TestDeckWithoutMusicOrPNG(t *testing.T) {
	page, _ := Deck(report(t), Options{})
	html := string(page)
	if strings.Contains(html, "<audio") || strings.Contains(html, `id="mute"`) || strings.Contains(html, "card-5.png") {
		t.Fatal("music or save shown without files")
	}
}

func TestFirstPage(t *testing.T) {
	page, err := Deck(report(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	start := regexp.MustCompile(`(?s)<div id="start".*?<script>`).FindString(string(page))
	// The shared header carries the year and the disclaimer uses digits (5 more);
	// the opening headline and subtitle stay digit-free.
	visible := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(noHeader(start), " "))
	for _, want := range []string{"Your agents have", "been talking.", "About you,", "all year,", "and it's all good things...",
		"Unwrap my year →", "Only counts from your local history. Nothing uploaded, no model calls.",
		"Reads local history from Claude Code, Codex, Cursor and 5 more", "▸ Details", "Who's behind the mask?"} {
		if !strings.Contains(visible, want) {
			t.Errorf("first page lacks %q", want)
		}
	}
	if strings.Contains(visible, "Sharing as") || strings.Contains(string(page), "Sharing as") {
		t.Fatal("Sharing as must be removed")
	}
	withoutNote := regexp.MustCompile(`(?s)<div class="cnote">.*?</div>`).ReplaceAllString(noHeader(start), " ")
	visibleWithoutNote := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(withoutNote, " "))
	if regexp.MustCompile(`[0-9]`).MatchString(visibleWithoutNote) || strings.Contains(string(page), "Add a line") || strings.Contains(string(page), `class="paste"`) ||
		strings.Contains(string(page), `class="card c1"`) || !strings.Contains(start, `id="nm"`) || strings.Contains(start, `class="spot"`) || !strings.Contains(start, `<img class="sil"`) ||
		!strings.Contains(start, `<section class="card first on"`) || !strings.Contains(start, `<div class="top">`) || !strings.Contains(start, `<div class="foot">`) ||
		!strings.Contains(start, `<div class="label">Your year</div>`) ||
		!strings.Contains(start, `placeholder="Your name (optional)"`) ||
		strings.Contains(strings.ToLower(string(page)), "agent persona") {
		t.Fatalf("first page %q", visible)
	}
	r := report(t)
	for n := 1; n <= Cards(r); n++ {
		p, err := Card(r, n)
		if err != nil || network.Match(p) || strings.Contains(string(p), "<script") || strings.Contains(string(p), `>Share</button>`) {
			t.Fatalf("card %d: %v", n, err)
		}
	}
}

func TestCardCopyAndArt(t *testing.T) {
	r := report(t)
	p, _ := Card(r, pos(r, "words"))
	if !strings.Contains(string(p), "36</span> words to me.") {
		t.Fatal("words card")
	}
	p, _ = Card(r, pos(r, "persona"))
	if !strings.Contains(string(p), "data:image/svg&#43;xml;base64,") || !strings.Contains(string(p), `<div class="stats">`) ||
		!strings.Contains(string(p), `<div class="lede">You&#39;re the</div>`) ||
		!strings.Contains(string(p), `class="hero h o persona-name`) ||
		strings.Contains(strings.ToLower(string(p)), "callsign") ||
		strings.Contains(string(p), `class="frame"`) ||
		!strings.Contains(string(p), `data-slot="assets/persona/`+r.Persona.Persona+`.svg"`) {
		t.Fatal("persona card")
	}
	// Three spectrums with poles at both ends; no conclusion word on the left, no numbers.
	visible := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(regexp.MustCompile(`(?s)<div class="stats">.*?(<div class="hl">|<div class="foot">)`).FindString(string(p)), " "))
	if strings.Count(string(p), `<div class="sb `) != 3 || regexp.MustCompile(`[0-9]`).MatchString(visible) || strings.Contains(string(p), `class="row"`) ||
		strings.Contains(string(p), `class="sn"`) || strings.Contains(string(p), `class="lv"`) ||
		!strings.Contains(visible, "Night") || !strings.Contains(visible, "Day") {
		t.Fatalf("stat bars %q", visible)
	}
	// The persona reveal is the share card. Without an ask the greeting card
	// is omitted, so persona is second to last and advice is last.
	if pos(r, "persona") != Cards(r)-1 || pos(r, "notes") != 0 || r.Cards[Cards(r)-1].ID != "advice" || strings.Contains(string(p), `>Share</button>`) {
		t.Fatal("persona card is not second to last, notes appeared without an ask, advice is not last, or the PNG card has the share action")
	}
	deck, _ := Deck(r, Options{PNG: true, SharePNG: []byte("\x89PNG")})
	reveal := regexp.MustCompile(`(?s)<section class="card c5".*?</section>`).FindString(string(deck))
	if !strings.Contains(reveal, `id="share"`) || !strings.Contains(reveal, `class="sv"`) || strings.Contains(string(deck), "That&#39;s your year.") || strings.Contains(string(deck), `class="card cf"`) {
		t.Fatal("share action is not on the persona card")
	}
	if got := ShareText(r); !strings.Contains(got, ": I'm the "+r.Persona.Title+". ") {
		t.Fatalf("share text %q", got)
	}
	if got := ShareText(r); regexp.MustCompile(`https?:|@|/`).MatchString(got) {
		t.Fatalf("share text %q", got)
	}
}

func TestOutputDirMustBeIgnored(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, ".git"), 0700)
	if err := CheckOutputDir(filepath.Join(repo, "out")); err == nil {
		t.Fatal("unignored folder accepted")
	}
	if err := CheckOutputDir(filepath.Join(t.TempDir(), "out")); err != nil {
		t.Fatal(err)
	}
}

func TestWriteHTMLWithoutChrome(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	var log strings.Builder
	if err := Write(report(t), dir, "", "", &log); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil || !strings.Contains(log.String(), "no local Chrome") || !strings.Contains(log.String(), "music.mp3") || strings.Contains(log.String(), "--music") {
		t.Fatalf("log %q %v", log.String(), err)
	}
}

func TestPastedRowsAndPrompt(t *testing.T) {
	r := report(t)
	r.ApplyPasted(map[string]string{"grok": "Keeps the whole studio humming."})
	page, _ := Deck(r, Options{})
	html := string(page)
	if !strings.Contains(html, `data-agent="grok">`) || !strings.Contains(html, "&ldquo;Keeps the whole studio humming.&rdquo;") ||
		strings.Contains(html, `data-agent="pi" hidden`) || strings.Contains(html, "How to ask your") {
		t.Fatal("pasted row missing, or the paste form is back")
	}
	if p, _ := Card(r, pos(r, "crew")); !strings.Contains(string(p), "Keeps the whole studio humming.") {
		t.Fatal("PNG card lacks the pasted line")
	}
	// The pasted agent counts: Claude plus Grok is a crew of two everywhere.
	if got := wrapped.CrewSize(r); got != 2 || !strings.Contains(ShareText(r), " with 2 agents ") || !strings.Contains(html, `data-crew="2"`) {
		t.Fatalf("crew count %d %q", got, ShareText(r))
	}
}

func TestTokensCard(t *testing.T) {
	r := report(t, `{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1200000,"output_tokens":300000,"cache_read_input_tokens":900000000,"cache_creation_input_tokens":1000000}}}`)
	page, err := Deck(r, Options{PNG: true})
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	n := Cards(r)
	playbook := fmt.Sprintf(`<b>%02d</b> / Your playbook`, n)
	title := fmt.Sprintf(`<b>%02d</b> / Your title`, pos(r, "persona"))
	models := fmt.Sprintf(`<b>%02d</b> / Your models`, pos(r, "models"))
	for _, want := range []string{`id="card-1"><div class="wrap">`, `<b>01</b> / Your tokens`, `<b>02</b> / Your words`, models, title, playbook,
		">903 million<", `<span class="sg">≈</span> <span class="r">the Linux kernel source × 2.3</span>`, "Decades of patches, in one sitting.",
		"<div class=\"note\">Counted from local input, output and cached token logs.</div>"} {
		if !strings.Contains(html, want) {
			t.Errorf("deck lacks %q", want)
		}
	}
	if strings.Contains(html, ` / Your card`) || strings.Contains(html, `class="card cn"`) {
		t.Fatal("greeting card must be omitted without an ask")
	}
	// The total shows once: no exact count, no stack line, no per-agent counts.
	tokens := html[strings.Index(html, `<section class="card ct"`):]
	tokens = tokens[:strings.Index(tokens, "</section>")]
	if strings.Contains(tokens, "902,500,000") || strings.Contains(tokens, "giraffes") || strings.Contains(tokens, "</b> tokens") || strings.Count(tokens, `class="bk eq`) != 1 || !strings.Contains(tokens, `<span class="shr"><i style="width:100%"></i></span>`) {
		t.Errorf("tokens card repeats the total %q", tokens)
	}
	if strings.Count(html, `<span class="seg">`) != n || !strings.Contains(html, `<div class="in">A handful`) && !strings.Contains(html, `<div class="in">`) {
		t.Fatalf("segments %d, cards %d", strings.Count(html, `<span class="seg">`), n)
	}
	if p, _ := Card(r, 1); !strings.Contains(string(p), "Your tokens") || strings.Contains(string(p), "Your words") {
		t.Fatal("card 1 is not the tokens card")
	}
	if _, err := Card(r, n+1); err == nil {
		t.Fatalf("card %d rendered", n+1)
	}
}

// stripTags is the visible text of a page's card section.
func stripTags(page string) string {
	section := regexp.MustCompile(`(?s)<section.*</section>`).FindString(page)
	return html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(section, " "))
}

// The name goes only into the local page: the JSON report and the share
// text the page starts from never hold it. Persona/cover HTML may show it.
func TestNameStaysOutOfJSON(t *testing.T) {
	r := report(t)
	dir := filepath.Join(t.TempDir(), "out")
	if err := Write(r, dir, "", "Fixture Sharer", io.Discard); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	html := string(page)
	if !strings.Contains(html, `id="nm" value="Fixture Sharer"`) || strings.Contains(html, "fenWrappedName") {
		t.Fatal("the name field holds the typed name and nothing is remembered")
	}
	if strings.Contains(html, "Sharing as") {
		t.Fatal("Sharing as must be gone")
	}
	if !strings.Contains(html, `<span class="who">Fixture Sharer,</span>`) {
		t.Fatal("name must personalize the persona lede in the story page")
	}
	if share := regexp.MustCompile(`data-share="[^"]*"`).FindString(html); share == "" || strings.Contains(share, "Fixture") || !strings.Contains(share, "My Year with Agents") {
		t.Fatalf("share text %q", share)
	}
	data, err := wrapped.Encode(r)
	if err != nil || strings.Contains(string(data), "Fixture Sharer") || strings.Contains(string(data), `"name"`) {
		t.Fatal("name in the JSON report")
	}
	if p, _ := Card(r, pos(r, "persona")); strings.Contains(string(p), "Fixture Sharer") {
		t.Fatal("Card without Options.Name must not bake the name")
	}
	if p, _ := CardOpts(r, pos(r, "persona"), Options{Name: "Fixture Sharer"}); !strings.Contains(string(p), "Fixture Sharer") {
		t.Fatal("CardOpts with Name must bake the persona lede")
	}
}

// Every persona has its art slot; the files are placeholders for now.
func TestPersonaArtSlots(t *testing.T) {
	for _, p := range append(wrapped.Personas, wrapped.Persona{ID: "silhouette"}) {
		data, err := assets.ReadFile("assets/" + PersonaArtSlot(p.ID))
		if err != nil || !strings.Contains(string(data), "<svg") {
			t.Errorf("%s: %v", p.ID, err)
		}
	}
}

// Each data card shows its insight, with no digits in it, and no advice:
// no takeaway and no "Because" line on any card but the playbook.
func TestStatCardsShowBeats(t *testing.T) {
	r := report(t)
	advice, _ := Card(r, pos(r, "advice"))
	for n := 1; n <= Cards(r); n++ {
		p, _ := Card(r, n)
		id := r.Cards[n-1].ID
		beats := regexp.MustCompile(`(?s)<div class="beats">.*?</div></div>`).FindString(string(p))
		if id != "advice" {
			for _, tip := range wrapped.Tips {
				if strings.Contains(string(p), html.EscapeString(tip.Text)) {
					t.Errorf("%s shows the %s tip", id, tip.ID)
				}
			}
			if strings.Contains(string(p), `class="tk"`) || strings.Contains(string(p), `class="bc"`) || strings.Contains(string(p), "Because ") {
				t.Errorf("%s shows advice", id)
			}
		}
		if b := r.Cards[n-1].Beat; b != nil {
			if strings.Contains(string(p), html.EscapeString(b.Takeaway)) {
				t.Errorf("%s shows its takeaway", id)
			}
			if !strings.Contains(beats, html.EscapeString(b.Insight)) ||
				regexp.MustCompile(`[0-9]`).MatchString(html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(beats, " "))) {
				t.Errorf("%s beats %q", id, beats)
			}
		} else if beats != "" {
			t.Errorf("%s has beats", id)
		}
	}
	// Every tip that fired sits on the playbook card instead.
	for _, m := range r.Cards[pos(r, "advice")-1].Vars["tips"].([]map[string]any) {
		if !strings.Contains(string(advice), html.EscapeString(m["takeaway"].(string))) {
			t.Errorf("playbook lacks %v", m["id"])
		}
	}
}

// Drawn art is optional: a slot without its local PNG keeps the placeholder.
func TestPersonaArtFallback(t *testing.T) {
	for _, p := range append(wrapped.Personas, wrapped.Persona{ID: "silhouette"}) {
		fallback := template.URL("data:placeholder")
		got := art(p.ID, fallback)
		if _, err := assets.ReadFile("assets/" + PersonaArtFile(p.ID)); err != nil {
			if got != fallback {
				t.Errorf("%s: no art file but no placeholder", p.ID)
			}
		} else if !strings.HasPrefix(string(got), "data:image/png;base64,") {
			t.Errorf("%s: art file not used", p.ID)
		}
	}
}

// pos is card id's 1-based place in the deck.
func pos(r wrapped.Report, id string) int {
	for i, c := range r.Cards {
		if c.ID == id {
			return i + 1
		}
	}
	return 0
}

// The models card names the most-used model; a one-month span is hero only,
// with no time chart. The by-agent card follows, with a head count and splits.
func TestModelsCardRender(t *testing.T) {
	r := report(t,
		`{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"assistant","uuid":"r2","timestamp":"2026-09-02T14:30:00Z","message":{"id":"m2","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"assistant","uuid":"r3","timestamp":"2026-09-03T14:30:00Z","message":{"id":"m3","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
	)
	n := pos(r, "models")
	if n == 0 || n != pos(r, "models_by_agent")-1 || pos(r, "models_by_agent") != pos(r, "persona")-1 {
		t.Fatalf("models at %d by-agent at %d persona at %d", n, pos(r, "models_by_agent"), pos(r, "persona"))
	}
	p, _ := Card(r, n)
	html := beforeFoot(string(p))
	if !strings.Contains(html, "Your most-used model") || !strings.Contains(html, ">Claude Fixture 1<") ||
		strings.Contains(html, `<svg`) || strings.Contains(html, `class="sbar"`) || strings.Contains(stripTags(html), "%") {
		t.Fatal("models card")
	}
	p, _ = Card(r, pos(r, "models_by_agent"))
	html = string(p)
	if !strings.Contains(html, "By agent") || !strings.Contains(html, wrapped.PuristName) ||
		!strings.Contains(html, wrapped.PuristLine) || !strings.Contains(html, "1 agent · 1 model") ||
		!strings.Contains(html, "Claude Fixture 1") || !strings.Contains(html, "100%") ||
		!strings.Contains(html, `<div class="sbar"><i style="width:100%;background:#f07818">`) ||
		!strings.Contains(html, "Each figure is within that agent.") {
		t.Fatal("by-agent card")
	}
}

// The story page has a pause control; a card PNG never does.
func TestModelsCardTimeRender(t *testing.T) {
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "models", TemplateID: "models_v1",
		Lines:    []string{"Your most-used model", "GPT 5.3", "You tried 3 models this year."},
		Footnote: "Split by tokens where the logs count them per model, else by turns, replies or sessions. Approximate, since each agent logs and keeps history differently. " + wrapped.ClaudeCleanupNote,
		Vars: map[string]any{
			"time_grain":    wrapped.TimeGrainMonth,
			"time_headline": "Sep you mostly used GPT 5.3; by Dec it was Claude Opus 4.5",
			"time_periods": []wrapped.ModelPeriod{
				{Key: "2026-09", Label: "Sep", Model: "gpt-5.3", Name: "GPT 5.3", Parts: []wrapped.ModelShare{{Model: "gpt-5.3", Label: "GPT 5.3", Percent: 80}, {Model: "grok-code", Label: "Grok Code", Percent: 20}}},
				{Key: "2026-10", Label: "Oct", Missing: true, Name: wrapped.NotInLocalHistory},
				{Key: "2026-11", Label: "Nov", Model: "claude-opus-4-5", Name: "Claude Opus 4.5", Parts: []wrapped.ModelShare{{Model: "claude-opus-4-5", Label: "Claude Opus 4.5", Percent: 60}, {Model: "gpt-5.3", Label: "GPT 5.3", Percent: 40}}},
				{Key: "2026-12", Label: "Dec so far", Model: "claude-opus-4-5", Name: "Claude Opus 4.5", Parts: []wrapped.ModelShare{{Model: "claude-opus-4-5", Label: "Claude Opus 4.5", Percent: 100}}},
			},
		}}}}
	page, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	html := beforeFoot(string(page))
	for _, want := range []string{"Sep you mostly used GPT 5.3; by Dec it was Claude Opus 4.5", "Sep", "GPT 5.3", "Oct", "not in local history", "Nov", "Claude Opus 4.5", "Dec so far",
		"Approximate, since each agent logs and keeps history differently.", wrapped.ClaudeCleanupNote, `<svg class="cols"`, `fill="#f07818"`, `fill="#7b4dff"`, `<rect class="gap"`, `fill="` + lighten("#7b4dff", 0.5) + `"`} {
		if !strings.Contains(html, want) {
			t.Errorf("models time card lacks %q", want)
		}
	}
	if strings.Contains(html, "no usage") || strings.Contains(html, "AI") || strings.Contains(html, "How your models shifted") ||
		strings.Contains(html, "You switched from") || strings.Contains(html, `class="sbar"`) || strings.Contains(html, `class="chip`) ||
		strings.Contains(html, "<path") || strings.Contains(html, `class="col hit"`) || strings.Contains(html, `opacity="0.55"`) ||
		strings.Contains(html, `<text class="top"`) {
		t.Error("forbidden copy")
	}
	if !strings.Contains(html, `class="seg name"`) || !strings.Contains(html, ">GPT 5.3<") || !strings.Contains(html, ">80%<") {
		t.Error("top model name should sit inside its segment")
	}
}

func TestPauseControl(t *testing.T) {
	r := report(t)
	deck, _ := Deck(r, Options{PNG: true})
	page := string(deck)
	if !strings.Contains(page, `<button type="button" class="pz" aria-pressed="false" aria-label="Pause" title="Pause">`) ||
		!strings.Contains(page, ".paused .seg.now i{animation-play-state:paused}") || !strings.Contains(page, "e.key===' '") ||
		!strings.Contains(page, "pointerdown") {
		t.Fatal("deck lacks the pause control")
	}
	for n := 1; n <= Cards(r); n++ {
		if p, _ := Card(r, n); strings.Contains(string(p), `id="pause"`) {
			t.Fatalf("card %d PNG has the pause control", n)
		}
	}
}

// A lower-bound tokens card says "at least" over the headline, explains it
// from local records, and lists the untracked agent with no number.
func TestTokensLowerBound(t *testing.T) {
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "tokens", Lines: []string{"Your crew went through", "at least 307 million tokens.",
		"\u2248 Apollo 11 flight software \u00d7 205", "One small prompt for you, one giant leap for your agents."}, Footnote: wrapped.TokensFootnoteAtLeast,
		Vars: map[string]any{"compare_eq": wrapped.Equation{Left: "\u2265 306,825,216 tokens", Sign: "\u2248", Right: "Apollo 11 flight software \u00d7 205"},
			"rows": []map[string]any{{"agent": "codex", "line": "306,511,690 tokens", "part_pct": 100}, {"agent": "cursor", "untracked": true, "line": "not tracked locally"}}}}}}
	p, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(p)
	for _, want := range []string{`<div class="atl">at least</div>`, `<span class="o">307 million</span>`, "At least: counted from local input, output and cached token logs; some agents don&#39;t keep token counts locally.",
		`<span class="ut">not tracked locally</span>`, `<span class="sg">≈</span> <span class="r">Apollo 11 flight software × 205</span>`, `<div class="tg">One small prompt for you, one giant leap for your agents.</div>`, `<i style="width:100%">`} {
		if !strings.Contains(page, want) {
			t.Errorf("lower-bound card lacks %q", want)
		}
	}
	if strings.Contains(page, "306,") || strings.Contains(page, "not tracked locally</span> tokens") {
		t.Error("untracked row shows a token unit")
	}
}

// The start page and the opening card use the committed cover silhouette
// when it is embedded, which it is in this tree.
func TestStartArt(t *testing.T) {
	v := build(report(t))
	if v.Opening == "" || v.Start == "" {
		t.Fatal("no start or opening art")
	}
	if _, err := assets.ReadFile("assets/" + PersonaArtFile("silhouette")); err != nil {
		t.Fatal("cover silhouette.png must be embedded")
	}
	if !strings.HasPrefix(string(v.Start), "data:image/png;base64,") {
		t.Error("start page does not use silhouette.png")
	}
	if !strings.HasPrefix(string(v.Opening), "data:image/png;base64,") {
		t.Error("opening art does not use silhouette.png")
	}
	deck, _ := Deck(report(t), Options{})
	if !strings.Contains(html.UnescapeString(string(deck)), `<img class="sil" alt="" src="`+string(v.Start)+`">`) {
		t.Error("start page does not show the start art")
	}
}

// startPage is the first page of a deck: the part before its script.
func startPage(t *testing.T, r wrapped.Report) string {
	t.Helper()
	p, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`(?s)<div id="start".*?<script>`).FindString(string(p))
}

// The cover pins its exact strings: the full-width button that starts the
// story, the short privacy line, the one-line sources summary, and the
// collapsed Details whose body starts with the stats paragraph and then lists
// every agent's paths. The old run-on sources block, the old disclaimer and
// the old Start button are gone.
func TestCoverButtonPrivacyAndDetails(t *testing.T) {
	start := startPage(t, report(t))
	for _, want := range []string{
		`<button type="button" id="go" class="unwrap">Unwrap my year →</button>`,
		`<p class="priv">Only counts from your local history. Nothing uploaded, no model calls.</p>`,
		`<p class="srcs">Reads local history from Claude Code, Codex, Cursor and 5 more</p>`,
		`<details class="srcd"><summary>▸ Details</summary><p class="dtx">Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded.</p><ul>`,
	} {
		if !strings.Contains(start, want) {
			t.Errorf("cover lacks %q", want)
		}
	}
	for _, gone := range []string{"Everything runs locally", "0 tokens", "8 agents", "Reads local history for", ">Start<", "coding agents"} {
		if strings.Contains(start, gone) {
			t.Errorf("cover still has %q", gone)
		}
	}
	// Order: headline, then the button, then the privacy line, summary and Details; the hint comes last.
	order := []string{`<h1 class="st">`, `<div class="ss">`, `id="go"`, `class="priv"`, `class="srcs"`, `<details`, `class="foot"`, "Tap or use the arrow keys"}
	last := -1
	for _, mark := range order {
		i := strings.Index(start, mark)
		if i < 0 || i <= last {
			t.Fatalf("cover order: %q at %d after %d", mark, i, last)
		}
		last = i
	}
	// The disclosure starts closed and holds every agent's paths after the paragraph.
	d := regexp.MustCompile(`(?s)<details class="srcd"[^>]*>.*?</details>`).FindString(start)
	if d == "" || strings.Contains(strings.SplitN(d, ">", 2)[0], "open") {
		t.Fatalf("Details missing or open by default: %q", d)
	}
	un := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(d, ""))
	prev := strings.Index(un, wrapped.OpeningDetails)
	if prev < 0 {
		t.Fatal("Details paragraph missing")
	}
	for _, w := range wrapped.SourceList("") {
		i := strings.Index(un, w.Name+" "+w.Paths)
		if i < prev {
			t.Errorf("Details lacks %s after the paragraph: %q", w.Name, un)
		}
		prev = i
	}
	if strings.Contains(strings.SplitN(start, "<details", 2)[0], "~/.claude") {
		t.Error("paths show outside the disclosure")
	}
	// Restrained: the button has no glow, gradient or shadow.
	css, _ := assets.ReadFile("assets/style.css")
	rule := regexp.MustCompile(`\.start \.unwrap\{[^}]*\}`).FindString(string(css))
	if rule == "" || strings.Contains(rule, "radial") || strings.Contains(rule, "linear-gradient") || regexp.MustCompile(`box-shadow:[^;}]*[1-9]`).MatchString(rule) || strings.Contains(rule, "filter") {
		t.Errorf("unwrap button style %q", rule)
	}
}

// Exported (static) covers and PNG cards never carry the disclosure or paths:
// only the one-line summary stays.
func TestExportedCoverAndCardsHaveNoDetailsOrPaths(t *testing.T) {
	r := report(t)
	static, err := StartCard(r, "")
	if err != nil {
		t.Fatal(err)
	}
	s := string(static)
	if !strings.Contains(s, `<p class="srcs">Reads local history from Claude Code, Codex, Cursor and 5 more</p>`) {
		t.Error("static cover lacks the summary line")
	}
	for _, bad := range []string{"<details", `class="srcd"`, "▸ Details", "~/.claude", "~/.codex", "Only stats are used"} {
		if strings.Contains(s, bad) {
			t.Errorf("static cover carries %q", bad)
		}
	}
	for n := 1; n <= Cards(r); n++ {
		page, err := Card(r, n)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"<details", `class="srcd"`, "~/.claude", "Reads local history", "Unwrap my year"} {
			if strings.Contains(string(page), bad) {
				t.Errorf("card %d carries %q", n, bad)
			}
		}
	}
	deck, _ := Deck(r, Options{})
	if stage := strings.SplitN(string(deck), `<div id="start"`, 2)[0]; strings.Contains(stage, `class="srcd"`) || strings.Contains(stage, "Reads local history") {
		t.Error("the stage frames carry the sources block")
	}
}

// The cover story.js starts from #go and the Details toggle flips its arrow
// without moving the story on.
func TestCoverScriptStartsFromGoAndFlipsDetails(t *testing.T) {
	js, _ := assets.ReadFile("assets/story.js")
	for _, want := range []string{`getElementById('go').addEventListener('click'`, `.srcd`, `'toggle'`, `e.stopPropagation()`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("story.js lacks %q", want)
		}
	}
}

// Share embeds the persona PNG for the share sheet or the clipboard,
// with a toast for the result; without a PNG it stays text-only.
func TestShareWithImage(t *testing.T) {
	r := report(t)
	png := []byte("\x89PNG fixture")
	deck, _ := Deck(r, Options{PNG: true, SharePNG: png})
	page := string(deck)
	for _, want := range []string{`data-png="data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"`, `<div id="toast" class="toast" role="status"`,
		"navigator.canShare({files:[file]})", "err.name===&#39;AbortError&#39;", "new ClipboardItem({&#39;image/png&#39;:Promise.resolve(blob)})",
		"Image copied: paste it into your post (Cmd+V)", "Image saved: attach it to your post", "a.download=file||&#39;agents-wrapped.png&#39;"} {
		if !strings.Contains(page, want) && !strings.Contains(html.UnescapeString(page), html.UnescapeString(want)) {
			t.Errorf("deck lacks %q", want)
		}
	}
	if plain, _ := Deck(r, Options{PNG: true}); strings.Contains(string(plain), "data-png=") {
		t.Fatal("data-png without a PNG")
	}
	for n := 1; n <= Cards(r); n++ {
		if p, _ := Card(r, n); strings.Contains(string(p), `id="toast"`) || strings.Contains(string(p), "data-png=") {
			t.Fatalf("card %d PNG has share internals", n)
		}
	}
}

// Highlights render as a big brand-orange Bricolage number with one small emoji
// plus a short dark playful line, with no tiers, badges, borders, or decoration.
func TestHighlightsRenderAndNoBadgeMarkup(t *testing.T) {
	css, _ := assets.ReadFile("assets/style.css")
	s := string(css)
	for _, want := range []string{
		".c5 .hl{margin-top:76px}",
		".c5 .hh{font-size:30px;font-weight:700;letter-spacing:3.2px;text-transform:uppercase;color:#202020;line-height:1}",
		".c5 .hlist{display:flex;align-items:flex-start;gap:44px;margin-top:38px}",
		// The emoji sits centred on the number and scales with it.
		".c5 .hv{display:flex;align-items:center;gap:10px;font-size:60px;",
		".c5 .he{flex:none;font-size:.68em;line-height:1}",
		".c5 .hi{flex:1 1 0;min-width:min-content}",
		".c5 .hv{", ".c5 .he{", ".c5 .hn{font-family:var(--persona-font);font-size:1em;", "color:var(--primary)",
		"white-space:nowrap", ".c5 .ht{", "color:#202020",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("style.css lacks %q", want)
		}
	}
	if PersonaLabel != "Your title" {
		t.Fatalf("PersonaLabel = %q, want %q", PersonaLabel, "Your title")
	}
	for _, tc := range []struct{ id, in, want string }{
		{"total_tokens", "420M tokens", "420M"},
		{"total_tokens", "1.2B tokens", "1.2B"},
		{"longest_focus", "12h 45m", "12h 45m"},
		{"longest_focus", "45 min", "45 min"},
		{"messages", "260 messages", "260"},
		{"longest_back_and_forth", "18 turns", "18"},
		{"longest_streak", "14 days", "14"},
		{"active_days", "29 days", "29"},
		{"models_used", "7 models", "7"},
		{"agents_used", "5 agents", "5"},
	} {
		if got := highlightHeadline(tc.id, tc.in); got != tc.want {
			t.Errorf("highlightHeadline(%q, %q) = %q, want %q", tc.id, tc.in, got, tc.want)
		}
	}
	seenEmoji := map[template.HTML]string{}
	for id := range wrapped.HighlightLines {
		e := highlightEmoji[id]
		if e == "" {
			t.Errorf("highlightEmoji missing %q", id)
		}
		if other, dup := seenEmoji[e]; dup {
			t.Errorf("highlightEmoji %q is shared by %q and %q", e, other, id)
		}
		seenEmoji[e] = id
	}
	for id, want := range map[string]template.HTML{
		"total_tokens": "&#x26A1;", "messages": "&#x1F4AC;", "sessions": "&#x1F4A1;",
		"longest_back_and_forth": "&#x1F3D3;", "longest_focus": "&#x1F3AF;", "busiest_day": "&#x1F4A5;",
		"longest_streak": "&#x1F525;", "active_days": "&#x1F4C5;", "busiest_day_sessions": "&#x1F680;",
		"max_concurrent_sessions": "&#x1F939;", "agents_used_min_5": "&#x1F3C6;", "agents_used": "&#x1F916;",
		"models_used": "&#x1F9E0;",
	} {
		if highlightEmoji[id] != want {
			t.Errorf("highlightEmoji[%q] = %q, want %q", id, highlightEmoji[id], want)
		}
	}
	for _, gone := range []string{".c5 .ach", ".c5 .t-legendary", ".c5 .t-epic", ".c5 .t-common", ".c5 .tier", "@keyframes rv-medal", "@keyframes rv-star", "@keyframes twinkle", "@keyframes shine-once", "padding-box"} {
		if strings.Contains(s, gone) {
			t.Errorf("style.css still contains badge rule %q", gone)
		}
	}
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Conductor", "A few words from you and the whole crew moves in time."},
		Vars: map[string]any{"persona": "conductor", "highlights": []wrapped.Highlight{
			{ID: "total_tokens", Category: wrapped.CategoryVolume, Unit: "tokens", Value: 420_000_000, Display: "420M tokens", Line: wrapped.HighlightLines["total_tokens"]},
			{ID: "longest_focus", Category: wrapped.CategoryTime, Unit: "minutes", Value: 255, Display: "4h 15m", Line: wrapped.HighlightLines["longest_focus"]},
			{ID: "longest_streak", Category: wrapped.CategoryConsistency, Unit: "days", Value: 14, Display: "14 days", Line: wrapped.HighlightLines["longest_streak"]},
		}}}}}
	p, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(p)
	for _, want := range []string{
		`<div class="hl"><div class="hh">Highlights</div><div class="hlist">`,
		`<div class="hi" data-highlight="total_tokens"><div class="hv"><span class="he" aria-hidden="true">&#x26A1;</span><span class="hn">420M</span></div><div class="ht">` + highlightLineHTML("total_tokens") + `</div></div>`,
		`<div class="hi" data-highlight="longest_focus"><div class="hv"><span class="he" aria-hidden="true">&#x1F3AF;</span><span class="hn">4h 15m</span></div><div class="ht">` + highlightLineHTML("longest_focus") + `</div></div>`,
		`<div class="hi" data-highlight="longest_streak"><div class="hv"><span class="he" aria-hidden="true">&#x1F525;</span><span class="hn">14</span></div><div class="ht">` + highlightLineHTML("longest_streak") + `</div></div>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("persona card lacks %q", want)
		}
	}
	for _, gone := range []string{`class="ach"`, `class="tier"`, `t-legendary`, `t-epic`, `t-common`, `Achievements unlocked`, `class="ai"`, `badge`} {
		if strings.Contains(strings.ToLower(page), strings.ToLower(gone)) {
			t.Errorf("persona card still contains badge/tier markup %q", gone)
		}
	}
	// Highlight flattering lines hold no digits, AI, favorite, or agent persona.
	for _, m := range regexp.MustCompile(`<div class="ht">(.*?)</div>`).FindAllStringSubmatch(page, -1) {
		line := html.UnescapeString(regexp.MustCompile(`</?b>`).ReplaceAllString(m[1], ""))
		if strings.Contains(line, "*") {
			t.Errorf("highlight line shows a literal asterisk: %q", line)
		}
		if regexp.MustCompile(`[0-9]|(?i)\bAI\b|(?i)favou?rite|(?i)agent persona`).MatchString(line) {
			t.Errorf("highlight line violates copy rules: %q", line)
		}
	}
}

// The persona axes are spectrums: end labels, a center cutoff tick and a
// marker at the person's place.
func TestSpectrums(t *testing.T) {
	r := report(t)
	p, _ := Card(r, pos(r, "persona"))
	page := string(p)
	for _, want := range []string{`<div class="sp sp-time"><span class="tick"></span><span class="mk" style="left:`, `<div class="sp sp-crew">`, `<div class="sp sp-talk">`,
		"&#x1F319; Night", "&#x2600;&#xFE0F; Day", "&#x1F5E1;&#xFE0F; Solo", "&#x1F6E1;&#xFE0F; Squad", "&#x26A1; Brief", "&#x1F4DC; Chatty"} {
		if !strings.Contains(page, want) {
			t.Errorf("persona card lacks %q", want)
		}
	}
	if strings.Count(page, `<span class="tick"></span>`) != 3 || strings.Count(page, `class="mk"`) != 3 {
		t.Fatal("ticks or markers")
	}
	if strings.Count(page, `class="mw`) != 3 || !strings.Contains(page, `<span class="mk" style="left:`) || !strings.Contains(page, `<span class="mw`) {
		t.Fatal("conclusion word should sit on the marker")
	}
	if strings.Contains(page, `class="lv"`) || strings.Contains(page, `class="sn"`) {
		t.Fatal("conclusion word should not sit on the left")
	}
}

func TestBarLean(t *testing.T) {
	if barLean(0) != "left" || barLean(49) != "left" || barLean(51) != "right" || barLean(100) != "right" || barLean(50) != "" {
		t.Fatal("lean sides")
	}
	if got := leanWord(wrapped.StatBar{Trait: "Day", Fill: 93}); got != "Day" {
		t.Fatalf("strong: %q", got)
	}
	if got := leanWord(wrapped.StatBar{Trait: "Squad", Fill: 63}); got != "Mostly Squad" {
		t.Fatalf("lean: %q", got)
	}
	if got := leanWord(wrapped.StatBar{Trait: "Chatty", Fill: 51}); got != "Balanced" {
		t.Fatalf("near cutoff: %q", got)
	}
	if wordAt(93) != "end" || wordAt(10) != "start" || wordAt(63) != "" {
		t.Fatal("word anchor")
	}
	if poleLabel("Night") != "&#x1F319; Night" || poleLabel("Day") != "&#x2600;&#xFE0F; Day" || poleLabel("Solo") != "&#x1F5E1;&#xFE0F; Solo" {
		t.Fatal("pole labels")
	}
	css, _ := assets.ReadFile("assets/style.css")
	s := string(css)
	if !strings.Contains(s, `.c5 .sb .ends{`) || !strings.Contains(s, `color:#9aa0aa`) ||
		!strings.Contains(s, `.c5 .sb .ends .lean{font-weight:700;color:#202020}`) {
		t.Fatal("leaning pole should be bold full-ink; the other pole stays grey")
	}
	if !strings.Contains(s, `.c5 .sb .mw{position:absolute;left:50%;top:auto;right:auto;bottom:calc(100% + 8px);transform:translateX(-50%);background:transparent;z-index:auto;`) ||
		!strings.Contains(s, `.c5 .sb .mw.start{left:0;right:auto;transform:none}`) ||
		!strings.Contains(s, `.c5 .sb .mw.end{left:auto;right:0;transform:none}`) {
		t.Fatal("marker word CSS must override .start inset/background and stay inside bar ends")
	}
}

// The advice card shows each fired tip with its because line.
func TestAdviceRender(t *testing.T) {
	r := report(t)
	p, _ := Card(r, pos(r, "advice"))
	tips, _ := r.Cards[pos(r, "advice")-1].Vars["tips"].([]map[string]any)
	if len(tips) == 0 {
		if !strings.Contains(string(p), html.EscapeString(wrapped.AdviceFallback)) {
			t.Fatal("no tips and no fallback")
		}
		return
	}
	for _, tp := range tips {
		if !strings.Contains(string(p), `<div class="bc">`+html.EscapeString(tp["because"].(string))+`</div>`) {
			t.Errorf("advice lacks because for %v", tp["id"])
		}
	}
}

// Digits on the words and tokens cards appear only in the whitelisted
// places: the card label, the headline count, the exact count, the token
// rows, the footnote, and the equivalence lines.
func TestDigitWhitelist(t *testing.T) {
	r := report(t, `{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1200000,"output_tokens":300000,"cache_read_input_tokens":900000000,"cache_creation_input_tokens":1000000}}}`)
	allowed := regexp.MustCompile(`(?s)<div class="label">.*?</div>|<div class="n">.*?</div>|<div class="big[^"]*">.*?</div>|<div class="bk eq[^"]*">.*?</div></div>|<div class="bk eq[^"]*">.*?</div>|<div class="stk">.*?</div>|<div class="panel">.*?</div>\s*</div>\s*</div>\s*</div>|<div class="cnote">.*?</div>|<div class="top">.*?<div class="tag">.*?</div></div>`)
	for _, id := range []string{"words", "tokens"} {
		p, _ := Card(r, pos(r, id))
		rest := stripTags(allowed.ReplaceAllString(string(p), ""))
		if regexp.MustCompile(`[0-9]`).MatchString(rest) {
			t.Errorf("%s card has digits outside the whitelist: %q", id, rest)
		}
	}
}

// noHeader drops the shared header (year and card number are labels).
func noHeader(page string) string {
	return regexp.MustCompile(`(?s)<div class="top">.*?<div class="tag">.*?</div></div>\s*<div class="label">.*?</div>`).ReplaceAllString(page, "")
}

// Every card has the same header and footer; the story footer saves that
// card's own PNG under its own name, and no PNG card carries a control.
func TestSharedHeaderFooter(t *testing.T) {
	r := report(t)
	pngs := map[string][]byte{}
	for _, c := range r.Cards {
		pngs[c.ID] = []byte("\x89PNG " + c.ID)
	}
	deck, _ := Deck(r, Options{PNG: true, CardPNGs: pngs})
	page := string(deck)
	// The first page uses the same header and footer, plus one per card.
	if strings.Count(page, `<div class="top">`) != Cards(r)+1 || strings.Count(page, `<div class="foot">`) != Cards(r)+1 || strings.Count(page, `class="sv"`) != Cards(r) ||
		strings.Count(page, `class="pz"`) != Cards(r) || strings.Count(page, `class="sx"`) != 1 {
		t.Fatal("header, footer or controls not on every card")
	}
	for i, c := range r.Cards {
		want := `data-png="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngs[c.ID]) + `" data-file="` + cardExportName(2026, i+1, c.ID) + `"`
		if !strings.Contains(page, want) {
			t.Errorf("card %s saves the wrong image", c.ID)
		}
	}
	// Save all sits on the last card only, and not without PNGs.
	stage := page[:strings.Index(page, `<div id="start"`)]
	last := stage[strings.LastIndex(stage, `<section class="card`):]
	if strings.Count(page, `class="sa"`) != 1 || !strings.Contains(last, `<button type="button" class="sa" data-zip="`+zipExportName(2026)+`">Save all</button>`) {
		t.Error("save all not on the last card")
	}
	if d, _ := Deck(r, Options{}); strings.Contains(string(d), `class="sa"`) {
		t.Error("save all without PNGs")
	}
	if d, _ := Deck(r, Options{PNG: true, CardPNGs: pngs, ShareEveryCard: true}); strings.Count(string(d), `class="sx"`) != Cards(r) {
		t.Error("share on every card")
	}
	for n := 1; n <= Cards(r); n++ {
		p, _ := Card(r, n)
		if strings.Contains(string(p), `class="ctl"`) || strings.Contains(string(p), `class="url"`) || strings.Count(regexp.MustCompile(`(?s)<div class="dots".*?</div>`).FindString(string(p)), `<i class="on">`) != 1 {
			t.Fatalf("PNG card %d footer", n)
		}
	}
}

// A saved persona card under the retired raccoon_king ID renders as
// the dj persona (DJTitle), with the dj art slot.
func TestLegacyPersonaCard(t *testing.T) {
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Raccoon King", "Lights out, crew out. You rule the night shift."},
		Vars: map[string]any{"persona": "raccoon_king"}}}}
	p, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(p)
	if !strings.Contains(page, ">"+wrapped.DJTitle+"<") || !strings.Contains(page, "You drop commands. Your agents drop results.") || !strings.Contains(page, `data-slot="assets/persona/dj.svg"`) ||
		strings.Contains(strings.ToLower(page), "raccoon") {
		t.Fatal("legacy persona card")
	}
}

// With no highlights (or incomplete entries), the highlights section is left out.
func TestNoEmptyHighlights(t *testing.T) {
	for _, hs := range [][]wrapped.Highlight{nil, {}, {{ID: "sessions"}}} {
		r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Conductor", "x"},
			Vars: map[string]any{"persona": "conductor", "highlights": hs}}}}
		p, _ := Card(r, 1)
		if strings.Contains(string(p), `class="hl"`) || strings.Contains(string(p), "Highlights") {
			t.Fatalf("empty highlights shown for %+v", hs)
		}
	}
}

// The story page animates cards as they come on screen. Reduced motion
// turns it off, a tap skips it, and the share images (single cards) carry no
// script so they stay the finished frame.
func TestEntryAnimation(t *testing.T) {
	css, _ := assets.ReadFile("assets/style.css")
	js, _ := assets.ReadFile("assets/story.js")
	for _, want := range []string{"@keyframes rv-rise", "@keyframes rv-grow", "@keyframes rv-pop", "@keyframes rv-tick{from{opacity:0;transform:scaleY(.06)}}", ".story .card.on .tk{transform-origin:50% 100%;animation:rv-tick .75s", ".story .c4.on .tl.rv{animation-duration:.75s}", ".story .card.skip", "@property --glow", ".story.desk .card", "prefers-reduced-motion",
		".story .card{position:relative;left:auto;top:auto;margin:0;zoom:var(--s,.4);display:none;border-radius:24px}"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("style.css lacks %q", want)
		}
	}
	if strings.Contains(string(css), "transform:scale(var(--s") {
		t.Error("story card still sizes with transform:scale; that leaves a stale WebKit layer")
	}
	for _, want := range []string{"prefers-reduced-motion", "skip", "requestAnimationFrame", "HOLD=1800", "BEAT=1", "function box(", "+4500", "t+=1.25+1.5",
		"var tPeak=t+.3*g;hero('.big');", "mark(e,'tk',tPeak)", "mark(e,'rv',tPeak)"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("story.js lacks %q", want)
		}
	}
	if !strings.Contains(string(js), "each('.hlist .hi',.22)") {
		t.Error("persona highlights stagger missing")
	}
	r := report(t)
	for n := 1; n <= Cards(r); n++ {
		p, err := Card(r, n)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(p), "<script") {
			t.Errorf("card %d image page carries a script", n)
		}
	}
}

// The persona card opens with "You are..." and a black silhouette derived
// from the same persona art, then reveals the persona name and full-color
// art together after a short beat. Callsign copy is gone; single-card PNGs
// and reduced motion skip straight to the revealed state.
func TestPersonaSilhouetteReveal(t *testing.T) {
	cssBytes, _ := assets.ReadFile("assets/style.css")
	jsBytes, _ := assets.ReadFile("assets/story.js")
	css, js := string(cssBytes), string(jsBytes)

	// No callsign copy or frame hook remains anywhere.
	r := report(t)
	deckBytes, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	deck := string(deckBytes)
	cardBytes, err := Card(r, pos(r, "persona"))
	if err != nil {
		t.Fatal(err)
	}
	card := string(cardBytes)
	for _, hay := range []string{deck, card, css, js} {
		if strings.Contains(strings.ToLower(hay), "callsign") || strings.Contains(hay, "They gave you") {
			t.Fatal("callsign copy still present")
		}
	}
	if strings.Contains(css, ".c5 .frame") || strings.Contains(js, "'.frame'") {
		t.Fatal("stale .frame styling or timer remains")
	}

	// Silhouette step: "You are..." + existing art forced black via CSS filter.
	if !strings.Contains(deck, `<div class="lede"><span class="pre-lede">You are&hellip;</span><span class="rev-lede">You&#39;re the</span></div>`) {
		t.Fatal("story persona card lacks You are... teaser and revealed lead")
	}
	for _, want := range []string{
		`.c5{--persona-font:"Bricolage Grotesque"`,
		`.c5 .persona-name{font-family:var(--persona-font);font-weight:700;letter-spacing:-3.5px}`,
		`.story .c5.pre:not(.skip) .art{filter:brightness(0)}`,
		`.story .c5.pre:not(.skip) .pre-lede{display:inline}`,
		`.story .c5.pre:not(.skip) .rev-lede{display:none}`,
		`.story .c5.on.revealed .rev-lede,.story .c5.on.revealed .persona-name{animation:rv-fade`,
		`.story .c5.pre .art{filter:none}`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css lacks %q", want)
		}
	}

	// Bricolage Grotesque display font is embedded locally with its OFL 1.1 license
	// and scoped solely to the persona name via --persona-font.
	fontBytes, err := assets.ReadFile("assets/fonts/BricolageGrotesque-Bold.woff2")
	if err != nil || len(fontBytes) == 0 {
		t.Fatalf("missing embedded Bricolage Grotesque font: %v", err)
	}
	oflBytes, err := assets.ReadFile("assets/fonts/BricolageGrotesque-OFL.txt")
	if err != nil || !strings.Contains(string(oflBytes), "SIL OPEN FONT LICENSE Version 1.1") ||
		!strings.Contains(string(oflBytes), "Copyright 2022 The Bricolage Grotesque Project Authors") {
		t.Fatalf("missing or incomplete OFL 1.1 license file: %v", err)
	}
	for _, hay := range []string{deck, card} {
		for _, want := range []string{
			`font-src data:;`,
			`@font-face{font-family:"Bricolage Grotesque";src:url("data:font/woff2;base64,`,
		} {
			if !strings.Contains(hay, want) {
				t.Errorf("rendered page lacks %q", want)
			}
		}
	}

	// Single-card non-interactive render skips straight to the revealed state.
	cardBody := card[strings.Index(card, "<body"):]
	if strings.Contains(cardBody, "pre-lede") || strings.Contains(cardBody, "You are&hellip;") || strings.Contains(cardBody, `class="card c5 pre"`) {
		t.Fatal("single-card render must skip straight to the revealed state")
	}
	if !strings.Contains(cardBody, `<div class="lede">You&#39;re the</div>`) || !strings.Contains(cardBody, `class="hero h o persona-name`) {
		t.Fatal("single-card render missing revealed persona title hook")
	}

	// Story script swaps silhouette to revealed state together after a 1.25s beat,
	// without scale/bounce animations on persona art or name, and honors still/skip.
	for _, want := range []string{
		`REVEAL=BEAT*1.25`,
		`function stopReveal(c)`,
		`if(!still&&kind(c)==='c5')`,
		`c.classList.add('pre')`,
		`c.classList.remove('pre');c.classList.add('revealed')`,
		`else if(k==='c5'){t=REVEAL+.35;beat();words('.pl');`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("story.js lacks %q", want)
		}
	}
	if strings.Contains(js, `k==='c5'){q('.art')`) || strings.Contains(js, `words('.frame')`) || strings.Contains(js, `hero('.h')`) {
		t.Error("story.js c5 reveal must not use old callsign or pop/artin scale animations")
	}
}

// Book and work titles in comparison lines are rendered inside <cite> via
// html/template escaping (italic only, no color/weight change, no raw HTML).
func TestComparisonBookTitlesItalicAndEscaped(t *testing.T) {
	css, _ := assets.ReadFile("assets/style.css")
	if !strings.Contains(string(css), "cite{font-style:italic;font-weight:inherit;color:inherit}") {
		t.Fatal("style.css lacks italic-only cite rule")
	}

	// All 5 books in wrapped.Books italicize cleanly on the words card.
	for _, b := range wrapped.Books {
		r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
			ID: "words", Speaker: "claude",
			Lines: []string{"You never stop typing.", "1,250,000 words to me.", "That's more than twice " + b.Title + "."},
			Vars:  map[string]any{"book": b.Title},
		}}}
		p, err := Card(r, 1)
		if err != nil {
			t.Fatal(err)
		}
		want := `<div class="bt">That&#39;s more than twice <cite>` + html.EscapeString(b.Title) + `</cite>.</div>`
		if !strings.Contains(string(p), want) {
			t.Errorf("%q: card lacks %q", b.Title, want)
		}
	}

	// Short-story fallback has no book title and renders no <cite>.
	shortRep := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
		ID: "words", Speaker: "claude",
		Lines: []string{"You never stop typing.", "100 words to me.", "That's the start of a great short story."},
	}}}
	if p, err := Card(shortRep, 1); err != nil || strings.Contains(string(p), "<cite>") {
		t.Fatalf("short story card should not contain <cite>: %v", err)
	}

	// Work titles in TokenRefs italicize; non-work refs stay roman.
	for _, ref := range wrapped.TokenRefs {
		eq := wrapped.Equation{Left: "100 tokens", Sign: "\u2248", Right: ref.Label + " \u00d7 3"}
		r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
			ID:    "tokens",
			Lines: []string{"Your crew went through", "100 tokens.", eq.Sign + " " + eq.Right, ref.Tagline},
			Vars:  map[string]any{"compare_eq": eq, "compare_ref": ref.ID},
		}}}
		p, err := Card(r, 1)
		if err != nil {
			t.Fatal(err)
		}
		page := string(p)
		if ref.Title == "" {
			if strings.Contains(page, "<cite>") {
				t.Errorf("non-work ref %q unexpectedly rendered <cite>", ref.ID)
			}
			continue
		}
		want := `<cite>` + html.EscapeString(ref.Title) + `</cite>`
		if !strings.Contains(page, want) {
			t.Errorf("work ref %q lacks %q", ref.ID, want)
		}
	}

	// A title containing < and & must be HTML-escaped by html/template.
	evilTitle := `Cats & Dogs <script>alert(1)</script>`
	evilRep := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
		ID: "words", Speaker: "claude",
		Lines: []string{"You never stop typing.", "100,000 words to me.", "That's more than " + evilTitle + "."},
		Vars:  map[string]any{"book": evilTitle},
	}}}
	p, err := Card(evilRep, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(p)
	wantEscaped := `<div class="bt">That&#39;s more than <cite>Cats &amp; Dogs &lt;script&gt;alert(1)&lt;/script&gt;</cite>.</div>`
	if !strings.Contains(page, wantEscaped) {
		t.Fatalf("escaped title missing; want %q", wantEscaped)
	}
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Fatal("unescaped <script> leaked into rendered HTML")
	}
}

// brandsWithoutOfficialMark lists any supported agent explicitly allowed to
// use the single-letter fallback because the vendor publishes no official mark.
var brandsWithoutOfficialMark = map[string]bool{}

// Every supported agent in wrapped.Agents plus Fennec must map to a locally
// bundled logo asset and render an <img> (never a letter placeholder) in crew
// rows and quote speaker headers.
func TestAllSupportedBrandsHaveLogos(t *testing.T) {
	allBrands := append(append([]string{}, wrapped.Agents...), "fennec")
	for _, id := range allBrands {
		if brandsWithoutOfficialMark[id] {
			continue
		}
		file := icons[id]
		if file == "" {
			t.Fatalf("supported brand %q lacks an entry in icons", id)
		}
		raw, err := assets.ReadFile("assets/" + file)
		if err != nil || len(raw) == 0 {
			t.Fatalf("supported brand %q asset %q unreadable or empty: %v", id, file, err)
		}
		w := agent(id)
		switch {
		case strings.HasSuffix(file, ".svg"):
			if !strings.Contains(string(raw), "<svg") {
				t.Fatalf("brand %q asset %q is not an SVG", id, file)
			}
			if network.Match(raw) {
				t.Fatalf("brand %q asset %q contains a remote URL", id, file)
			}
			if !strings.HasPrefix(string(w.Icon), "data:image/svg+xml;base64,") {
				t.Fatalf("brand %q did not resolve to an SVG data URL", id)
			}
		case strings.HasSuffix(file, ".png"):
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width == 0 || cfg.Height == 0 {
				t.Fatalf("brand %q PNG %q decode failed: %v (%dx%d)", id, file, err, cfg.Width, cfg.Height)
			}
			if !w.Full || !strings.HasPrefix(string(w.Icon), "data:image/png;base64,") {
				t.Fatalf("brand %q PNG did not resolve as a full PNG data URL (full=%v)", id, w.Full)
			}
		default:
			t.Fatalf("brand %q uses unsupported asset format %q", id, file)
		}
	}

	// Verify rendered HTML for quote speaker and crew rows embeds an <img> for
	// every supported agent and never falls back to a bare letter initial.
	letterFallback := regexp.MustCompile(`<div class="ic[^"]*">[A-Z]</div>`)
	for _, id := range allBrands {
		if brandsWithoutOfficialMark[id] {
			continue
		}
		r := wrapped.Report{
			Year: 2026,
			Cards: []wrapped.Card{
				{
					ID: "words", Speaker: id,
					Lines: []string{names[id] + ` says... "You never stop typing."`, "120 words to me.", "That's the start of a great short story."},
				},
				{
					ID: "crew", Speaker: id,
					Lines: []string{names[id] + ` says... "You run a whole crew."`},
					Vars: map[string]any{
						"rows": []map[string]any{{"agent": id, "role": "The scout", "tagline": "Tries every idea first", "line": "5 sessions"}},
					},
				},
			},
		}
		for n := 1; n <= Cards(r); n++ {
			pageBytes, err := Card(r, n)
			if err != nil {
				t.Fatalf("render card %d for %q: %v", n, id, err)
			}
			page := string(pageBytes)
			if letterFallback.MatchString(page) {
				t.Fatalf("card %d for brand %q fell back to letter placeholder: %q", n, id, letterFallback.FindString(page))
			}
			if !strings.Contains(page, `<img alt="" src="data:image/`) {
				t.Fatalf("card %d for brand %q missing embedded logo image", n, id)
			}
		}
	}
	// Removed duplicate grok-bot.svg must stay absent from embedded assets.
	if _, err := assets.ReadFile("assets/grok-bot.svg"); err == nil {
		t.Fatal("unused assets/grok-bot.svg should not exist")
	}
}

func TestTokensCardGridAndCap(t *testing.T) {
	// 10 rows passed into render.build must be capped defensively at MaxTokenRows (8),
	// use the 4-column grid class, and show no "more" chip.
	var rows []map[string]any
	ids := []string{"claude", "codex", "cursor", "pi", "grok", "agy", "nova", "forge", "grokbot", "kimi"}
	for i, id := range ids {
		row := map[string]any{"agent": id, "line": "100 tokens", "part_pct": 10}
		if i >= 8 {
			row["untracked"] = true
			row["line"] = wrapped.NotTracked
		}
		rows = append(rows, row)
	}
	r := wrapped.Report{
		Year: 2026,
		Cards: []wrapped.Card{{
			ID:       "tokens",
			Lines:    []string{"Your crew went through", "at least 1.1 billion tokens.", "", "One small prompt."},
			Footnote: wrapped.TokensFootnoteAtLeast,
			Vars:     map[string]any{"rows": rows, "at_least": true},
		}},
	}
	pageBytes, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(pageBytes)
	if !strings.Contains(page, `<div class="panel cols-4">`) {
		t.Fatalf("expected 4-column grid panel on tokens card")
	}
	if count := strings.Count(page, `<div class="m" data-agent="`); count != wrapped.MaxTokenRows {
		t.Fatalf("rendered %d agent cells, want %d", count, wrapped.MaxTokenRows)
	}
	if strings.Contains(page, `data-agent="grokbot"`) || strings.Contains(page, `data-agent="kimi"`) {
		t.Fatalf("overflow agents beyond 8 must be hidden")
	}
	if strings.Contains(strings.ToLower(page), "+2 more") || strings.Contains(strings.ToLower(page), "2 more") {
		t.Fatalf("tokens card must not show a more chip")
	}

	// 3 agents use a 3-column grid so there is no empty trailing track.
	r.Cards[0].Vars["rows"] = rows[:3]
	p3, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(p3), `<div class="panel cols-3">`) {
		t.Fatalf("expected 3-column grid panel for 3 agents")
	}
}

// highlightLineHTML is the caption of id as the card renders it: escaped
// text with the unit word in <b>.
func highlightLineHTML(id string) string {
	return wrapped.CaptionFor(wrapped.Highlight{ID: id, Line: wrapped.HighlightLines[id]}).HTML()
}

func TestHighlightCaptionBold(t *testing.T) {
	for id, want := range map[string]string{
		"total_tokens":            "<b>Tokens</b> spun through your whole agent crew.",
		"messages":                "<b>Prompts</b> fired off to your agent crew.",
		"sessions":                "<b>Sessions</b> kicked off when inspiration struck.",
		"longest_back_and_forth":  "<b>Turns</b> traded deep inside one rabbit hole.",
		"longest_focus":           "<b>Longest focus session</b> without a break.",
		"busiest_day":             "<b>Prompts</b> sent on your wildest shipping day.",
		"longest_streak":          "<b>Days</b> straight with your agents on deck.",
		"active_days":             "<b>Days</b> you showed up and built together.",
		"busiest_day_sessions":    "<b>Sessions</b> opened on your wildest day.",
		"max_concurrent_sessions": "<b>Sessions</b> stacked and running at once.",
		"agents_used_min_5":       "Different <b>agents</b> that earned a real roster spot.",
		"agents_used":             "Different <b>agents</b> drafted onto your squad.",
		"models_used":             "Different <b>models</b> put through their paces.",
	} {
		if got := highlightLineHTML(id); got != want {
			t.Errorf("%s caption HTML = %q, want %q", id, got, want)
		}
	}
	c := wrapped.CaptionFor(wrapped.Highlight{ID: "messages", Line: "Prompts <you> & \"me\"."})
	if got := c.HTML(); got != "<b>Prompts</b> &lt;you&gt; &amp; &#34;me&#34;." {
		t.Errorf("escaped caption = %q", got)
	}
	if got := wrapped.CaptionFor(wrapped.Highlight{ID: "messages", Line: "Say <hi>."}).HTML(); got != "Say &lt;hi&gt;." {
		t.Errorf("caption without its unit word = %q", got)
	}
}

// The persona totals note is one named constant, always shown on the persona
// card (story deck and exported card, with or without highlights) and on no
// other card.
func TestPersonaTotalsNoteOnlyOnPersona(t *testing.T) {
	var extra []string
	for i := 1; i <= 3; i++ {
		extra = append(extra, `{"type":"assistant","uuid":"r`+strconv.Itoa(i)+`","timestamp":"2026-09-0`+strconv.Itoa(i)+`T14:30:00Z","message":{"id":"m`+strconv.Itoa(i)+`","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`)
	}
	r := report(t, extra...)
	if pos(r, "models_by_agent") == 0 || pos(r, "persona") == 0 {
		t.Fatal("fixture lacks a By Agent or persona card")
	}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(deck), `<div class="excl">`+personaTotalsNote+`</div>`) {
		t.Error("story deck lacks the persona totals note")
	}
	bare := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Conductor", "x"}, Vars: map[string]any{"persona": "conductor"}}}}
	if p, _ := Card(bare, 1); !strings.Contains(string(p), `<div class="excl">`+personaTotalsNote+`</div>`) ||
		strings.Index(string(p), personaTotalsNote) > strings.Index(string(p), `<div class="foot">`) {
		t.Error("persona card without highlights lacks the note above the footer")
	}
	for n, c := range r.Cards {
		page, err := Card(r, n+1)
		if err != nil {
			t.Fatal(err)
		}
		if c.ID == "persona" {
			note, foot := strings.Index(string(page), `<div class="excl">`+personaTotalsNote+`</div>`), strings.Index(string(page), `<div class="foot">`)
			if note < 0 || foot < 0 || note > foot {
				t.Errorf("persona note at %d, footer at %d: want the note before the footer", note, foot)
			}
			for _, before := range []string{` persona-name`, `class="stats"`, `class="hl"`} {
				if i := strings.Index(string(page), before); i < 0 || i > note {
					t.Errorf("%s at %d: want it before the note at %d", before, i, note)
				}
			}
		}
		if got, want := strings.Contains(string(page), personaTotalsNote), c.ID == "persona"; got != want {
			t.Errorf("card %q: note present = %v, want %v", c.ID, got, want)
		}
	}
}

// TestPersonaNoteClearsWrappedHighlights checks that the persona totals note
// stays in flow above the footer without colliding with 3-line highlight
// captions in both export and story renders.
func TestPersonaNoteClearsWrappedHighlights(t *testing.T) {
	css, err := assets.ReadFile("assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(css), ".c5 .wrap>.excl{position:absolute") {
		t.Fatal(".c5 .wrap>.excl must not be absolutely positioned over highlights")
	}
	if !strings.Contains(string(css), ".c5 .wrap>.excl{margin-top:auto;padding-top:16px;font-size:22px;line-height:1.35;color:var(--faint)}") || strings.Contains(string(css), ".ca .excl,.c5 .excl") {
		t.Fatal(".c5 .wrap>.excl must match .ca .note/.cm.timed .note typography without sharing .ca .excl")
	}
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome for layout assertion")
	}
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
		ID: "persona", Lines: []string{"You're the Conductor", "A few words from you and the whole crew moves in time."},
		Vars: map[string]any{
			"persona": "conductor",
			"stat_bars": []wrapped.StatBar{
				{Axis: "time", Trait: "Day", Fill: 75, Marker: 75}, {Axis: "crew", Trait: "Squad", Fill: 92, Marker: 92}, {Axis: "talk", Trait: "Brief", Fill: 68, Marker: 32},
			},
			"highlights": []wrapped.Highlight{
				{ID: "total_tokens", Display: "2B tokens", Line: wrapped.HighlightLines["total_tokens"]},
				{ID: "agents_used", Display: "5 agents", Line: wrapped.HighlightLines["agents_used"]},
				{ID: "longest_focus", Display: "4h 15m", Line: wrapped.HighlightLines["longest_focus"]},
			},
		},
	}}}
	browser, err := startChrome(chrome)
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	defer browser.Close()
	_ = browser.setDeadline(time.Minute)
	const probe = `(()=>{const c=document.querySelector('.c5');if(document.body.classList.contains('story')){const st=document.getElementById('start');if(st)st.style.display='none';c.classList.add('on','skip');c.classList.remove('pre');}const cr=c.getBoundingClientRect(),s=cr.width/1080,r=el=>{const b=el.getBoundingClientRect();return {t:(b.top-cr.top)/s,b:(b.bottom-cr.top)/s,h:b.height/s};},hts=[...c.querySelectorAll('.ht')].map(r);return {w:cr.width/s,h:cr.height/s,hlBottom:Math.max(...hts.map(x=>x.b)),maxCaptionH:Math.max(...hts.map(x=>x.h)),excl:r(c.querySelector('.wrap>.excl')),foot:r(c.querySelector('.foot'))};})()`
	single, _ := Card(r, 1)
	deck, _ := Deck(r, Options{PNG: true})
	dir := t.TempDir()
	for name, page := range map[string][]byte{"export": single, "story": deck} {
		file := filepath.Join(dir, name+".html")
		if err := os.WriteFile(file, page, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := browser.navigateFile(file); err != nil {
			t.Fatalf("%s navigate: %v", name, err)
		}
		if err := browser.call("Runtime.evaluate", map[string]any{"expression": captureReadyJS, "awaitPromise": true}, nil, nil); err != nil {
			t.Fatalf("%s ready: %v", name, err)
		}
		var eval struct {
			Result struct{ Value json.RawMessage }
		}
		if err := browser.call("Runtime.evaluate", map[string]any{"expression": probe, "returnByValue": true}, &eval, nil); err != nil {
			t.Fatalf("%s probe: %v", name, err)
		}
		var m struct {
			W, H, HLBottom, MaxCaptionH float64
			Excl, Foot                  struct{ T, B, H float64 }
		}
		if err := json.Unmarshal(eval.Result.Value, &m); err != nil {
			t.Fatalf("%s decode: %v", name, err)
		}
		if m.W < 1079 || m.H < 1919 || m.MaxCaptionH < 90 {
			t.Fatalf("%s unexpected frame or unwrapped captions: %+v", name, m)
		}
		if m.HLBottom > m.Excl.T-0.5 || m.Excl.B > m.Foot.T-0.5 || m.Foot.B > m.H+1 {
			t.Errorf("%s layout collision: hlBottom=%.1f excl=%.1f..%.1f foot=%.1f..%.1f frame=%.1f", name, m.HLBottom, m.Excl.T, m.Excl.B, m.Foot.T, m.Foot.B, m.H)
		}
	}
}

func TestModelsFootnoteClearsLegendAndFooter(t *testing.T) {
	css, err := assets.ReadFile("assets/style.css")
	if err != nil || !strings.Contains(string(css), ".cm.timed .note{font-size:22px;line-height:1.35;bottom:140px}") ||
		!strings.Contains(string(css), ".story .cm.timed .note,.story .ca .note{bottom:180px}") {
		t.Fatalf("missing timed/story note style rules: %v", err)
	}
	fits := func(aboveB, noteT, noteB, footT, footB, frameH, scrollH, clientH float64) bool {
		return scrollH <= clientH+1 && aboveB <= noteT-0.5 && noteB <= footT-0.5 && footB <= frameH+1
	}
	if fits(1610, 1605, 1780, 1788, 1887, 1920, 175, 175) {
		t.Fatal("expected legend overlap to fail fit check")
	}
	if fits(1610, 1661, 1780, 1749, 1848, 1920, 119, 119) {
		t.Fatal("expected story footer overlap to fail fit check")
	}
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
	base := "Split by tokens where the logs count them per model, else by turns, replies or sessions. Approximate, since each agent logs and keeps history differently."
	periods := []wrapped.ModelPeriod{
		{Key: "2026-Q1", Label: "Jan–Mar", Model: "gpt-5.6-sol", Name: "GPT 5.6 Sol", Parts: []wrapped.ModelShare{{Model: "gpt-5.6-sol", Percent: 50}, {Model: "claude-opus-4-5", Percent: 25}, {Model: "gpt-5", Percent: 20}, {Model: "others", Percent: 5}}},
		{Key: "2026-Q2", Label: "Apr–Jun", Model: "gpt-5.6-sol", Name: "GPT 5.6 Sol", Parts: []wrapped.ModelShare{{Model: "gpt-5.6-sol", Percent: 50}, {Model: "claude-opus-5", Percent: 25}, {Model: "default", Percent: 15}, {Model: "gpt-6-astra", Percent: 10}}},
	}
	modelsRep := func(foot string) wrapped.Report {
		return wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
			ID: "models", TemplateID: "models_v1", Lines: []string{"Your most-used model", "GPT 5.6 Sol", "You tried 8 models this year."}, Footnote: foot,
			Vars: map[string]any{"time_grain": wrapped.TimeGrainQuarter, "time_headline": "Jan–Mar you mostly used GPT 5.6 Sol; by Oct–Dec it was GPT 6 Astra", "time_periods": periods},
		}}}
	}
	byAgentRep := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{
		ID: "models_by_agent", TemplateID: "models_by_agent_v1",
		Lines:    []string{wrapped.AllRounderName, wrapped.AllRounderLine, "3 agents · 6 models"},
		Footnote: "Each figure is within that agent. No model records: Kimi, Cline, Roo Code, Windsurf, and Aider.",
		Vars: map[string]any{"rows": []wrapped.AgentModels{
			{Agent: "codex", Split: []wrapped.ModelShare{{Model: "gpt-5.3", Label: "GPT 5.3", Percent: 70}, {Model: "gpt-5", Label: "GPT 5", Percent: 30}}},
			{Agent: "claude", Split: []wrapped.ModelShare{{Model: "claude-opus-4-5", Label: "Claude Opus 4.5", Percent: 80}, {Model: "claude-sonnet-4-5", Label: "Claude Sonnet 4.5", Percent: 20}}},
			{Agent: "cursor", Split: []wrapped.ModelShare{{Model: "default", Label: "Auto", Percent: 60}, {Model: "claude-opus-4-5", Label: "Claude Opus 4.5", Percent: 40}}},
		}},
	}}}
	worstRep := modelsRep(base + " " + wrapped.ClaudeCleanupNote)
	type check struct {
		name, cardSel, aboveSel string
		story                   bool
		page                    []byte
		err                     error
	}
	expBase, expBaseErr := Card(modelsRep(base), 1)
	expWorst, expWorstErr := Card(worstRep, 1)
	storyWorst, storyWorstErr := Deck(worstRep, Options{PNG: true})
	caExp, caExpErr := Card(byAgentRep, 1)
	caStory, caStoryErr := Deck(byAgentRep, Options{PNG: true})
	cases := []check{
		{"export_base", ".cm", ".lg", false, expBase, expBaseErr},
		{"export_worst", ".cm", ".lg", false, expWorst, expWorstErr},
		{"story_worst", ".cm", ".lg", true, storyWorst, storyWorstErr},
		{"ca_export", ".ca", ".panel", false, caExp, caExpErr},
		{"ca_story", ".ca", ".panel", true, caStory, caStoryErr},
	}
	dir := t.TempDir()
	for _, tc := range cases {
		file := filepath.Join(dir, tc.name+".html")
		probe := fmt.Sprintf(`(()=>{const c=document.querySelector(%q);if(document.body.classList.contains('story')){const st=document.getElementById('start');if(st)st.style.display='none';c.classList.add('on','skip');}const cr=c.getBoundingClientRect(),s=cr.width/1080,r=el=>{const b=el.getBoundingClientRect();return {t:(b.top-cr.top)/s,b:(b.bottom-cr.top)/s};},n=c.querySelector('.note');return {w:cr.width/s,h:cr.height/s,color:getComputedStyle(n).color,above:r(c.querySelector(%q)),note:r(n),foot:r(c.querySelector('.foot')),scrollH:n.scrollHeight,clientH:n.clientHeight};})()`, tc.cardSel, tc.aboveSel)
		var eval struct {
			Result struct{ Value json.RawMessage }
		}
		var m struct {
			W, H, ScrollH, ClientH float64
			Color                  string
			Above, Note, Foot      struct{ T, B float64 }
		}
		if tc.err != nil || os.WriteFile(file, tc.page, 0o600) != nil || browser.navigateFile(file) != nil ||
			browser.call("Runtime.evaluate", map[string]any{"expression": captureReadyJS, "awaitPromise": true}, nil, nil) != nil ||
			browser.call("Runtime.evaluate", map[string]any{"expression": probe, "returnByValue": true}, &eval, nil) != nil ||
			json.Unmarshal(eval.Result.Value, &m) != nil {
			t.Fatalf("%s probe failed: %v", tc.name, tc.err)
		}
		if m.W < 1079 || m.H < 1919 || m.Color != "rgb(163, 163, 163)" || !fits(m.Above.B, m.Note.T, m.Note.B, m.Foot.T, m.Foot.B, m.H, m.ScrollH, m.ClientH) {
			t.Errorf("%s layout/style failed: %+v", tc.name, m)
		}
		if !tc.story && (m.Note.B < 1779.5 || m.Note.B > 1780.5 || m.Foot.T < 1787.5 || m.Foot.T > 1788.5) {
			t.Errorf("%s static export geometry changed: note.b=%.2f foot.t=%.2f", tc.name, m.Note.B, m.Foot.T)
		}
	}
}

// Every card header (story deck, exported card, start cover) carries
// runfennec.com under the logo; the footer URL stays as it was.
func TestHeaderSiteUnderLogo(t *testing.T) {
	const logo = `<div class="bw"><div class="brand"><img alt="" src="data:`
	const site = `Fennec</div><div class="site">runfennec.com</div></div>`
	r := report(t)
	for n, c := range r.Cards {
		page, err := Card(r, n+1)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(page); !strings.Contains(s, logo) || !strings.Contains(s, site) || strings.Count(s, `class="site"`) != 1 || strings.Contains(s, `class="url"`) {
			t.Errorf("card %q: header lacks the site line under the logo", c.ID)
		}
	}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Count(string(deck), `class="site"`), Cards(r)+1; got != want {
		t.Errorf("deck has %d site lines, want %d (every card and the cover)", got, want)
	}
	cover, err := StartCard(r, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cover), site) {
		t.Error("exported cover lacks the site line under the logo")
	}
}
