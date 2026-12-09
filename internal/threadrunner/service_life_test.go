package threadrunner

import (
	"strings"
	"testing"
	"time"

	"fennec/internal/telemetry/telemetrytest"
)

func TestRestartReason(t *testing.T) {
	unit := serviceUnit("/home/u", "/home/u/.local/fennec/terminal/aa/fennec-terminal")
	moved := serviceUnit("/home/u", "/home/u/.local/fennec/terminal/bb/fennec-terminal")
	other := []byte(strings.Replace(string(unit), "RestartSec=3", "RestartSec=5", 1))
	for _, c := range []struct {
		old  []byte
		want string
	}{{nil, "unit_installed"}, {unit, "binary_changed"}, {other, "unit_changed"}} {
		if got := restartReason(c.old, moved); got != c.want {
			t.Errorf("restartReason = %s, want %s", got, c.want)
		}
	}
}

// TestServiceRunTelemetry: a start names Fennec's restart reason and caller
// from a fresh marker and how the previous run ended; a stop names its
// signal and, without a marker, its source (FEN-1254).
func TestServiceRunTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	home := t.TempDir()
	saved := stopSource
	stopSource = func() string { return "systemd_stop" }
	t.Cleanup(func() { stopSource = saved })

	first := StartServiceRun(home)
	start := r.Take()
	if len(start) != 1 || start[0]["event"] != "thread_service_started" || start[0]["op"] != "none" || start[0]["step"] != "external" || start[0]["method"] != nil {
		t.Fatalf("first start = %v", start)
	}
	first.Stop("sigterm")
	stop := r.Take()
	if len(stop) != 1 || stop[0]["event"] != "thread_service_stopped" || stop[0]["op"] != "sigterm" || stop[0]["step"] != "systemd_stop" {
		t.Fatalf("stop = %v", stop)
	}

	markRestart(home, "board_connect", "binary_changed")
	second := StartServiceRun(home)
	start = r.Take()
	if start[0]["op"] != "stopped" || start[0]["step"] != "binary_changed" || start[0]["method"] != "board_connect" {
		t.Fatalf("restart = %v", start)
	}
	_ = second // killed: never stops

	third := StartServiceRun(home)
	start = r.Take()
	if start[0]["op"] != "unclean" || start[0]["step"] != "external" {
		t.Fatalf("after a kill = %v", start)
	}
	// The marker that started the second run does not explain the third's stop.
	third.Stop("returned")
	if stop = r.Take(); stop[0]["step"] != "none" || stop[0]["method"] != nil {
		t.Fatalf("returned = %v", stop)
	}
}

func TestFreshRestartIgnoresOldMarkers(t *testing.T) {
	home := t.TempDir()
	markRestart(home, "install_command", "unit_changed")
	if _, ok := freshRestart(home, time.Now()); !ok {
		t.Fatal("fresh marker ignored")
	}
	if _, ok := freshRestart(home, time.Now().Add(restartFresh+time.Second)); ok {
		t.Fatal("stale marker counted as fresh")
	}
}

func TestDigestID(t *testing.T) {
	sum := make([]byte, 32)
	for i := range sum {
		sum[i] = 0xff
	}
	if got := DigestID(sum); got != "ffffffff-ffff-4fff-bfff-ffffffffffff" {
		t.Fatalf("DigestID = %s", got)
	}
	if DigestID(nil) != "" {
		t.Fatal("short digest")
	}
}
