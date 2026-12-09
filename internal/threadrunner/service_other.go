//go:build !linux

package threadrunner

import (
	"context"
	"fmt"
	"path/filepath"
)

func Systemd() bool { return false }

var ErrServiceRunning = fmt.Errorf("thread runner is already running")

func LockService(string) (func(), error) {
	return nil, fmt.Errorf("cloud thread service requires Linux")
}

func EnsureService(context.Context, string) error {
	return fmt.Errorf("cloud thread service requires Linux")
}

func EnsureServiceFor(context.Context, string, string) error {
	return fmt.Errorf("cloud thread service requires Linux")
}

func serviceDirectory(home string) string {
	return filepath.Join(home, ".local/fennec/thread-service")
}
