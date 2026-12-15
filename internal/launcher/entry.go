package launcher

import (
	"bytes"
	"encoding/json"
	"fennec/internal/agentcmd"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type entryRecord = agentcmd.EntryRecord

// MovedName is where a regular-file entry's original stays while wrapped.
func MovedName(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".fennec-original")
}

var errManagedLauncher = agentcmd.ErrManagedLauncher

func RestoreEntry(path string) error {
	return withEntryLock(path, func() error { return restoreEntry(path) })
}
func restoreEntry(path string) error {
	data, err := os.ReadFile(path + ".fennec-original.json")
	if err != nil {
		return err
	}
	var record entryRecord
	if json.Unmarshal(data, &record) != nil || (record.Link == "" && !record.Moved) {
		return fmt.Errorf("invalid entry backup")
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, []byte(record.Wrapper)) && (record.PendingWrapper == "" || !bytes.Equal(current, []byte(record.PendingWrapper))) {
		return fmt.Errorf("entry was changed by another installer; preserved")
	}
	if record.Moved {
		if record.Target != MovedName(path) {
			return fmt.Errorf("invalid entry backup")
		}
		if err = os.Rename(record.Target, path); err != nil {
			return err
		}
		return os.Remove(path + ".fennec-original.json")
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".fennec-restore-")
	if err != nil {
		return err
	}
	name := temp.Name()
	temp.Close()
	os.Remove(name)
	defer os.Remove(name)
	if err = os.Symlink(currentLink(record.Link, record.Target), name); err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	return os.Remove(path + ".fennec-original.json")
}

// OriginalEntry resolves only an intact managed wrapper, without executing it.
func OriginalEntry(path string) (string, error) {
	return agentcmd.OriginalEntry(path)
}

func withEntryLock(path string, operation func() error) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute entry required")
	}
	lock, err := os.OpenFile(path+".fennec-lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return operation()
}
