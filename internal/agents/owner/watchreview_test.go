package owner

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func trig(kind string, at time.Time) board.WatcherTrigger {
	return board.WatcherTrigger{Kind: kind, At: at}
}

// FEN-442: a burst of triggers becomes one review once it settles, never
// sooner than 15 min after the last review, never later than 15 min after
// its first trigger; with nothing pending the 4 h timer is the fallback; a
// person's "look now" goes at once. 15 min and 4 h are configurable.
func TestWatcherReviewDebounce(t *testing.T) {
	c := WatchReviewConfig{}
	last := t0
	cases := []struct {
		name    string
		pending []board.WatcherTrigger
		want    time.Time
	}{
		{"nothing pending: the fallback timer", nil, t0.Add(4 * time.Hour)},
		{"one trigger long after the last review: once it settles", []board.WatcherTrigger{trig("thread_done", t0.Add(time.Hour))}, t0.Add(time.Hour + 2*time.Minute)},
		{"one trigger right after the last review: debounced", []board.WatcherTrigger{trig("thread_done", t0.Add(time.Minute))}, t0.Add(15 * time.Minute)},
		{"a burst: after its last trigger settles", []board.WatcherTrigger{trig("thread_done", t0.Add(time.Hour)), trig("thread_failed", t0.Add(time.Hour+30*time.Second)), trig("thread_stuck", t0.Add(time.Hour+90*time.Second))}, t0.Add(time.Hour + 210*time.Second)},
		{"a burst that never stops: 15 min after its first", []board.WatcherTrigger{trig("a", t0.Add(time.Hour)), trig("b", t0.Add(time.Hour+5*time.Minute)), trig("c", t0.Add(time.Hour+10*time.Minute)), trig("d", t0.Add(time.Hour+14*time.Minute))}, t0.Add(time.Hour + 15*time.Minute)},
		{"look now", []board.WatcherTrigger{trig("thread_done", t0.Add(time.Minute)), trig("manual", t0.Add(2*time.Minute))}, t0.Add(2 * time.Minute)},
	}
	for _, tc := range cases {
		got := c.NextReview(board.WatcherBook{LastReview: last, Pending: tc.pending})
		if !got.Equal(tc.want) {
			t.Errorf("%s: %s, want %s", tc.name, got.Format("15:04:05"), tc.want.Format("15:04:05"))
		}
	}
	custom := WatchReviewConfig{Debounce: 30 * time.Minute, Fallback: time.Hour}
	if got := custom.NextReview(board.WatcherBook{LastReview: last}); !got.Equal(t0.Add(time.Hour)) {
		t.Errorf("custom fallback: %s", got)
	}
	if got := custom.NextReview(board.WatcherBook{LastReview: last, Pending: []board.WatcherTrigger{trig("x", t0.Add(time.Minute))}}); !got.Equal(t0.Add(30 * time.Minute)) {
		t.Errorf("custom debounce: %s", got)
	}
	t.Setenv("FENNEC_WATCHER_REVIEW_DEBOUNCE", "20m")
	t.Setenv("FENNEC_WATCHER_REVIEW_FALLBACK", "6h")
	if e := WatchReviewConfigFromEnv(); e.debounce() != 20*time.Minute || e.fallback() != 6*time.Hour || e.streak() != 3 {
		t.Errorf("from env: %+v", e)
	}
}

// reviewRunner is a runner on a fake clock with the watcher review on.
func reviewRunner(t *testing.T) (Runner, board.Store, board.Project, *time.Time) {
	t.Helper()
	now := t0
	s, p := setup(t)
	s.Now = func() time.Time { return now }
	// The runner reads the same clock as the store: with the real one, the
	// fixture's day drifts out of windows such as sentBack's 48 h.
	r := Runner{Store: s, review: newWatchReview(), sessions: newSessionStore(), Agenda: AgendaConfig{Off: true}, clock: func() time.Time { return now }}
	return r, s, p, &now
}

func pendingReviews(t *testing.T, s board.Store, p board.Project) []board.MainMessage {
	t.Helper()
	var out []board.MainMessage
	for _, m := range mustMain(t, s, p).MainPending() {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "review" {
			out = append(out, m)
		}
	}
	return out
}

// The fallback timer: the first look only starts the clock; 4 h later a
// review starts only if something happened, else it is recorded as
// skipped without calling the model; triggers in a burst make one review,
// and the next waits 15 min.
func TestWatcherReviewFallbackTimer(t *testing.T) {
	r, s, p, now := reviewRunner(t)
	projects := []string{p.ID}
	r.tickReviews(*now, projects)
	if len(pendingReviews(t, s, p)) != 0 {
		t.Fatal("a review at the first look")
	}
	f, _ := s.Ingestions(p.ID)
	if len(f.Ingestions) != 1 || f.Ingestions[0].Name != board.WatcherReviewName || f.Ingestions[0].Cadence != 4*time.Hour {
		t.Fatalf("the review is not listed among the watchers: %+v", f.Ingestions)
	}
	// Nothing happens for 4 h: the timer fires but skips the model.
	*now = now.Add(4*time.Hour + time.Second)
	r.tickReviews(*now, projects)
	if len(pendingReviews(t, s, p)) != 0 {
		t.Fatal("a review with nothing new")
	}
	b, _ := s.WatcherBook(p.ID)
	if len(b.Reviews) != 1 || b.Reviews[0].Outcome != "skipped" || !b.LastReview.Equal(*now) {
		t.Fatalf("reviews %+v", b.Reviews)
	}
	// Ticks before the deadline read nothing (a deadline in memory).
	r.tickReviews(now.Add(time.Hour), projects)
	if b2, _ := s.WatcherBook(p.ID); len(b2.Reviews) != 1 {
		t.Fatal("reviewed before the deadline")
	}
	// Something happens; 4 h later the timer starts a real review.
	*now = now.Add(time.Minute)
	s.PostMain(p.ID, "shiqimei", "hello", false)
	s.TakeMain(p.ID)
	*now = now.Add(4*time.Hour + time.Second)
	r.tickReviews(*now, projects)
	got := pendingReviews(t, s, p)
	if len(got) != 0 {
		t.Fatalf("ordinary conversation caused routine upkeep: %+v", got)
	}
	r.trigger(p.ID, board.WatcherTrigger{Kind: "manual", At: *now})
	r.tickReviews(*now, projects)
	if len(pendingReviews(t, s, p)) != 1 {
		t.Fatal("explicit routine review did not wake")
	}
	s.TakeMain(p.ID)
	reviewed := *now
	// A burst of triggers right after: one review, 15 min after the last.
	for _, k := range []string{"thread_done", "thread_failed", "thread_sent_back"} {
		r.trigger(p.ID, board.WatcherTrigger{Kind: k, Watcher: "ci", Ref: "NR-1", At: *now})
		*now = now.Add(20 * time.Second)
		r.tickReviews(*now, projects)
	}
	*now = now.Add(5 * time.Minute)
	r.tickReviews(*now, projects)
	if len(pendingReviews(t, s, p)) != 0 {
		t.Fatal("debounce: a second review within 15 min")
	}
	*now = reviewed.Add(15 * time.Minute)
	r.tickReviews(*now, projects)
	got = pendingReviews(t, s, p)
	if len(got) != 1 || strings.Count(got[0].Body, "\n- thread_") != 3 {
		t.Fatalf("burst review: %+v", got)
	}
	b, _ = s.WatcherBook(p.ID)
	if len(b.Pending) != 0 || b.Ledger[board.WatcherReviewName].Fired != 2 {
		t.Fatalf("book %+v %+v", b.Pending, b.Ledger[board.WatcherReviewName])
	}
}

// Thread status changes become triggers: done, failed, sent back after
// review, and a release reported by a finished thread. The first look
// only remembers.
func TestWatcherReviewThreadTriggers(t *testing.T) {
	r, s, p, _ := reviewRunner(t)
	s.RunID = board.RunIDs("calm-fox")
	req, err := s.CreateRequest(p.ID, "shiqimei", "Fix the menu", "body")
	if err != nil {
		t.Fatal(err)
	}
	r.noteThreadChanges(p.ID, p.Key)
	if b, _ := s.WatcherBook(p.ID); len(b.Pending) != 0 {
		t.Fatalf("triggers at the first look: %+v", b.Pending)
	}
	if _, err := s.Complete(p.ID, req.Number, "calm-fox", "claude", "Released 0.3.2 to TestFlight.", board.Resolved); err != nil {
		t.Fatal(err)
	}
	finish(t, s, p, "Broken", "bold-owl", "It failed.", board.Failed)
	r.noteThreadChanges(p.ID, p.Key)
	b, _ := s.WatcherBook(p.ID)
	if kinds := strings.Join(board.WatcherTriggerKinds(b.Pending), ","); kinds != "release" {
		t.Fatalf("kinds %s (%+v)", kinds, b.Pending)
	}
}

// The same question asked again, a while later, is a trigger; a quick
// rephrase within minutes is not.
func TestRepeatQuestion(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	c := board.MainChannel{Messages: []board.MainMessage{
		{ID: 1, Author: "shiqimei", Body: "FEN-362 现在进展怎么样了？", At: at(0)},
		{ID: 2, Author: "owner", Agent: true, Body: "还在跑", At: at(1)},
		{ID: 3, Author: "shiqimei", Body: "the idle cpu number after the release looks high", At: at(5)},
	}}
	cases := []struct {
		body string
		at   time.Time
		want int
	}{
		{"FEN-362 现在进展怎么样了？", at(120), 1},
		{"FEN-362 到底怎么样了?", at(120), 1},
		{"FEN-362 现在进展怎么样了？", at(10), 0},
		{"what does the idle cpu number look like after the release", at(300), 3},
		{"add dark mode to settings please", at(300), 0},
	}
	for _, tc := range cases {
		prev, ok := askedBefore(c, board.MainMessage{ID: 9, Author: "shiqimei", Body: tc.body, At: tc.at})
		got := 0
		if ok {
			got = prev.ID
		}
		if got != tc.want {
			t.Errorf("%q: repeats #%d, want #%d", tc.body, got, tc.want)
		}
	}
}

// A run woken by a watcher alone that does something counts as acted; a
// watcher review that changes nothing stays silent and is recorded as
// such; the review's prompt holds the ledger and the outcomes.
func TestWatcherLedgerFromRuns(t *testing.T) {
	r, s, p, _ := reviewRunner(t)
	f := newFakeMagpie(t)
	r.Magpie = f.magpie()
	ref := finish(t, s, p, "Profile idle CPU", "calm-fox", "working on it", board.NeedsYou)
	n, _ := refNumber(ref, p.Key)
	step := 0
	f.answer = func(_ *http.Request, q fakeRequest) map[string]any {
		step++
		if step == 1 {
			args, _ := json.Marshal(map[string]any{"action": "follow_up", "ref": ref, "text": "Where are you?"})
			return toolAnswer([2]string{"thread", string(args)})
		}
		return textAnswer("done")
	}
	if _, err := s.WakeOwner(p.ID, board.OwnerWake{Ingestion: "board-patrol", Kind: "stuck", Ref: ref, Number: n, Finding: "stuck 22 min", Minutes: 22, Version: 1, Running: "Bash: cargo build --release"}, "## Board patrol: stuck"); err != nil {
		t.Fatal(err)
	}
	if err := r.answer(context.Background(), p.ID, mustMain(t, s, p), time.Now()); err != nil {
		t.Fatal(err)
	}
	b, _ := s.WatcherBook(p.ID)
	if l := b.Ledger["board-patrol"]; l == nil || l.Fired != 1 || l.Acted != 1 || l.Ignored != 0 {
		t.Fatalf("patrol ledger %+v", l)
	}
	if kinds := board.WatcherTriggerKinds(b.Pending); strings.Join(kinds, ",") != "thread_nudged,thread_stuck" {
		t.Fatalf("triggers %v", kinds)
	}
	lf, _ := s.WatcherLogic(p.ID)
	if len(lf.Outcomes) != 1 || lf.Outcomes[0].Running != "Bash: cargo build --release" || lf.Outcomes[0].Gap != 22 || lf.Outcomes[0].Title != "Profile idle CPU" || lf.Outcomes[0].Verdict != board.OutcomePending {
		t.Fatalf("outcome %+v", lf.Outcomes)
	}
	s.JudgeWatcherOutcome(p.ID, lf.Outcomes[0].ID, board.OutcomeNegative, "a command was still running when it was nudged: Bash: cargo build --release", "still building")

	// The review: silent, recorded, and its prompt has what it needs.
	s.SetIngestionStatus(p.ID, ingestion.Status{Name: "board-patrol", Title: "Board patrol", Cadence: 5 * time.Minute, Health: ingestion.OK})
	step = 1
	r.tickReviews(t0, []string{p.ID}) // first look
	b, _ = s.WatcherBook(p.ID)
	if _, err := r.reviewIfDue(p.ID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	reviews := pendingReviews(t, s, p)
	if len(reviews) != 1 {
		t.Fatalf("no review started; pending %+v", b.Pending)
	}
	body := reviews[0].Body
	for _, want := range []string{"thread_nudged", "board-patrol (Board patrol, every 5m): fired 1, acted 1", "v1: 0 positive, 1 negative", "running Bash: cargo build --release", "stuck after 20m"} {
		if !strings.Contains(body, want) {
			t.Fatalf("review body lacks %q:\n%s", want, body)
		}
	}
	before := len(f.calls())
	if err := r.answer(context.Background(), p.ID, mustMain(t, s, p), time.Now()); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	if len(calls) == before {
		t.Fatal("the review never reached the model")
	}
	if text := calls[before].lastText(); !strings.Contains(text, "this is a review (watcher or demand)") {
		t.Fatalf("review turn:\n%s", text)
	}
	b, _ = s.WatcherBook(p.ID)
	last := b.Reviews[len(b.Reviews)-1]
	if last.Outcome != "silent" || last.Done.IsZero() {
		t.Fatalf("review %+v", last)
	}
	if l := b.Ledger[board.WatcherReviewName]; l.Fired != 1 || l.Acted != 0 {
		t.Fatalf("review ledger %+v", l)
	}
	for _, m := range mustMain(t, s, p).Messages {
		if m.Agent {
			t.Fatalf("a silent review posted: %q", m.Body)
		}
	}
}

// The system prompt tells the owner agent how to review its watchers;
// without FEN-441's watcher tool the proposals go in a reply.
func TestSystemPromptHasTheReviewGuide(t *testing.T) {
	s, p := setup(t)
	prompt := Runner{Store: s}.systemPrompt(p.ID)
	for _, want := range []string{"Watcher review:", "- Add:", "- Adjust:", "- Retire:", "ingestion action=lesson", "at least 5"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("no %q in the system prompt", want)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(prompt), "If it is unclear which thread an answer is for, ask.") {
		t.Fatal("the guide went after the prompt's last paragraph")
	}
	if hasTool("watcher") {
		if !strings.Contains(prompt, "with the watcher tool (action=update with logic)") {
			t.Fatal("cards available but not used")
		}
	} else if strings.Contains(prompt, "watcher tool") || !strings.Contains(prompt, "proposal cards are not available") {
		t.Fatal("the prompt names a watcher tool this build lacks")
	}
	if (Runner{Store: s}).systemPrompt(p.ID) != prompt {
		t.Fatal("the prompt is not stable")
	}
}

// The owner agent proposes a new logic version with the watcher tool; the
// card waits for the person.
func TestWatcherToolProposesLogic(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Project: p.ID, Author: "shiqimei"}
	raw := `{"action":"update","name":"board-patrol","why":"6 of the last 8 nudges interrupted a running build.","logic":{"stuck":{"after":"20m","command_running":"longer","command_after":"90m"}}}`
	out, err := tools.Call("watcher", json.RawMessage(raw))
	if err != nil || !strings.Contains(out, "keeps its current logic (v1)") {
		t.Fatal(out, err)
	}
	if _, err := tools.Call("watcher", json.RawMessage(`{"action":"update","name":"board-patrol","logic":{"stuck":{"after":"20m","command_running":"skip"}}}`)); err == nil {
		t.Fatal("a logic change without why")
	}
	if _, err := tools.Call("watcher", json.RawMessage(`{"action":"update","name":"board-patrol","why":"x","logic":{"stuck":{"after":"2m"}}}`)); err == nil {
		t.Fatal("a 2 min stuck rule")
	}
	c := mustMain(t, s, p)
	last := c.Messages[len(c.Messages)-1]
	if last.Proposal == nil || last.Proposal.Action != board.ProposeLogic || !last.Agent {
		t.Fatalf("card %+v", last)
	}
	if _, v := s.PatrolLogicOf(p.ID); v != 1 {
		t.Fatal("applied before the person approved")
	}
	out, _ = tools.Call("ingestion", json.RawMessage(`{"action":"outcomes","name":"board-patrol"}`))
	if !strings.Contains(out, "logic (v1, built in)") {
		t.Fatalf("outcomes:\n%s", out)
	}
}

// FEN-442, weight: the person's feedback on what a watcher caused, read
// from the channel: a quote reply calling it noise, one engaging with it,
// moving past one without a word; and a nudged thread sent back.
func TestWatcherFeedbackFromTheChannel(t *testing.T) {
	r, s, p, _ := reviewRunner(t)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	c := board.MainChannel{Messages: []board.MainMessage{
		{ID: 1, Author: "shiqimei", Body: "hi", At: at(0)},
		{ID: 2, Author: "owner", Agent: true, Body: "Noticed NR-7 was stuck and nudged it.", Watchers: []string{"board-patrol"}, At: at(1)},
		{ID: 3, Author: "owner", Agent: true, Body: "NR-9 recheck: still fine.", Watchers: []string{"nr-9-recheck"}, At: at(2)},
	}}
	noise := board.MainMessage{ID: 4, Author: "shiqimei", Body: "别再提醒这个了，没用", At: at(3), Quote: &board.MainQuote{ID: 2, Agent: true}}
	r.feedbackFrom(p.ID, c, noise)
	b, _ := s.WatcherBook(p.ID)
	if l := b.Ledger["board-patrol"]; l == nil || l.Negative != 1 || l.Feedback[0].Kind != "said_noise" {
		t.Fatalf("noise: %+v", l)
	}
	if l := b.Ledger["nr-9-recheck"]; l == nil || l.Negative != 0.5 || l.Feedback[0].Kind != "ignored" {
		t.Fatalf("ignored: %+v", l)
	}
	c.Messages = append(c.Messages, noise, board.MainMessage{ID: 5, Author: "owner", Agent: true, Body: "NR-9 recheck: done.", Watchers: []string{"nr-9-recheck"}, At: at(4)})
	r.feedbackFrom(p.ID, c, board.MainMessage{ID: 6, Author: "shiqimei", Body: "thanks, close NR-9 then", At: at(5)})
	b, _ = s.WatcherBook(p.ID)
	if l := b.Ledger["nr-9-recheck"]; l.Positive != 1 {
		t.Fatalf("naming its thread is engaging: %+v", l)
	}
	// A thread the patrol nudged is sent back after review.
	ref := finish(t, s, p, "Fix the menu", "calm-fox", "done", board.Resolved)
	n, _ := refNumber(ref, p.Key)
	s.AddWatcherOutcome(p.ID, board.WatcherOutcome{Watcher: "board-patrol", Version: 1, Ref: ref, Number: n, Kind: "stuck", Verb: "follow_up"})
	r.sentBack(p.ID, ref, n)
	b, _ = s.WatcherBook(p.ID)
	if l := b.Ledger["board-patrol"]; l.Negative != 2 || l.Feedback[len(l.Feedback)-1].Kind != "sent_back" {
		t.Fatalf("sent back: %+v", l)
	}
}
