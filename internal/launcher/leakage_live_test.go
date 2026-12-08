package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/terminalstream"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveTerminalLeakage exercises the real production ExecuteStream path
// (probeDisplay, CaptureLocalTerminalEnv, OfferLocal, terminalstream.Serve,
// herdr-core, predict.Engine, viewerStdout/apcFilter, terminalinput.Decoder,
// terminalstate.Restore) against a real cloud agent.
//
// Driven by scripts/terminal-leakage (go run ./scripts/terminal-leakage) with FENNEC_LIVE_LEAKAGE_TEST=1.
func TestLiveTerminalLeakage(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_LEAKAGE_TEST") != "1" {
		t.Skip("set FENNEC_LIVE_LEAKAGE_TEST=1 (see scripts/terminal-leakage)")
	}
	agent := os.Getenv("FENNEC_LIVE_AGENT")
	if agent == "" {
		agent = "claude"
	}
	serveCmd := os.Getenv("FENNEC_LIVE_SERVE_CMD")
	if serveCmd == "" {
		t.Fatal("FENNEC_LIVE_SERVE_CMD is required (e.g. '/path/to/fennec-terminal serve --protocol=11')")
	}
	parts := strings.Fields(serveCmd)

	// Use /tmp explicitly so the unix socket path stays well below macOS's
	// 104-byte sun_path limit (macOS GUI apps set a long $TMPDIR under /var/folders).
	home, err := os.MkdirTemp("/tmp", "fl-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ipcDir := filepath.Join(home, ".config/fennec/ipc")
	if err := os.MkdirAll(ipcDir, 0700); err != nil {
		t.Fatal(err)
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	sessionID := hex.EncodeToString(nonce[:])

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	transport, err := terminalstream.Start(cmd)
	if err != nil {
		t.Fatalf("start transport: %v", err)
	}
	defer transport.Close()

	readyCtx, readyCancel := context.WithTimeout(ctx, 15*time.Second)
	defer readyCancel()
	if err := transport.Ready(readyCtx); err != nil {
		t.Fatalf("transport ready: %v", err)
	}

	opening := terminalstream.Frame{
		Type: "launch",
		ID:   sessionID,
		Launch: &cloudruntime.LocalLaunch{
			ID:             sessionID,
			Agent:          agent,
			LocalDirectory: "/tmp",
			Device:         "1234abcd",
		},
	}
	socketPath, err := terminalstream.OfferLocal(ctx, transport, ipcDir, opening)
	if err != nil {
		t.Fatalf("offer local: %v", err)
	}

	plan := LaunchPlan{
		RuntimeID:  "00000000-0000-0000-0000-000000000000",
		Device:     "1234abcd",
		SessionID:  sessionID,
		StreamID:   sessionID,
		StreamPath: socketPath,
		Agent:      agent,
		Resume:     true,
	}
	intent := LaunchIntent{
		RequestID: sessionID,
		Agent:     agent,
		Directory: "/tmp",
	}

	err = ExecuteStream(plan, intent, home, func() {})
	var detached DetachedError
	if err != nil && !errors.As(err, &detached) {
		t.Fatalf("ExecuteStream: %v", err)
	}
}
