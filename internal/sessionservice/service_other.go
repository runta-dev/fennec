//go:build !linux

package sessionservice

import (
	"context"
	"fmt"
	"path/filepath"
)

func Systemd() bool { return false }

var ErrServiceRunning = fmt.Errorf("session service is already running")

func LockService(string) (func(), error) {
	return nil, fmt.Errorf("cloud session service requires Linux")
}

func EnsureService(context.Context, string) error {
	return fmt.Errorf("cloud session service requires Linux")
}

func EnsureServiceFor(context.Context, string, string) error {
	return fmt.Errorf("cloud session service requires Linux")
}

func serviceDirectory(home string) string {
	return filepath.Join(home, ".local/fennec/session-service")
}
