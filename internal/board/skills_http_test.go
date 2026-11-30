package board

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// FEN-271: the desktop reaches the board through its daemon, which forwards
// only plain paths, so the skill list has a route without a query string.
func TestProjectSkillsRoute(t *testing.T) {
	old := Skills
	defer func() { Skills = old }()
	var gotAgent, gotProject string
	Skills = func(_ context.Context, _ string, agent string, p Project) any {
		gotAgent, gotProject = agent, p.ID
		return []string{"imagegen"}
	}
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Skills"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://board.fennec"+path, nil))
		return response
	}
	response := get("/v1/projects/" + p.ID + "/skills/codex")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "imagegen") || gotAgent != "codex" || gotProject != p.ID {
		t.Fatalf("%d %s agent=%q project=%q", response.Code, response.Body, gotAgent, gotProject)
	}
	if response := get("/v1/projects/" + p.ID + "/skills/nobody"); response.Code == http.StatusOK {
		t.Fatalf("unknown agent: %d", response.Code)
	}
	if response := get("/v1/projects/missing/skills/codex"); response.Code == http.StatusOK {
		t.Fatalf("unknown project: %d", response.Code)
	}
}
