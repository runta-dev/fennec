package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"fennec/internal/board"
)

const HerdrSendTimeout = 90 * time.Second

func HerdrQueryTimeout(method string) time.Duration {
	if method == "terminal.send" {
		return HerdrSendTimeout
	}
	return 20 * time.Second
}

// Use the public API through connect so Herdr resolves its own socket and
// configuration. The CLI's ls formatter drops labels and titles, requiring an
// extra get per terminal; terminal.list returns one complete, current snapshot.
func herdrQuery(home string) func(context.Context, string, any) (json.RawMessage, error) {
	return func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			return nil, err
		}
		if method == "terminal.send" {
			// FEN-937: journal what Fennec types before typing it, so the
			// typed-message mirror knows it as Fennec's own input by what
			// was sent, whatever its wording. Best effort: a journal that
			// cannot be written must not hold up the delivery.
			if terminal, text := sentInput(params); terminal != "" {
				_ = board.RecordSent(home, terminal, text)
			}
		}
		step, cancel := context.WithTimeout(ctx, HerdrQueryTimeout(method))
		defer cancel()
		command := exec.CommandContext(step, filepath.Join(home, ".local/bin/herdr-core"), "connect")
		command.Stdin = bytes.NewReader(append(request, '\n'))
		raw, err := command.Output()
		if err != nil {
			if step.Err() != nil {
				return nil, fmt.Errorf("Herdr %s was not confirmed: %w", method, step.Err())
			}
			return nil, err
		}
		return decodeHerdrReply(raw)
	}
}

// sentInput is the terminal and text of a terminal.send request.
func sentInput(params any) (terminal, text string) {
	p, ok := params.(map[string]any)
	if !ok {
		return "", ""
	}
	terminal, _ = p["terminal"].(string)
	text, _ = p["text"].(string)
	return terminal, text
}

type herdrRefusal struct {
	Data struct {
		Kind string `json:"kind"`
	} `json:"data"`
}

func (e *herdrRefusal) Error() string { return "Herdr refused input: " + e.Data.Kind }

// HerdrRefusal builds the error a herdr-core refusal of this kind decodes to.
func HerdrRefusal(kind string) error {
	refusal := &herdrRefusal{}
	refusal.Data.Kind = kind
	return refusal
}

// HerdrRefusalKind returns the kind of a herdr-core refusal ("unavailable",
// "blocked", ...), or "" when err is not one. A refusal means nothing was typed.
func HerdrRefusalKind(err error) string {
	var refusal *herdrRefusal
	if errors.As(err, &refusal) {
		return refusal.Data.Kind
	}
	return ""
}

func decodeHerdrReply(raw []byte) (json.RawMessage, error) {
	var reply struct {
		Version string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if len(raw) <= (4<<20)+65536 && json.Unmarshal(raw, &reply) == nil && reply.Version == "2.0" && reply.ID == 1 && len(reply.Error) > 0 && string(reply.Error) != "null" {
		var refusal herdrRefusal
		if json.Unmarshal(reply.Error, &refusal) == nil && refusal.Data.Kind != "" {
			return nil, &refusal
		}
	}
	if len(raw) > (4<<20)+65536 || json.Unmarshal(raw, &reply) != nil || reply.Version != "2.0" || reply.ID != 1 || len(reply.Error) > 0 && string(reply.Error) != "null" || len(reply.Result) == 0 || string(reply.Result) == "null" {
		return nil, fmt.Errorf("Herdr query was not confirmed")
	}
	return reply.Result, nil
}
