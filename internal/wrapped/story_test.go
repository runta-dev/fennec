package wrapped

import (
	"slices"
	"testing"
	"time"
)

// pacific is a fixed UTC-8 zone, so local hours and months differ from UTC.
var pacific = time.FixedZone("fixture", -8*3600)

func localMS(t *testing.T, text string) int64 {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", text, pacific)
	if err != nil {
		t.Fatal(err)
	}
	return at.UnixMilli()
}

func TestNightBoundary(t *testing.T) {
	for text, night := range map[string]bool{
		"2026-06-01 05:59": true, "2026-06-01 06:00": false, "2026-06-01 12:00": false,
		"2026-06-01 17:59": false, "2026-06-01 18:00": true, "2026-06-01 23:59": true, "2026-06-01 00:00": true,
	} {
		if got := isNight(localMS(t, text), pacific); got != night {
			t.Errorf("%s night=%v, want %v", text, got, night)
		}
	}
	// 02:00 UTC is 18:00 here: the local hour decides.
	if !isNight(time.Date(2026, 6, 2, 2, 0, 0, 0, time.UTC).UnixMilli(), pacific) {
		t.Fatal("UTC hour used")
	}
}

func TestTokenSpread(t *testing.T) {
	tok := func(text string, total, fresh int64) tokenEvent {
		return tokenEvent{localMS(t, text), Tokens{Input: fresh, CacheRead: total - fresh, Total: total}}
	}
	var all []taggedSession
	// Twelve sessions of 1..12 tokens each at noon, then one big night one.
	for i := int64(1); i <= 12; i++ {
		all = append(all, taggedSession{"codex", session{tokens: []tokenEvent{tok("2026-06-01 12:00", i, 0)}}})
	}
	all = append(all, taggedSession{"claude", session{tokens: []tokenEvent{tok("2026-06-30 17:59", 100, 10), tok("2026-06-30 18:00", 100, 10)}}})
	all = append(all, taggedSession{"claude", session{}}) // no tokens: not ranked
	sp := computeTokenSpread(all, pacific)
	w := sp.WithCache
	// 78 + 200 = 278; top 10 = 200 + 12..4 (72) = 272.
	if w.Total != 278 || w.Sessions != 13 || w.Top1Tokens != 200 || w.TopSessionAgent != "claude" || w.Top10Tokens != 272 ||
		w.Top1Percent != 71.9 || w.Top10Percent != 97.8 || w.Night != 100 || w.Day != 178 || w.NightPercent != 36 {
		t.Fatalf("with cache %+v", w)
	}
	if a := w.ByAgent["claude"]; a.Day != 100 || a.Night != 100 || a.NightPercent != 50 {
		t.Fatalf("by agent %+v", a)
	}
	// Without cache only fresh input and output count.
	wo := sp.WithoutCache
	if wo.Total != 20 || wo.Sessions != 1 || wo.Top1Tokens != 20 || wo.Top10Percent != 100 || wo.Night != 10 {
		t.Fatalf("without cache %+v", wo)
	}
	if !slices.Equal(sp.Agents, []string{"codex", "claude"}) {
		t.Fatalf("agents %v", sp.Agents)
	}
	if computeTokenSpread([]taggedSession{{"cursor", session{times: []int64{1}}}}, pacific) != nil {
		t.Fatal("spread without tokens")
	}
}

func TestMonthBuckets(t *testing.T) {
	// 2026-09-01 03:00 UTC is still August 31 here.
	edge := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC).UnixMilli()
	sep := localMS(t, "2026-09-10 10:00")
	oct := localMS(t, "2026-10-10 10:00")
	all := []taggedSession{
		{"codex", session{times: []int64{edge, sep}, userWords: []int{10, 30}, userTimes: []int64{edge, sep},
			tokens: []tokenEvent{{edge, Tokens{Total: 5}}, {sep, Tokens{Total: 7}}}}},
		{"cursor", session{times: []int64{sep}, userWords: []int{2, 4, 6}, userTimes: []int64{sep, sep, sep}}},
		{"cursor", session{times: []int64{sep}, userWords: []int{8}, userTimes: []int64{sep}}},
		{"codex", session{times: []int64{oct}, userWords: []int{40, 50}, userTimes: []int64{oct, oct}}},
		{"grok", session{times: []int64{oct}, userWords: []int{1}}}, // no message times: the session's start
	}
	models := &ModelStats{TopByMonth: map[string]string{"2026-09": "model-a"}}
	st := computeStory(all, models, pacific)
	aug, s9, o := st.Months["2026-08"], st.Months["2026-09"], st.Months["2026-10"]
	if st.FirstMonth != "2026-08" || aug.Sessions != 1 || aug.Messages != 1 || aug.Tokens != 5 || aug.TopAgent != "codex" {
		t.Fatalf("august %+v", aug)
	}
	// September: 2 cursor sessions beat codex's 0 started there; words 30,2,4,6,8.
	if s9.Sessions != 2 || s9.Messages != 5 || s9.Tokens != 7 || s9.MedianWords != 6 || s9.MeanWords != 10 || s9.TopAgent != "cursor" || s9.TopModel != "model-a" {
		t.Fatalf("september %+v", s9)
	}
	if o.Sessions != 2 || o.AgentSessions["grok"] != 1 || o.Messages != 3 || o.TopAgent != "codex" {
		t.Fatalf("october %+v", o)
	}
	if !slices.Equal(st.Switches, []Switch{{"2026-09", "codex", "cursor"}, {"2026-10", "cursor", "codex"}}) {
		t.Fatalf("switches %+v", st.Switches)
	}
	if st.FirstSeen["codex"] != "2026-08" || st.FirstSeen["cursor"] != "2026-09" || st.FirstSeen["grok"] != "2026-10" {
		t.Fatalf("first seen %+v", st.FirstSeen)
	}
	// Peaks: sessions tie Sept/Oct (2 of 5) and the earlier month wins;
	// messages peak in Sept (5 of 9, 55.6%), which leads.
	b := st.Biggest
	if b.Sessions.Month != "2026-09" || b.Sessions.Percent != 40 || b.Messages.Month != "2026-09" || b.Messages.Percent != 55.6 ||
		b.Tokens == nil || b.Tokens.Month != "2026-09" || b.Tokens.Percent != 58.3 || b.Lead != "tokens" || b.Month != "2026-09" {
		t.Fatalf("biggest %+v tokens %+v", b, b.Tokens)
	}
	// Median words: August 10, October 40 -> +300%.
	if tr := st.MessageTrend; tr.FirstMonth != "2026-08" || tr.LastMonth != "2026-10" || tr.FirstMedian != 10 || tr.LastMedian != 40 ||
		tr.ChangePercent != 300 || tr.Direction != "longer" || tr.Threshold != TrendThreshold {
		t.Fatalf("trend %+v", tr)
	}
	if computeStory(nil, nil, pacific) != nil {
		t.Fatal("story from nothing")
	}
}

func TestTrendLabel(t *testing.T) {
	for _, c := range []struct {
		first, last int
		change      float64
		label       string
	}{
		{10, 12, 20, "flat"}, {10, 8, -20, "flat"}, {100, 121, 21, "longer"}, {100, 79, -21, "shorter"},
		{0, 0, 0, "flat"}, {0, 5, 100, "longer"}, {20, 10, -50, "shorter"}, {50, 50, 0, "flat"},
	} {
		if change, label := trendOf(c.first, c.last); change != c.change || label != c.label {
			t.Errorf("%d->%d = %v %s, want %v %s", c.first, c.last, change, label, c.change, c.label)
		}
	}
	// One active month has no trend.
	ms := localMS(t, "2026-06-01 10:00")
	st := computeStory([]taggedSession{{"codex", session{times: []int64{ms}, userWords: []int{5, 100}, userTimes: []int64{ms, ms}}}}, nil, pacific)
	if st.MessageTrend.Direction != "flat" || st.MessageTrend.ChangePercent != 0 {
		t.Fatalf("single month %+v", st.MessageTrend)
	}
}
