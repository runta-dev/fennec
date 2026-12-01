package render

import (
	"encoding/base64"
	"errors"
	"html"
	"html/template"
	"io"
	"os"
	"os/exec"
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

func TestDeckIsLocalStory(t *testing.T) {
	page, err := Deck(report(t), Options{PNG: true, Music: true, SharePNG: []byte("\x89PNG")})
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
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
		`<audio id="music" loop preload="none" src="music.mp3">`, "fenWrappedMuted", `id="go"`, `<button type="button" class="btn" id="save">Save image</button>`, "Share to X", "attach the image you saved"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	// Saving uses the in-page PNG as a blob URL; a file:// page may not download a sibling file.
	if regexp.MustCompile(`card-[0-9]+\.png`).MatchString(html) || !strings.Contains(html, "var blob=pngBlob();if(blob){download(blob);") ||
		!strings.Contains(html, "URL.createObjectURL(blob)") || !strings.Contains(html, "URL.revokeObjectURL(u)") {
		t.Fatal("save must use the in-page PNG, never a card file link")
	}
	if strings.Contains(html, "autoplay") || strings.Contains(html, "alpha") || regexp.MustCompile(`\bAI\b`).MatchString(html) {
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

func TestCardOneHasNoNumbers(t *testing.T) {
	page, err := Card(report(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	section := regexp.MustCompile(`(?s)<section.*</section>`).FindString(string(page))
	visible := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(section, " "))
	if section == "" || regexp.MustCompile(`[0-9]`).MatchString(visible) || !strings.Contains(visible, "Your agents have") || !strings.Contains(visible, "been talking.") ||
		!strings.Contains(visible, "About you.") || !strings.Contains(visible, "All year.") || !strings.Contains(visible, "It's all good things.") ||
		!strings.Contains(section, `<div class="subs"><div>About you.</div><div>All year.</div><div>It&#39;s all good things.</div></div>`) ||
		strings.Contains(strings.ToLower(string(page)), "agent persona") {
		t.Fatalf("card 1 text %q", visible)
	}
	r := report(t)
	for n := 2; n <= Cards(r); n++ {
		p, err := Card(r, n)
		if err != nil || network.Match(p) || strings.Contains(string(p), "<script") || strings.Contains(string(p), "Share to X") {
			t.Fatalf("card %d: %v", n, err)
		}
	}
}

func TestCardCopyAndArt(t *testing.T) {
	r := report(t)
	p, _ := Card(r, 2)
	if !strings.Contains(string(p), "36</span> words to me.") || !strings.Contains(string(p), "Counted by Claude") {
		t.Fatal("words card")
	}
	p, _ = Card(r, pos(r, "persona"))
	if !strings.Contains(string(p), "data:image/svg&#43;xml;base64,") || !strings.Contains(string(p), "Your crew agrees.") || !strings.Contains(string(p), `<div class="stats">`) ||
		!strings.Contains(string(p), "You&#39;re the") || !strings.Contains(string(p), `<div class="frame">They gave you a callsign.</div><div class="lede">You&#39;re the</div>`) || !strings.Contains(string(p), `data-slot="assets/persona/`+r.Persona.Persona+`.svg"`) {
		t.Fatal("persona card")
	}
	// Three RPG stat bars with a word level each, no numbers shown; no stats row.
	visible := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(regexp.MustCompile(`(?s)<div class="stats">.*?(<div class="ach">|<div class="foot">)`).FindString(string(p)), " "))
	if strings.Count(string(p), `<div class="sb `) != 3 || regexp.MustCompile(`[0-9]`).MatchString(visible) || strings.Contains(string(p), `class="row"`) ||
		!regexp.MustCompile(`(Legendary|Epic|Strong|Rising)`).MatchString(visible) {
		t.Fatalf("stat bars %q", visible)
	}
	// The persona reveal is the share card, second to last; the advice card follows it.
	if pos(r, "persona") != Cards(r)-1 || r.Cards[Cards(r)-1].ID != "advice" || strings.Contains(string(p), "Share to X") {
		t.Fatal("persona card is not second to last, or the PNG card has the share action")
	}
	deck, _ := Deck(r, Options{PNG: true, SharePNG: []byte("\x89PNG")})
	reveal := regexp.MustCompile(`(?s)<section class="card c5".*?</section>`).FindString(string(deck))
	if !strings.Contains(reveal, `id="share"`) || !strings.Contains(reveal, `id="save"`) || strings.Contains(string(deck), "That&#39;s your year.") || strings.Contains(string(deck), `class="card cf"`) {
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
	if err := Write(report(t), dir, "", "", "", &log); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil || !strings.Contains(log.String(), "no local Chrome") || !strings.Contains(log.String(), "music.mp3") {
		t.Fatalf("log %q %v", log.String(), err)
	}
}

func TestPastedRowsAndPrompt(t *testing.T) {
	r := report(t)
	r.ApplyPasted(map[string]string{"grok": "Keeps the whole studio humming."})
	page, _ := Deck(r, Options{})
	html := string(page)
	if !strings.Contains(html, `data-agent="grok">`) || !strings.Contains(html, "&ldquo;Keeps the whole studio humming.&rdquo;") ||
		!strings.Contains(html, `data-agent="pi" hidden`) || !strings.Contains(html, "How to ask your") || !strings.Contains(html, "raccoon_king (Raccoon King)") ||
		!strings.Contains(html, `data-personas="speedrunner,storyteller,conductor,dungeon_master,midnight_tinkerer,night_philosopher,raccoon_king,vampire_ceo"`) {
		t.Fatal("pasted row or prompt missing")
	}
	if p, _ := Card(r, 3); !strings.Contains(string(p), "Keeps the whole studio humming.") {
		t.Fatal("PNG card lacks the pasted line")
	}
	// The pasted agent counts: Claude plus Grok is a crew of two everywhere.
	if got := wrapped.CrewSize(r); got != 2 || !strings.Contains(ShareText(r), " with 2 agents ") || !strings.Contains(html, `data-crew="2"`) {
		t.Fatalf("crew count %d %q", got, ShareText(r))
	}
}

// TestBrowserCheckMatchesGo runs the story page's check() under node, when
// installed, against the same cases as wrapped.ValidateLine.
func TestBrowserCheckMatchesGo(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	js, _ := assets.ReadFile("assets/story.js")
	fn := regexp.MustCompile(`(?s)function check\(line\)\{.*?\n  \}`).Find(js)
	if fn == nil {
		t.Fatal("check() not found")
	}
	pasted := regexp.MustCompile(`(?s)function pasted\(text,ids\)\{.*?\n  \}`).Find(js)
	if pasted == nil {
		t.Fatal("pasted() not found")
	}
	ids := make([]string, len(wrapped.Personas))
	for i, p := range wrapped.Personas {
		ids[i] = strconv.Quote(p.ID)
	}
	cases := []string{"Keeps the whole studio humming.", "", "two\nlines", strings.Repeat("a", 121), strings.Repeat("a", 120), "Top 1", "Top \u0661",
		"conductor | Keeps the crew moving.", " `vampire_ceo` | Sunrise suits you. ", "steady_builder | Old ids are gone.", "wizard | Magic.", "conductor |", "raccoon_king | Took 3 tries.", "| No id."}
	for _, c := range cases {
		script := string(fn) + "\n" + string(pasted) + "\nvar g=pasted(" + strconv.Quote(c) + ",[" + strings.Join(ids, ",") + "]);" +
			"process.stdout.write((check(" + strconv.Quote(c) + ")?'bad':'ok')+'\\t'+(g.err?'bad':'ok:'+g.persona+':'+g.line))"
		out, err := exec.Command(node, "-e", script).Output()
		if err != nil {
			t.Fatal(err)
		}
		gotCheck, gotPasted, _ := strings.Cut(string(out), "\t")
		if goOK := wrapped.ValidateLine(c) == nil; goOK != (gotCheck == "ok") {
			t.Errorf("%q: go %v, browser %s", c, goOK, gotCheck)
		}
		want := "bad"
		if id, line, err := wrapped.ParsePasted(c); err == nil {
			want = "ok:" + id + ":" + line
		}
		if gotPasted != want {
			t.Errorf("pasted %q: go %q, browser %q", c, want, gotPasted)
		}
	}
}

func TestTokensCard(t *testing.T) {
	r := report(t, `{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1200000,"output_tokens":300000,"cache_read_input_tokens":900000000,"cache_creation_input_tokens":1000000}}}`)
	page, err := Deck(r, Options{PNG: true})
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{`id="card-2"><div class="wrap">`, `<b>02</b> / Your tokens`, `<b>03</b> / Your words`, `<b>06</b> / Your models`, `<b>07</b> / Your persona`, `<b>08</b> / Your playbook`,
		">903 million<", `902,500,000 tokens</span> <span class="sg">≈</span> <span class="r">Apollo 11 flight software × 602</span>`, "One small prompt for you, one giant leap for your agents.", "Printed out, that&#39;s a stack about 36 giraffes tall.", "902,500,000 tokens, as their own logs counted them.", "from the Claude logs on this computer."} {
		if !strings.Contains(html, want) {
			t.Errorf("deck lacks %q", want)
		}
	}
	if strings.Count(html, `class="seg"`) != 8 || Cards(r) != 8 || !strings.Contains(html, `<div class="in">A handful`) && !strings.Contains(html, `<div class="in">`) {
		t.Fatalf("segments %d", strings.Count(html, `class="seg"`))
	}
	if p, _ := Card(r, 2); !strings.Contains(string(p), "Your tokens") || strings.Contains(string(p), "Your words") {
		t.Fatal("card 2 is not the tokens card")
	}
	if p, _ := Card(r, 1); regexp.MustCompile(`[0-9]`).MatchString(stripTags(string(p))) {
		t.Fatal("card 1 shows a number")
	}
	if _, err := Card(r, 9); err == nil {
		t.Fatal("card 9 rendered")
	}
}

// stripTags is the visible text of a page's card section.
func stripTags(page string) string {
	section := regexp.MustCompile(`(?s)<section.*</section>`).FindString(page)
	return html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(section, " "))
}

func TestDisplayNameFallbacks(t *testing.T) {
	fake := func(outputs map[string]string) Runner {
		return func(name string, args ...string) (string, error) {
			key := strings.Join(append([]string{name}, args...), " ")
			if out, ok := outputs[key]; ok {
				return out, nil
			}
			return "", errors.New("not found")
		}
	}
	cases := []struct {
		outputs    map[string]string
		goos, want string
	}{
		{map[string]string{"git config user.name": "Fixture Person\n", "id -F": "Other"}, "darwin", "Fixture Person"},
		{map[string]string{"git config user.name": "  \n", "id -F": "Fixture Mac\n"}, "darwin", "Fixture Mac"},
		{map[string]string{"dscl . -read /Users/fixture RealName": "RealName:\n Fixture Dscl\n"}, "darwin", "Fixture Dscl"},
		{map[string]string{"dscl . -read /Users/fixture RealName": "RealName: Fixture One Line\n"}, "darwin", "Fixture One Line"},
		{map[string]string{"id -F": "Not Used On Linux"}, "linux", "Fixture Account"},
		{map[string]string{}, "darwin", "Fixture Account"},
	}
	for _, c := range cases {
		if got := displayName(fake(c.outputs), c.goos, "fixture", " Fixture Account "); got != c.want {
			t.Errorf("%v on %s: %q, want %q", c.outputs, c.goos, got, c.want)
		}
	}
}

// The name goes only into the local page: the JSON report and the share
// text the page starts from never hold it.
func TestNameStaysOutOfJSON(t *testing.T) {
	r := report(t)
	dir := filepath.Join(t.TempDir(), "out")
	if err := Write(r, dir, "", "", "Fixture Sharer", io.Discard); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	html := string(page)
	if !strings.Contains(html, `id="nm" value="Fixture Sharer"`) || !strings.Contains(html, `id="asn"`) || !strings.Contains(html, "fenWrappedName") {
		t.Fatal("name field missing from the page")
	}
	if share := regexp.MustCompile(`data-share="[^"]*"`).FindString(html); share == "" || strings.Contains(share, "Fixture") || !strings.Contains(share, "My Agents Wrapped") {
		t.Fatalf("share text %q", share)
	}
	data, err := wrapped.Encode(r)
	if err != nil || strings.Contains(string(data), "Fixture Sharer") || strings.Contains(string(data), `"name"`) {
		t.Fatal("name in the JSON report")
	}
	if p, _ := Card(r, len(r.Cards)); strings.Contains(string(p), "Fixture Sharer") {
		t.Fatal("name on a PNG card")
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

// Each stat card shows its insight, with no digits in it; crew and rhythm
// keep their takeaway, and the advice card collects the tokens and words ones.
func TestStatCardsShowBeats(t *testing.T) {
	r := report(t)
	advice, _ := Card(r, pos(r, "advice"))
	for n := 1; n <= Cards(r); n++ {
		p, _ := Card(r, n)
		id := r.Cards[n-1].ID
		beats := regexp.MustCompile(`(?s)<div class="beats">.*?</div></div>`).FindString(string(p))
		if b := r.Cards[n-1].Beat; b != nil {
			keeps := id == "crew" || id == "rhythm"
			// The advice card holds exactly the takeaways moved off their cards.
			if strings.Contains(string(advice), html.EscapeString(b.Takeaway)) == keeps {
				t.Errorf("advice and the %s takeaway: keeps=%v", id, keeps)
			}
			if !strings.Contains(beats, html.EscapeString(b.Insight)) || strings.Contains(beats, html.EscapeString(b.Takeaway)) != keeps ||
				regexp.MustCompile(`[0-9]`).MatchString(html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(beats, " "))) {
				t.Errorf("%s beats %q", id, beats)
			}
		} else if beats != "" {
			t.Errorf("%s has beats", id)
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

// The models card names the most-used model and splits each agent with bars; no
// percentages are printed.
func TestModelsCardRender(t *testing.T) {
	r := report(t, `{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}`)
	n := pos(r, "models")
	if n == 0 || n != pos(r, "persona")-1 {
		t.Fatalf("models card at %d", n)
	}
	p, _ := Card(r, n)
	if !strings.Contains(string(p), "Your most-used model") || !strings.Contains(string(p), ">Claude Fixture 1<") || !strings.Contains(string(p), `<div class="sbar"><i style="width:100%;background:#f07818">`) ||
		strings.Contains(stripTags(string(p)), "%") {
		t.Fatal("models card")
	}
}

// The story page has a pause control; a card PNG never does.
func TestPauseControl(t *testing.T) {
	r := report(t)
	deck, _ := Deck(r, Options{PNG: true})
	page := string(deck)
	if !strings.Contains(page, `<button type="button" id="pause" aria-pressed="false" aria-label="Pause">`) ||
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
		"At least 306,825,216 tokens, as their own logs counted them.", "\u2265 306,825,216 tokens \u2248 Apollo 11 flight software \u00d7 205", "One small prompt for you, one giant leap for your agents."},
		Vars: map[string]any{"compare_eq": wrapped.Equation{Left: "\u2265 306,825,216 tokens", Sign: "\u2248", Right: "Apollo 11 flight software \u00d7 205"}, "stack_line": wrapped.StackLine(306825216), "bound_note": "At least, from your local records. Cursor doesn't keep token counts on this computer.",
			"rows": []map[string]any{{"agent": "codex", "line": "306,511,690 tokens"}, {"agent": "cursor", "untracked": true, "line": "not tracked locally"}}}}}}
	p, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	page := string(p)
	for _, want := range []string{`<div class="atl">at least</div>`, `<span class="o">307 million</span>`, "At least, from your local records. Cursor doesn&#39;t keep token counts on this computer.",
		`<span class="ut">not tracked locally</span>`, `<span class="l">≥ 306,825,216 tokens</span> <span class="sg">≈</span> <span class="r">Apollo 11 flight software × 205</span>`, "Printed out, that&#39;s a stack about 12 giraffes tall.", `<div class="tg">One small prompt for you, one giant leap for your agents.</div>`, "<b>306,511,690</b> tokens"} {
		if !strings.Contains(page, want) {
			t.Errorf("lower-bound card lacks %q", want)
		}
	}
	if strings.Contains(page, "not tracked locally</span> tokens") {
		t.Error("untracked row shows a token unit")
	}
}

func TestOpeningSaysLocal(t *testing.T) {
	if p, _ := Card(report(t), 1); !strings.Contains(string(p), "Counted from your local agent history.") {
		t.Fatal("opening lacks the local-records line")
	}
}

// Share to X embeds the persona PNG for the share sheet or the clipboard,
// with a toast for the result; without a PNG it stays text-only.
func TestShareWithImage(t *testing.T) {
	r := report(t)
	png := []byte("\x89PNG fixture")
	deck, _ := Deck(r, Options{PNG: true, SharePNG: png})
	page := string(deck)
	for _, want := range []string{`data-png="data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"`, `<div id="toast" class="toast" role="status"`,
		"navigator.canShare({files:[file]})", "err.name===&#39;AbortError&#39;", "new ClipboardItem({&#39;image/png&#39;:Promise.resolve(blob)})",
		"Image copied: paste it into your post (Cmd+V)", "Image saved: attach it to your post", "a.download=&#39;agents-wrapped.png&#39;"} {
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

// Achievement tiles carry their tier; only the story page animates the
// Legendary sheen, and reduced motion turns it off.
func TestBadgeTierCSS(t *testing.T) {
	css, _ := assets.ReadFile("assets/style.css")
	s := string(css)
	for _, want := range []string{".c5 .t-legendary:after{", ".story .c5 .t-legendary:after{animation:shimmer", ".c5 .t-epic{", ".c5 .t-common{",
		"@media (prefers-reduced-motion:reduce){.story .c5 .t-legendary:after{animation:none}}"} {
		if !strings.Contains(s, want) {
			t.Errorf("style.css lacks %q", want)
		}
	}
	if regexp.MustCompile(`(?m)^\.c5 \.t-legendary:after\{[^}]*animation`).MatchString(s) {
		t.Fatal("the PNG card animates the sheen")
	}
	r := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Conductor", "x"},
		Vars: map[string]any{"persona": "conductor", "badges": []wrapped.Badge{{ID: "heavy_lifter", Name: "Heavy Lifter", Perk: "p", Tier: wrapped.Legendary},
			{ID: "early_bird", Name: "Early Bird", Perk: "p", Tier: wrapped.Epic}, {ID: "marathoner", Name: "Marathoner", Perk: "p", Tier: wrapped.Common}}}}}}
	p, _ := Card(r, 1)
	for _, want := range []string{`class="a a-heavy_lifter t-legendary"><div class="tier">legendary</div>`, `t-epic"><div class="tier">epic</div>`, `t-common"><div class="tier">common</div>`} {
		if !strings.Contains(string(p), want) {
			t.Errorf("persona card lacks %q", want)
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
		`<div class="ends"><span>Night</span><span>Day</span></div>`, `<div class="ends"><span>Solo</span><span>Team</span></div>`,
		`<div class="ends"><span>Brief</span><span>Chatty</span></div>`} {
		if !strings.Contains(page, want) {
			t.Errorf("persona card lacks %q", want)
		}
	}
	if strings.Count(page, `<span class="tick"></span>`) != 3 || strings.Count(page, `class="mk"`) != 3 {
		t.Fatal("ticks or markers")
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
	allowed := regexp.MustCompile(`(?s)<div class="label">.*?</div>|<div class="n">.*?</div>|<div class="big[^"]*">.*?</div>|<div class="bk eq[^"]*">.*?</div></div>|<div class="bk eq[^"]*">.*?</div>|<div class="stk">.*?</div>|<div class="panel">.*?</div>\s*</div>\s*</div>\s*</div>|<div class="note">.*?</div>|<div class="top">.*?</div></div>`)
	for _, id := range []string{"words", "tokens"} {
		p, _ := Card(r, pos(r, id))
		rest := stripTags(allowed.ReplaceAllString(string(p), ""))
		if regexp.MustCompile(`[0-9]`).MatchString(rest) {
			t.Errorf("%s card has digits outside the whitelist: %q", id, rest)
		}
	}
}
