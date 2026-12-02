package board

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestMainAgendaChanges(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Agenda events"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFixedKnowledge(project.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.KnowledgePath(project.ID), "AGENDA.md")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	note := func(want int) {
		t.Helper()
		if _, err := store.NoteMainEvents(project.ID); err != nil {
			t.Fatal(err)
		}
		channel, err := store.Main(project.ID)
		if err != nil || len(channel.Messages) != want {
			t.Fatalf("messages = %d, want %d, err %v", len(channel.Messages), want, err)
		}
		if len(channel.MainPending()) != 0 {
			t.Fatal("agenda updates must not wake the owner and cause an update loop")
		}
		for _, message := range channel.Messages {
			if !message.System || message.Author != "agenda" || message.Event != nil {
				t.Fatalf("not a badge-free agenda event: %+v", message)
			}
		}
	}
	write("---\ntitle: Agenda\n---\n\n# Agenda\n\n- [ ] First goal\n")
	note(0)
	write("---\ntitle: Agenda\ngenerated: today\n---\n\n# Agenda\n\n- [ ] First goal\n\n")
	note(0)
	write("# Agenda\n\n- [x] First goal\n")
	note(1)
	note(1)
	if _, _, err := store.EditKnowledge(project.ID, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeReplace, Old: "First goal", Text: "Second goal", By: "test"}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for index := 0; index < 8; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := store.noteMainAgenda(project.ID); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	note(2)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(strings.ReplaceAll(string(data), "\n", "\r\n"))
	note(2)
	write("# Agenda\n\n- [x] First goal\n")
	note(3)
	history, err := store.MainHistory(project.ID, dayOf(MainMessage{At: store.now()}))
	if err != nil || len(history) != 3 {
		t.Fatalf("history = %d, %v", len(history), err)
	}
}

func TestMainAgendaRepairsLegacyHistory(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Legacy agenda events"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFixedKnowledge(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.NoteMainEvents(project.ID); err != nil {
		t.Fatal(err)
	}
	_, err = store.changeMain(project.ID, func(channel *MainChannel) error {
		for _, state := range []string{"", "agenda_updated"} {
			channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor,
				Agent: true, System: true, Body: "Agenda updated", At: store.now(), Event: &MainEvent{State: state}})
			channel.Next++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for iteration := 0; iteration < 2; iteration++ {
		if _, err := store.NoteMainEvents(project.ID); err != nil {
			t.Fatal(err)
		}
		channel, err := store.Main(project.ID)
		if err != nil || len(channel.Messages) != 2 || channel.Next != 3 || channel.Ends[agendaVersionKey] == "" {
			t.Fatalf("repair lost IDs or baseline: %+v, %v", channel, err)
		}
		history, err := store.MainHistory(project.ID, dayOf(MainMessage{At: store.now()}))
		if err != nil || len(history) != 2 {
			t.Fatalf("history = %+v, %v", history, err)
		}
		for _, message := range append(channel.Messages, history...) {
			if message.Author != "agenda" || message.Event != nil || !message.System || !message.Agent {
				t.Fatalf("old client would render a thread: %+v", message)
			}
		}
	}
	if legacyAgendaEvent(MainMessage{Author: MainEventAuthor, System: true, Body: "Other event", Event: &MainEvent{}}) {
		t.Fatal("must not hide an unrelated zero-number event")
	}
}
