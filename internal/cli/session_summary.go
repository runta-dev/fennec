package cli

import (
	"context"
	"encoding/json"
	"io"

	"fennec/internal/board"
)

// Ask the board to skip message rendering and attachment previews. Strip
// messages here too for older boards that ignore the view parameter.
func readSessionSummary(ctx context.Context, call sessionCaller, path string, output io.Writer) error {
	params := map[string]any{"method": "GET", "path": path + "?view=summary"}
	var status map[string]json.RawMessage
	if err := call(ctx, "board.call", params, &status); err != nil {
		return err
	}
	delete(status, "messages")
	return json.NewEncoder(output).Encode(status)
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
