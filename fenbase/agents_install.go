package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/setup"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type agentInstall struct {
	mu      sync.Mutex
	Running bool
	Error   string
}
type installedAgent struct {
	agent.Agent
	Installing   bool   `json:"installing"`
	InstallError string `json:"install_error,omitempty"`
}

func installedBinary(home, id string) string {
	if id == "cursor" {
		id = "cursor-agent"
	}
	for _, dir := range []string{".local/fennec/agents/bin", ".local/bin", ".grok/bin", ".kimi-code/bin"} {
		path := filepath.Join(home, dir, id)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return path
		}
	}
	return ""
}

func (server *Server) installedAgents(home string) []installedAgent {
	result := []installedAgent{}
	for _, item := range agent.PanelList(nil) {
		item.Installed = installedBinary(home, item.ID) != ""
		if config := server.Config.Harnesses[item.ID]; len(config.Command) > 0 {
			if info, err := os.Stat(config.Command[0]); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
				item.Installed = true
			}
		}
		row := installedAgent{Agent: item}
		if value, ok := server.agentInstalls.Load(home + "/" + item.ID); ok {
			job := value.(*agentInstall)
			job.mu.Lock()
			row.Installing, row.InstallError = job.Running, job.Error
			job.mu.Unlock()
		}
		result = append(result, row)
	}
	return result
}

func (server *Server) installPanelAgent(home string, raw json.RawMessage) (any, error) {
	var input struct {
		Agent string `json:"agent"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil, errors.New("invalid install request")
	}
	script, err := setup.EnsureAgentScript(setup.Agent{ID: input.Agent, Version: "latest"})
	if err != nil {
		return nil, err
	}
	value, _ := server.agentInstalls.LoadOrStore(home+"/"+input.Agent, &agentInstall{})
	job := value.(*agentInstall)
	job.mu.Lock()
	if job.Running {
		job.mu.Unlock()
		return map[string]bool{"installing": true}, nil
	}
	job.Running, job.Error = true, ""
	job.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		run := func(script string) error {
			cmd := exec.CommandContext(ctx, "/bin/sh", "-s")
			cmd.Dir = home
			// Do not inherit the operator's provider keys, npm config or HOME.
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache")}
			cmd.Stdin = strings.NewReader(script)
			return cmd.Run()
		}
		var installErr error
		if installedBinary(home, input.Agent) == "" {
			installErr = run(setup.NodeSetupScript)
			if installErr == nil {
				installErr = run(script)
			}
		}
		if installErr == nil && installedBinary(home, input.Agent) == "" {
			installErr = errors.New("executable missing")
		}
		job.mu.Lock()
		defer job.mu.Unlock()
		job.Running = false
		if installErr != nil {
			job.Error = "Installation failed. Click to retry."
		}
	}()
	return map[string]bool{"installing": true}, nil
}
