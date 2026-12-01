package cli

import (
	"fennec/internal/board"
	"testing"
	"time"
)

func TestZoneName(t *testing.T) {
	for in, want := range map[string]string{
		"/var/db/timezone/zoneinfo/Asia/Singapore": "Asia/Singapore",
		"/usr/share/zoneinfo/America/New_York":     "America/New_York",
		"Europe/Berlin":                            "Europe/Berlin",
		"/etc/zoneinfo/Nowhere/Land":               "",
		"":                                         "",
	} {
		if got := zoneName(in); got != want {
			t.Errorf("zoneName(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv("TZ", ":Asia/Tokyo")
	if got := systemTimeZone(); got != "Asia/Tokyo" {
		t.Fatalf("TZ = %q", got)
	}
}

// The Mac reports its zone when the daemon starts and when it changes, and
// leaves alone one another client reported in between (FEN-469).
func TestTimeZoneReporter(t *testing.T) {
	s := board.Store{Home: t.TempDir(), Role: "local"}
	p, _ := s.CreateProject(board.Project{Name: "A"})
	now, zone := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), "Asia/Singapore"
	z := timeZoneReporter{now: func() time.Time { return now }, system: func() string { return zone }}
	got := func() string { q, _ := s.Project(p.ID); return q.TimeZone }

	z.report(s)
	if got() != "Asia/Singapore" {
		t.Fatalf("start: %q", got())
	}
	s.SetTimeZone("Europe/Paris") // the phone, abroad
	now = now.Add(2 * time.Minute)
	z.report(s)
	if got() != "Europe/Paris" {
		t.Fatalf("overwrote the phone's zone: %q", got())
	}
	zone = "Asia/Tokyo"
	now = now.Add(30 * time.Second)
	z.report(s) // within the minute: not looked at yet
	if got() != "Europe/Paris" {
		t.Fatalf("looked again within a minute: %q", got())
	}
	now = now.Add(time.Minute)
	z.report(s)
	if got() != "Asia/Tokyo" {
		t.Fatalf("change not reported: %q", got())
	}
}
