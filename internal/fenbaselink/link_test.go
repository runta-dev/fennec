package fenbaselink

import (
	"context"
	"fennec/internal/agentservice"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvConfig, "")
	t.Setenv(EnvURI, "")
	if _, err := Resolve(home, "", false); err != ErrNotConfigured {
		t.Fatalf("empty resolve = %v", err)
	}
	if err := Save(home, Settings{URI: "fennec://alice:file-password@file.example/demo"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(home, ".config", "fennec", "fenbase.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("settings file mode = %v, %v", info, err)
	}
	settings, err := Resolve(home, "", false)
	if err != nil || settings.Source != SourceSettings || !strings.Contains(settings.URI, "file.example") {
		t.Fatalf("settings resolve = %+v, %v", settings, err)
	}
	t.Setenv(EnvURI, "fennec://alice:env-password@env.example/demo")
	if settings, _ = Resolve(home, "", false); settings.Source != SourceEnv {
		t.Fatalf("env resolve = %+v", settings)
	}
	if settings, _ = Resolve(home, "fennec://alice:flag-password@flag.example/demo", false); settings.Source != SourceFlag {
		t.Fatalf("flag resolve = %+v", settings)
	}
	custom := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv(EnvConfig, custom)
	if ConfigPath(home) != custom {
		t.Fatalf("FENBASE_CONFIG ignored: %s", ConfigPath(home))
	}
}

func TestSaveRejectsInvalidURI(t *testing.T) {
	t.Setenv(EnvConfig, "")
	if err := Save(t.TempDir(), Settings{URI: "https://alice@example.com/demo"}); err == nil {
		t.Fatal("saved a non-fennec URI")
	}
}

func TestRedactAndPassword(t *testing.T) {
	for raw, want := range map[string]string{
		"fennec://alice:s3cret@fenbase.example/demo":      "fennec://alice@fenbase.example/demo",
		"fennec://alice:s3cret@fenbase.example:9443/demo": "fennec://alice@fenbase.example:9443/demo",
		"fennec://alice:s3cret@[::1]:7443/":               "fennec://alice@[::1]:7443/",
	} {
		if got := Redact(raw); got != want || strings.Contains(got, "s3cret") {
			t.Errorf("Redact(%q) = %q, want %q", raw, got, want)
		}
	}
	filled, err := WithPassword("fennec://alice@fenbase.example/demo", "p@ss word")
	if err != nil {
		t.Fatal(err)
	}
	target, err := (Settings{URI: filled}).Target()
	if err != nil || target.Password != "p@ss word" || target.Workspace != "demo" || !strings.HasSuffix(target.Endpoint, ":7443/v1") {
		t.Fatalf("target = %+v, %v", target, err)
	}
}

func TestStatusNeverIncludesPassword(t *testing.T) {
	link, err := New(Settings{URI: "fennec://alice:do-not-leak@fenbase.example/demo"})
	if err != nil {
		t.Fatal(err)
	}
	status := link.Status()
	if status.Target != "fennec://alice@fenbase.example/demo" || status.User != "alice" || status.Workspace != "demo" || status.State != StateDisconnected {
		t.Fatalf("status = %+v", status)
	}
}

func TestConsumeAdvancesCursorAndResyncsOnGap(t *testing.T) {
	events := make(chan agentservice.SessionEvent, 8)
	for _, sequence := range []uint64{3, 4, 5, 7} {
		events <- agentservice.SessionEvent{Sequence: sequence}
	}
	cursor := uint64(4)
	var applied []uint64
	resync, err := consume(context.Background(), events, &cursor, func(event agentservice.SessionEvent) error {
		applied = append(applied, event.Sequence)
		return nil
	})
	if err != nil || !resync || cursor != 5 || len(applied) != 1 || applied[0] != 5 {
		t.Fatalf("resync=%v err=%v cursor=%d applied=%v", resync, err, cursor, applied)
	}
	close(events)
	if resync, err = consume(context.Background(), events, &cursor, nil); resync || err != nil {
		t.Fatalf("closed channel: resync=%v err=%v", resync, err)
	}
}
