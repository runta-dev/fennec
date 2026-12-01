package board

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgendaUpdateSnapshots(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Snapshot history"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFixedKnowledge(project.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.KnowledgePath(project.ID), "AGENDA.md")
	versions := []string{"# Agenda\n\n- [ ] Original", "# Agenda\n\n- [ ] First", "# Agenda\n\n- [ ] Second", "# Agenda\n\n- [ ] Original"}
	for _, body := range versions {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := store.noteMainAgenda(project.ID); err != nil {
			t.Fatal(err)
		}
		if err := store.noteMainAgenda(project.ID); err != nil {
			t.Fatal(err)
		}
	}
	channel, err := store.Main(project.ID)
	if err != nil || len(channel.Messages) != 3 {
		t.Fatalf("channel: %+v, %v", channel, err)
	}
	for index, message := range channel.Messages {
		update, err := store.MainAgendaUpdate(project.ID, message.ID)
		if err != nil || !update.Available || update.Before != versions[index] || update.After != versions[index+1] {
			t.Fatalf("event %d: %+v, %v", message.ID, update, err)
		}
	}
	legacy, err := store.MainAgendaUpdate(project.ID, 999)
	if err != nil || legacy.Available {
		t.Fatalf("legacy: %+v, %v", legacy, err)
	}
	_, version, err := store.agendaSnapshot(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(store.agendaSnapshotPath(project.ID, version)); err != nil {
		t.Fatal(err)
	}
	missing, err := store.MainAgendaUpdate(project.ID, channel.Messages[2].ID)
	if err != nil || missing.Available {
		t.Fatalf("missing: %+v, %v", missing, err)
	}
	if err := store.noteMainAgenda(project.ID); err != nil {
		t.Fatal(err)
	}
	channel, err = store.Main(project.ID)
	if err != nil || len(channel.Messages) != 3 {
		t.Fatalf("snapshot reseeding duplicated event: %+v, %v", channel, err)
	}
}
