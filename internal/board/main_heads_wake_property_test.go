package board

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A channel write made in this process while WaitMainHeads is reading the
// channels wakes it at once, never only at its next poll.
func TestPropertyMainHeadsWakeOnWriteDuringRead(t *testing.T) {
	s := Store{Home: t.TempDir()}
	for i := range 4 {
		if _, err := s.CreateProject(Project{Name: fmt.Sprintf("Heads %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := s.Projects()
	if err != nil {
		t.Fatal(err)
	}
	first := projects[0].ID
	for _, p := range projects[1:] {
		if _, err := s.changeMain(p.ID, func(c *MainChannel) error {
			for j := range 1500 {
				c.Messages = append(c.Messages, MainMessage{ID: c.Next, Author: "jordan", Body: fmt.Sprintf("message %d", j)})
				c.Next++
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	heads, err := s.WaitMainHeads(context.Background(), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	read := time.Hour
	for range 3 {
		started := time.Now()
		if _, err := s.WaitMainHeads(context.Background(), "", 0); err != nil {
			t.Fatal(err)
		}
		read = min(read, time.Since(started))
	}
	post := time.Hour
	for range 3 {
		started := time.Now()
		if _, err := s.PostMain(first, "jordan", "calibration", false); err != nil {
			t.Fatal(err)
		}
		post = min(post, time.Since(started))
	}
	if heads, err = s.WaitMainHeads(context.Background(), "", 0); err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		since := heads.Stamp
		done := make(chan time.Time, 1)
		ready := make(chan struct{})
		go func() {
			close(ready)
			next, err := s.WaitMainHeads(context.Background(), since, 3*time.Second)
			if err == nil {
				heads = next
			}
			done <- time.Now()
		}()
		<-ready
		time.Sleep(read/5 + time.Duration(r.Int63n(int64(read)*3/5+1)) - post)
		if _, err := s.PostMain(first, "jordan", proptest.Word(r, 10), false); err != nil {
			t.Fatal(err)
		}
		wrote := time.Now()
		returned := <-done
		if lag := returned.Sub(wrote); lag > headsPoll*9/10 {
			t.Fatalf("WaitMainHeads returned %s after the write (one read takes %s)", lag, read)
		}
	})
}
