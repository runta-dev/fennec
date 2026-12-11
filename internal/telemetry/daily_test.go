package telemetry

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func dailySender(home string) *sender {
	return &sender{
		opts: Options{Home: home, Client: "menubar", Version: "0.5.48"},
		url:  "https://example.invalid/telemetry",
		user: "11111111-2222-4333-8444-555555555555",
	}
}

func TestDailySnapshotsSurviveRestartAndRollOver(t *testing.T) {
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	home := t.TempDir()
	beforeMidnight := time.Date(2026, 12, 8, 23, 59, 59, 0, time.FixedZone("Singapore", 8*60*60))
	first := dailySender(home)
	first.recordDailySnapshot("signed_in_snapshot", nil, beforeMidnight)
	first.recordDailySnapshot("agent_location_snapshot", Fields{"step": "cloud"}, beforeMidnight)
	if len(first.queue) != 2 {
		t.Fatalf("initial snapshots = %v", first.queue)
	}
	schema := loadSchema(t)
	for _, event := range first.queue {
		checkEvent(t, schema, event)
		if event["user_id"] != first.user || event["schema"] != Schema || event["install_id"] == "" {
			t.Fatalf("identity = %v", event)
		}
	}
	for restart := 0; restart < 3; restart++ {
		restarted := dailySender(home)
		restarted.recordDailySnapshot("signed_in_snapshot", nil, beforeMidnight)
		restarted.recordDailySnapshot("agent_location_snapshot", Fields{"step": "local"}, beforeMidnight)
		if len(restarted.queue) != 0 {
			t.Fatalf("restart %d duplicated snapshots: %v", restart, restarted.queue)
		}
	}
	afterMidnight := beforeMidnight.Add(time.Second)
	restarted := dailySender(home)
	restarted.recordDailySnapshot("signed_in_snapshot", nil, afterMidnight.UTC())
	restarted.recordDailySnapshot("agent_location_snapshot", Fields{"step": "local"}, afterMidnight.UTC())
	restarted.recordDailySnapshot("signed_in_snapshot", nil, beforeMidnight)
	restarted.recordDailySnapshot("agent_location_snapshot", Fields{"step": "cloud"}, beforeMidnight)
	if len(restarted.queue) != 2 || restarted.queue[1]["step"] != "local" {
		t.Fatalf("next day or clock rollback = %v", restarted.queue)
	}
}

func TestDailySnapshotsWaitForEligibleSender(t *testing.T) {
	for _, scenario := range []string{"signed_out", "dev", "nightly", "off", "do_not_track", "settings_off", "cloud", "desktop"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("FENNEC_TELEMETRY", "")
			t.Setenv("DO_NOT_TRACK", "")
			home := t.TempDir()
			current := dailySender(home)
			switch scenario {
			case "signed_out":
				current.user = ""
			case "dev", "nightly":
				current.opts.Version += "-" + scenario
			case "off":
				t.Setenv("FENNEC_TELEMETRY", "off")
			case "do_not_track":
				t.Setenv("DO_NOT_TRACK", "1")
			case "settings_off":
				if err := os.MkdirAll(filepath.Join(home, ".config/fennec"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(home, ".config/fennec/settings.json"), []byte(`{"no_telemetry":true}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "cloud":
				current.opts.Cloud = true
			case "desktop":
				current.opts.Client = "desktop"
			}
			current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
			current.recordDailySnapshot("agent_location_snapshot", Fields{"step": "cloud"}, time.Now())
			if len(current.queue) != 0 {
				t.Fatalf("ineligible sender queued events: %v", current.queue)
			}
			if _, err := os.Stat(filepath.Join(home, ".config/fennec/telemetry-daily.json")); !os.IsNotExist(err) {
				t.Fatalf("ineligible sender consumed daily allowance: %v", err)
			}
		})
	}
}

func TestDailySnapshotsAccountArrivalAndDamagedWatermark(t *testing.T) {
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	home := t.TempDir()
	current := dailySender(home)
	account := current.user
	current.user = ""
	current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	current.user = account
	current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	current.user = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	if len(current.queue) != 1 || current.queue[0]["user_id"] != account {
		t.Fatalf("account arrival or switch = %v", current.queue)
	}
	if err := os.WriteFile(filepath.Join(home, ".config/fennec/telemetry-daily.json"), []byte(`broken`), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := dailySender(home)
	restarted.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	restarted.recordDailySnapshot("agent_location_snapshot", Fields{"step": "cloud"}, time.Now())
	if len(restarted.queue) != 0 {
		t.Fatalf("damaged watermark allowed duplicates: %v", restarted.queue)
	}
}

func TestDailySnapshotLockContentionDefersWithoutConsumingDay(t *testing.T) {
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	home := t.TempDir()
	if installID(home, true) == "" {
		t.Fatal("missing installation identity")
	}
	lock, err := os.OpenFile(filepath.Join(home, ".config/fennec/telemetry-daily.json.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	current := dailySender(home)
	current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	if len(current.queue) != 0 {
		t.Fatalf("recorded while another process held the lock: %v", current.queue)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	current.recordDailySnapshot("signed_in_snapshot", nil, time.Now())
	if len(current.queue) != 1 {
		t.Fatalf("lock contention consumed the day: %v", current.queue)
	}
}
