package board

import (
	"testing"
	"time"
)

// FEN-492: a line is dated by the newest edit that didn't have it as it is
// now; moving it isn't a change, ticking it is; lines older than the kept
// history get no time.
func TestAgendaLineTimes(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	snaps := map[string]string{
		"a": "## Now\n\n- [ ] Old milestone\n- [ ] Ship it\n",
		"b": "## Now\n\n- [ ] Old milestone\n- [ ] Ship it\n  - [ ] Part one (FEN-1)\n",
		"c": "## Done\n\n- [ ] Old milestone\n  - [ ] Part one (FEN-1)\n- [ ] Ship it\n",
	}
	changes := []KnowledgeChange{
		{At: at(1), Before: "gone"},
		{At: at(2), Before: "a"},
		{At: at(3), Before: "b"},
		{At: at(4), Before: "c"},
	}
	body := "## Done\n\n- [x] Ship it\n- [ ] Old milestone\n  - [ ] Part one (FEN-1)\n\nnot an item\n"
	got := agendaLineTimes(body, changes, func(name string) (string, bool) {
		s, ok := snaps[name]
		return s, ok
	})
	want := map[string]time.Time{"Ship it": at(4), "Part one (FEN-1)": at(2)}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if !got[k].Equal(v) {
			t.Errorf("%q: got %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["Old milestone"]; ok {
		t.Error("a line older than the kept history has no time")
	}
}

func TestAgendaLineKey(t *testing.T) {
	for in, want := range map[string]string{
		"  - [x] Done (FEN-2)": "Done (FEN-2)",
		"- [ ]":                "",
		"* plain":              "plain",
		"## Now":               "",
		"- [link](x)":          "[link](x)",
	} {
		if got := agendaLineKey(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
