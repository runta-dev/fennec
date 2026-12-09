package cli

import (
	"context"
	"fennec/internal/commandstream"
	"fennec/internal/setup"
	"fmt"
	"log"
	"time"
)

// Partial completion must not revoke a peer already verified in this preparation.
// A new result for the same agent replaces the previous result, including failures.
func updatePreparedRoutes(current, updates []setup.RouteResult) []setup.RouteResult {
	for _, update := range updates {
		found := false
		for i := range current {
			if current[i].Agent == update.Agent {
				current[i] = update
				found = true
				break
			}
		}
		if !found {
			current = append(current, update)
		}
	}
	return current
}

// Each agent installs and verifies independently; only publication is serialized.
func prepareAgentsIndependently(ctx context.Context, agents []setup.Agent, routes []setup.AgentRoute, install func(context.Context, setup.Agent) error, configure func(context.Context, setup.AgentRoute) ([]setup.RouteResult, error), publish func([]setup.RouteResult)) error {
	if len(agents) != len(routes) {
		return fmt.Errorf("agent route count mismatch")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type completion struct {
		results []setup.RouteResult
		err     error
	}
	completed := make(chan completion, len(agents))
	slots := make(chan struct{}, 4)
	for i, a := range agents {
		queued := time.Now()
		// A known configuration problem needs no binary or remote operation.
		// Publish before admission: unrelated downloads must not make a missing
		// model or consent look like an in-progress configuration.
		if routes[i].Problem != "" {
			log.Printf("session preparation agent=%s step=route_prerequisites elapsed_ms=%d status=%s", a.ID, time.Since(queued).Milliseconds(), routes[i].Problem)
			completed <- completion{results: []setup.RouteResult{{Agent: routes[i].Agent, Model: routes[i].Model, Status: routes[i].Problem}}}
			continue
		}
		go func(a setup.Agent, route setup.AgentRoute) {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				completed <- completion{err: ctx.Err()}
				return
			}
			defer func() { <-slots }()
			log.Printf("session preparation agent=%s step=queue elapsed_ms=%d", a.ID, time.Since(queued).Milliseconds())
			if err := ctx.Err(); err != nil {
				completed <- completion{err: err}
				return
			}
			if err := install(ctx, a); err != nil {
				if ctx.Err() != nil {
					completed <- completion{err: ctx.Err()}
					return
				}
				if _, exited := commandstream.RemoteExitStatus(err); !exited {
					completed <- completion{err: err}
					return
				}
				completed <- completion{results: []setup.RouteResult{{Agent: route.Agent, Model: route.Model, Status: "installation_failed"}}}
				return
			}
			if err := ctx.Err(); err != nil {
				completed <- completion{err: err}
				return
			}
			started := time.Now()
			result, err := configure(ctx, route)
			log.Printf("session preparation agent=%s step=configure elapsed_ms=%d", a.ID, time.Since(started).Milliseconds())
			if err != nil && ctx.Err() == nil {
				// A failed route is not evidence that another agent is unusable.
				// Shared cancellation remains fatal, but preserve peer results.
				completed <- completion{results: []setup.RouteResult{{Agent: route.Agent, Model: route.Model, Status: "configuration_failed"}}}
				return
			}
			completed <- completion{results: result, err: err}
		}(a, routes[i])
	}
	for range agents {
		select {
		case done := <-completed:
			if err := ctx.Err(); err != nil {
				return err
			}
			if done.err != nil {
				return done.err
			}
			publish(done.results)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
