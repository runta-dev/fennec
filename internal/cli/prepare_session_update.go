package cli

import (
	"context"
	"fennec/internal/commandstream"
	"fennec/internal/control"
	"fennec/internal/setup"
	"fennec/internal/updater"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func prepareSessionUpdate(ctx context.Context, home, artifacts string, releaseVersion ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	client := control.Client{Socket: filepath.Join(home, ".config/fennec/ipc/control.sock")}
	var state struct {
		Runtime struct {
			ID string `json:"runtime_id"`
		} `json:"runtime"`
		Services struct {
			Ready bool `json:"broker_ready"`
		} `json:"services"`
	}
	if err := client.Call(ctx, "state.get", nil, &state); err != nil {
		return err
	}
	if !state.Services.Ready || state.Runtime.ID == "" {
		return fmt.Errorf("session service not connected; preparation deferred to startup")
	}
	var profile struct {
		UserID string `json:"user_id"`
	}
	if err := client.Call(ctx, "account.profile", nil, &profile); err != nil {
		return err
	}
	if profile.UserID == "" {
		return fmt.Errorf("cloud account unavailable")
	}
	return setup.PrewarmTerminalBinary(ctx, artifacts, func(ctx context.Context) (*commandstream.Session, error) {
		return openManagedCommand(ctx, home, profile.UserID, state.Runtime.ID)
	}, releaseVersion...)
}

func prepareSessionUpdateCommand(arguments []string) error {
	if len(arguments) != 1 || !filepath.IsAbs(arguments[0]) {
		return fmt.Errorf("absolute terminal artifacts directory required")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return prepareSessionUpdate(context.Background(), home, arguments[0], updater.BundleVersion(updater.BundlePath(executable)))
}
