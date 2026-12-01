//go:build unix

// Package stackdump writes every goroutine's stack to a private file on
// SIGUSR1 without stopping the process. It exists for hangs that log nothing,
// such as a stream that silently stops delivering bytes. SIGUSR2 records a
// CPU profile, for work too short to show up in stack dumps.
package stackdump

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Install handles SIGUSR1 and SIGUSR2 until ctx ends. SIGUSR1 writes
// dir/goroutines-<pid>-<UTC time>.txt (0600). SIGUSR2 starts a CPU profile,
// dir/cpu-<pid>-<UTC time>.pprof, that ends after ProfileLength or at the
// next SIGUSR2. Install before anything can receive the signals: Go's default
// action for either terminates the process.
func Install(ctx context.Context, dir string) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		defer signal.Stop(signals)
		var profile *cpuProfile
		var done <-chan time.Time
		stop := func() {
			if profile != nil {
				profile.stop()
				profile, done = nil, nil
			}
		}
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				stop()
			case sig := <-signals:
				if sig == syscall.SIGUSR1 {
					_, _ = Write(dir)
				} else if profile != nil {
					stop()
				} else if p, err := startCPUProfile(dir); err == nil {
					profile, done = p, time.After(ProfileLength)
				}
			}
		}
	}()
}
