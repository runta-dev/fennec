package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/agentservice"
	"fennec/internal/control"
	"fennec/internal/fenbaselink"
	"fennec/internal/launcher"
	cloudruntime "fennec/internal/runtime"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

const fenbaseWaitPollInterval = 2 * time.Second

type fenbaseSessionListPayload struct {
	Terminals []cloudruntime.LocalTerminal `json:"terminals"`
	Sessions  []agentservice.Session       `json:"sessions"`
}

func (h *fenbaseControl) activeLink() (*fenbaselink.Link, bool) {
	if !h.isEnabled() {
		return nil, false
	}
	h.reloadIfChanged()
	link := h.current()
	return link, link != nil
}

func (h *fenbaseControl) active() bool {
	_, ok := h.activeLink()
	return ok
}

func fenbaseFault(code string, err error) error {
	var fault *control.Fault
	if errors.As(err, &fault) {
		return fault
	}
	return &control.Fault{Code: code, Message: err.Error(), Retryable: !fenbaselink.Fatal(err)}
}

func normalizeFenbaseSessionID(raw string) string {
	if parsed, err := uuid.Parse(strings.TrimSpace(raw)); err == nil {
		return strings.ReplaceAll(parsed.String(), "-", "")
	}
	return strings.TrimSpace(raw)
}

func canonicalFenbaseSessionID(raw string) (string, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", &control.Fault{Code: "invalid_params", Message: "Invalid Fenbase session ID"}
	}
	return parsed.String(), nil
}

// buildFenbaseListing adapts Fenbase's sessions.list payload into the
// cloud_listing shape Desktop's session page expects: sorted deterministically,
// with agent/status/timestamp metadata and without fennec.workspace/project
// labels (Desktop reserves those for board threads and hides them from the
// sidebar Sessions group).
func buildFenbaseListing(status fenbaselink.Status, payload fenbaseSessionListPayload) (map[string]any, string) {
	sessionsByID := make(map[string]agentservice.Session, len(payload.Sessions))
	for _, session := range payload.Sessions {
		sessionsByID[normalizeFenbaseSessionID(session.ID)] = session
	}
	terminals := make([]map[string]any, 0, max(len(payload.Terminals), len(payload.Sessions)))
	seen := make(map[string]bool, len(payload.Terminals))
	for _, terminal := range payload.Terminals {
		id := normalizeFenbaseSessionID(terminal.ID)
		if id == "" {
			id = normalizeFenbaseSessionID(terminal.Labels["fennec.session"])
		}
		if id == "" {
			continue
		}
		seen[id] = true
		session, hasSession := sessionsByID[id]
		state := terminal.State
		if state == "" {
			state = "live"
		}
		if hasSession && (session.State == "stopped" || session.State == "failed" || session.State == "archived") {
			state = "exited"
		}
		harness := terminal.Agent
		if harness == "" {
			harness = terminal.Labels["fennec.agent"]
		}
		if harness == "" && hasSession {
			harness = session.Harness
		}
		statusState := "idle"
		if len(terminal.Status) > 0 {
			var parsed struct {
				State string `json:"state"`
			}
			if json.Unmarshal(terminal.Status, &parsed) == nil && parsed.State != "" {
				statusState = parsed.State
			}
		} else if hasSession && session.State == "failed" {
			statusState = "error"
		}
		address := terminal.Address
		if address == "" {
			address = "tfenbase" + id
		}
		row := buildFenbaseTerminalRow(id, address, harness, state, statusState, session, hasSession)
		terminals = append(terminals, row)
	}
	for _, session := range payload.Sessions {
		id := normalizeFenbaseSessionID(session.ID)
		if id == "" || seen[id] {
			continue
		}
		state := "live"
		if session.State == "stopped" || session.State == "failed" || session.State == "archived" {
			state = "exited"
		}
		statusState := "idle"
		if session.State == "failed" {
			statusState = "error"
		}
		row := buildFenbaseTerminalRow(id, "tfenbase"+id, session.Harness, state, statusState, session, true)
		terminals = append(terminals, row)
	}
	sort.Slice(terminals, func(i, j int) bool {
		return terminals[i]["address"].(string) < terminals[j]["address"].(string)
	})
	runtimeID := "fenbase:" + status.Context
	if status.Context == "" {
		runtimeID = "fenbase:" + status.Workspace
	}
	listing := map[string]any{
		"loaded":     true,
		"runtime_id": runtimeID,
		"source":     "fenbase",
		"terminals":  terminals,
	}
	raw, _ := json.Marshal(listing)
	digest := sha256.Sum256(raw)
	return listing, hex.EncodeToString(digest[:8])
}

func buildFenbaseTerminalRow(id, address, harness, state, statusState string, session agentservice.Session, hasSession bool) map[string]any {
	shortID := id
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	title := shortID
	if harness != "" {
		title = fmt.Sprintf("%s · %s", harness, shortID)
	}
	row := map[string]any{
		"id":      id,
		"address": address,
		"name":    harness,
		"agent":   harness,
		"title":   title,
		"state":   state,
		"status": map[string]string{
			"app":   harness,
			"state": statusState,
		},
		"labels": map[string]string{
			"fennec.session": id,
			"fennec.agent":   harness,
			"fennec.source":  "fenbase",
		},
	}
	if hasSession {
		if !session.Created.IsZero() {
			row["created_ms"] = session.Created.UnixMilli()
		}
		if !session.LastActivity.IsZero() {
			row["status_ms"] = session.LastActivity.UnixMilli()
		} else if !session.Created.IsZero() {
			row["status_ms"] = session.Created.UnixMilli()
		}
	}
	return row
}

func (h *fenbaseControl) fetchSessions(ctx context.Context, link *fenbaselink.Link) (map[string]any, string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var payload fenbaseSessionListPayload
	if err := link.Call(callCtx, "sessions.list", "", nil, &payload); err != nil {
		return nil, "", fenbaseFault("fenbase_call_failed", err)
	}
	listing, stamp := buildFenbaseListing(link.Status(), payload)
	return listing, stamp, nil
}

// waitSessions serves Desktop's sessions.wait long-poll when a Fenbase context
// is active. It wakes immediately on context changes or local session
// mutations, and polls the Fenbase connection periodically for remote changes.
func (h *fenbaseControl) waitSessions(ctx context.Context, raw json.RawMessage) (any, bool, error) {
	if _, ok := h.activeLink(); !ok {
		return nil, false, nil
	}
	var params struct {
		Since  string `json:"since"`
		WaitMS int    `json:"wait_ms"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &params) != nil || params.WaitMS < 0 {
		return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session wait"}
	}
	wait := min(time.Duration(params.WaitMS)*time.Millisecond, maxSessionsWait)
	if params.Since == "" {
		wait = 0
	}
	deadline := time.Now().Add(wait)
	for {
		link, ok := h.activeLink()
		if !ok {
			return nil, false, nil
		}
		changed := h.changes()
		listing, stamp, err := h.fetchSessions(ctx, link)
		if err == nil {
			if params.Since == "" || stamp != params.Since || !time.Now().Before(deadline) {
				listing["stamp"] = stamp
				return listing, true, nil
			}
		} else if params.Since == "" || !time.Now().Before(deadline) {
			return nil, true, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if err != nil {
				return nil, true, err
			}
			listing["stamp"] = stamp
			return listing, true, nil
		}
		step := min(remaining, fenbaseWaitPollInterval)
		timer := time.NewTimer(step)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, true, ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// handleSession routes controlplane sessions.* calls to the active Fenbase
// context. When no Fenbase context is current it returns handled=false so the
// existing Runta cloud session path runs unchanged.
func (h *fenbaseControl) handleSession(ctx context.Context, operation string, raw json.RawMessage) (any, bool, error) {
	link, ok := h.activeLink()
	if !ok {
		return nil, false, nil
	}
	switch operation {
	case "list", "refresh":
		listing, _, err := h.fetchSessions(ctx, link)
		return listing, true, err
	case "stop":
		var params agentservice.SessionParams
		if len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
			return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
		}
		id, err := canonicalFenbaseSessionID(params.SessionID)
		if err != nil {
			return nil, true, err
		}
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var result json.RawMessage
		if err := link.Call(callCtx, "session.stop", id, nil, &result); err != nil {
			return nil, true, fenbaseFault("stop_unconfirmed", err)
		}
		h.notifyChanged()
		return map[string]any{"state": "finished", "session_id": params.SessionID}, true, nil
	case "send":
		var params agentservice.SessionParams
		if len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
			return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
		}
		id, err := canonicalFenbaseSessionID(params.SessionID)
		if err != nil {
			return nil, true, err
		}
		if params.Text == "" || len(params.Text) > 1<<20 {
			return nil, true, &control.Fault{Code: "invalid_params", Message: "Session input must contain 1-1048576 bytes"}
		}
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var result json.RawMessage
		input := map[string]string{"text": params.Text, "operation_id": uuid.NewString()}
		if err := link.Call(callCtx, "session.send", id, input, &result); err != nil {
			return nil, true, fenbaseFault("fenbase_call_failed", err)
		}
		return result, true, nil
	case "read":
		var params agentservice.SessionParams
		if len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
			return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
		}
		id, err := canonicalFenbaseSessionID(params.SessionID)
		if err != nil {
			return nil, true, err
		}
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var result json.RawMessage
		if err := link.Call(callCtx, "trajectory.export", id, map[string]any{"after": 0}, &result); err != nil {
			return nil, true, fenbaseFault("fenbase_call_failed", err)
		}
		return result, true, nil
	case "resume":
		var params agentservice.SessionParams
		if len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
			return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
		}
		id, err := canonicalFenbaseSessionID(params.SessionID)
		if err != nil {
			return nil, true, err
		}
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var result json.RawMessage
		if err := link.Call(callCtx, "session.start", id, nil, &result); err != nil {
			return nil, true, fenbaseFault("attach_failed", err)
		}
		if err := link.WaitReady(callCtx, id); err != nil {
			return nil, true, fenbaseFault("attach_failed", err)
		}
		h.notifyChanged()
		return result, true, nil
	default:
		return nil, true, &control.Fault{Code: "not_supported", Message: "Session operation " + operation + " is not supported on Fenbase yet"}
	}
}

// startSession creates and starts a Fenbase session for Desktop's Sessions +
// menu when a Fenbase context is active.
func (h *fenbaseControl) startSession(ctx context.Context, raw json.RawMessage) (any, bool, error) {
	link, ok := h.activeLink()
	if !ok {
		return nil, false, nil
	}
	var params struct {
		Agent   string `json:"agent"`
		Model   string `json:"model"`
		Project string `json:"project"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &params) != nil || strings.TrimSpace(params.Agent) == "" {
		return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
	}
	if params.Agent == launcher.ShellAgent {
		return nil, true, &control.Fault{Code: "not_supported", Message: "Plain cloud terminal is not supported on Fenbase yet"}
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var created agentservice.Session
	if err := link.Call(callCtx, "session.create", "", map[string]string{"harness": params.Agent}, &created); err != nil {
		return nil, true, fenbaseFault("launch_failed", err)
	}
	if err := link.Call(callCtx, "session.start", created.ID, nil, nil); err != nil {
		return nil, true, fenbaseFault("launch_failed", err)
	}
	if err := link.WaitReady(callCtx, created.ID); err != nil {
		return nil, true, fenbaseFault("launch_failed", err)
	}
	if message := strings.TrimSpace(params.Message); message != "" {
		if err := link.Call(callCtx, "session.send", created.ID, map[string]string{"text": message, "operation_id": uuid.NewString()}, nil); err != nil {
			return nil, true, fenbaseFault("send_failed", err)
		}
	}
	h.notifyChanged()
	return map[string]string{"session_id": normalizeFenbaseSessionID(created.ID)}, true, nil
}
