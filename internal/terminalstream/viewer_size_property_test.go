package terminalstream

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A viewer size is taken only when it is at least 20x5, and a taken size is
// the reported one capped at 1000, so no viewer can shrink a terminal below
// the floor.
func TestPropertyViewerSizeNeverShrinksBelowFloor(t *testing.T) {
	proptest.Run(t, 2000, func(t *testing.T, r *rand.Rand) {
		pick := func(floor int) int {
			switch r.Intn(4) {
			case 0:
				return r.Intn(floor)
			case 1:
				return floor + r.Intn(3) - 1
			case 2:
				return -r.Intn(100)
			}
			return r.Intn(3000)
		}
		rows, columns := pick(5), pick(20)
		gotRows, gotColumns, ok := viewerSize(rows, columns)
		if large := rows >= 5 && columns >= 20; ok != large {
			t.Fatalf("viewerSize(%d, %d) ok=%v, want %v", rows, columns, ok, large)
		}
		if ok && (int(gotRows) != min(rows, 1000) || int(gotColumns) != min(columns, 1000)) {
			t.Fatalf("viewerSize(%d, %d) = %dx%d", rows, columns, gotRows, gotColumns)
		}
	})
}
