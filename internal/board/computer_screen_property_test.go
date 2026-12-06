package board

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Every computer card keeps its state when an older client rewrites the
// channel without the computer field, and each completion changes the
// channel's stamp.
func TestPropertyComputerCardsSurviveOlderWriter(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		store, project := watcherProject(t)
		var ids []string
		for step := 0; step < 1+r.Intn(5); step++ {
			if r.Intn(3) == 0 {
				if _, err := store.PostMain(project.ID, "person", proptest.Word(r, 12), false); err != nil {
					t.Fatal(err)
				}
			}
			id := fmt.Sprintf("%032x", r.Int63())
			if _, err := store.PostComputer(project.ID, "Sign in "+proptest.Word(r, 6), id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		for _, id := range ids {
			if r.Intn(2) != 0 {
				continue
			}
			before, err := store.Main(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			current, err := store.ComputerState(project.ID, id)
			if err != nil {
				t.Fatal(err)
			}
			state := proptest.Pick(r, "done", "failed")
			if err := store.FinishComputer(project.ID, id, state); err != nil {
				t.Fatal(err)
			}
			after, err := store.Main(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current != state && before.Stamp() == after.Stamp() {
				t.Fatalf("finishing %s (%s to %s) left the channel stamp unchanged", id, current, state)
			}
		}
		want, err := store.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var legacy MainChannel
		if err := readJSON(store.mainPath(project.ID), &legacy); err != nil {
			t.Fatal(err)
		}
		for index := range legacy.Messages {
			legacy.Messages[index].Computer = nil
		}
		if err := writeJSON(store.mainPath(project.ID), legacy); err != nil {
			t.Fatal(err)
		}
		got, err := store.Main(project.ID)
		if err != nil || len(got.Messages) != len(want.Messages) {
			t.Fatalf("read after older writer: %d messages, %v", len(got.Messages), err)
		}
		for index, message := range want.Messages {
			if message.Computer != nil && (got.Messages[index].Computer == nil || *got.Messages[index].Computer != *message.Computer) {
				t.Fatalf("message %d lost its computer card %+v: %+v", message.ID, *message.Computer, got.Messages[index].Computer)
			}
		}
	})
}

// An incremental read after any message ID returns every newer message and
// every earlier computer card, in channel order, so completions reach clients.
func TestPropertyIncrementalReadCarriesComputerCards(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var channel MainChannel
		for i := 1; i <= r.Intn(12); i++ {
			message := MainMessage{ID: i, Author: "person", Body: proptest.Word(r, 6)}
			if r.Intn(3) == 0 {
				message.Agent = true
				message.Computer = &ComputerMessage{ID: fmt.Sprintf("%032x", i), State: proptest.Pick(r, "active", "done", "failed")}
			}
			channel.Messages = append(channel.Messages, message)
		}
		after := 1 + r.Intn(len(channel.Messages)+1)
		got := map[int]bool{}
		last := 0
		for _, message := range channel.After(after).Messages {
			if message.ID <= last {
				t.Fatalf("after %d: message %d out of order", after, message.ID)
			}
			last = message.ID
			got[message.ID] = true
		}
		for _, message := range channel.Messages {
			if (message.ID > after || message.Computer != nil) && !got[message.ID] {
				t.Fatalf("after %d: missing message %d (computer %+v)", after, message.ID, message.Computer)
			}
		}
	})
}

// However computer screens and ordinary messages interleave, a channel keeps
// at most one active computer screen, and it is the newest one posted.
func TestPropertyChannelKeepsOneActiveComputerScreen(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store, project := watcherProject(t)
		newest := 0
		for step := 0; step < 2+r.Intn(8); step++ {
			if r.Intn(3) == 0 {
				if _, err := store.PostMain(project.ID, "person", proptest.Word(r, 20), false); err != nil {
					t.Fatal(err)
				}
				continue
			}
			id := fmt.Sprintf("%032x", r.Intn(4))
			message, err := store.PostComputer(project.ID, "Sign in "+proptest.Word(r, 8), id)
			if err != nil {
				t.Fatal(err)
			}
			newest = message.ID
		}
		channel, err := store.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var active []int
		for _, message := range channel.Messages {
			if message.Computer != nil && message.Computer.State == "active" {
				active = append(active, message.ID)
			}
		}
		if newest != 0 && (len(active) != 1 || active[0] != newest) {
			t.Fatalf("active screens %v, newest posted %d", active, newest)
		}
	})
}
