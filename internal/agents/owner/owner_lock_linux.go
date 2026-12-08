//go:build linux

package owner

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// lockProjectOwner takes a non-blocking exclusive file lock for a project's
// owner agent so at most one owner session runs per project across processes
// (FEN-1238).
func lockProjectOwner(mainDir string) (release func(), locked bool, err error) {
	if mainDir == "" {
		return func() {}, true, nil
	}
	if err := os.MkdirAll(mainDir, 0700); err != nil {
		return nil, false, err
	}
	fd, err := unix.Open(filepath.Join(mainDir, "owner.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, false, err
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		_ = unix.Flock(fd, unix.LOCK_UN)
		_ = unix.Close(fd)
	}, true, nil
}
