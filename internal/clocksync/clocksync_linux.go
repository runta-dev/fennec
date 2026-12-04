//go:build linux

// Package clocksync keeps Linux KVM cloud computers synchronized to host time
// via chrony and /dev/ptp_kvm, which works even when outbound UDP 123 (NTP) is
// blocked by an egress gateway.
package clocksync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const ptpKVMConf = `# Managed by Fennec: sync KVM guest clock via paravirtualized PTP hardware clock
# so cloud VMs stay synchronized even when outbound UDP 123 (NTP) is blocked.
refclock PHC /dev/ptp_kvm poll 3 dpoll -2 offset 0 prefer
makestep 1.0 3
`

type env struct {
	euid        func() int
	systemdRoot string
	ptpDevice   string
	chronyDir   string
	confPath    string
	lockPath    string
	lookPath    func(string) (string, error)
	run         func(ctx context.Context, extraEnv []string, name string, args ...string) ([]byte, error)
	isTest      func() bool
}

func defaultEnv() env {
	return env{
		euid:        os.Geteuid,
		systemdRoot: "/run/systemd/system",
		ptpDevice:   "/dev/ptp_kvm",
		chronyDir:   "/etc/chrony/conf.d",
		confPath:    "/etc/chrony/conf.d/fennec-ptp-kvm.conf",
		lockPath:    "/run/fennec-clock-sync.lock",
		lookPath:    lookPathWithSbin,
		run:         runCommand,
		isTest:      isTestBinary,
	}
}

// Ensure installs (when apt-get is available) and configures chrony to sync
// against /dev/ptp_kvm on root-owned systemd KVM cloud computers. It is
// idempotent and returns nil without side effects on non-KVM, non-systemd, or
// non-root hosts.
func Ensure(ctx context.Context) error {
	return ensure(ctx, defaultEnv())
}

func ensure(ctx context.Context, e env) error {
	if e.isTest != nil && e.isTest() {
		return nil
	}
	if e.euid() != 0 {
		return nil
	}
	if !isDir(e.systemdRoot) || !pathExists(e.ptpDevice) {
		return nil
	}
	if _, err := e.lookPath("systemctl"); err != nil {
		return nil
	}

	// Fast path: already configured and active.
	if _, err := e.lookPath("chronyd"); err == nil {
		if existing, err := os.ReadFile(e.confPath); err == nil && bytes.Equal(existing, []byte(ptpKVMConf)) {
			unit := chronyUnit(ctx, e)
			if _, err := e.run(ctx, nil, "systemctl", "is-active", "--quiet", unit); err == nil {
				return nil
			}
		}
	}

	unlock, err := acquireLock(e.lockPath)
	if err != nil {
		return err
	}
	defer unlock()

	installed := false
	if _, err := e.lookPath("chronyd"); err != nil {
		if _, aptErr := e.lookPath("apt-get"); aptErr != nil {
			// Unsupported distribution without chronyd or apt-get.
			return nil
		}
		installCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		aptEnv := []string{"DEBIAN_FRONTEND=noninteractive"}
		if out, err := e.run(installCtx, aptEnv, "apt-get", "update", "-qq"); err != nil {
			return fmt.Errorf("apt-get update: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := e.run(installCtx, aptEnv, "apt-get", "install", "-y", "--no-install-recommends", "chrony"); err != nil {
			return fmt.Errorf("apt-get install chrony: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		installed = true
	}

	if !isDir(e.chronyDir) {
		if err := os.MkdirAll(e.chronyDir, 0755); err != nil {
			return fmt.Errorf("create chrony conf.d: %w", err)
		}
	}

	changed, err := writeFileAtomicIfChanged(e.confPath, []byte(ptpKVMConf), 0644)
	if err != nil {
		return fmt.Errorf("write %s: %w", e.confPath, err)
	}

	unit := chronyUnit(ctx, e)
	if installed || changed {
		if out, err := e.run(ctx, nil, "systemctl", "enable", "--now", unit); err != nil {
			return fmt.Errorf("systemctl enable --now %s: %w (%s)", unit, err, strings.TrimSpace(string(out)))
		}
		if out, err := e.run(ctx, nil, "systemctl", "restart", unit); err != nil {
			return fmt.Errorf("systemctl restart %s: %w (%s)", unit, err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	if _, err := e.run(ctx, nil, "systemctl", "is-active", "--quiet", unit); err != nil {
		if out, err := e.run(ctx, nil, "systemctl", "enable", "--now", unit); err != nil {
			return fmt.Errorf("systemctl enable --now %s: %w (%s)", unit, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func chronyUnit(ctx context.Context, e env) string {
	if _, err := e.run(ctx, nil, "systemctl", "cat", "chrony.service"); err == nil {
		return "chrony.service"
	}
	return "chronyd.service"
}

func writeFileAtomicIfChanged(path string, content []byte, mode os.FileMode) (bool, error) {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, content) {
		return false, nil
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".fennec-clock-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return false, err
	}
	return true, nil
}

func acquireLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("clock sync setup already in progress")
		}
		return nil, err
	}
	return func() { unix.Close(fd) }, nil
}

func lookPathWithSbin(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", exec.ErrNotFound
}

func runCommand(ctx context.Context, extraEnv []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	return cmd.CombinedOutput()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func isTestBinary() bool {
	exe, err := os.Executable()
	return err == nil && strings.HasSuffix(filepath.Base(exe), ".test")
}
