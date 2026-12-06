package wrapped

import (
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// The greeting card is in the deck exactly when the agents were asked, at
// most once, and the other cards keep their CardOrder order around it.
func TestPropertyGreetingCardOnlyWhenAgentsWereAsked(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		report := Report{Year: 2026, Agents: map[string]Stats{}}
		for _, agent := range Agents {
			if r.Intn(2) == 0 {
				report.Agents[agent] = Stats{Sessions: 1 + r.Intn(40), MessagesFromMe: r.Intn(400), ActiveDays: 1 + r.Intn(30)}
			}
		}
		report.AskAsked = r.Intn(2) == 0
		if report.AskAsked {
			for i := r.Intn(4); i > 0; i-- {
				report.AgentQuotes = append(report.AgentQuotes, AgentQuote{Agent: proptest.Pick(r, Agents...), Line: proptest.Word(r, 40)})
			}
		}
		check := func(stage string, cards []Card) {
			t.Helper()
			var ids []string
			for _, c := range cards {
				ids = append(ids, c.ID)
			}
			if slices.Contains(ids, "notes") != report.AskAsked {
				t.Fatalf("%s: asked=%v but the deck is %v", stage, report.AskAsked, ids)
			}
			last := -1
			for _, id := range ids {
				at := slices.Index(CardOrder, id)
				if at <= last {
					t.Fatalf("%s: cards %v out of CardOrder", stage, ids)
				}
				last = at
			}
		}
		report.Cards = buildCards(report)
		check("built", report.Cards)
		report.AskAsked = !report.AskAsked
		report.refreshNotesCard()
		if len(report.Cards) > 0 {
			check("refreshed", report.Cards)
		}
	})
}
