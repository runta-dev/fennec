package owner

import (
	"context"
	"encoding/json"
	"math/rand"
	"sync"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// However late the background take of the person's messages lands, a reply
// posted by an acting tool leaves the channel no longer working once the
// take is done.
func TestPropertyReplyBeforeTheTakeStillEndsWorking(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		s, p := setup(t)
		var last int
		for i := 1 + r.Intn(3); i > 0; i-- {
			m, err := s.PostMain(p.ID, "jordanlee", proptest.Word(r, 30), false)
			if err != nil {
				t.Fatal(err)
			}
			last = m.ID
		}
		delay := time.Duration(r.Intn(4)) * time.Millisecond
		taken := make(chan struct{})
		take := sync.OnceFunc(func() {
			go func() {
				time.Sleep(delay)
				if _, err := s.TakeMainThrough(p.ID, last, true); err != nil {
					t.Error(err)
				}
				close(taken)
			}()
		})
		a := &run{tools: Tools{Store: s, Author: "jordanlee", Project: p.ID, Seen: &last}, taken: taken, take: take, now: time.Now}
		args, _ := json.Marshal(map[string]string{"text": "On it " + proptest.Word(r, 10)})
		if _, err := a.call(context.Background(), "post", string(args)); err != nil {
			t.Fatal(err)
		}
		take()
		<-taken
		c, err := s.Main(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if c.Working {
			t.Fatalf("still working after the reply, with the take %s late", delay)
		}
	})
}
