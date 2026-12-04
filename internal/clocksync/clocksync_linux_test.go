//go:build linux

package clocksync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEnsureInstallsAndConfiguresChrony(t *testing.T) {
	tmp := t.TempDir()
	systemdDir := filepath.Join(tmp, "systemd")
	if err := os.MkdirAll(systemdDir, 0755); err != nil {
		t.Fatal(err)
	}
	ptpDev := filepath.Join(tmp, "ptp_kvm")
	if err := os.WriteFile(ptpDev, nil, 0600); err != nil {
		t.Fatal(err)
	}
	chronyDir := filepath.Join(tmp, "chrony", "conf.d")
	confPath := filepath.Join(chronyDir, "fennec-ptp-kvm.conf")
	lockPath := filepath.Join(tmp, "clock.lock")

	var calls []string
	chronyInstalled := false
	e := env{
		euid:        func() int { return 0 },
		systemdRoot: systemdDir,
		ptpDevice:   ptpDev,
		chronyDir:   chronyDir,
		confPath:    confPath,
		lockPath:    lockPath,
		isTest:      func() bool { return false },
		lookPath: func(name string) (string, error) {
			if name == "chronyd" && !chronyInstalled {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + name, nil
		},
		run: func(_ context.Context, _ []string, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "apt-get" && len(args) > 0 && args[0] == "install" {
				chronyInstalled = true
			}
			return nil, nil
		},
	}

	if err := ensure(context.Background(), e); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	gotConf, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	if string(gotConf) != ptpKVMConf {
		t.Fatalf("unexpected conf:\n%s", gotConf)
	}

	wantCalls := []string{
		"apt-get update -qq",
		"apt-get install -y --no-install-recommends chrony",
		"systemctl cat chrony.service",
		"systemctl enable --now chrony.service",
		"systemctl restart chrony.service",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}

	// Second call hits the idempotent fast path without reinstalling or restarting.
	calls = nil
	if err := ensure(context.Background(), e); err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	wantFast := []string{
		"systemctl cat chrony.service",
		"systemctl is-active --quiet chrony.service",
	}
	if !reflect.DeepEqual(calls, wantFast) {
		t.Fatalf("fast path calls = %v, want %v", calls, wantFast)
	}
}

func TestEnsureSkipsNonRootOrMissingPTP(t *testing.T) {
	tmp := t.TempDir()
	systemdDir := filepath.Join(tmp, "systemd")
	_ = os.MkdirAll(systemdDir, 0755)
	called := false
	base := env{
		euid:        func() int { return 1000 },
		systemdRoot: systemdDir,
		ptpDevice:   filepath.Join(tmp, "missing-ptp"),
		lookPath:    func(string) (string, error) { called = true; return "", nil },
		run:         func(context.Context, []string, string, ...string) ([]byte, error) { called = true; return nil, nil },
		isTest:      func() bool { return false },
	}
	if err := ensure(context.Background(), base); err != nil {
		t.Fatalf("non-root ensure: %v", err)
	}
	base.euid = func() int { return 0 }
	if err := ensure(context.Background(), base); err != nil {
		t.Fatalf("missing-ptp ensure: %v", err)
	}
	if called {
		t.Fatal("expected no commands when non-root or /dev/ptp_kvm is absent")
	}
}
