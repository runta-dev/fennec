package controlplane

import (
	"context"
	"errors"
	"slices"
	"time"

	"fennec/internal/commandstream"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
)

// slowPreparation is when a preparation that is still going is reported as
// preparation_slow (docs/telemetry.md).
var slowPreparation = 3 * time.Minute

// preparationTiming follows one preparation, from its first pass to ready or
// to giving up, across automatic retries.
type preparationTiming struct {
	epoch    uint64
	started  time.Time
	attempts int
	slow     *time.Timer
	// offlineSince is when the connection to the cloud computer was lost;
	// the next ready is then timed as a reconnect, not a preparation.
	offlineSince time.Time
}

// knownStages are the steps and stages telemetry may name (the schema's step
// list); anything else is sent as unknown.
var knownStages = []string{"resolve", "shell_check", "start_resident", "install_magpie", "start_magpie", "sync_accounts", "install_node", "install_agents", "recover_routes",
	"allocating", "migrating_credentials", "installing_session_service", "installing_magpie", "starting_magpie", "configuring_routes", "agents_installed"}

func stageName(stage string) string {
	if slices.Contains(knownStages, stage) {
		return stage
	}
	return "unknown"
}

// slowStep is the step a preparation that is taking long is on (FEN-1028:
// every preparation_slow said unknown). The cloud computer's own stages
// before allocation map onto the schema: starting is Runta starting or
// resuming it, connecting is the SSH connection that ends resolve. A pass
// that failed and waits for its retry names the step that failed; between
// passes it is retry_wait, and a pass that has not reported a stage yet is
// still gathering this device's inputs (prepare).
func slowStep(state RuntimeState) string {
	progress := state.Events["runtime_progress"]
	stage := progress["stage"]
	switch {
	case stage == "failed" && progress["failure_step"] != "":
		return stageName(progress["failure_step"])
	case !state.Running:
		return "retry_wait"
	case stage == "connecting":
		return "resolve"
	case stage == "starting":
		return "starting"
	case stage == "":
		return "prepare"
	}
	return stageName(stage)
}

// beginPreparationLocked counts a pass, starting the timing when this is the
// first pass of a new preparation.
func (c *Controller) beginPreparationLocked(epoch uint64) {
	p := &c.preparation
	if p.started.IsZero() || p.epoch != epoch {
		offlineSince := p.offlineSince
		if p.epoch != epoch && !p.started.IsZero() {
			offlineSince = time.Time{}
		}
		p.end()
		p.epoch, p.started, p.offlineSince = epoch, time.Now(), offlineSince
		started := p.started
		p.slow = time.AfterFunc(slowPreparation, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.preparation.started != started {
				return
			}
			telemetry.Record("preparation_slow", telemetry.Fields{"step": slowStep(c.runtime), "duration_ms": time.Since(started).Milliseconds(), "attempts": c.preparation.attempts})
		})
	}
	p.attempts++
}

func (p *preparationTiming) end() {
	if p.slow != nil {
		p.slow.Stop()
	}
	*p = preparationTiming{}
}

// offline stops timing the preparation (time spent offline is not the
// preparation's) and starts timing the reconnect.
func (p *preparationTiming) offline() {
	since := p.offlineSince
	if since.IsZero() {
		since = time.Now()
	}
	p.end()
	p.offlineSince = since
}

func (p *preparationTiming) ready() {
	if !p.offlineSince.IsZero() {
		telemetry.Record("operation_finished", telemetry.Fields{"op": "reconnect", "outcome": "ok", "duration_ms": time.Since(p.offlineSince).Milliseconds(), "attempts": p.attempts})
		p.end()
		return
	}
	if p.started.IsZero() {
		return
	}
	telemetry.Record("operation_finished", telemetry.Fields{"op": "preparation", "outcome": "ok", "duration_ms": time.Since(p.started).Milliseconds(), "attempts": p.attempts})
	p.end()
}

// failed records one failed pass and, when it will not be retried, the end
// of the preparation. Only the step, the kind of error and the exit code are
// sent; the message stays in the logs.
func (p *preparationTiming) failed(err, ctxErr error, retrying bool) {
	if p.started.IsZero() {
		return
	}
	if err == nil {
		err = ctxErr
	}
	fields := telemetry.Fields{"step": "unknown", "error": telemetry.ErrorKind(err), "retrying": retrying, "attempts": p.attempts}
	var step *setup.StepError
	if errors.As(err, &step) {
		fields["step"] = stageName(step.Step)
	}
	if code, ok := commandstream.RemoteExitStatus(err); ok {
		fields["exit_code"], fields["error"] = code, "remote_command"
	}
	telemetry.Record("preparation_failed", fields)
	if retrying {
		return
	}
	outcome, kind := "failed", fields["error"]
	if errors.Is(err, context.DeadlineExceeded) {
		outcome = "timeout"
	}
	telemetry.Record("operation_finished", telemetry.Fields{"op": "preparation", "outcome": outcome, "error": kind, "duration_ms": time.Since(p.started).Milliseconds(), "attempts": p.attempts})
	p.end()
}
