package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// However projects are created, deleted and renamed, no two projects on the
// board, deleted ones included, ever number their requests with the same key.
func TestPropertyProjectKeysStayUniqueAcrossTheBoard(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		s := Store{Home: t.TempDir()}
		keys := map[string]string{}
		var live []string
		holder := func(key, except string) string {
			for id, k := range keys {
				if k == key && id != except {
					return id
				}
			}
			return ""
		}
		for step := 0; step < 10; step++ {
			switch op := r.Intn(4); {
			case op <= 1 || len(live) == 0:
				p, err := s.CreateProject(Project{
					Name: fmt.Sprintf("%s %d", proptest.Pick(r, "Fennec", "Fennec project", "Fen", "Tasks", "Abcdefgh", "Watch TV"), step),
					Key:  proptest.Pick(r, "", "", "FEN", "FEN2", "TASK", "ABCDEF", "TV"),
				})
				if err != nil {
					t.Fatal(err)
				}
				if other := holder(p.Key, ""); other != "" {
					t.Fatalf("new project %s got the key %s of %s", p.ID, p.Key, other)
				}
				keys[p.ID] = p.Key
				live = append(live, p.ID)
			case op == 2 && len(live) > 1:
				i := r.Intn(len(live))
				if err := s.DeleteProject(live[i]); err != nil {
					t.Fatal(err)
				}
				live = slices.Delete(live, i, i+1)
			default:
				id := proptest.Pick(r, live...)
				key := proptest.Pick(r, "FEN", "FEN2", "FEN3", "TASK", "ABCDE2", "TV", "NEW")
				change, _ := json.Marshal(map[string]string{"key": key})
				p, err := s.UpdateProject(id, change)
				if owner := holder(key, id); owner != "" {
					if !errors.Is(err, ErrKeyTaken) {
						t.Fatalf("renaming %s to %s, the key of %s, gave %v", id, key, owner, err)
					}
				} else if err != nil {
					t.Fatalf("renaming %s to the free key %s: %v", id, key, err)
				} else {
					keys[id] = p.Key
				}
			}
		}
	})
}
