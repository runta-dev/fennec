package cli

import (
	"bytes"
	"encoding/json"
	"io"

	"fennec/internal/board"
)

func sessionView(raw json.RawMessage, request board.Request) (map[string]any, error) {
	var view map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&view); err != nil {
		return nil, err
	}
	if request.Status != "" {
		view["status"] = request.SessionStatus()
	}
	if summary := request.SessionSummary(); summary != "" {
		view["summary"] = summary
	}
	for list, key := range map[string]string{"runs": "state", "related": "status"} {
		rows, _ := view[list].([]any)
		for _, row := range rows {
			fields, _ := row.(map[string]any)
			if state, ok := fields[key].(string); ok {
				fields[key] = board.SessionState(state)
			}
		}
	}
	return view, nil
}

func encodeUnavailableOutput(output io.Writer, view map[string]any, request board.Request, ended bool) error {
	response := map[string]any{"request": view, "result": nil}
	if ended {
		response["ended"], response["message"] = true, "session ended"
		if report := request.SessionReport(); report != "" {
			response["text"] = report
		}
	}
	return json.NewEncoder(output).Encode(response)
}
