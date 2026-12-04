package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveNavArrowsStayOffExports(t *testing.T) {
	r := report(t)
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	html := string(deck)
	if !strings.Contains(html, `class="sarrow prev" aria-label="Previous"`) ||
		!strings.Contains(html, `class="sarrow next" aria-label="Next"`) {
		t.Fatal("story deck is missing prev/next arrows")
	}
	if !strings.Contains(html, `id="stage"><button type="button" class="sarrow prev"`) {
		t.Fatal("arrows must sit in the stage, outside the cards")
	}
	if !strings.Contains(html, "e.stopPropagation();if(started)show(at+1)") ||
		!strings.Contains(html, "e.stopPropagation();if(started)show(at-1)") {
		t.Fatal("arrow clicks must stopPropagation and call show")
	}
	if !strings.Contains(html, "classList.toggle('sarrows',w>=700&&w-1080*s>=144)") {
		t.Fatal("arrows must hide when the window is narrow or the card leaves no side room")
	}
	for n := 1; n <= Cards(r); n++ {
		page, err := Card(r, n)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(page), `aria-label="Previous"`) ||
			strings.Contains(string(page), `aria-label="Next"`) ||
			strings.Contains(string(page), `class="sarrow`) {
			t.Fatalf("export card %d has live nav arrows", n)
		}
	}
	cover, err := StartCard(r, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cover), `class="sarrow`) {
		t.Fatal("cover export has live nav arrows")
	}
}

// Clicking Next on a wide live page advances exactly one card. Export pages
// have no arrow buttons in the DOM.
func TestLiveNavArrowClickAdvancesOneCard(t *testing.T) {
	chrome := chromeForTest(t)
	if path := chromeOnPath(os.Getenv("HOME"), "google-chrome"); path != "" {
		chrome = path
	}
	r := report(t)
	if Cards(r) < 3 {
		t.Fatalf("need several cards, got %d", Cards(r))
	}
	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "story.html")
	if err := os.WriteFile(deckPath, deck, 0600); err != nil {
		t.Fatal(err)
	}
	export, err := Card(r, 1)
	if err != nil {
		t.Fatal(err)
	}
	exportPath := filepath.Join(dir, "export.html")
	if err := os.WriteFile(exportPath, export, 0600); err != nil {
		t.Fatal(err)
	}

	b, err := startChrome(chrome)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	_ = b.setDeadline(2 * time.Minute)

	if err := b.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": 1400, "height": 900, "deviceScaleFactor": 1, "mobile": false,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.navigateFile(deckPath); err != nil {
		t.Fatal(err)
	}
	if err := b.call("Runtime.evaluate", map[string]any{
		"expression": captureReadyJS, "awaitPromise": true,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	probe := `(()=>{
	  const on=()=>{const c=document.querySelector('.stage .card.on');return c?c.id:'';};
	  const btn=document.querySelector('.sarrow.next');
	  const prev=document.querySelector('.sarrow.prev');
	  const style=btn?getComputedStyle(btn).display:'missing';
	  const start=document.getElementById('go');
	  if(start)start.click();
	  const before=on();
	  const ev=new MouseEvent('click',{bubbles:true,cancelable:true,view:window});
	  btn.dispatchEvent(ev);
	  const after=on();
	  return JSON.stringify({
	    before:before, after:after,
	    display:style, arrows:document.body.classList.contains('sarrows'),
	    prevDisabled:prev&&prev.disabled, nextDisabled:btn&&btn.disabled,
	    count:document.querySelectorAll('.stage .card').length
	  });
	})()`
	got := evalString(t, b, probe)
	t.Log(got)
	if !strings.Contains(got, `"arrows":true`) {
		t.Fatalf("arrows not shown on a wide live page: %s", got)
	}
	// Fixture cards are 1-based ids card-1, card-2, ...
	if !strings.Contains(got, `"before":"card-1"`) || !strings.Contains(got, `"after":"card-2"`) {
		t.Fatalf("Next did not advance exactly one card: %s", got)
	}
	if strings.Contains(got, `"after":"card-3"`) {
		t.Fatalf("Next double-advanced: %s", got)
	}

	if err := b.navigateFile(exportPath); err != nil {
		t.Fatal(err)
	}
	exportProbe := evalString(t, b, `String(document.querySelectorAll('.sarrow, [aria-label="Previous"], [aria-label="Next"]').length)`)
	if exportProbe != "0" {
		t.Fatalf("export DOM has %s nav arrows", exportProbe)
	}
}
