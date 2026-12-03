package queuescheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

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
