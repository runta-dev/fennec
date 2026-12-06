package board

import (
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// The query-free skill route hands every known agent and existing project to
// the skill list, and refuses an unknown agent or project.
func TestPropertyProjectSkillRouteReachesSkillList(t *testing.T) {
	old := Skills
	t.Cleanup(func() { Skills = old })
	var gotAgent, gotProject string
	Skills = func(_ context.Context, _ string, agent string, p Project) any {
		gotAgent, gotProject = agent, p.ID
		return []string{"skill-" + agent}
	}
	s := testStore(t)
	var projects []string
	for _, name := range []string{"Skills", "Second"} {
		p, err := s.CreateProject(Project{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		projects = append(projects, p.ID)
	}
	var agents []string
	for a := range Agents {
		agents = append(agents, a)
	}
	slices.Sort(agents)
	handler := s.Handler()
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		agent, project := proptest.Pick(r, agents...), proptest.Pick(r, projects...)
		known := true
		switch r.Intn(4) {
		case 0:
			agent, known = "x"+proptest.Word(r, 6), false
		case 1:
			project, known = "missing-"+proptest.Word(r, 6), false
		}
		gotAgent, gotProject = "", ""
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/projects/"+project+"/skills/"+agent, nil))
		if !known {
			if rec.Code == http.StatusOK {
				t.Fatalf("%s/%s answered 200: %s", project, agent, rec.Body)
			}
			return
		}
		var body struct{ Skills []string }
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || !slices.Equal(body.Skills, []string{"skill-" + agent}) {
			t.Fatalf("%s/%s: %d %s", project, agent, rec.Code, rec.Body)
		}
		if gotAgent != agent || gotProject != project {
			t.Fatalf("%s/%s listed skills of %s/%s", project, agent, gotProject, gotAgent)
		}
	})
}
