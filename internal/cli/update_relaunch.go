package cli

import (
	"context"
	"errors"
	"fennec/internal/installation"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Only called by the installer's verified-publish/rollback reopen hook. launchd,
// not the retiring daemon, owns both the worker and the last-resort UI job.
func scheduleUpdateRelaunch(ctx context.Context, home, app string) error {
	directory := filepath.Join(home, ".config/fennec/ipc")
	info, err := os.Lstat(directory)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("private update relaunch directory required")
	}
	label := "com.runta.fennec.update-relaunch." + strconv.FormatInt(time.Now().UnixNano(), 10)
	output := filepath.Join(directory, "update-relaunch.log")
	err = exec.CommandContext(ctx, "/bin/launchctl", "submit", "-l", label, "-o", output, "-e", output, "--", filepath.Join(app, "Contents/MacOS/fen"), "update-relaunch-worker", label).Run()
	if err != nil {
		return fmt.Errorf("schedule update relaunch: %w", err)
	}
	return nil
}

func updateRelaunchWorker(args []string) error {
	if runtime.GOOS != "darwin" || len(args) != 1 {
		return fmt.Errorf("invalid update relaunch worker")
	}
	suffix := strings.TrimPrefix(args[0], "com.runta.fennec.update-relaunch.")
	if suffix == args[0] {
		return fmt.Errorf("invalid update relaunch label")
	}
	if _, err := strconv.ParseInt(suffix, 10, 64); err != nil {
		return fmt.Errorf("invalid update relaunch label")
	}
	// Derive the bundle from our own executable, never an unverified caller path.
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	location, err := installation.Inspect(binary, home)
	if err != nil {
		return err
	}
	if location.Required {
		return fmt.Errorf("update relaunch requires an installed application")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app := location.Application
	exe := filepath.Join(app, "Contents/MacOS/Fennec")
	// Do not reopen an altered or unsigned bundle, even in the fallback.
	if err := installation.SystemOperations().Verify(ctx, app); err != nil {
		return err
	}
	running, open := platformUIControls(app, nil)
	fallback := func(ctx context.Context) error {
		// A direct child (even setsid) can die when its launchd job exits. Give the
		// application its own one-shot job, with no KeepAlive or login-item change.
		output := filepath.Join(home, ".config/fennec/ipc/update-relaunch-ui.log")
		return exec.CommandContext(ctx, "/bin/launchctl", "submit", "-l", args[0]+".ui", "-o", output, "-e", output, "--", exe, "--installed-application", app, "--update-relaunch-fallback").Run()
	}
	err = confirmUpdateRelaunch(ctx, open, fallback, running, 10*time.Second)
	if err != nil {
		log.Printf("update relaunch failed: %v", err)
	} else {
		log.Print("update relaunch confirmed: installed UI finished launching")
	}
	// Remove only our completed worker. The fallback UI has a separate label.
	cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	_ = exec.CommandContext(cleanup, "/bin/launchctl", "remove", args[0]).Run()
	return err
}

func platformUIControls(app string, run func(context.Context, string, ...string) error) (running func(context.Context) bool, open func(context.Context) error) {
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		}
	}
	exe := filepath.Join(app, "Contents/MacOS/Fennec")
	running = func(ctx context.Context) bool {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return run(probe, exe, "--platform-ui-running", app) == nil
	}
	open = func(ctx context.Context) error {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// Without -n, retries coalesce with an application still starting.
		return run(attempt, "/usr/bin/open", "-g", app, "--args", "--installed-application", app)
	}
	return running, open
}

func confirmUpdateRelaunch(ctx context.Context, open, fallback func(context.Context) error, running func(context.Context) bool, grace time.Duration) error {
	wait := func() bool {
		deadline := time.NewTimer(grace)
		defer deadline.Stop()
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			if running(ctx) {
				return true
			}
			select {
			case <-ctx.Done():
				return false
			case <-deadline.C:
				return false
			case <-tick.C:
			}
		}
	}
	var last error
	for i := 0; i < 2; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if running(ctx) {
			return nil
		}
		last = open(ctx)
		if last != nil {
			log.Printf("update relaunch open attempt %d: %v", i+1, last)
		}
		if wait() {
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	log.Print("update relaunch: LaunchServices unconfirmed; using independent UI job")
	if err := fallback(ctx); err != nil {
		return errors.Join(last, err)
	}
	if wait() {
		return nil
	}
	return errors.Join(last, fmt.Errorf("installed UI launch was not confirmed"))
}
