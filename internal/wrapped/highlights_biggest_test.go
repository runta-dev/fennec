package wrapped

import (
	"slices"
	"testing"
	"time"
)

func TestBiggestCountHighlightPool(t *testing.T) {
	cases := []struct {
		name string
		r    Report
		id   string
		val  int64
		line string
	}{
		{
			name: "real year 21/8/3 picks busiest_day_sessions",
			r: Report{
				Agents: map[string]Stats{
					"cursor": {Sessions: 100}, "codex": {Sessions: 50}, "claude": {Sessions: 20},
				},
				Overlap:     &Overlap{MaxSessions: 8},
				highlightIn: highlightInput{busiestDaySessions: 21},
			},
			id: "busiest_day_sessions", val: 21, line: "Sessions opened on your wildest day.",
		},
		{
			name: "largest wins over earlier tie-break order",
			r: Report{
				Agents:      map[string]Stats{"a": {Sessions: 5}, "b": {Sessions: 5}, "c": {Sessions: 5}},
				Overlap:     &Overlap{MaxSessions: 9},
				highlightIn: highlightInput{busiestDaySessions: 4},
			},
			id: "max_concurrent_sessions", val: 9, line: "Sessions stacked and running at once.",
		},
		{
			name: "tie keeps earlier busiest_day_sessions over max_concurrent",
			r: Report{
				Overlap:     &Overlap{MaxSessions: 6},
				highlightIn: highlightInput{busiestDaySessions: 6},
			},
			id: "busiest_day_sessions", val: 6, line: "Sessions opened on your wildest day.",
		},
		{
			name: "tie keeps max_concurrent over agents_used_min_5",
			r: Report{
				Agents:  map[string]Stats{"a": {Sessions: 5}, "b": {Sessions: 5}, "c": {Sessions: 5}},
				Overlap: &Overlap{MaxSessions: 3},
			},
			id: "max_concurrent_sessions", val: 3, line: "Sessions stacked and running at once.",
		},
		{
			name: "agents_used_min_5 wins when it is the largest",
			r: Report{
				Agents: map[string]Stats{
					"a": {Sessions: 5}, "b": {Sessions: 5}, "c": {Sessions: 5},
					"d": {Sessions: 5}, "e": {Sessions: 5},
				},
				Overlap:     &Overlap{MaxSessions: 2},
				highlightIn: highlightInput{busiestDaySessions: 2},
			},
			id: "agents_used_min_5", val: 5, line: "Different agents that earned a real roster spot.",
		},
		{
			name: "under threshold skips",
			r: Report{
				Agents:      map[string]Stats{"a": {Sessions: 5}}, // roster count 1
				Overlap:     &Overlap{MaxSessions: 1},
				highlightIn: highlightInput{busiestDaySessions: 1},
			},
			id: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, ok := biggestCountHighlight(c.r)
			if c.id == "" {
				if ok {
					t.Fatalf("expected skip, got %+v", h)
				}
				return
			}
			if !ok || h.ID != c.id || h.Value != c.val || h.Line != c.line || h.Unit == "" {
				t.Fatalf("got %+v ok=%v, want id=%s val=%d line=%q", h, ok, c.id, c.val, c.line)
			}
			if c.id == "agents_used_min_5" && h.Unit != "agents" || c.id != "agents_used_min_5" && h.Unit != "sessions" {
				t.Fatalf("unit %q for %s", h.Unit, c.id)
			}
		})
	}
}

func TestBiggestCountDoesNotUseMaxAgentsOrMessages(t *testing.T) {
	r := Report{
		Overlap:     &Overlap{MaxAgents: 9, MaxSessions: 1},
		highlightIn: highlightInput{busiestDaySessions: 1, busiestDayMessages: 99},
		Total:       Stats{MessagesFromMe: 99, ActiveDays: 5},
	}
	if _, ok := biggestCountHighlight(r); ok {
		t.Fatal("MaxAgents and messages must stay out of the pool")
	}
}

func TestBusiestDaySessionsFromFirstTimestamp(t *testing.T) {
	tz := time.FixedZone("PT", -8*3600)
	ts := func(s string) int64 {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, tz)
		if err != nil {
			t.Fatal(err)
		}
		return tm.UnixMilli()
	}
	// Three sessions open on May 2 (first record), one on May 1: busiest is 3.
	tagged := []taggedSession{
		{agent: "claude", s: session{times: []int64{ts("2026-05-02 09:00"), ts("2026-05-03 10:00")}}},
		{agent: "codex", s: session{times: []int64{ts("2026-05-02 11:00")}}},
		{agent: "cursor", s: session{times: []int64{ts("2026-05-02 18:00"), ts("2026-05-02 19:00")}}},
		{agent: "pi", s: session{times: []int64{ts("2026-05-01 08:00")}}},
	}
	in := highlightInputs(tagged, tz)
	if in.busiestDaySessions != 3 {
		t.Fatalf("busiestDaySessions = %d, want 3", in.busiestDaySessions)
	}
	h, ok := biggestCountHighlight(Report{highlightIn: in})
	if !ok || h.ID != "busiest_day_sessions" || h.Value != 3 {
		t.Fatalf("got %+v", h)
	}
}

func TestComputeHighlightsPicksBiggestCount(t *testing.T) {
	r := Report{
		Total:       Stats{Sessions: 40, MessagesFromMe: 100, LongestFocusMinutes: 60, ActiveDays: 10},
		Overlap:     &Overlap{MaxSessions: 8},
		highlightIn: highlightInput{busiestDaySessions: 21, busiestDayMessages: 50},
		Agents:      map[string]Stats{"a": {Sessions: 4, ActiveDays: 4}},
	}
	got := computeHighlights(r)
	if !slices.Equal(highlightIDs(got), []string{"messages", "active_days", "busiest_day_sessions"}) {
		t.Fatalf("got %v", highlightIDs(got))
	}
	if got[2].Line != "Sessions opened on your wildest day." || got[2].Value != 21 {
		t.Fatalf("slot 3 %+v", got[2])
	}
}
