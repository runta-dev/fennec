package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveAgendaHistoryAlignmentAndIsolation(t *testing.T) {
	for _, language := range []string{"en", "zh"} {
		t.Run(language, func(t *testing.T) {
			store := testStore(t)
			project, _ := store.CreateProject(Project{Name: "Archive"})
			other, _ := store.CreateProject(Project{Name: "Unchanged"})
			title := AgendaTitle(language, AgendaDone)
			for _, id := range []string{project.ID, other.ID} {
				_, _, err := store.EditKnowledge(id, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeRewrite,
					Text: "# Agenda\n\n## Goal\n\nKeep this goal\n\n## " + title + "\n\n- [x] Completed item\n  - [x] Details\n\n### Milestone\n\nFinished\n\n## Now\n\n- [ ] Next task\n", Why: "fixture"})
				if err != nil {
					t.Fatal(err)
				}
			}
			_, before, _ := store.KnowledgeDoc(project.ID, AgendaDoc)
			request := httptest.NewRequest(http.MethodPost, "/v1/projects/"+project.ID+"/agenda/archive", nil)
			request.Host = "board.fennec"
			response := httptest.NewRecorder()
			store.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("%d: %s", response.Code, response.Body.String())
			}
			var doc Concept
			if err := json.Unmarshal(response.Body.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(doc.Body, "Completed item") || strings.Contains(doc.Body, "Finished") ||
				!strings.Contains(doc.Body, "## "+title+"\n") || !strings.Contains(doc.Body, "Keep this goal") || !strings.Contains(doc.Body, "- [ ] Next task") {
				t.Fatalf("unexpected archive: %s", doc.Body)
			}
			if len(doc.Sections) != 3 || doc.Sections[1].Role != AgendaDone || doc.Sections[1].Body != "" {
				t.Fatalf("sections: %+v", doc.Sections)
			}
			changes, err := store.KnowledgeChanges(project.ID, AgendaDoc)
			if err != nil || len(changes) != 2 {
				t.Fatalf("history: %+v %v", changes, err)
			}
			change := changes[len(changes)-1]
			if change.By != "user" || change.Action != KnowledgeArchiveDone || change.Why == "" {
				t.Fatalf("change: %+v", change)
			}
			snapshot, err := os.ReadFile(filepath.Join(store.KnowledgePath(project.ID), change.Before))
			if err != nil || string(snapshot) != before {
				t.Fatalf("snapshot: %v", err)
			}
			book, err := store.WatcherBook(project.ID)
			if err != nil || book.Agenda == nil || book.Agenda.Aligned.IsZero() {
				t.Fatalf("alignment: %+v %v", book.Agenda, err)
			}
			if _, err := store.ArchiveAgenda(project.ID); err != nil {
				t.Fatal(err)
			}
			after, _ := store.KnowledgeChanges(project.ID, AgendaDoc)
			if len(after) != len(changes) {
				t.Fatal("repeat archive added history")
			}
			untouched, _ := store.Agenda(other.ID)
			if !strings.Contains(untouched.Body, "Completed item") {
				t.Fatal("changed another project")
			}
		})
	}
}

func TestLegacyNextHeadingsKeepTheirContent(t *testing.T) {
	for _, title := range []string{"Upcoming milestones", "\u540e\u7eed\u91cc\u7a0b\u7891"} {
		sections := agendaSections("# Agenda\n\n## " + title + "\n\n- [ ] Keep this milestone\n  - [ ] And its details\n")
		if len(sections) != 1 || sections[0].Role != AgendaNext || sections[0].Body != "- [ ] Keep this milestone\n  - [ ] And its details" {
			t.Errorf("%s: %+v", title, sections)
		}
	}
}

func TestArchiveAgendaIgnoresFencedHeadingsAndHandlesDuplicates(t *testing.T) {
	body := "# Agenda\n\n## Goal\n\n```md\n## Recently done\n- example\n```\n\n## Recently done\n\n- [x] One\n\n## Recently done\n\n- [x] Two\n\n## Now\n\n- [ ] Keep\n"
	got, _, err := applyKnowledgeEdit(body, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeArchiveDone})
	if err != nil || strings.Contains(got, "[x]") || !strings.Contains(got, "- example") || !strings.Contains(got, "- [ ] Keep") || strings.Count(got, "## Recently done") != 3 {
		t.Fatalf("%s: %v", got, err)
	}
}

func TestArchiveAgendaRejectsUnknownProjectAndOtherDocuments(t *testing.T) {
	store := testStore(t)
	if _, err := store.ArchiveAgenda("missing"); err == nil {
		t.Fatal("missing project succeeded")
	}
	project, _ := store.CreateProject(Project{Name: "Archive"})
	if _, _, err := store.EditKnowledge(project.ID, KnowledgeEdit{ID: TasteDoc, Action: KnowledgeArchiveDone}); err == nil {
		t.Fatal("archived taste")
	}
}

func TestReorderAgendaObjectivesPreservesIDsAndFormatting(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "OKR"})
	body := "# Agenda\n\n## OKR\n\n- [ ] O1 First objective\n  - [ ] KR1 Metric one\n  - [x] KR2 Metric two\n- [ ] O2 Second objective\n  - [ ] KR1 Metric three\n- [ ] O3 Third objective\n  - [ ] KR1 Metric four\n\n## Working\n\n- [ ] [O1·KR1] Work item\n"
	if _, _, err := store.EditKnowledge(project.ID, KnowledgeEdit{ID: AgendaDoc, Action: KnowledgeRewrite, Text: body, Why: "fixture"}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/projects/"+project.ID+"/agenda/objectives/order", strings.NewReader(`{"order":["O3","O1","O2"]}`))
	req.Host = "board.fennec"
	resp := httptest.NewRecorder()
	store.Handler().ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("%d: %s", resp.Code, resp.Body.String())
	}
	var doc Concept
	if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Sections) == 0 || len(doc.Sections[0].Objectives) != 3 {
		t.Fatalf("objectives: %+v", doc.Sections)
	}
	got := []string{doc.Sections[0].Objectives[0].ID, doc.Sections[0].Objectives[1].ID, doc.Sections[0].Objectives[2].ID}
	if strings.Join(got, ",") != "O3,O1,O2" {
		t.Fatalf("order=%v, body=%s", got, doc.Body)
	}
	if !strings.Contains(doc.Body, "## Working\n\n- [ ] [O1·KR1] Work item") {
		t.Fatalf("working section altered: %s", doc.Body)
	}
	// Repeat with same order is idempotent and does not error.
	if _, err := store.ReorderAgendaObjectives(project.ID, []string{"O3", "O1", "O2"}); err != nil {
		t.Fatalf("repeat reorder failed: %v", err)
	}
}
