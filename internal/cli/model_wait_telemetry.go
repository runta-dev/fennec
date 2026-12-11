package cli

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"fennec/internal/control"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
)

// modelWait notes what the bounded wait for a confirmed provider's models
// saw, so a wait that ends without a model says which stage held it up
// (FEN-1346; FEN-1344 could not tell from production). It only observes:
// the wait's limit, polling and result are waitForConfirmedModels' own. What
// it reports is counts, durations and fixed words, never a model, provider
// or account name, an error text or a credential.
type modelWait struct {
	started   time.Time
	providers []string

	mu         sync.Mutex
	reads      int           // model_catalog reads made
	answered   int           // of them, answered without an error
	listed     int           // of them, listing at least one model of any provider
	firstModel time.Duration // until a read first listed a confirmed provider's model; -1 when none did
	provider   string        // schema provider_state: the last /api/providers answer
}

func newModelWait(started time.Time, providers []string) *modelWait {
	return &modelWait{started: started, providers: providers, firstModel: -1, provider: "unprobed"}
}

// reading counts the catalog reads made through list.
func (w *modelWait) reading(list func(context.Context) ([]string, error)) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		models, err := list(ctx)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.reads++
		if err != nil {
			return models, err
		}
		w.answered++
		if len(models) > 0 {
			w.listed++
		}
		if w.firstModel < 0 && slices.ContainsFunc(models, func(model string) bool { return modelOfProviders(model, w.providers) }) {
			w.firstModel = time.Since(w.started)
		}
		return models, err
	}
}

// probed keeps what cloud Magpie's /api/providers last said of the confirmed
// providers; raw is nil when the read failed.
func (w *modelWait) probed(raw json.RawMessage) {
	state := "probe_failed"
	if raw != nil {
		state = confirmedProviderState(raw, w.providers, w.started)
	}
	w.mu.Lock()
	w.provider = state
	w.mu.Unlock()
}

// record sends the wait as onboarding_action step model_wait. fault is what
// the enable request returns when no model came, err what the wait ended
// with, and native the live sync's latest push of the agent's own sign-in.
func (w *modelWait) record(agent string, fault *control.Fault, err error, native string) {
	w.mu.Lock()
	fields := telemetry.Fields{
		"duration_ms":      time.Since(w.started).Milliseconds(),
		"attempts":         w.reads,
		"calls_completed":  w.answered,
		"calls_with_usage": w.listed,
		"provider_state":   w.provider,
		"native_sync":      native,
	}
	if w.firstModel >= 0 {
		fields["last_completion_ms"] = w.firstModel.Milliseconds()
	}
	w.mu.Unlock()
	action := "success"
	if fault != nil {
		action = "failed"
		fields["error"] = modelWaitError(err)
		telemetry.AddRPCCode(fields, fault)
		if fields["error"] == "canceled" {
			action = "cancel"
		}
	}
	telemetry.Onboarding("model_wait", action, agent, fields)
}

// modelWaitError is the schema's error for a wait that ended without a
// model: no_model when Magpie said the provider offers none and a fresh
// catalog read agreed, the kind of the last catalog read's error when that
// read failed, and timeout when reads were answered until the limit.
func modelWaitError(err error) string {
	if err == nil || errors.Is(err, errConfirmedModelsUnavailable) {
		return "no_model"
	}
	return telemetry.ErrorKind(err)
}

// providerStates are the schema's provider_state values for a provider
// Magpie's answer accounts for, the furthest along first: with several
// confirmed providers, or several accounts of one, the one nearest to
// offering models is reported.
var providerStates = []string{"listed", "fetching", "fetch_pending", "list_error", "empty", "no_models", "off", "signed_out", "excluded", "file_error", "missing"}

// confirmedProviderState reduces cloud Magpie's /api/providers answer to one
// schema provider_state for the confirmed providers:
//
//	probe_failed   the answer could not be read
//	cached         Magpie's saved list from before, not its current state
//	listed         a confirmed provider has models
//	fetching       found without models while Magpie is asking for lists
//	fetch_pending  found without models, no list fetched since the wait
//	               began and none being asked for: Magpie's next round has
//	               not come, or its last request failed and waits to retry
//	list_error     found, and its list request failed
//	empty          found, and a list fetched since the wait began is empty
//	no_models, off found, but set to serve no models or switched off
//	signed_out     not served: the agent is signed out where Magpie looks
//	excluded       not served: a credential read is pending or it was removed
//	file_error     not found, and Magpie cannot read its providers file
//	missing        not found at all
//
// since is when the wait began. Reasons Magpie words for people are never read.
func confirmedProviderState(raw json.RawMessage, providers []string, since time.Time) string {
	var state magpieProviders
	if json.Unmarshal(raw, &state) != nil || state.Providers == nil {
		return "probe_failed"
	}
	if state.Last {
		return "cached"
	}
	best := len(providerStates) - 1
	found := func(name string) {
		if at := slices.Index(providerStates, name); at >= 0 && at < best {
			best = at
		}
	}
	if state.FileError != "" {
		found("file_error")
	}
	for _, allowed := range providers {
		for _, p := range state.Providers {
			if setup.CanonicalCredentialProvider(p.ID) != allowed {
				continue
			}
			switch {
			case p.Off:
				found("off")
			case p.NoModels:
				found("no_models")
			case len(p.Models) > 0:
				found("listed")
			case p.ListError != "":
				found("list_error")
			case state.Fetching:
				found("fetching")
			case p.Fetched != nil && !p.Fetched.Before(since):
				found("empty")
			default:
				found("fetch_pending")
			}
		}
		for _, excluded := range state.Excluded {
			if setup.CanonicalCredentialProvider(excluded.Agent) != allowed {
				continue
			}
			if excluded.SignedOut && !excluded.Retry {
				found("signed_out")
			} else {
				found("excluded")
			}
		}
	}
	return providerStates[best]
}
