package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestControlDescriptionPreservesRunningComputerEndpoint(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config/fennec/ipc/computer.endpoint")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const existing = "running-daemon-endpoint"
	if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, services, controller := newControlApplication(ctx, home, filepath.Join(home, "fen"))
	defer services.close()
	defer cancel()
	if len(controller.Handlers()) == 0 {
		t.Fatal("control description has no methods")
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != existing {
			t.Fatal("describing control replaced the running bridge")
		}
		time.Sleep(time.Millisecond)
	}
}
