package cli

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A LaunchAgent that differs from the desired one only in launchd's shutdown
// and throttle tuning is the same registration; any other change is not.
func TestPropertyDaemonRegistrationIgnoresOnlyShutdownTuning(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		binary := "/" + proptest.Word(r, 10) + "/" + proptest.Printable(r, 24) + "/Fennec.app/Contents/MacOS/fen"
		logPath := "/" + proptest.Word(r, 10) + "/" + proptest.Printable(r, 24)
		desired := daemonPlist(binary, logPath)
		variant := desired
		for _, key := range []string{"ExitTimeOut", "ThrottleInterval"} {
			tuning := regexp.MustCompile(`<key>` + key + `</key><integer>[0-9]+</integer>`)
			switch r.Intn(3) {
			case 0:
				variant = tuning.ReplaceAll(variant, nil)
			case 1:
				variant = tuning.ReplaceAll(variant, []byte(`<key>`+key+`</key><integer>`+strconv.Itoa(r.Intn(1000))+`</integer>`))
			}
		}
		if !equivalentRegistration(variant, desired) || !equivalentRegistration(desired, variant) {
			t.Fatalf("tuning-only difference forces a restart:\n%s\n%s", variant, desired)
		}
		moved := daemonPlist(binary+proptest.Word(r, 4), logPath)
		if equivalentRegistration(variant, moved) || equivalentRegistration(moved, variant) {
			t.Fatalf("registration for another program accepted: %q", binary)
		}
		policy := bytes.Replace(variant, []byte("<key>SuccessfulExit</key><false/>"), []byte("<key>SuccessfulExit</key><true/>"), 1)
		if equivalentRegistration(policy, desired) {
			t.Fatal("launch policy change ignored")
		}
	})
}

// A same-build daemon is reused only when it runs from the installed binary
// (after resolving symlinks and redundant path elements) and its
// registration matches.
func TestPropertyDaemonReuseRequiresSameExecutableAndRegistration(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		build := proptest.Word(r, 12)
		root := "/" + proptest.Word(r, 8)
		binary := filepath.Join(root, proptest.Word(r, 8)+".app", "Contents/MacOS/fen")
		running, sameProgram := binary, true
		switch r.Intn(5) {
		case 1:
			running = strings.Replace(binary, "/Contents/", "/./Contents//", 1)
		case 2:
			running, sameProgram = filepath.Join(root, "moved-"+proptest.Word(r, 6)+".app", "Contents/MacOS/fen"), false
		case 3:
			running, sameProgram = "", false
		case 4:
			dir := t.TempDir()
			binary = filepath.Join(dir, "fen")
			running = filepath.Join(dir, "fennec-daemon")
			if err := os.WriteFile(binary, []byte("fixture"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(binary, running); err != nil {
				t.Fatal(err)
			}
		}
		actual := proptest.Pick(r, build, build, "older-"+build)
		registered := r.Intn(3) != 0
		want := actual == build && registered && sameProgram
		if got := reusableDaemon(build, actual, binary, running, registered); got != want {
			t.Fatalf("reusable(build=%q actual=%q binary=%q running=%q registered=%v) = %v, want %v", build, actual, binary, running, registered, got, want)
		}
	})
}

// Standalone daemon autostart never executes a Go test binary, whatever its
// directory or name.
func TestPropertyStandaloneControlNeverStartsATestBinary(t *testing.T) {
	t.Setenv("FENNEC_NO_AUTOSTART", "")
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		dir := filepath.Join(home, proptest.Word(r, 8))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(home, "spawned")
		binary := filepath.Join(dir, proptest.Word(r, 8)+proptest.Pick(r, ".test", ".test.exe"))
		if err := os.WriteFile(binary, []byte("#!/bin/sh\necho spawned > "+strconv.Quote(marker)+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := ensureStandaloneControl(ctx, binary, filepath.Join(home, "ipc", "control.sock"), 0, func() (string, error) {
			return "", errors.New("unavailable")
		})
		if err == nil {
			t.Fatalf("%s: autostart reported success", binary)
		}
		if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
			t.Fatalf("%s was executed (stat %v)", binary, statErr)
		}
	})
}
