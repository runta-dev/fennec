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
	s.PostMain(p.ID, "jordanlee", "the channel reloads", false)                               // 1
	ev(316)                                                                                   // 2
	s.PostMain(p.ID, "owner", "Opened FEN-322.\nIt builds on FEN-316.", true)                 // 3: same run, other thing
	s.PostMain(p.ID, "owner", "**FEN-316 → in review**", true)                                // 4
	s.PostMain(p.ID, "jordanlee", "sending is slow", false)                                   // 5
	ev(324)                                                                                   // 6
	s.PostMain(p.ID, "owner", "**FEN-324 → in review**, abb733e", true)                       // 7
	s.PostMain(p.ID, "jordanlee", "no loading dots", false)                                   // 8
	s.PostMain(p.ID, "owner", "Opened FEN-336; FEN-324 may be the cause. FEN-316 too.", true) // 9

	s.PostMain(p.ID, "jordanlee", "ok", false)                                        // 10
	ev(336)                                                                           // 11
	s.PostMain(p.ID, "owner", "The loading dots show again (FEN-336, 1a2b3c).", true) // 12: FEN-340 style
	s.PostMain(p.ID, "jordanlee", "thanks", false)                                    // 13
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
	a, _ := s.PostMain(p.ID, "jordanlee", "one", false)
	s.TakeMainThrough(p.ID, a.ID, true)
	b, _ := s.PostMain(p.ID, "jordanlee", "two", false)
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
	c, _ := s.PostMain(p.ID, "jordanlee", "three", false)
	s.TakeMainThrough(p.ID, c.ID, true)
	if !working() {
		t.Fatal("a person's message did not turn working on")
	}
}

// FEN-412: #348's case. A list posted before FEN-412 dropped the item of a
// thread already done (Number 0: no anchor). The repair anchors it right
// before the next item's heading; an item whose thread is back at work and
// the last item (its end can't be told from the text after) stay as they
// were.
func TestAnchorMainItemsRepairsDroppedDoneItems(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	var n [5]int
	for i := range n {
		s.RunID = RunIDs("calm-fox")
		r, err := s.CreateRequest(p.ID, "jordanlee", "T"+strconv.Itoa(i), "body")
		if err != nil {
			t.Fatal(err)
		}
		n[i] = r.Number
		if i == 2 {
			continue // still working
		}
		if _, err := s.Complete(p.ID, r.Number, "calm-fox", "claude", "Fixed.", Resolved); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Change(p.ID, r.Number, Resolved); err != nil {
			t.Fatal(err)
		}
	}
	head := func(i int) string { return "**FEN-" + strconv.Itoa(n[i]) + " · title**\n- 结果：done" }
	// n[0] kept its anchor; n[1] (done) and n[2] (working) were dropped;
	// n[3] anchored; n[4] (done) dropped but last.
	m, err := s.PostMainReply(p.ID, MainReply{Text: "可以验收了：", After: "",
		Items: []MainReplyItem{{Number: n[0], Text: head(0)}, {Number: 0, Text: head(1)}, {Number: 0, Text: head(2)}, {Number: n[3], Text: head(3)}, {Number: 0, Text: head(4)}}})
	if err != nil {
		t.Fatal(err)
	}
	s.PostMain(p.ID, "owner", "**FEN-"+strconv.Itoa(n[1])+"** has no button, reply \"done\"", true) // not a list
	if got, err := s.AnchorMainItems(p.ID); err != nil || got != 1 {
		t.Fatalf("changed %d, %v", got, err)
	}
	c, _ := s.Main(p.ID)
	got := c.Messages[0]
	var numbers []int
	for _, it := range got.ReviewItems {
		numbers = append(numbers, it.Number)
		want := head(slices.Index(n[:], it.Number))
		if body := got.Body[:it.End]; len(body) < len(want) || body[len(body)-len(want):] != want {
			t.Errorf("item %d ends at %d: %q", it.Number, it.End, body)
		}
	}
	if !slices.Equal(numbers, []int{n[0], n[1], n[3]}) {
		t.Fatalf("anchored %v (body %q)", numbers, m.Body)
	}
	if !slices.Contains(got.Reviews, n[1]) || slices.Contains(got.Reviews, n[2]) || slices.Contains(got.Reviews, n[4]) {
		t.Fatalf("reviews %v", got.Reviews)
	}
	if len(c.Messages[1].ReviewItems) != 0 || len(c.Messages[1].Reviews) != 0 {
		t.Fatalf("a plain reply changed: %+v", c.Messages[1])
	}
	day, _ := s.MainHistory(p.ID, dayOf(got))
	if len(day[0].ReviewItems) != 3 {
		t.Errorf("record %+v", day[0].ReviewItems)
	}
	if again, _ := s.AnchorMainItems(p.ID); again != 0 {
		t.Fatalf("changed %d again", again)
	}
}

func TestReviewListInPlaceEditAndNotify(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	makeReview := func(title string) int {
		s.RunID = RunIDs("calm-fox")
		r, err := s.CreateRequest(p.ID, "you", title, "body")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Complete(p.ID, r.Number, "calm-fox", "claude", "Done.", Resolved); err != nil {
			t.Fatal(err)
		}
		return r.Number
	}
	n1 := makeReview("Priority A")
	n2 := makeReview("Priority B")

	// First checklist message.
	m1, err := s.PostMainReply(p.ID, MainReply{
		Text:   "Review checklist:",
		Items:  []MainReplyItem{{Number: n1, Text: "**FEN-1 · Priority A**"}},
		Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	c1, _ := s.Main(p.ID)
	stamp1 := c1.Stamp()
	if m1.EditedAt != nil || c1.Revision != 0 || c1.NotifyRev != 0 {
		t.Fatalf("initial checklist should not be edited: rev=%d notifyRev=%d", c1.Revision, c1.NotifyRev)
	}

	// Re-posting the same item without new actionable items edits in place SILENTLY.
	m2, err := s.PostMainReply(p.ID, MainReply{
		Text:              "Review checklist (updated):",
		Items:             []MainReplyItem{{Number: n1, Text: "**FEN-1 · Priority A** (extra detail)"}},
		ReplaceReviewList: true,
		Notify:            true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m2.ID != m1.ID || m2.EditedAt == nil {
		t.Fatalf("expected in-place edit of #%d, got #%d edited=%v", m1.ID, m2.ID, m2.EditedAt)
	}
	c2, _ := s.Main(p.ID)
	if len(c2.Messages) != 1 {
		t.Fatalf("expected 1 checklist message, got %d", len(c2.Messages))
	}
	if c2.Stamp() == stamp1 {
		t.Fatalf("expected Stamp to change after edit: %q", c2.Stamp())
	}
	if c2.NotifyRev != 0 {
		t.Fatalf("expected silent edit (NotifyRev=0) when no new open item added, got %d", c2.NotifyRev)
	}
	// Delta read (After) must deliver the edited message to clients.
	delta := c2.After(m1.ID)
	if len(delta.Messages) != 1 || delta.Messages[0].ID != m1.ID || delta.Messages[0].Body != m2.Body {
		t.Fatalf("After(%d) did not return edited checklist: %+v", m1.ID, delta.Messages)
	}

	// Adding a genuinely new open review item posts a fresh checklist at the
	// bottom, collapses the previous checklist to a single line with no buttons,
	// and sets Notify on the new message (FEN-1139).
	m3, err := s.PostMainReply(p.ID, MainReply{
		Text: "Review checklist:",
		Items: []MainReplyItem{
			{Number: n1, Text: "**FEN-1 · Priority A**"},
			{Number: n2, Text: "**FEN-2 · Priority B**"},
		},
		ReplaceReviewList: true,
		Notify:            true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m3.ID == m1.ID || m3.EditedAt != nil || !m3.Notify {
		t.Fatalf("expected fresh notified checklist at bottom, got #%d edited=%v notify=%v", m3.ID, m3.EditedAt, m3.Notify)
	}
	c3, _ := s.Main(p.ID)
	if len(c3.Messages) != 2 {
		t.Fatalf("expected 2 messages (collapsed old + new bottom), got %d", len(c3.Messages))
	}
	collapsed := c3.Messages[0]
	if collapsed.ID != m1.ID || collapsed.Body != "Moved below" || len(collapsed.Reviews) != 0 || len(collapsed.ReviewItems) != 0 || collapsed.EditedAt == nil {
		t.Fatalf("expected old checklist collapsed to one line without buttons: %+v", collapsed)
	}
	if c3.Head().Notify != m3.ID {
		t.Fatalf("expected head notify=%d, got %+v", m3.ID, c3.Head())
	}
	// Delta read (After) delivers both the collapsed old message and the new checklist.
	delta3 := c3.After(m1.ID)
	if len(delta3.Messages) != 2 || delta3.Messages[0].ID != m1.ID || delta3.Messages[0].Body != "Moved below" || delta3.Messages[1].ID != m3.ID {
		t.Fatalf("After(%d) did not return collapsed old + new checklist: %+v", m1.ID, delta3.Messages)
	}

	// Removing an item (no new item added) edits the latest active checklist in place silently.
	m4, err := s.PostMainReply(p.ID, MainReply{
		Text:              "Review checklist:",
		Items:             []MainReplyItem{{Number: n2, Text: "**FEN-2 · Priority B**"}},
		ReplaceReviewList: true,
		Notify:            true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m4.ID != m3.ID || m4.EditedAt == nil {
		t.Fatalf("expected in-place edit of #%d when removing item, got #%d edited=%v", m3.ID, m4.ID, m4.EditedAt)
	}
	c4, _ := s.Main(p.ID)
	if len(c4.Messages) != 2 || c4.NotifyRev != 0 {
		t.Fatalf("expected 2 messages and NotifyRev=0 after removal edit, got len=%d notifyRev=%d", len(c4.Messages), c4.NotifyRev)
	}
}

func TestReviewListCollapsedStubFollowsChineseLanguage(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	makeReview := func(title string) int {
		s.RunID = RunIDs("calm-fox")
		r, err := s.CreateRequest(p.ID, "you", title, "body")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Complete(p.ID, r.Number, "calm-fox", "claude", "Done.", Resolved); err != nil {
			t.Fatal(err)
		}
		return r.Number
	}
	n1 := makeReview("第一项")
	n2 := makeReview("第二项")

	if _, err := s.PostMain(p.ID, "you", "帮我看看待验收清单", false); err != nil {
		t.Fatal(err)
	}
	m1, err := s.PostMainReply(p.ID, MainReply{
		Text:   "待验收清单：",
		Items:  []MainReplyItem{{Number: n1, Text: "**FEN-1 · 第一项**"}},
		Notify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := s.PostMainReply(p.ID, MainReply{
		Text: "待验收清单：",
		Items: []MainReplyItem{
			{Number: n1, Text: "**FEN-1 · 第一项**"},
			{Number: n2, Text: "**FEN-2 · 第二项**"},
		},
		ReplaceReviewList: true,
		Notify:            true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m2.ID == m1.ID {
		t.Fatalf("expected new bottom checklist message, got same ID #%d", m1.ID)
	}
	c, _ := s.Main(p.ID)
	if got := c.Messages[1].Body; got != "已移到下方" {
		t.Fatalf("expected Chinese collapsed stub, got %q", got)
	}
}

func TestReviewBatchCoalescesIntoOneMessage(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	makeReview := func(title string) int {
		s.RunID = RunIDs("calm-fox")
		r, err := s.CreateRequest(p.ID, "you", title, "body")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Complete(p.ID, r.Number, "calm-fox", "claude", "Done.", Resolved); err != nil {
			t.Fatal(err)
		}
		return r.Number
	}
	n1 := makeReview("Item 1")
	n2 := makeReview("Item 2")
	n3 := makeReview("Item 3")

	first, err := s.PostMainReply(p.ID, MainReply{Text: "FEN-1 ready", Reviews: []int{n1}, Notify: true})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PostMainReply(p.ID, MainReply{Text: "FEN-2 ready", Reviews: []int{n2}, Notify: true})
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.PostMainReply(p.ID, MainReply{Text: "FEN-3 ready", Reviews: []int{n3}, Notify: true})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID <= first.ID || third.ID <= second.ID {
		t.Fatalf("expected each new review item to post fresh at bottom, got #%d, #%d, #%d", first.ID, second.ID, third.ID)
	}
	c, _ := s.Main(p.ID)
	if len(c.Messages) != 3 {
		t.Fatalf("expected 3 messages (2 collapsed + 1 active), got %d", len(c.Messages))
	}
	for i := 0; i < 2; i++ {
		if c.Messages[i].Body != "Moved below" || len(c.Messages[i].Reviews) != 0 || len(c.Messages[i].ReviewItems) != 0 {
			t.Fatalf("expected earlier checklist #%d collapsed without buttons: %+v", c.Messages[i].ID, c.Messages[i])
		}
	}
	active := c.Messages[2]
	if !slices.Equal(active.Reviews, []int{n1, n2, n3}) || len(active.ReviewItems) != 3 {
		t.Fatalf("expected 3 anchored review items on active checklist, got reviews=%v items=%+v", active.Reviews, active.ReviewItems)
	}
}
