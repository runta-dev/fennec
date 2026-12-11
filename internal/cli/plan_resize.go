package cli

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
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
	// planIdleChecks consecutive idle checks, 5 minutes apart, are required
	// before a restart: the machine has been idle for at least 10 minutes.
	planIdleChecks = 3
)

type planShapeState struct {
	RuntimeID string `json:"runtime_id"`
	Shape     string `json:"shape"`
	// Pending is true from when the size is set until the restart that
	// applies it.
	Pending bool `json:"pending"`
	// DiskAttempts counts restarts made only to grow the disk, so a disk that
	// Runta refuses to grow does not restart the machine again and again.
	DiskAttempts int `json:"disk_attempts,omitempty"`
	// Plan is the last plan seen ("pro", "starter" or ""), so a runtime that
	// is created again starts at the plan's size.
	Plan string `json:"plan,omitempty"`
}

const planDiskAttempts = 3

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
	if plan == "pro" || plan == "starter" {
		return plan
	}
	if runta.HasShape(r, runta.ProShape) {
		return "legacy"
	}
	return ""
}

// sessionsIdle reports whether a session listing proves that nothing is
// running: no agent working or waiting for input, no background shell or
// monitor an agent left running, and no command running in a plain terminal.
// An unloaded or unreadable listing is not idle.
func sessionsIdle(raw json.RawMessage) bool {
	var listing struct {
		Loaded    bool              `json:"loaded"`
		Terminals []json.RawMessage `json:"terminals"`
	}
	if json.Unmarshal(raw, &listing) != nil || !listing.Loaded {
		return false
	}
	for _, terminal := range listing.Terminals {
		if terminalBusy(terminal) {
			return false
		}
	}
	return true
}

var idleShells = map[string]bool{"bash": true, "zsh": true, "sh": true, "fish": true, "dash": true, "login": true}

func terminalBusy(raw json.RawMessage) bool {
	var terminal struct {
		Status     json.RawMessage `json:"status"`
		Records    json.RawMessage `json:"records"`
		Foreground struct {
			Argv []string `json:"argv"`
		} `json:"foreground"`
	}
	if json.Unmarshal(raw, &terminal) != nil {
		return true
	}
	var state string
	if json.Unmarshal(terminal.Status, &state) != nil {
		var object struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(terminal.Status, &object)
		state = object.State
	}
	if state == "working" || state == "blocked" {
		return true
	}
	if state != "" {
		// A finished agent turn can leave background shells or monitors
		// working (Claude Code: "1 shell still running").
		var records map[string]struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(terminal.Records, &records)
		for _, record := range records {
			if record.State == "working" {
				return true
			}
		}
		return false
	}
	// A plain terminal: busy while its foreground program is not a shell.
	if len(terminal.Foreground.Argv) == 0 {
		return false
	}
	program := filepath.Base(strings.TrimPrefix(terminal.Foreground.Argv[0], "-"))
	return !idleShells[program]
}

// guestVCPUs is the vCPU count the cloud computer itself reports (nproc), 0
// when no recent sample is cached for runtimeID.
func (s *daemonServices) guestVCPUs(runtimeID string) int {
	s.metricsAPIMu.Lock()
	defer s.metricsAPIMu.Unlock()
	if s.metricsCache == nil || s.metricsCache["runtime_id"] != runtimeID || time.Since(s.metricsCacheAt) > time.Minute {
		return 0
	}
	value, _ := s.metricsCache["guest_vcpus"].(int)
	return value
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
	if !runta.IsFennecRuntime(r) || r.Status != "running" {
		return 0, nil
	}
	state := loadPlanShape(s.home)
	if state.RuntimeID != runtimeID {
		state = planShapeState{RuntimeID: runtimeID, Plan: state.Plan}
	}
	if state.Plan != plan {
		state.Plan = plan
		if err := savePlanShape(s.home, state); err != nil {
			return 0, err
		}
	}
	if name := planShapeName(plan, r); name != "" {
		shape := runta.ShapeForPlan(name)
		if runta.HasShape(r, shape) && name == "pro" && r.Resources.Requests.DiskGiB < shape.DiskGiB &&
			!state.Pending && state.DiskAttempts < planDiskAttempts {
			// The size is set but the disk is not: it grows at the next restart.
			state = planShapeState{RuntimeID: runtimeID, Shape: name, Pending: true, DiskAttempts: state.DiskAttempts + 1, Plan: plan}
			if err := savePlanShape(s.home, state); err != nil {
				return 0, err
			}
		}
		if !runta.HasShape(r, shape) {
			if _, err := client.SetShape(checkCtx, r, shape); err != nil {
				return 0, err
			}
			log.Printf("plan resize: runtime %s set to the %s size; it restarts when idle", runtimeID, name)
			state = planShapeState{RuntimeID: runtimeID, Shape: name, Pending: true, DiskAttempts: state.DiskAttempts, Plan: plan}
			if err := savePlanShape(s.home, state); err != nil {
				return 0, err
			}
		}
		// The guest's own vCPU count shows whether the size is in effect, so
		// a restart is still owed after this file was lost, or when the size
		// was set from another Mac.
		if guest := s.guestVCPUs(runtimeID); guest > 0 && runta.HasShape(r, shape) && uint32(guest) != shape.MaxVCPUs && !state.Pending {
			state = planShapeState{RuntimeID: runtimeID, Shape: name, Pending: true, DiskAttempts: state.DiskAttempts, Plan: plan}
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
	// Disk can only grow while the runtime is fully shut down, so it is set
	// here, between stop and start. Fennec's own connection may already have
	// started the runtime again; then the disk waits for the next restart.
	wait := client.WaitReady
	stopped, err := client.Get(restartCtx, runtimeID)
	if err != nil {
		return 0, err
	}
	if stopped.Status == "shutdown" || stopped.Status == "stopped" {
		shape := runta.ShapeForPlan(state.Shape)
		if stopped.Resources != nil && stopped.Resources.Requests.DiskGiB < shape.DiskGiB {
			if _, err := client.SetShape(restartCtx, stopped, shape); err != nil {
				log.Printf("plan resize: disk for runtime %s not changed: %v", runtimeID, err)
			}
		}
		if err := client.Start(restartCtx, runtimeID); err != nil {
			current, getErr := client.Get(restartCtx, runtimeID)
			if getErr != nil || (current.Status != "starting" && current.Status != "running" && current.Status != "provisioning") {
				return 0, err
			}
		} else {
			// The accepted start may not show in the status yet (FEN-1313).
			wait = client.WaitReadyAfterStart
		}
	}
	if err := wait(restartCtx, runtimeID, func(runta.Runtime) {}); err != nil {
		return 0, err
	}
	state.Pending = false
	return 0, savePlanShape(s.home, state)
}
