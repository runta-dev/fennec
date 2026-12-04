package threadscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var kimiMissingModel = regexp.MustCompile(`(?m)^\s*Error:\s+Failed to start a session:\s+Model "([A-Za-z0-9][A-Za-z0-9._:@/-]{0,255})" is not configured in config\.toml\.`)

func kimiStartFailure(text string) string {
	if !strings.Contains(text, "No session yet") || !kimiInputReady(text) {
		return ""
	}
	if match := kimiMissingModel.FindStringSubmatch(text); match != nil {
		return fmt.Sprintf("Kimi cannot start: model %q is not configured for this session; choose a model available in the current launch mode", match[1])
	}
	return ""
}

func kimiInputReady(text string) bool {
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "│ >") || index == 0 || index+2 >= len(lines) {
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(lines[index-1]), "╭─") {
			continue
		}
		for bottom := index + 1; bottom+1 < len(lines); bottom++ {
			if !strings.HasPrefix(strings.TrimSpace(lines[bottom]), "╰─") {
				continue
			}
			footer := strings.TrimSpace(lines[bottom+1])
			mode := strings.HasPrefix(footer, "Never Ask") || strings.HasPrefix(footer, "Ask When Needed") || strings.HasPrefix(footer, "Plan")
			return mode && strings.Contains(strings.Join(lines[bottom+1:], "\n"), "context:")
		}
	}
	return false
}

func waitForKimiInput(ctx context.Context, query func(context.Context, string, any) (json.RawMessage, error), terminal string) error {
	deadline := time.Now().Add(settleWindow)
	for {
		raw, err := query(ctx, "terminal.get", map[string]any{"terminal": terminal})
		if err != nil {
			return err
		}
		var state struct {
			State string `json:"state"`
			Turn  uint64 `json:"turn"`
		}
		if json.Unmarshal(raw, &state) != nil || state.State == "" {
			return fmt.Errorf("invalid terminal state while waiting for Kimi input")
		}
		if state.State != "live" {
			return fmt.Errorf("Kimi ended before its input box was ready; nothing was typed")
		}
		raw, err = query(ctx, "terminal.read", map[string]any{"terminal": terminal, "lines": 0})
		if err != nil {
			return err
		}
		var screen struct {
			Text string `json:"text"`
		}
		if err = json.Unmarshal(raw, &screen); err != nil {
			return err
		}
		if failure := kimiStartFailure(screen.Text); state.Turn == 0 && failure != "" {
			return errors.New(failure)
		}
		if kimiInputReady(screen.Text) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Kimi input box was not ready after %s; nothing was typed", settleWindow)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(settlePoll):
		}
	}
}
