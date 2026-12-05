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
	qrCaption = `<span class="qcap">Get your Year with Agents</span>`
	qrBlock   = `<div class="qrb">`
	qrCard    = `<div class="qrc"><svg class="qr" role="img" aria-label="QR code for runfennec.com/year"`
)

// checkQRFoot asserts the one QR on a page sits in the last block of the
// footer row (.qrb: optional caption, then the rounded .qrc card around the
// SVG), after the dots and, when there are buttons, after the whole .ctl
// block. caption says whether the "Get your Year with Agents" caption must be there.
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
	if !strings.Contains(foot, `<title>QR code for runfennec.com/year</title>`) || strings.Contains(foot, `<div class="foot">`+qrBlock) {
		t.Errorf("%s: QR lacks its title or the dots before it", name)
	}
	if got := strings.Count(page, "Get your Year with Agents"); got != map[bool]int{true: 1, false: 0}[caption] {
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
// QR for runfennec.com/year at the far right of the footer row, after the dots (and
// after the buttons on the story page), with no footer url text and no
// network reference. Exports carry the "Get your Year with Agents" caption; the story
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
		if strings.Contains(page, "Get your Year with Agents") || strings.Contains(page, `class="qcap"`) {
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
	if !strings.Contains(qrCaption, "Get your Year with Agents") {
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
	if strings.Contains(string(deck), "Get your Year with Agents") {
		t.Error("story deck shows the caption with the flag off")
	}
}

// The QR matrix is 25x25 (version 2, level M) drawn in a 33x33 viewBox: every
// dark run stays inside the 4-module quiet zone. Live and exports draw the
// box at 99px (3px per module, the nearest integer multiple to 96), in
// near-black (#111) on pure white, with crispEdges / pixelated rendering.
func TestQRSizeAndQuietZone(t *testing.T) {
	page, err := Card(report(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	svg := regexp.MustCompile(`<svg class="qr"[^>]*>`).FindString(string(page))
	if !strings.Contains(svg, `viewBox="0 0 33 33"`) || !strings.Contains(svg, `width="99" height="99"`) {
		t.Fatalf("unexpected QR box: %s", svg)
	}
	for _, rule := range []string{
		`.foot .qr{display:block;flex:none;width:99px;height:99px;color:#111;background:#fff;shape-rendering:crispEdges;image-rendering:pixelated;image-rendering:crisp-edges}`,
		`.story .foot .qr{width:99px;height:99px}`,
		`.story .foot .ctl{gap:20px}`,
		`.story .foot .ctl button{height:64px;`,
		`.story .foot .ctl .pz,.story .foot .ctl .sv{width:64px;`,
		`.story .foot .ctl svg{width:32px;height:32px}`,
		`.foot .qrc{flex:none;display:flex;padding:0;background:#fff;border:0;border-radius:0}`,
		`.story .foot .qrc{padding:0;border-radius:0}`,
		`.foot .qcap{`,
	} {
		if !strings.Contains(string(page), rule) {
			t.Errorf("missing CSS rule %q", rule)
		}
	}
	if !strings.Contains(string(page), `<path fill="currentColor" d="M4 4h7v1h-7z`) {
		t.Error("QR modules no longer use currentColor")
	}
	if 99%33 != 0 || 99/33 < 3 {
		t.Error("QR is not an integer >=3 px per module")
	}
	runs := qrRunRe.FindAllStringSubmatch(string(page), -1)
	if len(runs) < 50 {
		t.Fatalf("only %d dark runs", len(runs))
	}
	for _, m := range runs {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		w, _ := strconv.Atoi(m[3])
		if x < 4 || y < 4 || x+w > 29 || y > 28 {
			t.Fatalf("run %q leaves the 4-module quiet zone", m[0])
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

// qrURL is what the footer QR encodes: the Your Year with Agents page
// (version 2, level M, 25x25 matrix).
const qrURL = "https://runfennec.com/year"

// The footer QR decodes to qrURL: format bits, unmasked byte-mode payload and
// Reed-Solomon codewords are all checked against the committed SVG path.
func TestQREncodesSiteURL(t *testing.T) {
	page, err := Card(report(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	const n, quiet = 25, 4
	var m [n][n]bool
	for _, r := range qrRunRe.FindAllStringSubmatch(beforeQRTitleEnd(string(page)), -1) {
		x, _ := strconv.Atoi(r[1])
		y, _ := strconv.Atoi(r[2])
		w, _ := strconv.Atoi(r[3])
		for i := 0; i < w; i++ {
			m[y-quiet][x-quiet+i] = true
		}
	}
	bit := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	// Format bits around the top-left finder, bit 0 first.
	format := 0
	for i := 0; i < 15; i++ {
		r, c := 8, i
		switch {
		case i < 6:
			r, c = i, 8
		case i < 8:
			r, c = i+1, 8
		case i == 8:
			r, c = 8, 7
		default:
			r, c = 8, 14-i
		}
		format |= bit(m[r][c]) << i
	}
	format ^= 0x5412
	if rem := qrBCH(format >> 10); rem != format&0x3ff {
		t.Fatalf("format bits %015b fail their BCH check", format)
	}
	level, mask := format>>13, (format>>10)&7
	if level != 0 {
		t.Fatalf("error correction level bits %02b, want 00 (M)", level)
	}
	masks := []func(i, j int) bool{
		func(i, j int) bool { return (i+j)%2 == 0 }, func(i, j int) bool { return i%2 == 0 },
		func(i, j int) bool { return j%3 == 0 }, func(i, j int) bool { return (i+j)%3 == 0 },
		func(i, j int) bool { return (i/2+j/3)%2 == 0 }, func(i, j int) bool { return (i*j)%2+(i*j)%3 == 0 },
		func(i, j int) bool { return ((i*j)%2+(i*j)%3)%2 == 0 }, func(i, j int) bool { return ((i*j)%3+(i+j)%2)%2 == 0 },
	}
	// Function patterns of a version 2 symbol: finders with separators and
	// format areas, timing lines, the alignment pattern at (18,18).
	reserved := func(r, c int) bool {
		return (r < 9 && c < 9) || (r < 9 && c >= n-8) || (r >= n-8 && c < 9) || r == 6 || c == 6 ||
			(r >= 16 && r <= 20 && c >= 16 && c <= 20)
	}
	var bits []int
	up := true
	for c := n - 1; c > 0; c -= 2 {
		if c == 6 {
			c--
		}
		for k := 0; k < n; k++ {
			r := k
			if up {
				r = n - 1 - k
			}
			for _, cc := range []int{c, c - 1} {
				if !reserved(r, cc) {
					bits = append(bits, bit(m[r][cc] != masks[mask](r, cc)))
				}
			}
		}
		up = !up
	}
	const dataCW, ecCW = 28, 16
	cw := make([]byte, dataCW+ecCW)
	for i := range cw {
		for _, b := range bits[i*8 : i*8+8] {
			cw[i] = cw[i]<<1 | byte(b)
		}
	}
	if !qrSyndromesZero(cw, ecCW) {
		t.Fatal("Reed-Solomon check failed")
	}
	if cw[0]>>4 != 4 {
		t.Fatalf("mode %d, want byte mode", cw[0]>>4)
	}
	size := int(cw[0]&0xf)<<4 | int(cw[1]>>4)
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = cw[1+i]<<4 | cw[2+i]>>4
	}
	if string(payload) != qrURL {
		t.Fatalf("QR encodes %q, want %q", payload, qrURL)
	}
}

// beforeQRTitleEnd keeps the page from the QR title on, so qrRunRe reads the
// QR path and not another path earlier in the page.
func beforeQRTitleEnd(page string) string {
	i := strings.Index(page, `<title>QR code for runfennec.com/year</title>`)
	if i < 0 {
		return ""
	}
	page = page[i:]
	if j := strings.Index(page, `</svg>`); j >= 0 {
		page = page[:j]
	}
	return page
}

// qrBCH is the 10-bit BCH remainder of the 5 format data bits.
func qrBCH(data int) int {
	d := data << 10
	for i := 14; i >= 10; i-- {
		if d&(1<<i) != 0 {
			d ^= 0x537 << (i - 10)
		}
	}
	return d
}

// qrSyndromesZero reports whether cw is a codeword of the Reed-Solomon code
// with ec check bytes over GF(256), polynomial 0x11d.
func qrSyndromesZero(cw []byte, ec int) bool {
	var exp [512]byte
	var log [256]int
	x := 1
	for i := 0; i < 255; i++ {
		exp[i], log[x] = byte(x), i
		if x <<= 1; x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		exp[i] = exp[i-255]
	}
	for k := 0; k < ec; k++ {
		var s byte
		for _, c := range cw {
			if s != 0 {
				s = exp[log[s]+k]
			}
			s ^= c
		}
		if s != 0 {
			return false
		}
	}
	return true
}
