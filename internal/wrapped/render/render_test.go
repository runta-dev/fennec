package render

import (
	"errors"
	"html"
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
	page, err := Deck(report(t), Options{PNG: true, Music: true})
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if network.MatchString(html) {
		t.Fatalf("network reference: %q", network.FindString(html))
	}
	// The X post URL appears once, inside the Share click handler, never as an attribute.
	if strings.Count(html, "https://") != 1 || !strings.Contains(html, "share.addEventListener('click'") ||
		!regexp.MustCompile(`share\.addEventListener\('click',function\(e\)\{e\.stopPropagation\(\);[^{}]*window\.open\('https://x\.com/intent/post\?text=`).MatchString(html) {
		t.Fatal("share intent must be behind the click handler only")
	}
	for _, want := range []string{`class="bars"`, `class="seg"`, "ArrowRight", "ArrowLeft", "touchstart", "touchend", "prefers-reduced-motion",
		`<audio id="music" loop preload="none" src="music.mp3">`, "fenWrappedMuted", `id="go"`, `href="card-5.png" download`, "Share to X", "attach the image you saved"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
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
	if section == "" || regexp.MustCompile(`[0-9]`).MatchString(visible) || !strings.Contains(visible, "Your agents had a lot to say about you.") {
		t.Fatalf("card 1 text %q", visible)
	}
	for n := 2; n <= 5; n++ {
		p, err := Card(report(t), n)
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
	p, _ = Card(r, 5)
	if !strings.Contains(string(p), "data:image/webp;base64,") || !strings.Contains(string(p), "Your crew agrees.") || !strings.Contains(string(p), "agents in your crew") {
		t.Fatal("persona card")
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
		!strings.Contains(html, `data-agent="pi" hidden`) || !strings.Contains(html, "How to ask your") || !strings.Contains(html, "The Studio Head") {
		t.Fatal("pasted row or prompt missing")
	}
	if p, _ := Card(r, 3); !strings.Contains(string(p), "Keeps the whole studio humming.") {
		t.Fatal("PNG card lacks the pasted line")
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
	cases := []string{"Keeps the whole studio humming.", "", "two\nlines", strings.Repeat("a", 121), strings.Repeat("a", 120), "Top 1", "Top \u0661"}
	for _, c := range cases {
		script := string(fn) + "\nprocess.stdout.write(check(" + strconv.Quote(c) + ")?'bad':'ok')"
		out, err := exec.Command(node, "-e", script).Output()
		if err != nil {
			t.Fatal(err)
		}
		if goOK := wrapped.ValidateLine(c) == nil; goOK != (string(out) == "ok") {
			t.Errorf("%q: go %v, browser %s", c, goOK, out)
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
	for _, want := range []string{`id="card-2"><div class="wrap">`, `<b>02</b> / Your tokens`, `<b>03</b> / Your words`, `<b>06</b> / Your persona`,
		`href="card-6.png"`, ">903 million<", "902,500,000 tokens, as their own logs counted them.", "from the Claude logs on this computer."} {
		if !strings.Contains(html, want) {
			t.Errorf("deck lacks %q", want)
		}
	}
	if strings.Count(html, `class="seg"`) != 6 || Cards(r) != 6 {
		t.Fatalf("segments %d", strings.Count(html, `class="seg"`))
	}
	if p, _ := Card(r, 2); !strings.Contains(string(p), "Your tokens") || strings.Contains(string(p), "Your words") {
		t.Fatal("card 2 is not the tokens card")
	}
	if p, _ := Card(r, 1); regexp.MustCompile(`[0-9]`).MatchString(stripTags(string(p))) {
		t.Fatal("card 1 shows a number")
	}
	if _, err := Card(r, 7); err == nil {
		t.Fatal("card 7 rendered")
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
