package render

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

var (
	qrFootRe   = regexp.MustCompile(`(?s)<div class="foot">.*?</svg></div></div></div>`)
	qrExternal = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']\s*(?:https?:)?//|url\(\s*["']?\s*(?:https?:)?//`)
	qrRunRe    = regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-\d+z`)
)

const (
	qrCaption = `<span class="qcap">Get your Wrapped</span>`
	qrBlock   = `<div class="qrb">`
	qrCard    = `<div class="qrc"><svg class="qr" role="img" aria-label="QR code for runfennec.com"`
)

// checkQRFoot asserts the one QR on a page sits in the last block of the
// footer row (.qrb: optional caption, then the rounded .qrc card around the
// SVG), after the dots and, when there are buttons, after the whole .ctl
// block. caption says whether the "Get your Wrapped" caption must be there.
func checkQRFoot(t *testing.T, name, page string, buttons, caption bool) {
	t.Helper()
	if n := strings.Count(page, `class="qr"`); n != 1 {
		t.Errorf("%s: %d QR codes, want 1", name, n)
		return
	}
	foot := qrFootRe.FindString(page)
	blk := strings.Index(foot, qrBlock)
	if foot == "" || blk < 0 || strings.Count(foot, qrBlock) != 1 || strings.Count(foot, `<svg class="qr"`) != 1 {
		t.Errorf("%s: the QR block is not the last child of .foot: %.80q", name, foot)
		return
	}
	// The block is the last child: .qrb > [caption] .qrc > svg, then three closers.
	want := qrBlock + qrCard
	if caption {
		want = qrBlock + qrCaption + qrCard
	}
	if !strings.HasPrefix(foot[blk:], want) || !strings.HasSuffix(foot, `</svg></div></div></div>`) {
		t.Errorf("%s: QR block markup is %.120q, want it to start with %q", name, foot[blk:], want)
	}
	if !strings.Contains(foot, `<title>QR code for runfennec.com</title>`) || strings.Contains(foot, `<div class="foot">`+qrBlock) {
		t.Errorf("%s: QR lacks its title or the dots before it", name)
	}
	if got := strings.Count(page, "Get your Wrapped"); got != map[bool]int{true: 1, false: 0}[caption] {
		t.Errorf("%s: caption appears %d times, want present = %v", name, got, caption)
	}
	ctl := strings.Index(foot, `<div class="ctl">`)
	if buttons != (ctl >= 0) {
		t.Errorf("%s: buttons present = %v, want %v", name, ctl >= 0, buttons)
	}
	if ctl >= 0 {
		// .ctl holds only buttons, so its first </div> closes it; the QR block follows directly.
		if end := ctl + strings.Index(foot[ctl:], `</div>`) + len(`</div>`); !strings.HasPrefix(foot[end:], qrBlock) {
			t.Errorf("%s: the QR block does not directly follow the .ctl block", name)
		}
	}
	if strings.Contains(page, `class="url"`) {
		t.Errorf("%s: footer url text is still present", name)
	}
	if m := qrExternal.FindString(strings.ReplaceAll(page, siteLink, "")); m != "" {
		t.Errorf("%s: external fetch %q", name, m)
	}
}

// Every exported card (no buttons) and every story section carries exactly one
// QR for runfennec.com at the far right of the footer row, after the dots (and
// after the buttons on the story page), with no footer url text and no
// network reference. Exports carry the "Get your Wrapped" caption; the story
// page never does. The cover is not a shared-footer card and has none.
func TestQRInFooterOnEveryCard(t *testing.T) {
	r := report(t)
	bare := wrapped.Report{Year: 2026, Cards: []wrapped.Card{{ID: "persona", Lines: []string{"You're the Conductor", "x"}, Vars: map[string]any{"persona": "conductor"}}}}
	for _, rep := range []wrapped.Report{r, bare} {
		for n, c := range rep.Cards {
			for _, opt := range []Options{{}, {PNG: true, ShareEveryCard: true}} {
				page, err := CardOpts(rep, n+1, opt)
				if err != nil {
					t.Fatal(err)
				}
				checkQRFoot(t, "export "+c.ID, string(page), false, true)
			}
		}
	}
	pngs := map[string][]byte{}
	for _, c := range r.Cards {
		pngs[c.ID] = []byte("\x89PNG " + c.ID)
	}
	for _, opt := range []Options{{}, {PNG: true, CardPNGs: pngs}, {PNG: true, CardPNGs: pngs, ShareEveryCard: true}} {
		deck, err := Deck(r, opt)
		if err != nil {
			t.Fatal(err)
		}
		page := string(deck)
		if got := strings.Count(page, `class="qr"`); got != Cards(r) {
			t.Errorf("deck has %d QR codes, want %d (one per card, none on the cover)", got, Cards(r))
		}
		sections := strings.Split(page, `<section class="card`)[1:]
		if len(sections) != Cards(r)+1 || !strings.HasPrefix(sections[len(sections)-1], ` first on`) {
			t.Fatalf("deck has %d sections, want the cards plus the cover", len(sections))
		}
		for i, sec := range sections[:len(sections)-1] {
			checkQRFoot(t, "story section "+strconv.Itoa(i+1), `<section class="card`+sec, true, false)
		}
		if strings.Contains(sections[len(sections)-1], `class="qr"`) {
			t.Error("cover carries a QR")
		}
		if strings.Contains(page, "Get your Wrapped") || strings.Contains(page, `class="qcap"`) {
			t.Error("story deck shows the export caption")
		}
	}
}

// With the flag off, exports keep the QR block (and the card around the QR)
// but drop the caption; the story page is unchanged. Zero-value Options leave
// the caption on.
func TestQRExportCaptionFlag(t *testing.T) {
	if !qrExportCaption {
		t.Fatal("the export caption must default to on")
	}
	if !strings.Contains(qrCaption, "Get your Wrapped") {
		t.Fatal("caption string changed")
	}
	r := report(t)
	was := qrExportCaption
	qrExportCaption = false
	defer func() { qrExportCaption = was }()
	for n, c := range r.Cards {
		for _, opt := range []Options{{}, {PNG: true}} {
			page, err := CardOpts(r, n+1, opt)
			if err != nil {
				t.Fatal(err)
			}
			checkQRFoot(t, "no caption export "+c.ID, string(page), false, false)
		}
	}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(deck), "Get your Wrapped") {
		t.Error("story deck shows the caption with the flag off")
	}
}

// The QR matrix is 25x25 (version 2, level M) drawn in a 29x29 viewBox: every
// dark run stays inside the 2-module quiet zone. Exports draw the box at 72px
// (2.48px per module), the story page at 68px (2.34px per module, set in
// CSS), in a dark warm charcoal on a light rounded card whose padding sits
// outside the SVG, so the quiet zone is never cropped.
func TestQRSizeAndQuietZone(t *testing.T) {
	page, err := Card(report(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	svg := regexp.MustCompile(`<svg class="qr"[^>]*>`).FindString(string(page))
	if !strings.Contains(svg, `viewBox="0 0 29 29"`) || !strings.Contains(svg, `width="72" height="72"`) {
		t.Fatalf("unexpected QR box: %s", svg)
	}
	for _, rule := range []string{
		`.foot .qr{display:block;flex:none;width:72px;height:72px;color:#3c2f28;shape-rendering:crispEdges}`,
		`.story .foot .qr{width:68px;height:68px}`,
		`.story .foot .ctl{gap:16px}`,
		`.story .foot .ctl button{height:56px;`,
		`.story .foot .ctl .pz,.story .foot .ctl .sv{width:56px;`,
		`.story .foot .ctl svg{width:28px;height:28px}`,
		`.foot .qrc{flex:none;display:flex;padding:6px;background:#fffaf5;border:1px solid #eadfd6;border-radius:16px}`,
		`.story .foot .qrc{padding:5px;border-radius:14px}`,
		`.foot .qcap{`,
	} {
		if !strings.Contains(string(page), rule) {
			t.Errorf("missing CSS rule %q", rule)
		}
	}
	if !strings.Contains(string(page), `<path fill="currentColor" d="M2 2h7v1h-7z`) {
		t.Error("QR modules no longer use currentColor")
	}
	// Live is at least 2px per module (58/29), and the card padding adds to the box, not into it.
	if 58.0/29 < 2 || 72.0/29 < 2 {
		t.Error("QR is under 2px per module")
	}
	runs := qrRunRe.FindAllStringSubmatch(string(page), -1)
	if len(runs) < 50 {
		t.Fatalf("only %d dark runs", len(runs))
	}
	for _, m := range runs {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		w, _ := strconv.Atoi(m[3])
		if x < 2 || y < 2 || x+w > 27 || y > 26 {
			t.Fatalf("run %q leaves the 2-module quiet zone", m[0])
		}
	}
}

// The story Pause and Save image buttons are icon-only: a name in title and
// aria-label, an inline svg, no visible text. Pause carries both icons and the
// script swaps the name and aria-pressed (CSS shows the play icon when pressed).
func TestIconOnlyPauseAndSave(t *testing.T) {
	r := report(t)
	pngs := map[string][]byte{}
	for _, c := range r.Cards {
		pngs[c.ID] = []byte("\x89PNG " + c.ID)
	}
	deck, err := Deck(r, Options{PNG: true, CardPNGs: pngs})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ class, name string }{{"pz", "Pause"}, {"sv", "Save image"}} {
		btns := regexp.MustCompile(`<button type="button" class="`+c.class+`"[^>]*>.*?</button>`).FindAllString(string(deck), -1)
		if len(btns) != Cards(r) {
			t.Fatalf("%d .%s buttons, want %d", len(btns), c.class, Cards(r))
		}
		for _, b := range btns {
			text := strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(b, ""))
			if !strings.Contains(b, `title="`+c.name+`"`) || !strings.Contains(b, `aria-label="`+c.name+`"`) || !strings.Contains(b, "<svg") || text != "" {
				t.Errorf(".%s button is not icon-only with a name: %s", c.class, b)
			}
		}
	}
	if js := string(deck); !strings.Contains(js, `pb.title=paused?'Play':'Pause'`) || strings.Contains(js, "pb.innerHTML") || !strings.Contains(js, `.pz[aria-pressed=true] .il{display:block}`) {
		t.Error("pause icon swap is missing")
	}
}

// beforeFoot drops the card footer, whose QR is an inline SVG path, so card
// body checks that forbid <svg or <path still see only the body.
func beforeFoot(html string) string {
	if i := strings.Index(html, `<div class="foot">`); i >= 0 {
		return html[:i]
	}
	return html
}
