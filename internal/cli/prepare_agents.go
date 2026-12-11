package cli

import (
	"context"
	"errors"
	"fennec/internal/commandstream"
	"fennec/internal/setup"
	"fmt"
	"golang.org/x/crypto/ssh"
	"log"
	"sort"
	"time"
)

// agentInstallTimeout bounds a single agent's remote install so a stalled
// download or build cannot hold the entire 12-minute preparation pass
// (FEN-1292).
const agentInstallTimeout = 5 * time.Minute

func sshConnectionAlive(ctx context.Context, conn *ssh.Client, timeout time.Duration) bool {
	if conn == nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := conn.SendRequest("keepalive@openssh.com", true, nil)
		done <- err
	}()
	select {
	case err := <-done:
		return err == nil
	case <-probeCtx.Done():
		return false
	}
}

// installAgentBounded runs a single agent's install script with a per-agent
// timeout and isolates remote crashes (ssh.ExitMissingError while SSH stays
// alive) so one failing agent does not abort peer installs or trigger a
// 20-minute preparation retry loop (FEN-1292).
func installAgentBounded(ctx context.Context, conn *ssh.Client, a setup.Agent) error {
	script, err := setup.EnsureAgentScript(a)
	if err != nil {
		return err
	}
	agentCtx, cancel := context.WithTimeout(ctx, agentInstallTimeout)
	defer cancel()
	err = setup.Exec(agentCtx, conn, script)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if agentCtx.Err() != nil {
		log.Printf("session preparation agent=%s step=install timed out after %s", a.ID, agentInstallTimeout)
		return &isolatedAgentInstallError{err: err}
	}
	var exitMissing *ssh.ExitMissingError
	if errors.As(err, &exitMissing) && sshConnectionAlive(ctx, conn, 3*time.Second) {
		log.Printf("session preparation agent=%s step=install exited without status while SSH remained alive", a.ID)
		return &isolatedAgentInstallError{err: err}
	}
	return err
}

// isolatedAgentInstallError marks an install failure scoped to a single agent
// (such as a per-agent timeout or a remote process killed while the SSH
// connection remains alive) so peer agents still finish instead of aborting
// the entire preparation pass (FEN-1292).
type isolatedAgentInstallError struct{ err error }

func (e *isolatedAgentInstallError) Error() string { return e.err.Error() }
func (e *isolatedAgentInstallError) Unwrap() error { return e.err }

// agentInstallDispatchPriority schedules the heaviest cold installs first into
// the bounded download queue so large archives and source builds overlap with
// smaller agents instead of sitting at the tail (FEN-1292).
func agentInstallDispatchPriority(id string) int {
	switch id {
	case "zcode":
		return 0
	case "cursor":
		return 1
	case "agy":
		return 2
	case "codex", "claude":
		return 3
	default:
		return 4
	}
}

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
	order := make([]int, len(agents))
	for i := range agents {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return agentInstallDispatchPriority(agents[order[i]].ID) < agentInstallDispatchPriority(agents[order[j]].ID)
	})
	for _, i := range order {
		a := agents[i]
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
				var isolated *isolatedAgentInstallError
				if _, exited := commandstream.RemoteExitStatus(err); !exited && !errors.As(err, &isolated) {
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
