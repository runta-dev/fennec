package traffic

import (
	"context"
	"errors"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Across rate updates, rejected structural changes and updates landing while
// a nonblocking write is stalled, the scheduler always runs at the last
// accepted rates and keeps its packet, burst and queue limits.
func TestPropertyRateUpdatesSurviveStalledWritesAndKeepLimits(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		rates := func() Config {
			root := 1<<20 + r.Intn(1<<20)
			return Config{BytesPerSecond: root, BulkBytesPerSecond: 1 + r.Intn(root), BurstBytes: 4096, MaxPacketBytes: 1024, QueuePackets: 8}
		}
		want := rates()
		s := scheduler(t, ctx, want)
		for step := range 1 + r.Intn(5) {
			next := rates()
			switch r.Intn(3) {
			case 0:
				if err := s.UpdateConfig(next); err != nil {
					t.Fatalf("step %d: valid update rejected: %v", step, err)
				}
				want = next
			case 1:
				switch r.Intn(3) {
				case 0:
					next.BurstBytes += 1 + r.Intn(100)
				case 1:
					next.MaxPacketBytes -= 1 + r.Intn(100)
				default:
					next.QueuePackets += 1 + r.Intn(4)
				}
				if err := s.UpdateConfig(next); err == nil {
					t.Fatalf("step %d: structural change accepted: %+v", step, next)
				}
			default:
				blocked, updateAt := 1+r.Intn(3), r.Intn(3)
				calls := 0
				err := s.TryWrite(ctx, proptest.Word(r, 6), proptest.Pick(r, Bulk, Interactive), 1+r.Intn(1024), func() error {
					calls++
					if calls-1 == min(updateAt, blocked-1) {
						if err := s.UpdateConfig(next); err != nil {
							return err
						}
						want = next
					}
					if calls <= blocked {
						return ErrWouldBlock
					}
					return nil
				})
				if err != nil || calls != blocked+1 {
					t.Fatalf("step %d: stalled write: calls %d err %v", step, calls, err)
				}
			}
			s.mu.Lock()
			root, bulk := s.root.rate, s.bulk.rate
			s.mu.Unlock()
			if root != float64(want.BytesPerSecond) || bulk != float64(want.BulkBytesPerSecond) {
				t.Fatalf("step %d: rates %g/%g, want %+v", step, root, bulk, want)
			}
			if err := s.Write(ctx, "limit", Interactive, want.MaxPacketBytes+1, func() error { return nil }); !errors.Is(err, ErrPacketSize) {
				t.Fatalf("step %d: packet over the %d-byte limit: %v", step, want.MaxPacketBytes, err)
			}
		}
	})
}
