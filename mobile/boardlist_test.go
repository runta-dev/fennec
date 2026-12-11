package fennecmobile

import (
	"encoding/json"
	"testing"

	"fennec/internal/board"
)

func TestBoardListsTurnTheFirstDeltaIntoTheWholeList(t *testing.T) {
	var lists boardLists
	row := func(n int, title string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"number": n, "title": title})
		return raw
	}
	if have := lists.have("tok", "p"); have != nil {
		t.Fatalf("nothing kept yet, have = %v", have)
	}
	// The first stream sends the whole list; it is kept and passed on.
	if out, ok := lists.apply("tok", requestsEvent{Type: "requests", Project: "p", Reset: true, Requests: []json.RawMessage{row(3, "c"), row(2, "b"), row(1, "a")}}, false); !ok || out != nil {
		t.Fatalf("reset: out=%s ok=%v, want it passed on", out, ok)
	}
	have := lists.have("tok", "p")
	if len(have) != 3 || have["2"] != board.WatchRowDigest(row(2, "b")) {
		t.Fatalf("have = %v, want the digests the cloud computes", have)
	}

	// The next stream answers with a delta: row 2 changed, 1 is gone, 4 is
	// new. The app, which has no list from this stream, gets it whole.
	out, ok := lists.apply("tok", requestsEvent{Type: "requests", Project: "p", Order: []int{4, 3, 2}, Changed: []json.RawMessage{row(4, "d"), row(2, "B")}}, true)
	var got struct {
		Reset    bool `json:"reset"`
		Requests []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
		} `json:"requests"`
	}
	if !ok || json.Unmarshal(out, &got) != nil || !got.Reset || len(got.Requests) != 3 ||
		got.Requests[0].Title != "d" || got.Requests[1].Title != "c" || got.Requests[2].Title != "B" {
		t.Fatalf("first delta = %s ok=%v, want the whole list d c B", out, ok)
	}
	// Later deltas on the same stream pass through, and are kept.
	if out, ok := lists.apply("tok", requestsEvent{Type: "requests", Project: "p", Order: []int{3, 2}, Changed: []json.RawMessage{}}, false); !ok || out != nil {
		t.Fatalf("later delta: out=%s ok=%v, want it passed on", out, ok)
	}
	if have := lists.have("tok", "p"); len(have) != 2 || have["4"] != "" {
		t.Fatalf("have after removing 4 = %v", have)
	}

	// A delta naming a row that isn't kept can't be applied: dropped.
	if _, ok := lists.apply("tok", requestsEvent{Type: "requests", Project: "p", Order: []int{9}}, true); ok {
		t.Fatal("a delta with an unknown row was applied")
	}
	if have := lists.have("tok", "p"); have != nil {
		t.Fatalf("after a bad delta have = %v, want nothing", have)
	}

	// An empty list comes out as an empty array, not a missing one.
	lists.apply("tok", requestsEvent{Type: "requests", Project: "q", Reset: true, Requests: []json.RawMessage{row(1, "a")}}, false)
	out, ok = lists.apply("tok", requestsEvent{Type: "requests", Project: "q", Order: []int{}}, true)
	if !ok || string(out) != `{"requests":[],"reset":true,"type":"requests","workspace":"q"}` {
		t.Fatalf("emptied list = %s ok=%v", out, ok)
	}

	// Another account never sees this one's rows.
	if have := lists.have("other", "q"); have != nil {
		t.Fatalf("another token got have = %v", have)
	}
}
