package installation

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func quarantinedBundle(t *testing.T) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Fennec.app")
	inner := filepath.Join(app, "Contents/MacOS")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, "Fennec"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{app, filepath.Join(inner, "Fennec")} {
		if err := unix.Lsetxattr(path, quarantineAttribute, []byte("0083;00000000;Safari;"), 0); err != nil {
			t.Skipf("extended attributes unavailable: %v", err)
		}
	}
	return app
}

func quarantined(path string) bool {
	_, err := unix.Lgetxattr(path, quarantineAttribute, nil)
	return err == nil
}

func TestInstalledCopyAcceptedByGatekeeperIsNotQuarantined(t *testing.T) {
	app := quarantinedBundle(t)
	releaseQuarantine(context.Background(), app, func(context.Context, string) bool { return true }, clearQuarantine)
	if quarantined(app) || quarantined(filepath.Join(app, "Contents/MacOS/Fennec")) {
		t.Fatal("an accepted installed copy still carries the quarantine flag, so macOS asks again")
	}
}

func TestInstalledCopyRejectedByGatekeeperStaysQuarantined(t *testing.T) {
	app := quarantinedBundle(t)
	cleared := false
	releaseQuarantine(context.Background(), app, func(context.Context, string) bool { return false }, func(context.Context, string) error { cleared = true; return nil })
	if cleared || !quarantined(app) {
		t.Fatal("a copy Gatekeeper rejects must keep its quarantine flag")
	}
}

func TestUnquarantinedCopySkipsAssessment(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Fennec.app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	releaseQuarantine(context.Background(), app, func(context.Context, string) bool { t.Fatal("assessed an app without quarantine"); return false }, clearQuarantine)
}

func TestUnsignedQuarantinedCopyKeepsFlagWithRealGatekeeper(t *testing.T) {
	app := quarantinedBundle(t)
	releaseQuarantine(context.Background(), app, gatekeeperAccepts, clearQuarantine)
	if !quarantined(app) {
		t.Fatal("Gatekeeper accepted an unsigned bundle")
	}
}
