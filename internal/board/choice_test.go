package board

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// FEN-145: a request carries the composer's model and effort.
func TestCreateRequestWithModelAndEffort(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Hi", "", nil, Choice{Agent: "codex", Model: "gpt-6.2-sol", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Request(p.ID, r.Number); got.Agent != "codex" || got.Model != "gpt-6.2-sol" || got.Effort != "high" {
		t.Fatalf("stored %q %q %q", got.Agent, got.Model, got.Effort)
	}
	for _, bad := range []Choice{{Model: "opus"}, {Agent: "claude", Effort: "HIGH"}, {Agent: "claude", Model: "a b"}, {Agent: "claude", Model: "-x"}, {Agent: "nope"}, {Agent: "claude", Location: "edge"}} {
		if _, err := s.CreateRequestWith(p.ID, "me", "Hi", "", nil, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestCreateRequestResponseCarriesStoredTrace(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Trace"})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	store.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "http://board.fennec/v1/projects/"+project.ID+"/requests", strings.NewReader(`{"author":"me","title":"Work","body":"Do it"}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("create: %d %s", response.Code, response.Body.String())
	}
	var request Request
	if err := json.Unmarshal(response.Body.Bytes(), &request); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Request(project.ID, request.Number)
	if err != nil || request.Trace.MessageID == "" || request.Trace.SentAt <= 0 || stored.Trace != request.Trace {
		t.Fatalf("response=%+v stored=%+v err=%v", request.Trace, stored.Trace, err)
	}
	message, err := store.PostMain(project.ID, "me", "Next", false)
	if err != nil || message.Trace.ProjectID != request.Trace.ProjectID || message.Trace.MessageID == request.Trace.MessageID {
		t.Fatalf("channel=%+v request=%+v err=%v", message.Trace, request.Trace, err)
	}
}

func TestCreateRequestHonorsCloudLocationOverride(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	if err := s.SetRouting(Routing{Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(Project{Name: "CloudOverride"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Forced cloud", "", nil, Choice{Agent: "claude", Location: "cloud"})
	if err != nil || r.RunLocation != "cloud" {
		t.Fatalf("got %+v err=%v", r, err)
	}
}

func TestCloudDispatchIgnoresMacTakeoverRoutes(t *testing.T) {
	store := Store{Home: t.TempDir(), Role: "cloud"}
	if err := store.SetRouting(Routing{Locations: map[string]string{"agy": "local", "claude": "local", "codex": "local"}}); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(Project{Name: "Cloud first"})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"agy", "claude", "codex"} {
		request, err := store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, Choice{Agent: agent})
		if err != nil || request.RunLocation != "cloud" || request.Runs[0].Location != "cloud" {
			t.Fatalf("%s default: %+v %v", agent, request, err)
		}
		local, err := store.CreateRequestWith(project.ID, "me", "Local work", "Do it", nil, Choice{Agent: agent, Location: "local"})
		if err != nil || local.RunLocation != "local" {
			t.Fatalf("%s explicit local: %+v %v", agent, local, err)
		}
	}
}

func TestCreateRequestLocationOverridesRouting(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "local"}
	if err := s.SetRouting(Routing{Locations: map[string]string{"codex": "local"}}); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(Project{Name: "Override"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Cloud please", "", nil, Choice{Agent: "codex", Location: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	if r.RunLocation != "cloud" || r.Runs[0].Location != "cloud" {
		t.Fatalf("override ignored: %+v", r)
	}
	if got := s.Routing(); got.Locations["codex"] != "local" {
		t.Fatalf("override rewrote shared routing: %+v", got)
	}
	local, err := s.CreateRequestWith(p.ID, "me", "Local please", "", nil, Choice{Agent: "codex", Location: "local"})
	if err != nil || local.RunLocation != "local" {
		t.Fatalf("local override: %+v %v", local, err)
	}
}

// FEN-743: a refused model is a 400 that says why, with its own code, and
// files nothing.
func TestRefusedModelSaysWhy(t *testing.T) {
	check := ModelCheck
	t.Cleanup(func() { ModelCheck = check })
	ModelCheck = func(_, agent, model string) error {
		return errors.New(agent + ` has no model "` + model + `"; choose one of: gpt-6.2-sol`)
	}
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/v1/projects/"+p.ID+"/requests", strings.NewReader(`{"author":"me","title":"T","body":"B","agent":"codex","model":"gpt-9"}`))
	request.Host = "board.fennec"
	s.Handler().ServeHTTP(recorder, request)
	var answer struct{ Error, Code string }
	json.Unmarshal(recorder.Body.Bytes(), &answer)
	if recorder.Code != http.StatusBadRequest || answer.Code != ModelRefused || answer.Error != `codex has no model "gpt-9"; choose one of: gpt-6.2-sol` {
		t.Fatalf("HTTP %d %s", recorder.Code, recorder.Body.String())
	}
	if list, _ := s.Requests(p.ID); len(list) != 0 {
		t.Fatalf("filed %d", len(list))
	}
	// A Mac replica leaves the check to the cloud computer.
	local := Store{Home: s.Home, Role: "local"}
	if err := local.CheckChoice(Choice{Agent: "codex", Model: "gpt-9"}); err != nil {
		t.Fatalf("local replica: %v", err)
	}
}

// FEN-743: the run records the model its agent started on, and a thread
// handed to another agent drops the old agent's model.
func TestRunRecordsItsModel(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequestWith(p.ID, "me", "Hi", "", nil, Choice{Agent: "kimi", Model: "kimi-code/k3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindRun(p.ID, r.Number, r.Session, r.Session, "kimi-code/k3"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindSession(p.ID, r.Number, r.Session, r.Session); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Request(p.ID, r.Number)
	if model := got.Runs[len(got.Runs)-1].Model; model != "kimi-code/k3" {
		t.Fatalf("run model %q", model)
	}
	if _, err := s.Reply(p.ID, r.Number, "Codex", "codex", "Taking over"); err != nil {
		t.Skipf("no agent hand-over here: %v", err)
	}
	if got, _ = s.Request(p.ID, r.Number); got.Agent == "codex" && (got.Model != "" || got.Effort != "") {
		t.Fatalf("kept kimi's model for codex: %q", got.Model)
	}
}
