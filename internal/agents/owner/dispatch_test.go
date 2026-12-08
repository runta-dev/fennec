package owner

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-491: the agent of a thread the owner agent files follows the
// project's setting: one fixed agent, or sharing work within its pool.

func dispatchUsage(left map[string]float64) *Usage {
	u := &Usage{}
	for _, provider := range []string{"claude", "codex", "kimi-code"} {
		if l, ok := left[provider]; ok {
			u.Providers = append(u.Providers, UsageProvider{Provider: provider, Windows: []UsageWindow{{Name: "7 days", Used: 100 - l}}})
		}
	}
	return u
}

func TestPickAgent(t *testing.T) {
	now := time.Now()
	both := []board.Worker{{Agent: "claude", On: true}, {Agent: "codex", On: true}}
	multi := board.Project{Workers: both}
	single := board.Project{Workers: both, Dispatch: board.DispatchSingle, Agent: "claude"}
	chosen := board.Project{Workers: both, Dispatch: board.DispatchMultiple, Agents: []string{"kimi", "codex"}}
	cases := []struct {
		name  string
		p     board.Project
		asked string
		u     *Usage
		want  string
	}{
		{"no reading keeps the tie order", multi, "", nil, "codex"},
		{"explicit agent overrides sharing", multi, "claude", nil, "claude"},
		{"equal room goes to Codex first", multi, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 90}), "codex"},
		{"tight subscriptions are avoided", multi, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 5}), "claude"},
		{"normal and plenty share equally", multi, "", dispatchUsage(map[string]float64{"claude": 40, "codex": 95}), "codex"},
		{"explicit agent keeps tight subscription", multi, "claude", dispatchUsage(map[string]float64{"claude": 5, "codex": 95}), "claude"},
		{"everything tight falls back within the pool", multi, "", dispatchUsage(map[string]float64{"claude": 5, "codex": 5}), "codex"},
		{"missing usage remains eligible", multi, "", dispatchUsage(map[string]float64{"claude": 40}), "codex"},
		{"turned-off agent is skipped", board.Project{Workers: []board.Worker{{Agent: "claude", On: true}, {Agent: "codex"}}}, "", dispatchUsage(map[string]float64{"claude": 40, "codex": 95}), "claude"},
		{"\"multiple\" is the default", board.Project{Workers: both, Dispatch: board.DispatchMultiple}, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 90}), "codex"},
		{"single ignores room", single, "", dispatchUsage(map[string]float64{"claude": 5, "codex": 95}), "claude"},
		{"explicit agent overrides single default", single, "codex", nil, "codex"},
		{"single without an agent uses the first worker", board.Project{Workers: both, Dispatch: board.DispatchSingle}, "", nil, "claude"},
		{"explicit agent overrides enabled workers", multi, "kimi", nil, "kimi"},
		{"chosen agents: room decides within them", chosen, "", dispatchUsage(map[string]float64{"claude": 95, "codex": 95, "kimi-code": 95}), "codex"},
		{"explicit agent overrides pool", chosen, "claude", dispatchUsage(map[string]float64{"claude": 95, "codex": 95, "kimi-code": 50}), "claude"},
		{"chosen agents: no reading stays inside", chosen, "", nil, "codex"},
		{"chosen agents: all tight stays inside", chosen, "", dispatchUsage(map[string]float64{"claude": 95, "codex": 5, "kimi-code": 5}), "codex"},
		{"chosen agents: unreadable stays inside", chosen, "", dispatchUsage(map[string]float64{"claude": 95}), "codex"},
		{"chosen agents may be turned-off workers", board.Project{Workers: both, Agents: []string{"pi"}}, "", nil, "pi"},
	}
	for _, c := range cases {
		if got := pickAgent(c.p, c.asked, c.u, now, nil); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestThreadCreateFollowsDispatch(t *testing.T) {
	s, p := setup(t)
	p, err := s.UpdateProject(p.ID, json.RawMessage(`{"workers":[{"agent":"claude","on":true},{"agent":"codex","on":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	room := dispatchUsage(map[string]float64{"claude": 90, "codex": 90})
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID, Usage: func() *Usage { return room }}
	file := func(title string) board.Request {
		t.Helper()
		out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"`+title+`","body":"b"}`))
		if err != nil {
			t.Fatal(err)
		}
		var n int
		fmt.Sscanf(out, "Filed NR-%d", &n)
		r, err := s.Request(p.ID, n)
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return r
	}
	if r := file("Multiple"); r.Agent != "codex" {
		t.Fatalf("multiple: agent %q", r.Agent)
	}
	if _, err := s.UpdateProject(p.ID, json.RawMessage(`{"dispatch":"single","agent":"claude"}`)); err != nil {
		t.Fatal(err)
	}
	if r := file("Single"); r.Agent != "claude" {
		t.Fatalf("single: agent %q", r.Agent)
	}
}

func TestAntigravityDispatchWithoutQuota(t *testing.T) {
	project := board.Project{Dispatch: board.DispatchMultiple, Agents: []string{"claude", "codex", "agy"}}
	now := time.Now()
	cases := []struct {
		name  string
		asked string
		left  float64
		want  string
	}{
		{"plenty of known allowance", "", 90, "codex"},
		{"normal known allowance wins the tie", "", 40, "codex"},
		{"unknown allowance beats tight subscriptions", "", 5, "agy"},
		{"explicit agent bypasses balancing", "agy", 90, "agy"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := dispatchUsage(map[string]float64{"claude": test.left, "codex": test.left})
			if got := pickAgent(project, test.asked, usage, now, nil); got != test.want {
				t.Fatalf("agent = %q, want %q", got, test.want)
			}
		})
	}
	project.Dispatch, project.Agent = board.DispatchSingle, "agy"
	if got := pickAgent(project, "", dispatchUsage(map[string]float64{"codex": 90}), now, nil); got != "agy" {
		t.Fatalf("single agent = %q, want agy", got)
	}
}

func TestThreadCreateHonorsExplicitAgent(t *testing.T) {
	store, project := setup(t)
	if _, err := store.UpdateProject(project.ID, json.RawMessage(`{"dispatch":"single","agent":"agy"}`)); err != nil {
		t.Fatal(err)
	}
	tools := Tools{Store: store, Author: "me", Project: project.ID}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Recovery","body":"Use Codex","agent":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	var number int
	fmt.Sscanf(out, "Filed NR-%d", &number)
	request, err := store.Request(project.ID, number)
	if err != nil || request.Agent != "codex" || request.Runs[0].Agent != "codex" {
		t.Fatalf("explicit agent lost: %+v %v", request, err)
	}
}

func TestPickAgentBalancesRunningThreads(t *testing.T) {
	project := board.Project{Agents: []string{"codex", "claude", "agy"}}
	now := time.Now()
	usage := dispatchUsage(map[string]float64{"codex": 90, "claude": 40})
	loads := map[string]board.AgentLoad{
		"codex": {Running: 2}, "claude": {Running: 1}, "agy": {Running: 0},
	}
	if got := pickAgent(project, "", usage, now, loads); got != "agy" {
		t.Fatalf("unknown quota with least load: %s", got)
	}
	loads["agy"] = board.AgentLoad{Running: 3}
	if got := pickAgent(project, "", usage, now, loads); got != "claude" {
		t.Fatalf("normal quota with least load: %s", got)
	}
	usage = dispatchUsage(map[string]float64{"codex": 90, "claude": 5})
	if got := pickAgent(project, "", usage, now, loads); got != "codex" {
		t.Fatalf("tight quota must be avoided despite lower load: %s", got)
	}
	loads = map[string]board.AgentLoad{
		"codex": {LastStarted: now}, "claude": {LastStarted: now.Add(-time.Minute)}, "agy": {},
	}
	if got := pickAgent(project, "", nil, now, loads); got != "agy" {
		t.Fatalf("equal load must rotate to an unused agent: %s", got)
	}
	loads["agy"] = board.AgentLoad{LastStarted: now}
	if got := pickAgent(project, "", nil, now, loads); got != "claude" {
		t.Fatalf("equal load must rotate to oldest assignment: %s", got)
	}
}

func TestThreadDispatchBalancesConcurrentProjects(t *testing.T) {
	store, first := setup(t)
	second, err := store.CreateProject(board.Project{Name: "Second project"})
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []board.Project{first, second} {
		if _, err := store.UpdateProject(project.ID, json.RawMessage(`{"agents":["codex","claude","agy"]}`)); err != nil {
			t.Fatal(err)
		}
	}
	var group sync.WaitGroup
	for index := range 30 {
		group.Add(1)
		go func() {
			defer group.Done()
			project := first
			if index%2 == 1 {
				project = second
			}
			tools := Tools{Store: store, Project: project.ID, Author: "jordanlee"}
			if _, err := tools.Call("thread", json.RawMessage(fmt.Sprintf(`{"action":"create","title":"Concurrent %d","body":"Check sharing"}`, index))); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	counts := map[string]int{}
	for _, project := range []board.Project{first, second} {
		requests, err := store.Requests(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range requests {
			counts[request.Agent]++
		}
	}
	for _, agent := range []string{"codex", "claude", "agy"} {
		if counts[agent] != 10 {
			t.Fatalf("concurrent dispatch is unbalanced: %v", counts)
		}
	}
}

func TestThreadDispatchRotatesAfterCompletion(t *testing.T) {
	store, project := setup(t)
	if _, err := store.UpdateProject(project.ID, json.RawMessage(`{"agents":["codex","claude","agy"]}`)); err != nil {
		t.Fatal(err)
	}
	tools := Tools{Store: store, Project: project.ID, Author: "jordanlee"}
	for index, want := range []string{"codex", "claude", "agy", "codex", "claude", "agy"} {
		if _, err := tools.Call("thread", json.RawMessage(fmt.Sprintf(`{"action":"create","title":"Short task %d","body":"Check rotation"}`, index))); err != nil {
			t.Fatal(err)
		}
		request, err := store.Request(project.ID, index+1)
		if err != nil {
			t.Fatal(err)
		}
		if request.Agent != want {
			t.Fatalf("thread %d: %s, want %s", index+1, request.Agent, want)
		}
		if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Done", board.Resolved); err != nil {
			t.Fatal(err)
		}
	}
}

// FEN-743: create takes a model with its agent; the thread asks for it, and a
// model the agent lacks is refused with the board's reason, filing nothing.
func TestThreadCreateCarriesTheModel(t *testing.T) {
	store, project := setup(t)
	check := board.ModelCheck
	t.Cleanup(func() { board.ModelCheck = check })
	board.ModelCheck = func(_, agent, model string) error {
		if agent == "kimi" && model == "kimi-code/k3" {
			return nil
		}
		return fmt.Errorf("%s has no model %q; choose one of: kimi-code/k3", agent, model)
	}
	tools := Tools{Store: store, Author: "me", Project: project.ID}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Copy fix","body":"Fix the label","agent":"kimi","model":"kimi-code/k3"}`))
	if err != nil {
		t.Fatal(err)
	}
	var number int
	fmt.Sscanf(out, "Filed NR-%d", &number)
	request, err := store.Request(project.ID, number)
	if err != nil || request.Agent != "kimi" || request.Model != "kimi-code/k3" || request.Runs[0].Agent != "kimi" {
		t.Fatalf("model lost: %+v %v", request, err)
	}
	if want := "for kimi on kimi-code/k3"; !strings.Contains(out, want) {
		t.Fatalf("answer %q lacks %q", out, want)
	}
	before, _ := store.Requests(project.ID)
	for _, in := range []struct{ args, want string }{
		{`{"action":"create","title":"T","body":"B","agent":"kimi","model":"k9"}`, `no model "k9"; choose one of: kimi-code/k3`},
		{`{"action":"create","title":"T","body":"B","model":"kimi-code/k3"}`, "model needs agent"},
		{`{"action":"follow_up","ref":"NR-1","text":"x","model":"kimi-code/k3"}`, "only to action=create"},
	} {
		if _, err := tools.Call("thread", json.RawMessage(in.args)); err == nil || !strings.Contains(err.Error(), in.want) {
			t.Fatalf("%s: %v, want %q", in.args, err, in.want)
		}
	}
	if after, _ := store.Requests(project.ID); len(after) != len(before) {
		t.Fatalf("a refused model filed a thread: %d → %d", len(before), len(after))
	}
}
