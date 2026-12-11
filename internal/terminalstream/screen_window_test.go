package terminalstream

import (
	"context"
	"testing"
	"time"
)

func TestScreenWindowPreservesBoundsAndCancellation(t *testing.T) {
	for _, size := range []int{Window, screenWindow} {
		w := newWindowSize(size)
		if w.add(1) || w.take(size+1) != size || w.add(size+1) {
			t.Fatal("credit limit not enforced", size)
		}
		if !w.add(1) || w.take(size) != 1 {
			t.Fatal("partial credit not returned", size)
		}
		done := make(chan int, 1)
		go func() { done <- w.take(1) }()
		w.close()
		select {
		case n := <-done:
			if n != 0 {
				t.Fatal("closed window supplied credit")
			}
		case <-time.After(time.Second):
			t.Fatal("stalled writer survived cancellation")
		}
		b := newSocketBuffer()
		b.maximum = size
		if b.push(make([]byte, size)) != nil || b.push([]byte{1}) == nil {
			t.Fatal("receive buffer limit not enforced", size)
		}
		data, err := b.next(context.Background())
		if err != nil || len(data) != OutputChunk || b.push(make([]byte, len(data))) != nil {
			t.Fatal("consumption did not release bounded space", size)
		}
	}
}

func TestScreenWireWindowAllowsRepaintButKeepsLegacyLimit(t *testing.T) {
	for _, screen := range []bool{false, true} {
		w := newSocketWireWindow()
		w.screen = screen
		w.observe(250 * time.Millisecond)
		if screen && w.limit <= socketWireWindowMax {
			t.Fatal("screen still limited by the legacy socket window")
		}
		if !screen && w.limit != socketWireWindowMax || w.limit > screenWindow {
			t.Fatal("window escaped negotiated bound", screen, w.limit)
		}
		w.observe(time.Hour)
		if w.limit > screenWindow {
			t.Fatal("queueing grew window without bound")
		}
	}
}
