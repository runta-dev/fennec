package threadrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agylog"
	"fennec/internal/board"
	r "fennec/internal/runtime"
	"fmt"
	"log"
	"strconv"
)

type CloudExecutor struct {
	Runtime *r.LocalRuntime
	Device  string
	Store   board.Store
}

// ListAll asks Herdr for finished terminals too. Its default listing hides
// them, and a run whose terminal finished must be seen as finished, not absent.
var ListAll = map[string]any{"all": true}

func (c CloudExecutor) List(ctx context.Context) ([]Session, error) {
	raw, err := c.Runtime.Query(ctx, "terminal.list", ListAll)
	if err != nil {
		return nil, err
	}
	var list struct {
		Terminals []r.LocalTerminal `json:"terminals"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return nil, fmt.Errorf("invalid terminal listing")
	}
	out := []Session{}
	for _, t := range list.Terminals {
		if t.Labels["fennec.agent"] == "agy" && t.Labels["fennec.request"] != "" {
			if _, err := agylog.Resolve(c.Runtime.Home, t.Cwd, t.Labels["fennec.session"], t.Address); err != nil && !errors.Is(err, agylog.ErrUnavailable) {
				log.Printf("agy session binding %s/%s session=%s: %v", board.LabelProject(t.Labels), t.Labels["fennec.request"], t.Labels["fennec.session"], err)
			}
		}
		s := NewSession(t.Labels["fennec.session"], t.Address, t.State, t.Title, t.Status, t.Records, t.StatusMS)
		s.Cwd = t.Cwd
		s.Project = board.LabelProject(t.Labels)
		s.Request, _ = strconv.Atoi(t.Labels["fennec.request"])
		out = append(out, s)
	}
	return out, nil
}
func (c CloudExecutor) Start(ctx context.Context, p board.Project, request board.Request, prompt board.Prompt) error {
	input := launchInput{prompt: prompt}
	terminal, continued, delivered, err := continueThread(ctx, c.Runtime, c.Store, p.ID, request.Number, &input)
	if err != nil {
		return err
	}
	if delivered {
		// The agent got the prompt on its command line (FEN-332).
		note(ctx, "prompt", "command_line")
		return nil
	}
	if err := verifyDelivery(ctx, c.Store, c.Runtime.Query, p.ID, request, terminal.Address); err != nil {
		return err
	}
	orig := request
	if continued {
		request = board.ResumeRequestInput(request)
	}
	return sendRequest(ctx, c.Store, c.Runtime.Query, terminal.Address, request, prompt.For(continued), input.reservedRun, func(checkCtx context.Context) error {
		return verifyDelivery(checkCtx, c.Store, c.Runtime.Query, p.ID, orig, terminal.Address)
	})
}

// Query calls the cloud computer's herdr-core (types answers, THI-176).
func (c CloudExecutor) Query(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.Runtime.Query(ctx, method, params)
}

// End ends a herdr-core terminal; the agent's own session files stay, so a
// reopened thread resumes from them.
func (c CloudExecutor) End(ctx context.Context, address string) error {
	_, err := c.Runtime.Query(ctx, "terminal.kill", map[string]any{"terminal": address})
	return err
}
