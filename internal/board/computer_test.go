package board

import "testing"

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
	if _, err := store.PostComputer(project.ID, "Sign in", "../../other"); err == nil {
		t.Fatal("accepted invalid browser identifier")
	}
}
