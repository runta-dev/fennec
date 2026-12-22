//go:build linux

package sessionservice

import (
	"bytes"
	"context"
	"errors"
	"fennec/internal/toolpath"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// systemdRoot is where systemd marks a system it booted (sd_booted(3)).
// Self-hosted Docker computers have no systemd and no such directory.
var systemdRoot = "/run/systemd/system"

// Systemd reports whether systemd manages this computer. Without it,
// EnsureService starts the runner as a detached process instead.
func Systemd() bool {
	info, err := os.Stat(systemdRoot)
	return err == nil && info.IsDir()
}

// EnsureService owns only the session service. Agent sessions remain owned by
// herdr-core and survive a runner restart or a lost Mac transport.
func EnsureService(ctx context.Context, home string) error {
	return EnsureServiceFor(ctx, home, "terminal_connect")
}

// EnsureServiceFor is EnsureService for a named caller (terminal_connect or
// install_command), recorded with any restart it causes (FEN-1254).
func EnsureServiceFor(ctx context.Context, home, caller string) error {
	binary, err := filepath.EvalSymlinks(filepath.Join(home, ".local/fennec/bin/fennec-terminal"))
	if err != nil {
		return err
	}
	if !Systemd() {
		return ensureProcess(home, binary, caller)
	}
	return ensureUnit(ctx, home, binary, caller)
}

func ensureUnit(ctx context.Context, home, binary, caller string) error {
	name := "fennec-sessions.service"
	dir := "/etc/systemd/system"
	args := []string{}
	if os.Geteuid() != 0 {
		dir = filepath.Join(home, ".config/systemd/user")
		args = append(args, "--user")
	}
	unit := serviceUnit(home, binary)
	path := filepath.Join(dir, name)
	old, _ := os.ReadFile(path)
	changed := !bytes.Equal(old, unit)
	run := func(command ...string) error {
		_, err := exec.CommandContext(ctx, "systemctl", append(args, command...)...).Output()
		return err
	}
	// Retire the old scheduler only when upgrading a Fennec-managed unit.
	legacy := filepath.Join(dir, "fennec-threads.service")
	if data, err := os.ReadFile(legacy); err == nil && bytes.Contains(data, []byte("fennec-terminal")) && bytes.Contains(data, []byte(" thread-service run")) {
		if err = run("disable", "--now", filepath.Base(legacy)); err != nil {
			return err
		}
		if err = os.Remove(legacy); err != nil {
			return err
		}
		if err = run("daemon-reload"); err != nil {
			return err
		}
	}
	if changed {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, unit, 0600); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
		if err := run("daemon-reload"); err != nil {
			return err
		}
		if err := run("enable", name); err != nil {
			return err
		}
		return run("restart", name)
	}
	if run("is-active", "--quiet", name) == nil {
		return nil
	}
	return run("start", name)
}

func serviceDirectory(home string) string {
	return filepath.Join(home, ".local/fennec/session-service")
}

func lockService(home string) (release func(), err error) {
	fd, err := lockDirectory(serviceDirectory(home))
	if err != nil {
		return nil, err
	}
	return func() {
		unix.Close(fd)
	}, nil
}

func lockDirectory(dir string) (int, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return -1, err
	}
	fd, err := unix.Open(filepath.Join(dir, "run.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return -1, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// ErrServiceRunning means another runner already holds the run lock.
var ErrServiceRunning = errors.New("session service is already running")

// LockService makes "session-service run" single-instance on a computer, whether
// systemd or EnsureService started it. The lock lasts until release is called
// or the process exits.
func LockService(home string) (release func(), err error) {
	release, err = lockService(home)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil, ErrServiceRunning
	}
	return release, err
}

// ensureProcess starts "session-service run" in its own session when no
// runner holds the run lock. It is cheap enough to call on every terminal
// connection, which also restarts a runner that exited.
func ensureProcess(home, binary, caller string) error {
	release, err := lockService(home)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	// Release before starting so the child can take the lock. If two callers
	// race here, the second runner finds the lock held and exits.
	release()
	command := exec.Command(binary, "session-service", "run")
	command.Dir = home
	command.Env = append(os.Environ(), "HOME="+home, "PATH="+servicePath(home))
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Do not inherit stdio or SSH channels; the log keeps runner errors.
	log, err := os.OpenFile(filepath.Join(serviceDirectory(home), "service.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	command.Stdout = log
	command.Stderr = log
	if err = command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}

// servicePath is the PATH of the session service and of every session it starts:
// Fennec's bins, the default system directories, then the Go and Rust toolchains.
func servicePath(home string) string {
	return toolpath.Join(home, "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
}

func serviceUnit(home, binary string) []byte {
	path := servicePath(home)
	return []byte(fmt.Sprintf("[Unit]\nDescription=Fennec session service\nAfter=network.target\n[Service]\nType=simple\nKillMode=process\nEnvironment=HOME=%s\nEnvironment=%s\nExecStart=%s session-service run\nRestart=on-failure\nRestartSec=3\n[Install]\nWantedBy=default.target\n", strconv.Quote(home), strconv.Quote("PATH="+path), strconv.Quote(binary)))
}
