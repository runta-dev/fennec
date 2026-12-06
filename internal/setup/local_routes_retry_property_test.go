package setup

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Each agent's Magpie model query is retried exactly once: a query that fails
// once still yields the agent's route, and only two failures in a row report
// model_query_failed.
func TestPropertyLocalAgentRoutesRetryColdQueryOnce(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		home, bin := t.TempDir(), t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("PATH", bin)
		t.Setenv("CODEX_HOME", "")
		t.Setenv("KIMI_CODE_HOME", "")
		var script strings.Builder
		script.WriteString("#!/bin/sh\ncount=0\n[ -f \"$HOME/calls-$1\" ] && read count < \"$HOME/calls-$1\"\ncount=$((count+1))\necho $count > \"$HOME/calls-$1\"\ncase \"$1\" in\n")
		var agents []Agent
		failures, models := map[string]int{}, map[string]string{}
		for _, id := range []string{"kimi", "codex", "pi", "opencode"} {
			if r.Intn(3) == 0 {
				continue
			}
			agents = append(agents, Agent{ID: id})
			failures[id] = r.Intn(3)
			models[id] = strings.ToLower(proptest.Word(r, 6)) + "/" + proptest.Word(r, 8)
			script.WriteString(" " + id + ") [ \"$count\" -le " + strconv.Itoa(failures[id]) + " ] && exit 1; echo " + shellQuote(id+" model "+proptest.Pick(r, "", "magpie/")+models[id]) + ";;\n")
		}
		script.WriteString("esac\n")
		if err := os.WriteFile(filepath.Join(bin, "magpie"), []byte(script.String()), 0700); err != nil {
			t.Fatal(err)
		}
		routes := LocalAgentRoutes(context.Background(), agents)
		if len(routes) != len(agents) {
			t.Fatalf("routes %+v for %+v", routes, agents)
		}
		for _, route := range routes {
			calls, _ := os.ReadFile(filepath.Join(home, "calls-"+route.Agent))
			wantCalls := min(failures[route.Agent]+1, 2)
			if strings.TrimSpace(string(calls)) != strconv.Itoa(wantCalls) {
				t.Fatalf("%s queried %q times, want %d", route.Agent, calls, wantCalls)
			}
			if failures[route.Agent] < 2 && (route.Problem != "" || route.Model != models[route.Agent]) {
				t.Fatalf("%s after %d cold failures: %+v", route.Agent, failures[route.Agent], route)
			}
			if failures[route.Agent] == 2 && route.Problem != "model_query_failed" {
				t.Fatalf("%s failing every query: %+v", route.Agent, route)
			}
		}
	})
}
