package board

import (
	"strings"
	"testing"

	"fennec/internal/ingestion"
)

func TestSanitizeWatcherIcon(t *testing.T) {
	good := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
	  <!-- a clock -->
	  <circle cx="12" cy="12" r="8.5"/>
	  <g stroke-linecap="round"><path d="M12 7.5V12l3 2"/></g>
	</svg>`
	got, err := SanitizeWatcherIcon(good)
	if err != nil {
		t.Fatal(err)
	}
	want := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/></svg>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// Rebuilding is stable.
	if again, err := SanitizeWatcherIcon(got); err != nil || again != got {
		t.Fatalf("not stable: %v %s", err, again)
	}
	if got, err := SanitizeWatcherIcon("  "); got != "" || err != nil {
		t.Fatalf("empty: %q %v", got, err)
	}

	svg := func(body string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + body + `</svg>`
	}
	bad := map[string]string{
		"script":       svg(`<script>alert(1)</script><path d="M1 1h2"/>`),
		"onload":       `<svg viewBox="0 0 24 24" onload="x()"><path d="M1 1h2"/></svg>`,
		"href":         svg(`<use href="#a"/>`),
		"xlink":        svg(`<path xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="http://x/" d="M1 1h2"/>`),
		"image":        svg(`<image href="http://x/a.png"/>`),
		"style":        svg(`<path style="fill:red" d="M1 1h2"/>`),
		"fill":         svg(`<circle cx="12" cy="12" r="4" fill="#000"/>`),
		"colour":       svg(`<circle cx="12" cy="12" r="4" stroke="red"/>`),
		"text":         svg(`<text x="2" y="12">hi</text>`),
		"gradient":     svg(`<linearGradient id="g"/><path d="M1 1h2"/>`),
		"foreign":      svg(`<foreignObject><div/></foreignObject>`),
		"doctype":      `<!DOCTYPE svg [<!ENTITY x "y">]>` + svg(`<path d="M1 1h2"/>`),
		"url in d":     svg(`<path d="url(#x)"/>`),
		"grid":         `<svg viewBox="0 0 16 16"><path d="M1 1h2"/></svg>`,
		"no shapes":    svg(``),
		"not svg":      `<html><path d="M1 1h2"/></html>`,
		"two roots":    svg(`<path d="M1 1h2"/>`) + svg(`<path d="M1 1h2"/>`),
		"off grid":     svg(`<circle cx="12" cy="12" r="900"/>`),
		"stray text":   svg(`hello<path d="M1 1h2"/>`),
		"too big":      svg(strings.Repeat(`<path d="M1 1h2"/>`, 300)),
		"many shapes":  svg(strings.Repeat(`<path d="M1 1h2"/>`, 30)),
		"broken":       `<svg viewBox="0 0 24 24"><path d="M1 1h2">`,
		"attr in rect": svg(`<rect x="1" y="1" width="4" height="4" class="a"/>`),
	}
	for name, icon := range bad {
		if got, err := SanitizeWatcherIcon(icon); err == nil {
			t.Errorf("%s: accepted as %s", name, got)
		}
	}
}

// A stored icon that no longer passes is dropped, not kept.
func TestNormalizeDropsBadIcon(t *testing.T) {
	w := Watcher{Name: "x", Title: "X", Icon: `<svg viewBox="0 0 24 24"><script/></svg>`,
		Watch: WatchSource{Kind: "timer"}, Every: Span(3600e9), Retire: RetireRule{After: Span(86400e9)}}
	_ = w.Normalize()
	if w.Icon != "" {
		t.Fatalf("kept %s", w.Icon)
	}
}

// FEN-445: a drawing stored under the old stroke (2.25) is listed in
// today's style.
func TestFacesRestyleStoredIcons(t *testing.T) {
	old := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10.5"/></svg>`
	f := WatcherFile{Watchers: []Watcher{{Name: "ci", What: "CI", Icon: old}}}
	l := IngestionList{Ingestions: []ingestion.Status{{Name: "ci"}}}.WithFaces(f)
	if got := l.Faces["ci"].Icon; !strings.Contains(got, `stroke-width="`+WatcherIconStroke+`"`) || strings.Contains(got, "2.25") {
		t.Fatalf("not restyled: %s", got)
	}
}
