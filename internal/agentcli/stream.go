package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"fennec/internal/chatlog"
	"fennec/internal/runtime"
)

type statusEvent struct {
	Type string `json:"type"`
	session
}

type screenEvent struct {
	Type string `json:"type"`
	ID   string `json:"session_id"`
	Text string `json:"text"`
}

func screen(ctx context.Context, r *runtime.LocalRuntime, s session) (screenEvent, error) {
	raw, err := r.Query(ctx, "terminal.read", map[string]any{"terminal": s.Address, "lines": 0})
	if err != nil {
		return screenEvent{}, err
	}
	var result struct{ Text *string }
	if len(raw) > 1<<20 || json.Unmarshal(raw, &result) != nil || result.Text == nil {
		return screenEvent{}, errors.New("invalid agent screen")
	}
	return screenEvent{"screen", s.ID, *result.Text}, nil
}

// Keep a log line's items together. The offset is safe to resume only after
// the entire batch has been written, including any filtered-out tool output.
type transcriptEvent struct {
	Type   string          `json:"type"`
	ID     string          `json:"session_id"`
	Items  json.RawMessage `json:"items"`
	Offset int64           `json:"offset"`
	Reset  bool            `json:"reset"`
}

type logReader interface {
	Read(address, id string, offset int64) (string, error)
	ReadPath(address, id, path string, offset int64) (string, error)
}

func drain(ctx context.Context, reader logReader, s session, cursor *chatlog.Cursor, enc *json.Encoder) error {
	reset := false
	for ctx.Err() == nil {
		var raw string
		var err error
		if s.State != "live" || reset {
			// After exit the PID is gone. Drain only a path we resolved
			// while this terminal still belonged to the requested session.
			if cursor.Path == "" {
				return nil
			}
			raw, err = reader.ReadPath(s.Address, s.ID, cursor.Path, cursor.Offset)
		} else {
			raw, err = reader.Read(s.Address, s.ID, cursor.Offset)
		}
		if err != nil {
			return err
		}
		var batch struct {
			transcriptEvent
			Path string
		}
		if json.Unmarshal([]byte(raw), &batch) != nil || len(batch.Items) == 0 || batch.Items[0] != '[' || batch.Offset < 0 {
			return errors.New("invalid transcript response")
		}
		if batch.Path == "" {
			return nil // The agent has not written its first message yet.
		}
		if cursor.Path != "" && cursor.Path != batch.Path {
			// Even a larger replacement file must be read from the start.
			*cursor = chatlog.Cursor{Path: batch.Path}
			reset = true
			continue
		}
		cursor.Path = batch.Path
		batch.Reset = batch.Reset || reset
		if !batch.Reset && batch.Offset == cursor.Offset {
			return nil
		}
		batch.Type, batch.ID = "transcript", s.ID
		if err := enc.Encode(batch.transcriptEvent); err != nil {
			return err
		}
		cursor.Offset = batch.Offset
		reset = false
	}
	return ctx.Err()
}

func stream(ctx context.Context, r *runtime.LocalRuntime, s session, o options, reader logReader, enc *json.Encoder) error {
	// These agents have no native conversation parser. Their visible
	// terminal is still watchable without attaching or stealing focus.
	switch s.Agent {
	case "grok", "opencode", "zcode":
		if o.offset != 0 {
			return errors.New("this agent provides a screen stream only")
		}
		o.screen = true
	}
	cursor := chatlog.Cursor{Offset: o.offset}
	var previous session
	var lastScreen screenEvent
	for {
		if s.State == "live" && s != previous {
			if err := enc.Encode(statusEvent{"status", s}); err != nil {
				return err
			}
			previous = s
		}
		if o.screen {
			current, err := screen(ctx, r, s)
			if err != nil {
				return err
			}
			if current != lastScreen {
				if err := enc.Encode(current); err != nil {
					return err
				}
				lastScreen = current
			}
		} else if err := drain(ctx, reader, s, &cursor, enc); err != nil {
			return err
		}
		if s.State != "live" {
			// Consumers may close the stream as soon as they see exit.
			return enc.Encode(statusEvent{"status", s})
		}
		if o.once {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		next, err := s.refresh(ctx, r)
		if err != nil {
			return err
		}
		s = next
	}
}
