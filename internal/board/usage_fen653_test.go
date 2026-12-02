package board

import (
	"strings"
	"testing"
	"time"
)

// FEN-653: Cursor's report as Magpie gives it on 2026-12-03: the Cursor
// Models pool nearly full, Other Models spent, a Grok Bot allowance, money
// credits and the Total.
const cursorReport = `{"data":[{"provider":"cursor","name":"Cursor","kind":"subscription","plan":"Team","user":"a@example.com","windows":[
 {"name":"Cursor Models","used":7.84,"remaining":92.16,"resetsAt":"2026-12-07T22:12:21Z"},
 {"name":"Other Models","used":100,"remaining":0,"resetsAt":"2026-12-07T22:12:21Z"},
 {"name":"Grok Bot","used":0.15,"remaining":99.85,"resetsAt":"2026-12-09T01:49:03.832Z"},
 {"name":"Free usage","used":0,"remaining":100,"display":"+$262.29 on us","text":true},
 {"name":"Free credit","used":39.37,"remaining":60.63,"display":"$7,874.79 / $20,000.00","limit":20000,"unit":"USD"},
 {"name":"Total","used":22.58,"remaining":77.42,"resetsAt":"2026-12-07T22:12:21Z"}]}]}`

// The cursor agent runs on Auto, which draws on Cursor Models only: Other
// Models (and Grok Bot) are kept but aside, so a spent Other Models pool
// doesn't make Cursor tight; the Total still counts.
func TestCursorPoolsTheAgentDoesNotUseAreAside(t *testing.T) {
	got, err := parseMagpieQuotas([]byte(cursorReport))
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	var shown []string
	for _, w := range got[0].Windows {
		mark := ""
		if w.Aside {
			mark = " (aside)"
		}
		shown = append(shown, w.Name+mark)
	}
	if want := "Cursor Models,Other Models (aside),Grok Bot (aside),Total"; strings.Join(shown, ",") != want {
		t.Fatalf("windows = %v, want %s", shown, want)
	}
	if w, ok := got[0].Tightest(); !ok || w.Name != "Total" || w.Left < 77 || w.Left > 78 {
		t.Fatalf("tightest = %+v %v", w, ok)
	}
	brief := UsageBrief(Usage{Providers: got}, time.UTC, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if strings.Contains(brief, "Other Models") || !strings.Contains(brief, "Total 77% left") {
		t.Fatalf("brief = %q", brief)
	}
	// Another provider's window of the same name is not aside.
	other, _ := parseMagpieQuotas([]byte(`{"data":[{"provider":"devin","windows":[{"name":"Other Models","used":100}]}]}`))
	if other[0].Windows[0].Aside {
		t.Fatalf("devin = %+v", other[0].Windows)
	}
	// An account with only aside windows has nothing that limits it.
	if _, ok := (ProviderUsage{Windows: []UsageWindow{{Name: "Other Models", Aside: true}}}).Tightest(); ok {
		t.Fatal("aside-only account has a tightest window")
	}
}

// Z.ai's GLM plan reports resets of its week and its five hours (Magpie
// byWindow, read only): the counts are kept, with no credit to spend.
func TestZaiResetCountsWithoutACredit(t *testing.T) {
	for _, test := range []struct {
		resets, failure string
		known           bool
		weekly, five    int
	}{
		{`{"count":4,"byWindow":true,"weekly":4,"each":[{"window":"weekly"},{"window":"weekly"},{"window":"weekly"},{"window":"weekly"}]}`, "", true, 4, 0},
		{`{"count":3,"byWindow":true,"weekly":1,"fiveHour":2}`, "", true, 1, 2},
		{`{"count":4,"byWindow":true,"weekly":4}`, "key refused", false, 0, 0},
		{`{"count":0,"byWindow":true}`, "", false, 0, 0},
		{`{"count":2}`, "", false, 0, 0}, // not by window: which window is unknown
		{`null`, "", false, 0, 0},
	} {
		body := `{"data":[{"provider":"zai","kind":"plan","resets":` + test.resets + `,"error":"` + test.failure + `","windows":[{"name":"5 hours","used":0},{"name":"7 days","used":100}]}]}`
		rows, err := parseMagpieQuotas([]byte(body))
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: %v", body, err)
		}
		r := rows[0].Resets
		if (r != nil) != test.known || r != nil && (r.Count != test.weekly || r.FiveHour != test.five || r.Credit != "") {
			t.Fatalf("%s: %+v", test.resets, r)
		}
	}
}
