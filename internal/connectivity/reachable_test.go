package connectivity

import (
	"testing"
	"time"
)

// FEN-1132: a successful request announces that the network works, at most
// once per ReachableInterval on this device.
func TestReportReachableIsRateLimited(t *testing.T) {
	old := ReachableInterval
	ReachableInterval = 200 * time.Millisecond
	t.Cleanup(func() { ReachableInterval = old })
	m := NewMonitor(func() bool { return true }, time.Hour)

	first := m.Reachable()
	m.ReportReachable()
	select {
	case <-first:
	default:
		t.Fatal("first report did not signal")
	}
	second := m.Reachable()
	m.ReportReachable()
	select {
	case <-second:
		t.Fatal("report inside the interval signalled again")
	default:
	}
	time.Sleep(ReachableInterval + 20*time.Millisecond)
	m.ReportReachable()
	select {
	case <-second:
	default:
		t.Fatal("report after the interval did not signal")
	}
	var none *Monitor
	none.ReportReachable()
	if none.Reachable() != nil {
		t.Fatal("nil monitor should have no reachable channel")
	}
}
