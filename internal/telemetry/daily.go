package telemetry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func RecordDailySnapshot(event string, fields Fields) {
	global.recordDailySnapshot(event, fields, time.Now())
}

func (s *sender) recordDailySnapshot(event string, fields Fields, now time.Time) {
	if event != "signed_in_snapshot" && event != "agent_location_snapshot" {
		return
	}
	if event == "agent_location_snapshot" && fields["step"] != "local" && fields["step"] != "cloud" {
		return
	}
	if !s.isEnabled() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.Cloud || (s.opts.Client != "menubar" && s.opts.Client != "cli") || Channel(s.opts.Version) != "stable" || s.user == "" || s.url == "" || s.opts.Home == "" {
		return
	}
	if installID(s.opts.Home, true) == "" {
		return
	}
	day := now.In(time.FixedZone("Asia/Singapore", 8*60*60)).Format("2006-01-02")
	if !claimSnapshotDay(s.opts.Home, event, day) {
		return
	}
	s.recordLocked("", event, fields)
}

func claimSnapshotDay(home, event, day string) bool {
	path := filepath.Join(home, ".config/fennec/telemetry-daily.json")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	days := map[string]string{}
	data, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(data, &days) != nil || days == nil {
			return false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if days[event] >= day {
		return false
	}
	days[event] = day
	data, err = json.Marshal(days)
	if err != nil {
		return false
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".telemetry-daily-*")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return false
	}
	return os.Rename(file.Name(), path) == nil
}
