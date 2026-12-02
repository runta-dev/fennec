package owner

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-491: the agent of a thread the owner agent files follows the
// project's setting: one fixed agent, or the one with the most room.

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
		{"no reading takes the first agent", multi, "", nil, "claude"},
		{"no reading keeps the asked agent", multi, "claude", nil, "claude"},
		{"equal room goes to Codex first", multi, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 90}), "codex"},
		{"more room wins over the order", multi, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 10}), "claude"},
		{"asked agent with room is kept", multi, "claude", dispatchUsage(map[string]float64{"claude": 60, "codex": 95}), "claude"},
		{"asked agent that is tight moves", multi, "claude", dispatchUsage(map[string]float64{"claude": 5, "codex": 95}), "codex"},
		{"everything tight keeps the asked agent", multi, "claude", dispatchUsage(map[string]float64{"claude": 5, "codex": 5}), "claude"},
		{"signed-out agent is skipped", multi, "", dispatchUsage(map[string]float64{"claude": 40}), "claude"},
		{"turned-off agent is skipped", board.Project{Workers: []board.Worker{{Agent: "claude", On: true}, {Agent: "codex"}}}, "", dispatchUsage(map[string]float64{"claude": 40, "codex": 95}), "claude"},
		{"\"multiple\" is the default", board.Project{Workers: both, Dispatch: board.DispatchMultiple}, "", dispatchUsage(map[string]float64{"claude": 90, "codex": 90}), "codex"},
		{"single ignores room", single, "", dispatchUsage(map[string]float64{"claude": 5, "codex": 95}), "claude"},
		{"single ignores the asked agent", single, "codex", nil, "claude"},
		{"single without an agent uses the first worker", board.Project{Workers: both, Dispatch: board.DispatchSingle}, "codex", nil, "claude"},
		{"older projects keep an asked agent outside the workers", multi, "kimi", nil, "kimi"},
		{"chosen agents: room decides within them", chosen, "", dispatchUsage(map[string]float64{"claude": 95, "codex": 95, "kimi-code": 95}), "codex"},
		{"chosen agents: an asked agent outside them is not used", chosen, "claude", dispatchUsage(map[string]float64{"claude": 95, "codex": 95, "kimi-code": 50}), "codex"},
		{"chosen agents: no reading stays inside", chosen, "claude", nil, "kimi"},
		{"chosen agents: all tight stays inside", chosen, "claude", dispatchUsage(map[string]float64{"claude": 95, "codex": 5, "kimi-code": 5}), "codex"},
		{"chosen agents: unreadable stays inside", chosen, "", dispatchUsage(map[string]float64{"claude": 95}), "kimi"},
		{"chosen agents may be turned-off workers", board.Project{Workers: both, Agents: []string{"pi"}}, "", nil, "pi"},
	}
	for _, c := range cases {
		if got := pickAgent(c.p, c.asked, c.u, now); got != c.want {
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
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID, Usage: func() *Usage { return room }}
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
		{"unknown allowance beats tight subscriptions", "codex", 5, "agy"},
		{"explicit Antigravity selection is retained", "agy", 90, "agy"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			usage := dispatchUsage(map[string]float64{"claude": test.left, "codex": test.left})
			if got := pickAgent(project, test.asked, usage, now); got != test.want {
				t.Fatalf("agent = %q, want %q", got, test.want)
			}
		})
	}
	project.Dispatch, project.Agent = board.DispatchSingle, "agy"
	if got := pickAgent(project, "codex", dispatchUsage(map[string]float64{"codex": 90}), now); got != "agy" {
		t.Fatalf("single agent = %q, want agy", got)
	}
}
