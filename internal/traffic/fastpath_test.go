package traffic

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// FEN-468: an idle scheduler lets the caller write its packet itself; writes
// still never overlap, whether written in place or by drain.
func TestWritesStaySerialWithTheIdleFastPath(t *testing.T) {
	s, err := New(context.Background(), Config{BytesPerSecond: 1 << 20, BulkBytesPerSecond: 1 << 19, BurstBytes: 4096, MaxPacketBytes: 2048, QueuePackets: 64})
	if err != nil {
		t.Fatal(err)
	}
	var inside, overlaps, writes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				class := Interactive
				if i%2 == 0 {
					class = Bulk
				}
				err := s.Write(context.Background(), string(rune('a'+i%8)), class, 100, func() error {
					if inside.Add(1) > 1 {
						overlaps.Add(1)
					}
					writes.Add(1)
					inside.Add(-1)
					return nil
				})
				if err != nil {
					t.Error(err)
				}
			}
		}(i)
	}
	wg.Wait()
	if overlaps.Load() != 0 || writes.Load() != 64*20 {
		t.Fatalf("overlapping writes %d, writes %d", overlaps.Load(), writes.Load())
	}
}
