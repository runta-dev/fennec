package render

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/wrapped"
)

// However many models are ranked, no two named models share a color, and
// every named segment an agent's bar shows has a color no other has.
func TestPropertyModelColorsStayUnique(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var rank []string
		for i := r.Intn(3 * len(modelColors)); i > 0; i-- {
			id := fmt.Sprintf("model-%d", r.Intn(2*len(modelColors)))
			if r.Intn(5) == 0 {
				id = proptest.Pick(r, "", "others", "default", "auto")
			}
			rank = append(rank, id)
		}
		colors := colorsByRank(rank)
		owner := map[string]string{}
		for _, id := range rank {
			c := colors[id]
			if id == "" || id == "others" || id == "default" || id == "auto" || c == "" {
				continue
			}
			if prev, ok := owner[c]; ok && prev != id {
				t.Fatalf("%s and %s share %s in rank %v", prev, id, c, rank)
			}
			owner[c] = id
		}
		var split []wrapped.ModelShare
		seen := map[string]bool{}
		for _, id := range rank {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			split = append(split, wrapped.ModelShare{Model: id, Label: id, Percent: float64(r.Intn(400)) / 10})
		}
		segs := map[string]string{}
		for _, share := range visibleModelShares(split, colors) {
			if share.Percent <= 0 {
				t.Fatalf("zero segment %+v", share)
			}
			if share.Model == "default" || share.Model == "auto" {
				continue
			}
			c := colorOf(share.Model, colors)
			if prev, ok := segs[c]; ok {
				t.Fatalf("segments %s and %s both %s", prev, share.Model, c)
			}
			segs[c] = share.Model
		}
	})
}
