package board

import (
	"errors"
	"strings"
	"testing"
)

func TestLoginRequestRequiresEntry(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Please sign in to Discord")
	for _, body := range []string{"Sign in using message #2369", "请去上面那条扫码登录", "Authorize the account", "Scan the QR code", "见 #2369", "See #2369", "Use the message above", "请操作上面那条"} {
		if _, err := store.PostForm(project.ID, body, MessageForm{Kind: "task", Number: request.Number}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("form accepted missing entry %q: %v", body, err)
		}
		if _, err := store.PostDecision(project.ID, request.Number, body, Decision{Kind: DecisionAction, Reply: "Done"}, 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("decision accepted missing entry %q: %v", body, err)
		}
	}
	channel, _ := store.Main(project.ID)
	if len(channel.Messages) != 0 {
		t.Fatal("rejected requests mutated channel")
	}
	message, err := store.PostForm(project.ID, "Sign in here", MessageForm{Kind: "task", Number: request.Number, Entry: &ActionEntry{URL: "https://discord.com/login"}})
	if err != nil || !strings.Contains(message.Body, "https://discord.com/login") {
		t.Fatalf("authorization URL absent: %+v %v", message, err)
	}
}

func TestLoginScreenAndConfirmationShareLatestMessage(t *testing.T) {
	for _, decision := range []bool{false, true} {
		t.Run(map[bool]string{false: "form", true: "decision"}[decision], func(t *testing.T) {
			store := testStore(t)
			project, request := needsYouRequest(t, store, "Please sign in to Discord")
			screen, err := store.PostComputer(project.ID, "Please sign in", strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			post := func(id int) (MainMessage, error) {
				entry := &ActionEntry{ComputerMessage: id}
				if decision {
					return store.PostDecision(project.ID, request.Number, "请在这里扫码登录", Decision{Kind: DecisionAction, Reply: "Done", Entry: entry}, 0)
				}
				return store.PostForm(project.ID, "请在这里扫码登录", MessageForm{Kind: "task", Number: request.Number, Entry: entry})
			}
			combined, err := post(screen.ID)
			if err != nil || combined.ID != screen.ID || combined.Computer == nil || combined.Body != "请在这里扫码登录" {
				t.Fatalf("did not attach to worker screen: %+v %v", combined, err)
			}
			channel, _ := store.Main(project.ID)
			if len(channel.Messages) != 1 {
				t.Fatal("duplicate request")
			}
			_, err = store.PostComputer(project.ID, "Unrelated screen", strings.Repeat("b", 32))
			if err != nil {
				t.Fatal(err)
			}
			latest, err := post(screen.ID)
			if err != nil || latest.ID <= combined.ID || latest.Computer == nil || latest.Computer.State != "active" {
				t.Fatalf("old screen was not presented again: %+v %v", latest, err)
			}
			old := decisionMessage(t, store, project.ID, screen.ID)
			channel, _ = store.Main(project.ID)
			for _, message := range channel.Messages {
				if message.Computer != nil && message.Computer.ID == screen.Computer.ID {
					if message.ID != latest.ID {
						t.Fatal("an older browser service would finish the retired presentation instead of the latest request")
					}
					break
				}
			}
			if old.Computer.State != "done" || old.Form != nil && old.Form.State != "closed" || old.Proposal != nil && old.Proposal.State != ProposalClosed {
				t.Fatal("old request remains actionable")
			}
			if _, err := post(screen.ID); !errors.Is(err, ErrInvalid) {
				t.Fatalf("accepted retired screen: %v", err)
			}
			if err := store.FinishComputer(project.ID, screen.Computer.ID, "done"); err != nil {
				t.Fatal(err)
			}
			if got := decisionMessage(t, store, project.ID, latest.ID); got.Computer.State != "done" {
				t.Fatal("completion did not reach moved screen")
			}
		})
	}
}

func TestActionEntryRejectsInvalidTargets(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Sign in")
	for _, entry := range []*ActionEntry{{}, {ComputerMessage: -1}, {ComputerMessage: 42}, {URL: "javascript:alert(1)"}, {URL: "https://user:password@example.com"}, {URL: "https://example.com", ComputerMessage: 1}} {
		if _, err := store.PostForm(project.ID, "Sign in", MessageForm{Kind: "task", Number: request.Number, Entry: entry}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %+v: %v", entry, err)
		}
	}
}

func TestLoginEntryRefreshClosesPreviousRequest(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Sign in")
	first, err := store.PostForm(project.ID, "Sign in", MessageForm{Kind: "task", Number: request.Number, Entry: &ActionEntry{URL: "https://example.com/old"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PostComputer(project.ID, "Unrelated screen", strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	latest, err := store.PostForm(project.ID, "Sign in", MessageForm{Kind: "task", Number: request.Number, Entry: &ActionEntry{URL: "https://example.com/new"}})
	if err != nil || latest.ID <= first.ID {
		t.Fatalf("renewed URL remained in old message: %+v %v", latest, err)
	}
	if got := decisionMessage(t, store, project.ID, first.ID); got.Form.State != "closed" {
		t.Fatal("old URL request remains pending")
	}
	repeated, err := store.PostForm(project.ID, "Sign in", MessageForm{Kind: "task", Number: request.Number, Entry: &ActionEntry{URL: "https://example.com/new"}})
	if err != nil || repeated.ID != latest.ID {
		t.Fatalf("unchanged login request duplicated: %+v %v", repeated, err)
	}
	screen, err := store.PostComputer(project.ID, "Sign in", strings.Repeat("c", 32))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PostDecision(project.ID, request.Number, "Sign in", Decision{Kind: DecisionAction, Reply: "Done", Entry: &ActionEntry{ComputerMessage: screen.ID}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := decisionMessage(t, store, project.ID, latest.ID); got.Form.State != "closed" {
		t.Fatal("switching from form to screen decision left two requests")
	}
	link, err := store.PostDecision(project.ID, request.Number, "Sign in", Decision{Kind: DecisionAction, Reply: "Done", Entry: &ActionEntry{URL: "https://example.com/replacement"}}, 0)
	if err != nil || link.Computer != nil || link.ID <= screen.ID {
		t.Fatalf("URL retained an obsolete screen: %+v %v", link, err)
	}
	if got := decisionMessage(t, store, project.ID, screen.ID); got.Computer.State != "done" || got.Proposal.State != ProposalClosed {
		t.Fatal("replaced screen is still actionable")
	}
}
