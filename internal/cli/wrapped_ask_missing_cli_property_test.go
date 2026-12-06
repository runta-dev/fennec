package cli

import (
	"context"
	"errors"
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
	"fennec/internal/wrapped"
)

// The Wrapped ask goes to the top-ranked askable agents whose CLI is here,
// at most MaxAskAgents of them, and an agent whose CLI is missing never
// shows up on the greeting card as skipped.
func TestPropertyWrappedAskPassesOverMissingCLIs(t *testing.T) {
	agents := []string{"claude", "codex", "cursor", "pi", "kimi", "grok"}
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		f := newAskFake(t, "", false)
		now := f.io.now()
		report := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{}}
		present := map[string]bool{}
		for _, agent := range agents {
			if r.Intn(4) > 0 {
				report.Agents[agent] = wrapped.Stats{Sessions: r.Intn(6), LastUsed: now.Add(-time.Duration(r.Intn(90*24)) * time.Hour)}
			}
			present[agent] = r.Intn(2) == 0
		}
		_ = report.ApplyPasted(nil)
		var asked []string
		f.io.resolveAgent = func(agent string) bool { return present[agent] }
		f.io.askAgent = func(_ context.Context, agent, _ string) (string, error) {
			asked = append(asked, agent)
			return proptest.Pick(r, "Working with you feels easy and kind.\n", ""), proptest.Pick(r, nil, nil, errors.New("exit status 1"))
		}
		var want []string
		for _, agent := range wrapped.RankAskCandidates(report.Agents, now) {
			if wrapped.Askable(agent) && present[agent] && len(want) < wrapped.MaxAskAgents {
				want = append(want, agent)
			}
		}
		askLocalAgents(&report, f.io, nil)
		if !slices.Equal(asked, want) {
			t.Fatalf("present %v, stats %v: asked %v, want %v", present, report.Agents, asked, want)
		}
		for _, skip := range report.AskSkipped {
			if !present[skip.Agent] || skip.Reason == wrapped.SkipNotFound {
				t.Fatalf("present %v: card lists %+v", present, skip)
			}
		}
	})
}
