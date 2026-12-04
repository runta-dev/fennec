//go:build !linux

package threadscheduler

import (
	"context"
	"fmt"
)

func Systemd() bool { return false }

var ErrServiceRunning = fmt.Errorf("thread scheduler is already running")

func LockService(string) (func(), error) {
	return nil, fmt.Errorf("cloud thread service requires Linux")
}

func EnsureService(context.Context, string) error {
	return fmt.Errorf("cloud thread service requires Linux")
}
