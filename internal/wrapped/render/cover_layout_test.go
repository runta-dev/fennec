package render

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// coverProbe runs inside the deck: it measures the cover collapsed, opens
// Details, measures again and writes the numbers to the document title.
const coverProbe = `<script>setTimeout(function(){
function m(){var q=function(s){return document.querySelector(s).getBoundingClientRect();};
var f=q('#start .first'),g=q('#go'),n=q('#start .cnote'),h=q('#start .foot .sh'),s=q('#start .ss');
return {fy:f.top,fb:f.bottom,fw:f.width,gt:g.top,gb:g.bottom,gl:g.left,gr:g.right,nt:n.top,nb:n.bottom,ht:h.top,hb:h.bottom,sb:s.bottom};}
var r={closed:m()};
document.querySelector('.srcd').open=true;
setTimeout(function(){r.open=m();r.cls=document.getElementById('start').className;document.title='RES'+JSON.stringify(r);},300);
},600);</script>`

type coverBox struct {
	FY, FB, FW, GT, GB, GL, GR, NT, NB, HT, HB, SB float64
}

// TestCoverFitsClosedAndWithDetailsOpen measures the real cover in Chrome:
// the Unwrap button is full width right under the headline, the privacy and
// summary lines follow it, the hint is last, and nothing leaves the 1080x1920
// frame whether Details is closed or open.
func TestCoverFitsClosedAndWithDetailsOpen(t *testing.T) {
	chrome := FindChrome(os.Getenv("HOME"), "")
	if chrome == "" {
		t.Skip("no local Chrome for layout assertion")
	}
	page, err := Deck(report(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "cover.html")
	doc := strings.Replace(string(page), "</body>", coverProbe+"</body>", 1)
	if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	args := []string{"--headless=new", "--disable-gpu", "--no-first-run", "--disable-extensions", "--disable-background-networking",
		"--hide-scrollbars", "--mute-audio", "--user-data-dir=" + t.TempDir(), "--host-resolver-rules=MAP * ~NOTFOUND",
		"--force-device-scale-factor=1", "--window-size=1080,1920", "--virtual-time-budget=4000", "--dump-dom"}
	if os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	out, err := exec.CommandContext(ctx, chrome, append(args, "file://"+file)...).Output()
	if err != nil {
		t.Skipf("chrome could not dump the page: %v", err)
	}
	m := regexp.MustCompile(`<title>RES(\{.*?\})</title>`).FindSubmatch(out)
	if m == nil {
		t.Skip("chrome did not run the layout probe")
	}
	var res struct {
		Closed, Open coverBox
		Cls          string `json:"cls"`
	}
	raw := strings.NewReplacer(`"fy"`, `"FY"`, `"fb"`, `"FB"`, `"fw"`, `"FW"`, `"gt"`, `"GT"`, `"gb"`, `"GB"`, `"gl"`, `"GL"`, `"gr"`, `"GR"`,
		`"nt"`, `"NT"`, `"nb"`, `"NB"`, `"ht"`, `"HT"`, `"hb"`, `"HB"`, `"sb"`, `"SB"`).Replace(string(m[1]))
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("probe %s: %v", raw, err)
	}
	if !strings.Contains(res.Cls, "cv-open") {
		t.Errorf("opening Details did not mark the cover: %q", res.Cls)
	}
	for label, b := range map[string]coverBox{"closed": res.Closed, "open": res.Open} {
		// The deck scales its 1080x1920 frame to the window: measure in frame pixels.
		k := 1080 / b.FW
		b = coverBox{b.FY * k, b.FB * k, b.FW * k, b.GT * k, b.GB * k, b.GL * k, b.GR * k, b.NT * k, b.NB * k, b.HT * k, b.HB * k, b.SB * k}
		if b.FW < 1079 || b.FB-b.FY < 1919 {
			t.Fatalf("%s: frame %+v", label, b)
		}
		if b.GR-b.GL < 880 {
			t.Errorf("%s: button is %.0fpx wide, want full width", label, b.GR-b.GL)
		}
		if b.GT < b.SB-1 || b.GT-b.SB > 80 {
			t.Errorf("%s: button is not right under the headline (headline bottom %.0f, button top %.0f)", label, b.SB, b.GT)
		}
		if b.NT < b.GB-1 {
			t.Errorf("%s: privacy block overlaps the button (%.0f < %.0f)", label, b.NT, b.GB)
		}
		if b.NB > b.HT+1 {
			t.Errorf("%s: privacy block runs into the hint (%.0f > %.0f)", label, b.NB, b.HT)
		}
		if b.HB > b.FB-8 || b.NB > b.FB {
			t.Errorf("%s: content leaves the 1920px frame: %+v", label, b)
		}
	}
}
