package wrapped

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// An agent is loyal when exactly one named model takes 30% or more of its
// use. The by-agent persona for several agents is The All-Rounder exactly
// when more than half of them are explorers, and The Matchmaker otherwise.
func TestPropertyAgentPersonaFollowsExplorerMajority(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		rows := make([]AgentModels, 1+r.Intn(6))
		explorers := 0
		for i := range rows {
			main := 1
			if r.Intn(2) == 0 {
				main = proptest.Pick(r, 0, 2, 3)
				explorers++
			}
			row := AgentModels{Agent: fmt.Sprintf("agent-%d", i)}
			for j := 0; j < main; j++ {
				row.Split = append(row.Split, ModelShare{Model: fmt.Sprintf("model-%d", j), Percent: float64(300+r.Intn(701)) / 10})
			}
			for j := r.Intn(3); j > 0; j-- {
				row.Split = append(row.Split, proptest.Pick(r,
					ModelShare{Model: fmt.Sprintf("minor-%d", j), Percent: float64(r.Intn(300)) / 10},
					ModelShare{Model: proptest.Pick(r, "auto", "default", "others"), Percent: float64(r.Intn(1001)) / 10}))
			}
			r.Shuffle(len(row.Split), func(a, b int) { row.Split[a], row.Split[b] = row.Split[b], row.Split[a] })
			rows[i] = row
		}
		var want string
		switch {
		case len(rows) == 1 && explorers == 0:
			want = PuristName
		case len(rows) == 1:
			want = DeepDiverName
		case explorers*2 > len(rows):
			want = AllRounderName
		default:
			want = MatchmakerName
		}
		if name, _ := agentPersona(rows); name != want {
			t.Fatalf("%d agents with %d explorers: got %q, want %q", len(rows), explorers, name, want)
		}
	})
}

// An agent's model split never shows a row that rounds to 0%, and its rows
// still add up to the whole within rounding.
func TestPropertyAgentModelSplitHasNoZeroRows(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		byModel := map[string]int{}
		for i := 1 + r.Intn(8); i > 0; i-- {
			n := proptest.Pick(r, 1, 2, 3, 1+r.Intn(50), 1+r.Intn(100000))
			byModel[fmt.Sprintf("model-%d", r.Intn(12))] += n
		}
		row, _, ok := agentModels("pi", Stats{Models: &ModelStats{CountedPer: "turn", ByModel: byModel}})
		if !ok {
			t.Fatalf("no split for %v", byModel)
		}
		var total float64
		for _, share := range row.Split {
			if share.Percent <= 0 {
				t.Fatalf("zero row %+v in %+v from %v", share, row.Split, byModel)
			}
			total += share.Percent
		}
		if math.Abs(total-100) > 0.1*float64(len(row.Split)) {
			t.Fatalf("split adds to %.2f: %+v from %v", total, row.Split, byModel)
		}
	})
}
