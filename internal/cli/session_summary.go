package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"fennec/internal/board"
)

// Ask the board to skip message rendering and attachment previews. Strip
// messages here too for older boards that ignore the view parameter.
func readSessionSummary(ctx context.Context, call sessionCaller, path string, wait bool, output io.Writer) error {
	params := map[string]any{"method": "GET", "path": path + "?view=summary"}
	var last map[string]json.RawMessage
	for {
		var raw json.RawMessage
		err := call(ctx, "board.call", params, &raw)
		if err != nil {
			if !wait || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return err
			}
			break
		}
		var request board.Request
		if err := json.Unmarshal(raw, &request); err != nil {
			return err
		}
		var status map[string]json.RawMessage
		if err := json.Unmarshal(raw, &status); err != nil {
			return err
		}
		delete(status, "messages")
		last = status
		if !wait || sessionActionable(request) {
			return json.NewEncoder(output).Encode(last)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			continue
		}
		break
	}
	if last != nil {
		if err := json.NewEncoder(output).Encode(last); err != nil {
			return err
		}
	}
	return &sessionCommandError{code: "timeout", message: "Timed out waiting for the thread", exit: 5}
}

func sessionActionable(r board.Request) bool {
	// An accepted answer remains on the asking run until delivery.
	if r.Asking() && r.Answer != nil {
		return false
	}
	if r.Question != nil && r.Answer == nil {
		return true
	}
	switch r.Status {
	case board.NeedsYou, board.Review, board.Resolved, board.Failed, board.Unknown, board.Done, "stopped":
		return true
	}
	return len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "stopped"
}

func encodeUnavailableOutput(output io.Writer, raw json.RawMessage, r board.Request, ended bool) error {
	response := map[string]any{"request": raw, "result": nil}
	if ended {
		response["ended"], response["message"] = true, "session ended"
		for i := len(r.Messages) - 1; i >= 0; i-- {
			m := r.Messages[i]
			if m.RunID != "" && r.Session != "" && m.RunID != r.Session {
				continue
			}
			if m.FollowUp || m.InSession || m.Permission != nil {
				continue
			}
			if m.Body != "" && (m.Agent != "" && m.Author == m.Agent || board.Agents[m.Author]) {
				response["text"] = m.Body
				break
			}
		}
	}
	return json.NewEncoder(output).Encode(response)
}
