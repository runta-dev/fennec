package board

import (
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
