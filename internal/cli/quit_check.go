package cli

import (
	"context"
	"encoding/json"
	r "fennec/internal/runtime"
)

// quitCheckLimit caps how many running sessions the Quit Fennec confirmation names.
const quitCheckLimit = 5

type quitSession struct {
	Name  string `json:"name"`
	Agent string `json:"agent,omitempty"`
}

// quitCheck tells the menu bar app whether Quit Fennec must confirm first:
// Running > 0 means local sessions keep running after the daemon stops.
type quitCheck struct {
	Running  int           `json:"running"`
	Sessions []quitSession `json:"sessions"`
	More     int           `json:"more"`
}

// summarizeQuitSessions counts live Fennec sessions in the local terminal core
// and names at most limit of them. Plain shell tabs carry no session label.
func summarizeQuitSessions(terminals []r.LocalTerminal, limit int) quitCheck {
	check := quitCheck{Sessions: []quitSession{}}
	for _, t := range terminals {
		id := t.Labels["fennec.session"]
		if id == "" || t.State != "live" {
			continue
		}
		check.Running++
		if len(check.Sessions) == limit {
			check.More++
			continue
		}
		name := t.Title
		if name == "" {
			name = t.Name
		}
		if name == "" {
			name = id
		}
		check.Sessions = append(check.Sessions, quitSession{Name: name, Agent: t.Labels["fennec.agent"]})
	}
	return check
}

// quitCheckHandler answers app.quit_check. Without a local terminal core
// there are no local sessions, so the app quits without asking.
func (s *daemonServices) quitCheckHandler(ctx context.Context, _ json.RawMessage) (any, error) {
	s.mu.Lock()
	core := s.boardCore
	s.mu.Unlock()
	if core == nil {
		core = &boardLocalCore{lifetime: ctx}
	}
	if _, ok := core.available(); !ok {
		return summarizeQuitSessions(nil, quitCheckLimit), nil
	}
	raw, err := core.call(ctx, "terminal.list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var list struct {
		Terminals []r.LocalTerminal `json:"terminals"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return summarizeQuitSessions(list.Terminals, quitCheckLimit), nil
}
