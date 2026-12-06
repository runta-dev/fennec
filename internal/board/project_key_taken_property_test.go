package board

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Renaming a project over HTTP to a key any other project has, live or
// deleted, answers 409 with code key_taken and leaves the key unchanged.
func TestPropertyRenameToTakenKeyAnswersKeyTaken(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		s := Store{Home: t.TempDir(), Role: proptest.Pick(r, "cloud", "local")}
		var projects []Project
		for range 2 + r.Intn(3) {
			p, err := s.CreateProject(Project{Name: proptest.Word(r, 10)})
			if err != nil {
				t.Fatal(err)
			}
			projects = append(projects, p)
		}
		target := projects[0]
		other := projects[1+r.Intn(len(projects)-1)]
		if r.Intn(2) == 0 {
			if err := s.DeleteProject(other.ID); err != nil {
				t.Fatal(err)
			}
		}
		patch := func(key string) *httptest.ResponseRecorder {
			body, _ := json.Marshal(map[string]string{"key": key})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPatch, "/v1/projects/"+target.ID, strings.NewReader(string(body)))
			request.Host = "board.fennec"
			s.Handler().ServeHTTP(recorder, request)
			return recorder
		}
		answer := patch(other.Key)
		var decoded struct{ Error, Code string }
		_ = json.Unmarshal(answer.Body.Bytes(), &decoded)
		if answer.Code != http.StatusConflict || decoded.Code != KeyTaken {
			t.Fatalf("rename %s to %s: HTTP %d %s", target.Key, other.Key, answer.Code, answer.Body.String())
		}
		if p, err := s.Project(target.ID); err != nil || p.Key != target.Key {
			t.Fatalf("key after a refused rename: %q %v, want %q", p.Key, err, target.Key)
		}
		if own := patch(target.Key); own.Code != http.StatusOK {
			t.Fatalf("saving the project's own key: HTTP %d %s", own.Code, own.Body.String())
		}
	})
}
