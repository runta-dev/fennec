package cli

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"fennec/internal/runta"
)

// The Fennec plan decides the cloud computer's size: Pro pays for a larger
// machine than Starter. Runta applies new vCPU, memory and disk limits only
// when the guest starts, so a plan change is applied in two steps:
//
//  1. The daemon sets the plan's size on the runtime right away.
//  2. It restarts the runtime the next time no agent session is working or
//     waiting for input, so nothing running is interrupted.
//
// Only the Pro size and the move back from it are managed. Older machine
// shapes on Starter or without a plan are left as they are.

const (
	planResizeInterval = 5 * time.Minute
	// planIdleChecks consecutive idle checks are required before a restart.
	planIdleChecks = 2
)

type planShapeState struct {
	RuntimeID string `json:"runtime_id"`
	Shape     string `json:"shape"`
	// Pending is true from when the size is set until the restart that
	// applies it.
	Pending bool `json:"pending"`
}

func planShapePath(home string) string {
	return filepath.Join(home, ".config", "fennec", "plan-shape.json")
}

func loadPlanShape(home string) planShapeState {
	var state planShapeState
	if data, err := os.ReadFile(planShapePath(home)); err == nil && len(data) <= 4096 {
		_ = json.Unmarshal(data, &state)
	}
	return state
}

func savePlanShape(home string, state planShapeState) error {
	path := planShapePath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// planShapeName names the managed shape a runtime should get for plan, or ""
// when the runtime is left alone.
func planShapeName(plan string, r runta.Runtime) string {
	if plan == "pro" {
		return "pro"
	}
	if runta.HasShape(r, runta.ProShape) {
		return "starter"
	}
	return ""
}

// sessionsIdle reports whether a session listing proves that no agent is
// working or waiting for input. An unloaded or unreadable listing is not idle.
func sessionsIdle(raw json.RawMessage) bool {
	var listing struct {
		Loaded    bool `json:"loaded"`
		Terminals []struct {
			Status json.RawMessage `json:"status"`
		} `json:"terminals"`
	}
	if json.Unmarshal(raw, &listing) != nil || !listing.Loaded {
		return false
	}
	for _, terminal := range listing.Terminals {
		var status string
		if json.Unmarshal(terminal.Status, &status) != nil {
			var object struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal(terminal.Status, &object)
			status = object.State
		}
		if status == "working" || status == "blocked" {
			return false
		}
	}
	return true
}

func installPlanResize(ctx context.Context, s *daemonServices) {
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		idle := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			var err error
			idle, err = s.reconcilePlanShape(ctx, idle)
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("plan resize: %v", err)
			}
			timer.Reset(planResizeInterval)
		}
	}()
}

// reconcilePlanShape runs one check and returns the updated count of
// consecutive idle checks.
func (s *daemonServices) reconcilePlanShape(ctx context.Context, idle int) (int, error) {
	if s.network != nil && !s.network.Online() {
		return 0, nil
	}
	_, principal, _, ok := s.account.Session()
	if !ok {
		return 0, nil
	}
	token, isRunta := principal.RuntaToken()
	if !isRunta {
		return 0, nil
	}
	s.mu.Lock()
	runtimeID := s.config.RuntimeID
	channel := s.channel
	s.mu.Unlock()
	if runtimeID == "" {
		return 0, nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	billing, err := s.account.Billing(checkCtx)
	if err != nil {
		return 0, err
	}
	plan, known := billing["plan"].(string)
	if !known {
		// This environment has no plans.
		return 0, nil
	}
	client := runta.NewClient(s.home, token)
	r, err := client.Get(checkCtx, runtimeID)
	if err != nil {
		return 0, err
	}
	if r.Environment["FENNEC_PURPOSE"] != "shared-v1" || r.Status != "running" {
		return 0, nil
	}
	state := loadPlanShape(s.home)
	if state.RuntimeID != runtimeID {
		state = planShapeState{RuntimeID: runtimeID}
	}
	if name := planShapeName(plan, r); name != "" {
		shape := runta.ShapeForPlan(name)
		if !runta.HasShape(r, shape) {
			if _, err := client.SetShape(checkCtx, r, shape); err != nil {
				return 0, err
			}
			log.Printf("plan resize: runtime %s set to the %s size; it restarts when idle", runtimeID, name)
			state = planShapeState{RuntimeID: runtimeID, Shape: name, Pending: true}
			if err := savePlanShape(s.home, state); err != nil {
				return 0, err
			}
		}
	}
	if !state.Pending {
		return 0, nil
	}
	if channel == nil || !sessionsIdle(channel.cachedListing(true)) {
		return 0, nil
	}
	idle++
	if idle < planIdleChecks {
		return idle, nil
	}
	restartCtx, cancelRestart := context.WithTimeout(ctx, 10*time.Minute)
	defer cancelRestart()
	log.Printf("plan resize: restarting idle runtime %s to apply the %s size", runtimeID, state.Shape)
	if err := client.Stop(restartCtx, runtimeID); err != nil {
		return 0, err
	}
	// The connection to the cloud computer may start the runtime itself once
	// it sees it stopped; a failed start is fine when it is already starting.
	if err := client.Start(restartCtx, runtimeID); err != nil {
		if current, getErr := client.Get(restartCtx, runtimeID); getErr != nil || (current.Status != "starting" && current.Status != "running" && current.Status != "provisioning") {
			return 0, err
		}
	}
	if err := client.WaitReady(restartCtx, runtimeID, func(runta.Runtime) {}); err != nil {
		return 0, err
	}
	state.Pending = false
	return 0, savePlanShape(s.home, state)
}
