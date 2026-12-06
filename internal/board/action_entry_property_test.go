package board

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

func actionEntryFiller(r *rand.Rand) string {
	return strings.ReplaceAll(proptest.Printable(r, 40), "http", "htp")
}

// postLoginRequest asks the person to act on thread n with a decision or a
// task form.
func postLoginRequest(store Store, project string, n int, decision bool, body string, entry *ActionEntry) (MainMessage, error) {
	if decision {
		return store.PostDecision(project, n, body, Decision{Kind: DecisionAction, Reply: "Done", Entry: entry}, 0)
	}
	return store.PostForm(project, body, MessageForm{Kind: "task", Number: n, Entry: entry})
}

// A manual request that only points at an earlier message, with no
// actionable link of its own, is rejected whatever surrounds the pointer.
func TestPropertyActionEntryRejectsPointerToOlderMessage(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Please sign in to Discord")
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		pointer := proptest.Pick(r, fmt.Sprintf("#%d", r.Intn(100000)), "the message above", "the previous message", "an earlier message", "Previous Message")
		body := actionEntryFiller(r) + " " + pointer + " " + actionEntryFiller(r)
		if _, err := postLoginRequest(store, project.ID, request.Number, r.Intn(2) == 0, body, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("posted %q without an entry: %v", body, err)
		}
	})
}

// An entry that names neither a login screen nor a URL is rejected, even
// when the body happens to carry a link.
func TestPropertyActionEntryNeedsScreenOrURL(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Please sign in to Discord")
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		body := actionEntryFiller(r)
		if r.Intn(2) == 0 {
			body += " https://" + proptest.Word(r, 10) + ".example.com/" + proptest.Word(r, 8)
		}
		if _, err := postLoginRequest(store, project.ID, request.Number, r.Intn(2) == 0, "Sign in "+body, &ActionEntry{}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("posted an empty entry for %q: %v", body, err)
		}
	})
}

// However login forms, decisions, screens and links follow one another, a
// thread has at most one pending login request in the channel.
func TestPropertyThreadKeepsOnePendingLoginRequest(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, request := needsYouRequest(t, store, "Please sign in to Discord")
		screen := 0
		steps, posts := 2+r.Intn(5), 0
		for step := 0; step < steps || posts < 2; step++ {
			switch r.Intn(4) {
			case 0:
				message, err := store.PostComputer(project.ID, "Please sign in", fmt.Sprintf("%032x", r.Int63()))
				if err != nil {
					t.Fatal(err)
				}
				screen = message.ID
				continue
			case 1:
				if _, err := store.PostMain(project.ID, "person", "Any update?", false); err != nil {
					t.Fatal(err)
				}
				continue
			}
			entry := &ActionEntry{URL: "https://example.com/" + proptest.Word(r, 10)}
			if screen != 0 && r.Intn(2) == 0 {
				entry = &ActionEntry{ComputerMessage: screen}
			}
			body := "Sign in " + proptest.Pick(r, "here", "to Discord", proptest.Word(r, 6))
			posted, err := postLoginRequest(store, project.ID, request.Number, r.Intn(2) == 0, body, entry)
			if err != nil {
				screen = 0
				continue
			}
			posts++
			if entry.ComputerMessage != 0 {
				screen = posted.ID
			}
		}
		channel, err := store.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var pending []int
		for _, message := range channel.Messages {
			form := message.Form != nil && message.Form.Number == request.Number && message.Form.State == "pending"
			decision := message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.Decision.Number == request.Number && message.Proposal.State == ProposalPending
			if form || decision {
				pending = append(pending, message.ID)
			}
		}
		if len(pending) > 1 {
			t.Fatalf("thread %d has pending login requests on messages %v", request.Number, pending)
		}
	})
}

// Replacing a pending login screen with an authorization link leaves no
// active screen for that thread, and the link's message carries no screen.
func TestPropertyURLEntryRetiresLoginScreen(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, request := needsYouRequest(t, store, "Please sign in to Discord")
		screen, err := store.PostComputer(project.ID, "Please sign in", fmt.Sprintf("%032x", r.Int63()))
		if err != nil {
			t.Fatal(err)
		}
		body := proptest.Pick(r, "Sign in here", "Please sign in to Discord")
		decision := r.Intn(2) == 0
		if _, err := postLoginRequest(store, project.ID, request.Number, decision, body, &ActionEntry{ComputerMessage: screen.ID}); err != nil {
			t.Fatal(err)
		}
		if r.Intn(3) == 0 {
			if _, err := store.PostMain(project.ID, "person", "Any update?", false); err != nil {
				t.Fatal(err)
			}
		}
		if r.Intn(2) == 0 {
			body = "Sign in " + proptest.Word(r, 6)
		}
		link, err := postLoginRequest(store, project.ID, request.Number, decision != (r.Intn(4) == 0), body, &ActionEntry{URL: "https://example.com/" + proptest.Word(r, 10)})
		if err != nil {
			t.Fatal(err)
		}
		if link.Computer != nil {
			t.Fatalf("authorization link kept the screen: %+v", link.Computer)
		}
		channel, err := store.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range channel.Messages {
			if message.Computer != nil && message.Computer.State == "active" {
				t.Fatalf("message %d still shows an active screen after the link replaced it", message.ID)
			}
		}
	})
}
