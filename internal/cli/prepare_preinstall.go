package cli

import (
	"context"
	"fennec/internal/setup"
	"log"
	"sync"
	"time"
)

// preinstallAgentIDs selects the primary onboarding agents (Codex CLI and
// Claude Code) from the prepared inventory so they start installing as soon as
// SSH connects, overlapping with session service upload, Magpie setup, and
// credential sync.
func preinstallAgentIDs(ids []string) []string {
	present := make(map[string]bool, len(ids))
	for _, id := range ids {
		present[id] = true
	}
	var priority []string
	for _, id := range []string{"codex", "claude"} {
		if present[id] {
			priority = append(priority, id)
		}
	}
	return priority
}

type preinstalledAgent struct {
	ready chan struct{}
	err   error
}

type earlyPreinstall struct {
	nodeReady chan struct{}
	nodeErr   error

	agents map[string]*preinstalledAgent
	wg     sync.WaitGroup
}

func startEarlyPreinstall(
	ctx context.Context,
	ids []string,
	installNode func(context.Context) error,
	installAgent func(context.Context, setup.Agent) error,
) *earlyPreinstall {
	priority := preinstallAgentIDs(ids)
	p := &earlyPreinstall{
		nodeReady: make(chan struct{}),
		agents:    make(map[string]*preinstalledAgent, len(priority)),
	}
	for _, id := range priority {
		p.agents[id] = &preinstalledAgent{ready: make(chan struct{})}
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		started := time.Now()
		p.nodeErr = installNode(ctx)
		log.Printf("session preparation preinstall=node elapsed_ms=%d error=%v", time.Since(started).Milliseconds(), p.nodeErr)
		close(p.nodeReady)
		if p.nodeErr != nil || ctx.Err() != nil {
			err := p.nodeErr
			if err == nil {
				err = ctx.Err()
			}
			for _, id := range priority {
				a := p.agents[id]
				a.err = err
				close(a.ready)
			}
			return
		}
		var agentsWG sync.WaitGroup
		for _, id := range priority {
			a := p.agents[id]
			agentsWG.Add(1)
			go func(id string, a *preinstalledAgent) {
				defer agentsWG.Done()
				defer close(a.ready)
				agentStarted := time.Now()
				a.err = installAgent(ctx, setup.Agent{ID: id, Version: "latest"})
				log.Printf("session preparation preinstall=agent agent=%s elapsed_ms=%d error=%v", id, time.Since(agentStarted).Milliseconds(), a.err)
			}(id, a)
		}
		agentsWG.Wait()
	}()
	return p
}

func (p *earlyPreinstall) waitNode(ctx context.Context) error {
	if p == nil {
		return nil
	}
	select {
	case <-p.nodeReady:
		return p.nodeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *earlyPreinstall) waitAgent(ctx context.Context, id string) (bool, error) {
	if p == nil {
		return false, nil
	}
	a, ok := p.agents[id]
	if !ok {
		return false, nil
	}
	select {
	case <-a.ready:
		return true, a.err
	case <-ctx.Done():
		return true, ctx.Err()
	}
}

func (p *earlyPreinstall) wait() {
	if p == nil {
		return
	}
	p.wg.Wait()
}
