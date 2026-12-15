package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/launcher"
	"fmt"
	"io"
	"time"
)

const fenTakeoverUsage = "usage: fen takeover [agent on | agent off | routing]"

var takeoverCallControl = func(method string, params map[string]any, output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	if err := ensureControl(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return callControl([]string{method}, bytes.NewReader(data), output)
}

func fenTakeoverCommand(args []string, jsonOutput bool, output, notice io.Writer) error {
	positional := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			continue
		}
		positional = append(positional, arg)
	}
	if len(positional) == 0 {
		return takeoverCallControl("takeover.get", map[string]any{}, output)
	}
	if len(positional) == 1 && positional[0] == "routing" {
		return takeoverCallControl("takeover.routing", map[string]any{}, output)
	}
	if len(positional) != 2 || (positional[1] != "on" && positional[1] != "off") {
		return fmt.Errorf(fenTakeoverUsage)
	}
	agentID := positional[0]
	enabled := positional[1] == "on"
	if !enabled {
		return takeoverCallControl("takeover.set", map[string]any{"agent": agentID, "enabled": false}, output)
	}
	if !launcher.Supported[agentID] && agentID != agent.CodexDesktopID {
		return fmt.Errorf("unsupported takeover agent %q", agentID)
	}
	return takeoverCallControl("takeover.set", map[string]any{"agent": agentID, "enabled": true}, output)
}
