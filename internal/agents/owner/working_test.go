package owner

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

// FEN-346: the channel stops showing the owner agent working once its
// reply is posted, not when the run ends: in the real channel the model
// call that closes the turn after the reply (or more tool calls) kept the
// typing bubble up 2-3 s longer. A run that ends without a reply still
// clears it when it ends.
func TestWorkingEndsWithTheReply(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	var mu sync.Mutex
	silent := false
	hold := make(chan struct{})
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		mu.Lock()
		quiet, wait := silent, hold
		mu.Unlock()
		if q.Messages[len(q.Messages)-1]["role"] == "user" && !quiet {
			return toolAnswer([2]string{"post", `{"text":"On it."}`})
		}
		// The call that closes the turn, or a run that won't reply: held
		// until the test has looked.
		select {
		case <-wait:
		case <-r.Context().Done():
		}
		return textAnswer("done")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: s, Magpie: f.magpie(), Agenda: AgendaConfig{Off: true}})
	working := func() bool { c, _ := s.Main(p.ID); return c.Working }

	s.PostMain(p.ID, "jordanlee", "Check the build.", false)
	waitFor(t, 5*time.Second, func() bool {
		c, _ := s.Main(p.ID)
		return c.Messages[len(c.Messages)-1].Body == "On it."
	})
	if working() {
		t.Fatal("still working after the reply was posted")
	}
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) == 2 })
	if working() {
		t.Fatal("working again while the turn closes")
	}

	mu.Lock()
	silent = true
	close(hold)
	hold = make(chan struct{})
	release := hold
	mu.Unlock()
	s.PostMain(p.ID, "jordanlee", "Never mind.", false)
	// The take that turns it on runs beside the model request.
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) == 3 && working() })
	close(release)
	waitFor(t, 5*time.Second, func() bool { return !working() })
}

// FEN-609: when Magpie has no owner models configured (e.g. a fresh cloud
// computer with no signed-in agent), Runner.answer returns before calling
// TakeMainThrough, so Working is never flickered on and Handled stays untouched.
func TestUnverifiedMagpieNeverSetsWorking(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	f.listed = []string{} // no owner models listed
	msg, err := s.PostMain(p.ID, "jordanlee", "Hello", false)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	ch, err := s.Main(p.ID)
	if err != nil {
		t.Fatalf("main: %v", err)
	}
	r := Runner{Store: s, Magpie: f.magpie(), Agenda: AgendaConfig{Off: true}}
	if err := r.answer(context.Background(), p.ID, ch, time.Now()); err == nil {
		t.Fatal("expected verify error when Magpie lists no owner models")
	}
	after, err := s.Main(p.ID)
	if err != nil {
		t.Fatalf("main after: %v", err)
	}
	if after.Working {
		t.Fatalf("Working turned on despite unverified Magpie: %+v", after)
	}
	if after.Handled >= msg.ID {
		t.Fatalf("Handled advanced to %d (msg %d) despite unverified Magpie", after.Handled, msg.ID)
	}
}
