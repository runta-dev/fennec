package localssh

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A reachable Mac always passes the health probe: every attempt that has to
// perform cold SSH handshakes, including the one after a stale master is
// stopped, gets the cold-handshake budget.
func TestPropertyMacProbeGivesColdHandshakesTheColdBudget(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		stale := r.Intn(2) == 0
		warmCost := time.Duration(100+r.Intn(3000)) * time.Millisecond
		coldCost := time.Duration(1000+r.Intn(8500)) * time.Millisecond
		masterUp := r.Intn(2) == 0
		var log []string
		err := probeMac(context.Background(), t.TempDir(), LinkHealth{Device: "aabbccdd", Fresh: r.Intn(3) == 0}, func(ctx context.Context, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "-O stop") {
				log = append(log, "stop")
				stale, masterUp = false, false
				return nil, nil
			}
			deadline, ok := ctx.Deadline()
			if !ok {
				return nil, errors.New("unbounded probe")
			}
			cost := warmCost
			switch {
			case strings.Contains(joined, "ControlMaster=no"):
				cost = coldCost
				log = append(log, "fresh")
			case stale:
				log = append(log, "stale")
				return nil, errors.New("master is not answering")
			case !masterUp:
				cost = coldCost
				masterUp = true
				log = append(log, "rebuild")
			default:
				log = append(log, "warm")
			}
			if remaining := time.Until(deadline); cost > remaining {
				return nil, context.DeadlineExceeded
			}
			return []byte(args[len(args)-1] + "\n"), nil
		})
		if err != nil {
			t.Fatalf("reachable Mac (warm %s, cold %s) failed after %v: %v", warmCost, coldCost, log, err)
		}
	})
}
