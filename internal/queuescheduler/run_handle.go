package queuescheduler

import (
	"context"
	"encoding/json"
	"fennec/internal/board"
	"fmt"
	"os"
	"strconv"
	"time"
)

// TerminalIDEnv is set by herdr-core in every terminal it runs.
const TerminalIDEnv = "HC_TERMINAL_ID"

// RunHandleFromTerminal is the run handle of the queue thread whose agent
// runs in the herdr terminal id, read from the terminal's labels. It serves
// agents started before launches carried board.RunHandleEnv (FEN-862), so
// their short commands work too.
func RunHandleFromTerminal(ctx context.Context, query func(ctx context.Context, method string, params any) (json.RawMessage, error), id string) (board.RunHandle, error) {
	raw, err := query(ctx, "terminal.list", ListAll)
	if err != nil {
		return board.RunHandle{}, err
	}
	var list struct {
		Terminals []struct {
			Address string            `json:"address"`
			Labels  map[string]string `json:"labels"`
		} `json:"terminals"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return board.RunHandle{}, fmt.Errorf("invalid terminal listing")
	}
	for _, t := range list.Terminals {
		if t.Address != id {
			continue
		}
		n, _ := strconv.Atoi(t.Labels["fennec.request"])
		h := board.RunHandle{Project: t.Labels["fennec.queue"], Number: n, Agent: t.Labels["fennec.agent"], Session: t.Labels["fennec.session"]}
		if _, err := board.ParseRunHandle(h.String()); err != nil {
			return board.RunHandle{}, fmt.Errorf("terminal %s runs no queue thread", id)
		}
		return h, nil
	}
	return board.RunHandle{}, fmt.Errorf("terminal %s not found", id)
}

// SetRunHandleFromTerminal sets board.RunHandleEnv for a short-form queue
// command run in a herdr terminal that was started without it. Otherwise it
// does nothing; the command then reports what is missing.
func SetRunHandleFromTerminal(query func(ctx context.Context, method string, params any) (json.RawMessage, error), args []string) {
	id := os.Getenv(TerminalIDEnv)
	if os.Getenv(board.RunHandleEnv) != "" || id == "" || board.ShortRunArgs(args) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if h, err := RunHandleFromTerminal(ctx, query, id); err == nil {
		os.Setenv(board.RunHandleEnv, h.String())
	}
}
