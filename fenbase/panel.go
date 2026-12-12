package fenbase

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	runtimeinfo "fennec/internal/runtime"
	"fennec/internal/tailnet"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// These operations use the same services and wire types as the resident daemon.
// They never read the server process owner's provider or worker configuration.
var panelMethods = []string{"runtime.metrics", "machines.list", "agents.list", "agents.settings", "agents.settings.set", "model.get", "model.set", "agent.account.get", "agent.account.logout", "agents.install", "agent.login.start", "agent.login.finish", "agent.login.cancel", "terminal.read", "terminal.write", "terminal.resize", "magpie.gateway", "providers.import", "providers.usage", "tailnet.status", "tailnet.login", "tailnet.logout", "tailnet.add", "tailnet.remove", "tailnet.primary", "tailnet.this_mac", "magpie.providers"}

func (server *Server) panelOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if workspace.Owner != connection.user.ID {
		return nil, errors.New("workspace owner required")
	}
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	home, err := server.workerHome(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	switch message.Type {
	case "runtime.metrics":
		return server.cloudMetrics(), nil
	case "machines.list":
		return map[string]any{"cloud": server.cloudMetrics(), "tailnet": tailnet.ReadStatus(ctx, home, true), "machine": server.Store.Snapshot().Machines[workspace.ID]}, nil
	case "agents.list":
		rows := server.installedAgents(service.Scope.Home)
		preferences := server.agentPreferences(workspace.ID)
		for i := range rows {
			rows[i].Location = preferences[rows[i].ID].Location
			if rows[i].Location == "" {
				rows[i].Location = "cloud"
			}
		}
		return rows, nil
	case "agents.settings", "agents.settings.set", "model.get", "model.set", "agent.account.get", "agent.account.logout":
		return server.agentPanelOperation(ctx, connection, workspace, service, message)
	case "agents.install":
		return server.installPanelAgent(service.Scope.Home, message.Data)
	case "agent.login.start", "agent.login.finish", "agent.login.cancel":
		return server.agentLoginOperation(ctx, connection, workspace, service, message)
	case "terminal.read", "terminal.write", "terminal.resize":
		return server.terminalOperation(service, message)
	case "magpie.gateway":
		return server.gatewayPanel(ctx, service)
	case "providers.import":
		return server.importProviders(ctx, connection, workspace, message.Data)
	case "providers.usage":
		gateway, err := server.scopedGateway(ctx, service)
		if err != nil {
			return nil, err
		}
		// A restarted gateway or another workspace cannot reuse this cache.
		key := service.Scope.Key() + "/" + gateway
		source, ok := server.providerUsages.Load(key)
		if !ok {
			source, _ = server.providerUsages.LoadOrStore(key, board.NewSubscriptionUsageSource(gateway+"/v1/magpie/quotas"))
		}
		return source.(func(context.Context) board.Usage)(ctx), nil
	case "magpie.providers":
		return server.magpieProviders(ctx, connection, workspace, message.Data)
	}
	var request tailnet.Request
	if len(message.Data) > 0 && json.Unmarshal(message.Data, &request) != nil {
		return nil, errors.New("invalid worker request")
	}
	// Serialize mutations within this user's workspace, never across tenants.
	lock := server.workspaceLock("tailnet/" + service.Scope.Key())
	lock.Lock()
	defer lock.Unlock()
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	switch message.Type {
	case "tailnet.status":
		if request.Wait && request.Probe {
			return tailnet.ReadStatusProbed(ctx, home), nil
		}
		return tailnet.ReadStatus(ctx, home, request.Probe), nil
	case "tailnet.login":
		executable, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return tailnet.StartLoginCommand(ctx, home, executable, "tailnet-up", "--data", home)
	case "tailnet.logout":
		return tailnet.Logout(ctx, home)
	case "tailnet.add":
		result, err := tailnet.Add(ctx, home, request)
		if err == nil {
			err = server.refreshMachineSessions(ctx, workspace.ID)
		}
		return result, err
	case "tailnet.remove":
		result, err := tailnet.Remove(ctx, home, request)
		if err == nil {
			err = server.refreshMachineSessions(ctx, workspace.ID)
		}
		return result, err
	case "tailnet.primary":
		return tailnet.SetPrimary(ctx, home, request)
	case "tailnet.this_mac":
		return tailnet.SetThisMacWork(ctx, home, request)
	}
	return nil, errors.New("unknown panel operation")
}

func (server *Server) cloudMetrics() map[string]any {
	metrics := runtimeinfo.CollectSystemMetrics()
	result := map[string]any{}
	_ = json.Unmarshal(payload(metrics), &result)
	name, _ := os.Hostname()
	result["ready"], result["online"], result["status"] = true, true, "running"
	result["runtime_id"], result["name"] = "fenbase", name
	result["guest_vcpus"] = metrics.VCPUs
	// Unlike a managed elastic runtime, a plain server has no configured
	// memory range. Use its measured capacity instead of the UI fallback.
	if metrics.MemoryMaxMiB == 0 {
		result["memory_max_mib"] = metrics.MemoryCurrentMiB
	}
	if metrics.MemoryMinMiB == 0 {
		result["memory_min_mib"] = metrics.MemoryCurrentMiB
	}
	return result
}

// Keep UNIX socket paths short, without sharing state with provider profiles or
// another workspace. The data directory is operator-owned and private.
func (server *Server) workerHome(user, workspace string) (string, error) {
	digest := sha256.Sum256([]byte(user + "/" + workspace))
	home := filepath.Join(server.Store.Directory, "workers", fmt.Sprintf("%x", digest[:16]))
	root, err := os.OpenRoot(server.Store.Directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name, err := filepath.Rel(server.Store.Directory, home)
	if err != nil {
		return "", err
	}
	if err := root.MkdirAll(name, 0700); err != nil {
		return "", err
	}
	return home, nil
}

// Update live session SSH aliases after enrollment or removal. Starting a new
// session is not required to use a computer that was just added.
func (server *Server) refreshMachineSessions(ctx context.Context, workspace string) error {
	for _, session := range server.Store.Snapshot().Sessions {
		if session.Workspace != workspace || session.State != "running" {
			continue
		}
		if err := server.writeSSHConfig(ctx, session); err != nil {
			return errors.New("worker updated; session SSH configuration could not be refreshed")
		}
	}
	return nil
}
