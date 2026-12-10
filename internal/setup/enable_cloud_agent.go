package setup

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// EnableCloudAgent prepares only the confirmed agent. Existing binaries are
// reused; unrelated agent downloads cannot hold up a warm model change.
func EnableCloudAgent(ctx context.Context, home string, route AgentRoute) ([]RouteResult, error) {
	started := time.Now()
	script, err := EnsureAgentScript(Agent{ID: route.Agent, Version: "latest"})
	if err != nil {
		return nil, err
	}
	run := func(script string) error {
		command := exec.CommandContext(ctx, "/bin/sh", "-s")
		command.Env = append(os.Environ(), "HOME="+home)
		command.Stdin = strings.NewReader(script)
		output := &setupOutput{}
		command.Stdout, command.Stderr = output, output
		if err := command.Run(); err != nil {
			return fmt.Errorf("%w: %s", err, output.String())
		}
		return nil
	}
	binary := route.Agent
	if binary == "cursor" {
		binary = "cursor-agent"
	}
	info, statErr := os.Stat(filepath.Join(home, ".local/fennec/agents/bin", binary))
	if statErr != nil || info.Mode()&0111 == 0 {
		if err := run(NodeSetupScript); err != nil {
			return nil, err
		}
		if err := run(script); err != nil {
			return nil, err
		}
	}
	log.Printf("agent enable: agent=%s stage=binary elapsed_ms=%d", route.Agent, time.Since(started).Milliseconds())
	started = time.Now()
	// The sign-in's model list may have arrived while the agent installed.
	NoticeModelLists(home)
	results, err := ReconcileLocalRoutes(ctx, home, []AgentRoute{route})
	log.Printf("agent enable: agent=%s stage=configure elapsed_ms=%d error=%v", route.Agent, time.Since(started).Milliseconds(), err)
	return results, err
}
