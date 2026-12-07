package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func run(ctx context.Context, duration time.Duration, command []string) int {
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	child := exec.Command(command[0], command[1:]...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "cache sweep start:", err)
		return 1
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	parent := os.Getppid()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err == nil {
				return 0
			}
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() > 0 {
				return exit.ExitCode()
			}
			return 1
		case <-ticker.C:
			if os.Getppid() != parent {
				cancel()
			}
		case <-ctx.Done():
			fmt.Fprintf(os.Stderr, "cache sweep stopped: %v; process group=%d budget=%s\n", ctx.Err(), child.Process.Pid, duration)
			_ = syscall.Kill(-child.Process.Pid, syscall.SIGTERM)
			time.Sleep(200 * time.Millisecond)
			_ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL)
			select {
			case <-done:
			case <-time.After(time.Second):
				fmt.Fprintln(os.Stderr, "cache sweep child did not reap; any surviving lock must be preserved")
			}
			return 124
		}
	}
}

func main() {
	duration := flag.Duration("timeout", 2*time.Minute, "total sweep budget")
	flag.Parse()
	if *duration <= 0 || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: cache-sweep-guard [-timeout 2m] -- command [args...]")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	os.Exit(run(ctx, *duration, flag.Args()))
}
