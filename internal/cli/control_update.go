package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/connectivity"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/installation"
	"fennec/internal/launchprofile"
	"fennec/internal/updater"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

var (
	activeUpdaterMu sync.Mutex
	activeUpdater   *updater.Service
)

func startControlUpdater(ctx context.Context, _ *controlplane.Controller) {
	activeUpdaterMu.Lock()
	svc := activeUpdater
	activeUpdaterMu.Unlock()
	if svc != nil {
		svc.Start(ctx)
	}
}

func installUpdateControl(home, executable string, settings *desktopSettings, network *connectivity.Monitor, controller *controlplane.Controller) *updater.Service {
	bundlePath := updater.BundlePath(os.Args[0])
	if bundlePath == "" {
		bundlePath = updater.BundlePath(executable)
	}
	svc := updater.NewService(updater.Config{
		Bundle:  bundlePath,
		Network: network,
		AutoEnabled: func() bool {
			prefs, ok := settings.snapshot().(desktopPreferences)
			return !ok || !prefs.NoAutoUpdate
		},
		PrepareUpdate: func(ctx context.Context, stagedApp, destinationBundle string) (updater.PreparedUpdate, error) {
			return prepareControlUpdate(ctx, home, stagedApp, destinationBundle, false)
		},
		PrepareMinimal: func(ctx context.Context, stagedApp, destinationBundle string) (updater.PreparedUpdate, error) {
			return prepareControlUpdate(ctx, home, stagedApp, destinationBundle, true)
		},
	})

	activeUpdaterMu.Lock()
	activeUpdater = svc
	activeUpdaterMu.Unlock()
	registerUpdateControl(svc, controller)
	return svc
}

func registerUpdateControl(svc *updater.Service, controller *controlplane.Controller) {
	controller.UpdateState = func() any {
		return svc.Snapshot(context.Background(), false)
	}
	controller.Additional["update.status"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			Fresh bool `json:"fresh"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid update status request"}
		}
		return svc.Snapshot(ctx, req.Fresh), nil
	}
	controller.Additional["update.check"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			Download *bool `json:"download"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid update check request"}
		}
		download := true
		if req.Download != nil {
			download = *req.Download
		}
		return svc.Check(ctx, download), nil
	}
	controller.Additional["update.download"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
		return svc.Download(ctx), nil
	}
	controller.Additional["update.install"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
		snap, err := svc.Install(ctx)
		if err != nil {
			return snap, &control.Fault{Code: "update_failed", Message: err.Error(), Retryable: snap.Retry}
		}
		return snap, nil
	}
}

// prepareControlUpdate copies and verifies the staged app. minimal skips
// running the candidate (warm and session prewarm) for the one-shot fallback.
func prepareControlUpdate(ctx context.Context, home, stagedApp, destinationBundle string, minimal bool) (updater.PreparedUpdate, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("bundle installation requires macOS")
	}
	ops := installation.SystemOperations()
	// Verify the exact private copy, including its signer, before any
	// executable is warmed or the running application is stopped.
	ops.Verify = func(ctx context.Context, candidate string) error {
		return updater.VerifySameSigner(ctx, destinationBundle, candidate)
	}
	if !minimal {
		ops.Warm = func(ctx context.Context, candidate string) error {
			defer launchprofile.Begin("update.warm_executable")()
			warm, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			// Help never restores credentials, starts a daemon or launches
			// an agent. macOS evaluates the verified bundle before main.
			if err := exec.CommandContext(warm, filepath.Join(candidate, "Contents/MacOS/fen"), "fen", "--help").Run(); err != nil {
				return err
			}
			return nil
		}
		ops.PrepareServices = func(_ context.Context, candidate string) error {
			defer launchprofile.Begin("update.prewarm_sessions")()
			releaseVersion := updater.BundleVersion(candidate)
			// The upload runs in the background from a private copy; staging
			// neither waits on it nor exposes the staged tree to it.
			startSessionPrewarm(filepath.Join(candidate, "Contents/Resources"), func(ctx context.Context, artifacts string) error {
				return prepareSessionUpdate(ctx, home, artifacts, releaseVersion)
			})
			return nil
		}
	}
	baseOpenUI := ops.OpenUI
	ops.OpenUI = func(openCtx context.Context, appPath string) error {
		return relaunchAppWithRetry(openCtx, home, appPath, baseOpenUI)
	}
	prepared, err := installation.Prepare(ctx, stagedApp, destinationBundle, true, ops)
	if err != nil {
		return nil, err
	}
	return &preparedControlUpdate{Prepared: prepared, bundle: destinationBundle}, nil
}

type preparedControlUpdate struct {
	*installation.Prepared
	bundle string
}

func (p *preparedControlUpdate) Apply(ctx context.Context) error {
	if _, err := p.Prepared.Apply(ctx); err != nil {
		return err
	}
	// This job is independent of both the old daemon and native UI cold start.
	scheduleDetachedDaemonRollover(p.bundle)
	return nil
}

func relaunchAppWithRetry(ctx context.Context, home, appPath string, openOnce func(context.Context, string) error) error {
	waits := []time.Duration{300 * time.Millisecond, 600 * time.Millisecond, time.Second, 2 * time.Second}
	var lastErr error
	for i := 0; i <= len(waits); i++ {
		if i > 0 {
			timer := time.NewTimer(waits[i-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if openOnce != nil {
			if err := openOnce(ctx, appPath); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
	}
	exe := filepath.Join(appPath, "Contents/MacOS/Fennec")
	if info, err := os.Stat(exe); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
		logDir := filepath.Join(home, ".config/fennec/logs")
		_ = os.MkdirAll(logDir, 0700)
		cmd := exec.Command(exe, "--installed-application", appPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
			return nil
		}
	}
	return lastErr
}
