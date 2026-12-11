package localssh

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

var errMacUnreachable = errors.New("Mac reachability failed")

// A verified link is torn down, and the relay repaired, only after this many
// consecutive failed probes. The probe is a real ssh command through the relay,
// so it shares the link with user transfers: one slow probe during a large
// scp/rsync is congestion, not an outage, and restarting the relay for it
// dropped every in-flight session. Before the first verified probe a single
// failure still triggers repair at once, unless it only ran out of time (see
// linkFirstProbeAttempts).
const linkUnhealthyAfter = 3

// linkFirstProbeAttempts is how many times the first probe of a new link may
// run out of time before the link is torn down. Tearing down closes the
// bridges, so the cloud's half-built connection to the Mac is lost and the next
// round starts again from the shared connection and the relay bootstrap; on a
// slow link that turned one late probe into several failed rounds (FEN-1291).
// Any other first failure (refused, closed, no relay) still ends the link at
// once so it is repaired.
const linkFirstProbeAttempts = 2

// linkProbeInterval separates probes until the link is stable, and after a
// failed probe. A variable for tests.
var linkProbeInterval = 2 * time.Second

// linkSteadyInterval separates probes of a link that has been healthy for
// onlineStableWindow (FEN-468: every probe is an ssh command from the cloud
// through the relay into the Mac; every 2 s was a steady idle cost). A
// network change probes at once. A variable for tests.
var linkSteadyInterval = 10 * time.Second

// linkProbeTimeout bounds one probe: ProbeMac's multiplexed attempt, its fresh
// fallback, stopping the old master and the final multiplexed attempt. A first
// probe (two cold attempts around stopping the master) fits within it.
const linkProbeTimeout = macProbeTimeout + macFreshProbeTimeout + time.Second + macFreshProbeTimeout + time.Second

// monitorLink runs independently of transport ping/pong. The first full probe
// publishes reachability; broadcasting additionally requires a stable interval.
// Failed probes cancel the link's streams so Link reconciles the relay again.
func monitorLink(ctx context.Context, config LinkConfig, device, alias string, emit func(string, string)) error {
	return monitorLinkWithRound(ctx, config, device, alias, emit, nil)
}

func monitorLinkWithRound(ctx context.Context, config LinkConfig, device, alias string, emit func(string, string), round *relayRound) error {
	health := LinkHealth{Device: device}
	first := true
	stableSince := time.Time{}
	notifying := false
	eligible := false
	failures := 0
	notifyCtx, cancelNotify := context.WithCancel(ctx)
	defer cancelNotify()
	lastFresh := time.Time{}
	for {
		// A fresh connection is tried every 30 s, as when rounds were 2 s.
		health.Fresh = first || time.Since(lastFresh) >= 30*time.Second
		health.First = first
		if health.Fresh {
			lastFresh = time.Now()
		}
		step, cancel := context.WithTimeout(ctx, linkProbeTimeout)
		probed := time.Now()
		err := config.Health(step, health)
		cancel()
		if ctx.Err() == nil {
			recordRelayHealth(config, device, probed, err)
		}
		if err != nil {
			if ctx.Err() != nil {
				if first {
					round.RecordStep(RelayStepProbe, time.Since(probed), ctx.Err())
				}
				return ctx.Err()
			}
			failures++
			log.Printf("device relay probe failed (%d of %d, fresh=%v, %s): %v", failures, linkUnhealthyAfter, health.Fresh, time.Since(probed).Round(time.Millisecond), err)
			if first {
				probeStep := RelayStepProbe
				if isProbeRebuildError(err) {
					probeStep = RelayStepProbeRebuild
				}
				round.RecordStep(probeStep, time.Since(probed), err)
			}
			retryFirst := first && failures < linkFirstProbeAttempts && classifyRelayStepError(err) == "timeout"
			if (first && !retryFirst) || failures >= linkUnhealthyAfter {
				return fmt.Errorf("%w: %v", errMacUnreachable, err)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(linkProbeInterval):
			}
			continue
		}
		failures = 0
		if ctx.Err() != nil {
			if first {
				round.RecordStep(RelayStepProbe, time.Since(probed), ctx.Err())
			}
			return ctx.Err()
		}
		if !first {
			config.Metrics.Alive()
		}
		if first {
			round.RecordStep(RelayStepProbe, time.Since(probed), nil)
			round.Finish()
			config.Metrics.Connected()
			if config.onlineBatch != nil {
				eligible = config.onlineBatch.recovered(config.RuntimeID, time.Now())
			}
			emit("connected", alias)
			stableSince = time.Now()
			first = false
		}
		if config.onlineBatch != nil {
			config.onlineBatch.LastHealthy = time.Now().UnixNano()
			if err := saveOnlineBatch(config.Directory, *config.onlineBatch); err != nil {
				return err
			}
		}
		if eligible && !notifying && config.Notify != nil && time.Since(stableSince) >= onlineStableWindow {
			previous := onlineBatch{}
			if config.onlineBatch != nil {
				previous = *config.onlineBatch
			}
			batch, err := nextOnlineBatch(previous, config.RuntimeID, time.Now())
			if err != nil {
				return err
			}
			if err = saveOnlineBatch(config.Directory, batch); err != nil {
				return err
			}
			if config.onlineBatch != nil {
				*config.onlineBatch = batch
			}
			health.Generation, health.Since = batch.Generation, batch.Since
			go config.Notify(notifyCtx, health)
			notifying = true
		}
		wait := linkProbeInterval
		if time.Since(stableSince) >= onlineStableWindow {
			wait = linkSteadyInterval
		}
		var changed <-chan struct{}
		if config.Network != nil {
			changed = config.Network.Changes()
		}
		select {
		case <-ctx.Done():
			// Probes are farther apart now: remember that the link was
			// healthy until here, so a restart doesn't read the gap since
			// the last probe as an outage (onlineBatch.recovered).
			if config.onlineBatch != nil {
				config.onlineBatch.LastHealthy = time.Now().UnixNano()
				_ = saveOnlineBatch(config.Directory, *config.onlineBatch)
			}
			return ctx.Err()
		case <-time.After(wait):
		case <-changed:
		}
	}
}
