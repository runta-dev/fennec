package runtime

import (
	"context"
	"fennec/internal/board"
	"fmt"
	"regexp"
	"strconv"
	"time"
)

func StopScript(address, sessionID string) (string, error) {
	if !regexp.MustCompile(`^t[0-9a-z]+$`).MatchString(address) || !sessionIDPattern.MatchString(sessionID) {
		return "", fmt.Errorf("valid Herdr address and Fennec session ID required")
	}
	return "exec \"$HOME/.local/fennec/bin/fennec-terminal\" stop " + address + " " + sessionID + "\n", nil
}

func (runtime *LocalRuntime) Stop(ctx context.Context, address, id string) (LocalTerminal, error) {
	if IsCodexAppServerAddress(address) {
		return runtime.stopCodexAppServerSession(ctx, address, id)
	}
	started := time.Now()
	terminal, err := runtime.Terminal(ctx, address, id)
	if err != nil {
		return LocalTerminal{}, err
	}
	timings := map[string]float64{"stop_lookup": float64(time.Since(started).Microseconds()) / 1000}
	if project := board.LabelProject(terminal.Labels); project != "" && terminal.State != "finished" {
		number, err := strconv.Atoi(terminal.Labels["fennec.request"])
		if err != nil {
			return LocalTerminal{}, fmt.Errorf("invalid thread identity")
		}
		scheduled, err := (board.Store{Home: runtime.Home}).StopSession(project, number, id, "")
		if err != nil {
			return LocalTerminal{}, err
		}
		if scheduled {
			wait, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for terminal.State != "finished" {
				select {
				case <-wait.Done():
					return LocalTerminal{}, fmt.Errorf("stop requested; session end not confirmed: %w", wait.Err())
				case <-ticker.C:
				}
				terminal, err = runtime.Terminal(wait, address, id)
				if err != nil {
					return LocalTerminal{}, err
				}
			}
		}
	}
	if terminal.State != "finished" {
		started = time.Now()
		if _, err := runtime.Run(ctx, "kill", address); err != nil {
			return LocalTerminal{}, fmt.Errorf("stop not confirmed; inspect session before retrying")
		}
		timings["stop_kill"] = float64(time.Since(started).Microseconds()) / 1000
		started = time.Now()
		terminal, err = runtime.Terminal(ctx, address, id)
		if err != nil || terminal.State != "finished" {
			return LocalTerminal{}, fmt.Errorf("stop not confirmed; inspect session before retrying")
		}
		timings["stop_confirm"] = float64(time.Since(started).Microseconds()) / 1000
	}
	terminal.Timings = timings
	return terminal, nil
}
