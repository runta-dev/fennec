package cli

import (
	r "fennec/internal/runtime"
	"fmt"
	"testing"
)

func TestQuitCheckWithoutRunningSessionsQuitsWithoutAsking(t *testing.T) {
	terminals := []r.LocalTerminal{
		{State: "live", Title: "zsh"},
		{State: "exited", Title: "old", Labels: map[string]string{"fennec.session": "s0", "fennec.agent": "codex"}},
	}
	for _, list := range [][]r.LocalTerminal{nil, terminals} {
		check := summarizeQuitSessions(list, quitCheckLimit)
		if check.Running != 0 || len(check.Sessions) != 0 || check.More != 0 {
			t.Fatalf("no live session must mean no confirmation, got %+v", check)
		}
	}
}

func TestQuitCheckNamesRunningSessionsCapped(t *testing.T) {
	terminals := []r.LocalTerminal{{State: "live", Title: "zsh"}}
	for i := 0; i < 7; i++ {
		terminals = append(terminals, r.LocalTerminal{State: "live", Title: fmt.Sprintf("task %d", i), Labels: map[string]string{"fennec.session": fmt.Sprintf("s%d", i), "fennec.agent": "claude"}})
	}
	terminals = append(terminals, r.LocalTerminal{State: "live", Labels: map[string]string{"fennec.session": "untitled"}})
	check := summarizeQuitSessions(terminals, 5)
	if check.Running != 8 || len(check.Sessions) != 5 || check.More != 3 {
		t.Fatalf("want 8 running, 5 named, 3 more; got %+v", check)
	}
	if check.Sessions[0] != (quitSession{Name: "task 0", Agent: "claude"}) {
		t.Fatalf("first session = %+v", check.Sessions[0])
	}
	one := summarizeQuitSessions(terminals[len(terminals)-1:], 5)
	if one.Running != 1 || one.Sessions[0].Name != "untitled" || one.Sessions[0].Agent != "" {
		t.Fatalf("an untitled session falls back to its id, got %+v", one)
	}
}
