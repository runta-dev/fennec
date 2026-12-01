package board

import (
	"slices"
	"strconv"
	"testing"
)

// FEN-338: replies posted before reviews were stored are linked once, to
// the review event they answer; a reply that only names the thread later
// (another run) is not, nor is a reply in the event's run about another
// thing.
func TestLinkMainReviewsFixesOldReplies(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	ev := func(n int) {
		s.changeMain(p.ID, func(c *MainChannel) error {
			c.Messages = append(c.Messages, MainMessage{ID: c.Next, Author: "system", System: true,
				Event: &MainEvent{Ref: "FEN-" + strconv.Itoa(n), Number: n, Status: Review}, Body: "FEN-" + strconv.Itoa(n) + " → review", At: s.now()})
			c.Next++
			return nil
		})
	}
	s.PostMain(p.ID, "shiqimei", "the channel reloads", false)                                // 1
	ev(316)                                                                                   // 2
	s.PostMain(p.ID, "owner", "Opened FEN-322.\nIt builds on FEN-316.", true)                 // 3: same run, other thing
	s.PostMain(p.ID, "owner", "**FEN-316 → in review**", true)                                // 4
	s.PostMain(p.ID, "shiqimei", "sending is slow", false)                                    // 5
	ev(324)                                                                                   // 6
	s.PostMain(p.ID, "owner", "**FEN-324 → in review**, abb733e", true)                       // 7
	s.PostMain(p.ID, "shiqimei", "no loading dots", false)                                    // 8
	s.PostMain(p.ID, "owner", "Opened FEN-336; FEN-324 may be the cause. FEN-316 too.", true) // 9

	s.PostMain(p.ID, "shiqimei", "ok", false)                                         // 10
	ev(336)                                                                           // 11
	s.PostMain(p.ID, "owner", "The loading dots show again (FEN-336, 1a2b3c).", true) // 12: FEN-340 style
	s.PostMain(p.ID, "shiqimei", "thanks", false)                                     // 13
	ev(337)                                                                           // 14
	s.PostMain(p.ID, "owner", "Opened FEN-338.", true)                                // 15: never names it

	n, err := s.LinkMainReviews(p.ID)
	if err != nil || n != 3 {
		t.Fatalf("linked %d, %v", n, err)
	}
	c, _ := s.Main(p.ID)
	want := map[int][]int{4: {316}, 7: {324}, 12: {336}}
	for _, m := range c.Messages {
		if !slices.Equal(m.Reviews, want[m.ID]) {
			t.Errorf("message %d reviews %v, want %v", m.ID, m.Reviews, want[m.ID])
		}
	}
	if !slices.Equal(c.Messages[3].ReplyTo, []int{2}) {
		t.Errorf("reply_to %v", c.Messages[3].ReplyTo)
	}
	// The day records have the link too.
	day, _ := s.MainHistory(p.ID, dayOf(c.Messages[3]))
	if !slices.Equal(day[3].Reviews, []int{316}) {
		t.Errorf("record %+v", day[3])
	}
	// Once only.
	if n, _ := s.LinkMainReviews(p.ID); n != 0 {
		t.Fatalf("linked %d again", n)
	}
}

// FEN-346: a reply that has seen everything taken turns Working off; one
// from before the newest taken message (an interrupted turn's) does not,
// and thread events taken after it don't turn it back on.
func TestReplyEndsWorking(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	a, _ := s.PostMain(p.ID, "shiqimei", "one", false)
	s.TakeMainThrough(p.ID, a.ID, true)
	b, _ := s.PostMain(p.ID, "shiqimei", "two", false)
	s.TakeMainThrough(p.ID, b.ID, true)
	working := func() bool { c, _ := s.Main(p.ID); return c.Working }
	if _, err := s.PostMainReply(p.ID, MainReply{Text: "about one", Seen: a.ID}); err != nil || !working() {
		t.Fatalf("a reply that hasn't seen two ended working (%v)", err)
	}
	s.PostMainReply(p.ID, MainReply{Text: "about two", Seen: b.ID})
	if working() {
		t.Fatal("still working after the reply")
	}
	e, _ := s.PostMain(p.ID, "owner", "NR-1 → review", true)
	s.TakeMainThrough(p.ID, e.ID, false)
	if working() {
		t.Fatal("a thread event turned working back on")
	}
	c, _ := s.PostMain(p.ID, "shiqimei", "three", false)
	s.TakeMainThrough(p.ID, c.ID, true)
	if !working() {
		t.Fatal("a person's message did not turn working on")
	}
}
