package board

import (
	"strings"
	"testing"
)

func TestComputerMessageCompletion(t *testing.T) {
	store, project := watcherProject(t)
	id := "0123456789abcdef0123456789abcdef"
	message, err := store.PostComputer(project.ID, "Sign in to continue", id)
	if err != nil {
		t.Fatal(err)
	}
	if !message.Agent || message.Computer.State != "active" {
		t.Fatalf("unexpected message: %+v", message)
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
	restored, err := store.Main(project.ID)
	if err != nil || restored.Messages[0].Computer == nil {
		t.Fatalf("legacy writer lost browser state: %v", err)
	}
	if err := store.FinishComputer(project.ID, id, "done"); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishComputer(project.ID, id, "done"); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishComputer(project.ID, "missing", "done"); err == nil {
		t.Fatal("accepted missing message")
	}
	if err := store.FinishComputer(project.ID, id, "active"); err == nil {
		t.Fatal("reopened completed browser")
	}
	finished, err := store.Main(project.ID)
	if err != nil || finished.Messages[0].Computer.State != "done" {
		t.Fatalf("completion was lost: %v", err)
	}
	if restored.Stamp() == finished.Stamp() {
		t.Fatal("completion did not invalidate channel stamp")
	}
	delta := finished.After(message.ID)
	if len(delta.Messages) != 1 || delta.Messages[0].Computer.State != "done" {
		t.Fatal("incremental read lost completion")
	}
	if _, err := store.PostComputer(project.ID, "Sign in", "../../other"); err == nil {
		t.Fatal("accepted invalid browser identifier")
	}
}

func TestAnsweredComputerStates(t *testing.T) {
	for _, state := range []string{"submitted", "closed"} {
		channel := MainChannel{Messages: []MainMessage{
			{Computer: &ComputerMessage{ID: "form", State: "active"}, Form: &MessageForm{State: state}},
			{Computer: &ComputerMessage{ID: "other", State: "active"}, Form: &MessageForm{State: "pending"}},
		}}
		finishAnsweredComputers(&channel)
		if channel.Messages[0].Computer.State != "done" || channel.Messages[1].Computer.State != "active" {
			t.Fatalf("unexpected states: %+v", channel)
		}
	}
	for _, state := range []string{ProposalApproved, ProposalRejected, ProposalClosed} {
		channel := MainChannel{Messages: []MainMessage{{Computer: &ComputerMessage{State: "active"}, Proposal: &WatcherProposal{State: state}}}}
		finishAnsweredComputers(&channel)
		if channel.Messages[0].Computer.State != "done" {
			t.Fatalf("decision %s left screen active", state)
		}
	}
}

func TestPostComputerRetiresEarlierActiveScreen(t *testing.T) {
	store, project := watcherProject(t)
	firstID := strings.Repeat("a", 32)
	secondID := strings.Repeat("b", 32)
	first, err := store.PostComputer(project.ID, "Sign in to Stripe", firstID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.PostComputer(project.ID, "Sign in to Metronome", secondID)
	if err != nil {
		t.Fatal(err)
	}
	if firstState, err := store.ComputerState(project.ID, firstID); err != nil || firstState != "done" {
		t.Fatalf("earlier screen state = %q, err = %v; want done", firstState, err)
	}
	if secondState, err := store.ComputerState(project.ID, secondID); err != nil || secondState != "active" {
		t.Fatalf("latest screen state = %q, err = %v; want active", secondState, err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	delta := channel.After(first.ID)
	if len(delta.Messages) != 2 || delta.Messages[0].ID != first.ID || delta.Messages[0].Computer.State != "done" || delta.Messages[1].ID != second.ID || delta.Messages[1].Computer.State != "active" {
		t.Fatalf("incremental read did not deliver retired and active screens: %+v", delta.Messages)
	}
}

func TestStaleThreadClosesActiveComputerAndDecision(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Sign in to Stripe")
	firstID := strings.Repeat("c", 32)
	screen, err := store.PostComputerForThread(project.ID, "Sign in to Stripe", firstID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Change(project.ID, request.Number, Resolved); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Messages[0].ID != screen.ID || channel.Messages[0].Computer.State != "done" {
		t.Fatalf("resolved thread left standalone screen active: %+v", channel.Messages[0].Computer)
	}

	store2 := testStore(t)
	proj2, req2 := needsYouRequest(t, store2, "Sign in to Metronome")
	secondID := strings.Repeat("d", 32)
	screen2, err := store2.PostComputer(proj2.ID, "Sign in to Metronome", secondID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store2.PostDecision(proj2.ID, req2.Number, "Sign in to Metronome", Decision{Kind: DecisionAction, Reply: "Done", Entry: &ActionEntry{ComputerMessage: screen2.ID}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store2.FollowUp(proj2.ID, req2.Number, "person", "Skip Metronome", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store2.Main(proj2.ID); err != nil {
		t.Fatal(err)
	}
	if state, err := store2.ComputerState(proj2.ID, secondID); err != nil || state != "done" {
		t.Fatalf("steered thread left decision screen active: state=%q err=%v", state, err)
	}
}
