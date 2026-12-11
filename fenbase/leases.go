package fenbase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/audit"
	"fennec/internal/runta"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

type CloudConfig struct {
	Endpoint           string `json:"endpoint"`
	TokenEnv           string `json:"token_env"`
	MaxRuntimes        int    `json:"max_runtimes"`
	WarmRuntimes       int    `json:"warm_runtimes"`
	MaxRuntimesPerUser int    `json:"max_runtimes_per_user,omitempty"`
}

type Lease struct {
	ID           string    `json:"id"`
	Workspace    string    `json:"workspace"`
	Session      string    `json:"session,omitempty"`
	Name         string    `json:"name,omitempty"`
	Target       string    `json:"target,omitempty"`
	Provider     string    `json:"provider"`
	State        string    `json:"state"`
	Runtime      string    `json:"runtime,omitempty"`
	RuntimeOwner string    `json:"runtime_owner,omitempty"`
	Principal    string    `json:"principal,omitempty"`
	Funding      string    `json:"funding,omitempty"`
	Revision     uint64    `json:"revision,omitempty"`
	Created      time.Time `json:"created,omitempty"`
	Expires      time.Time `json:"expires"`
	Error        string    `json:"error,omitempty"`
}

func (server *Server) cloudClient() (*runta.Client, error) {
	config := server.Config.Cloud
	if config.MaxRuntimes <= 0 {
		return nil, errors.New("Runta provisioning disabled; configure a runtime budget explicitly")
	}
	if !strings.HasPrefix(config.Endpoint, "https://") {
		return nil, errors.New("Runta endpoint must use HTTPS")
	}
	token := os.Getenv(config.TokenEnv)
	if token == "" {
		return nil, errors.New("Runta service credential is not configured")
	}
	return &runta.Client{Endpoint: config.Endpoint, Token: token, CreateShape: runta.StarterShape}, nil
}

func (server *Server) saveLease(lease Lease) error {
	return server.Store.Update(func(state *State) error {
		if state.Leases == nil {
			state.Leases = map[string]Lease{}
		}
		state.Leases[lease.ID] = lease
		return nil
	})
}

func (server *Server) acquireLease(ctx context.Context, workspace Workspace, provider string, seconds int) (Lease, error) {
	if seconds <= 0 {
		seconds = 900
	}
	if seconds > 3600 {
		return Lease{}, errors.New("maximum lease is one hour; renew while in use")
	}
	if provider == "" {
		provider = "connected"
	}
	lock := server.workspaceLock("leases")
	lock.Lock()
	locked := true
	defer func() {
		if locked {
			lock.Unlock()
		}
	}()
	limit := server.Config.Cloud.MaxRuntimesPerUser
	if limit <= 0 {
		limit = 1
	}
	count := 0
	snapshot := server.Store.Snapshot()
	for _, lease := range snapshot.Leases {
		if lease.Workspace == workspace.ID && lease.Session == "" && lease.State != "released" {
			return Lease{}, errors.New("workspace already has a lease; renew or release it")
		}
		principal := lease.Principal
		if principal == "" {
			principal = snapshot.Workspaces[lease.Workspace].Owner
		}
		if principal == workspace.Owner && lease.Provider == "runta" && lease.State != "released" {
			count++
		}
	}
	lease := Lease{ID: uuid.NewString(), Workspace: workspace.ID, Provider: provider, State: "ready", Principal: workspace.Owner, Created: time.Now().UTC(), Expires: time.Now().Add(time.Duration(seconds) * time.Second)}
	switch provider {
	case "connected":
		server.mu.Lock()
		worker := server.workers[workspace.ID]
		server.mu.Unlock()
		_, paired := server.Store.Snapshot().Machines[workspace.ID]
		if worker == nil && !paired {
			return Lease{}, errors.New("no connected execution endpoint")
		}
	case "runta":
		if count >= limit {
			return Lease{}, errors.New("user cloud runtime budget reached")
		}
		lease.Funding = "service"
		for _, warm := range server.Store.Snapshot().Leases {
			if warm.Workspace == "" && warm.State == "ready" && warm.Provider == "runta" && time.Now().Before(warm.Expires) {
				warmLock := server.workspaceLock("cloud-job-" + warm.ID)
				warmLock.Lock()
				warm = server.Store.Snapshot().Leases[warm.ID]
				if warm.Workspace != "" || warm.State != "ready" || !time.Now().Before(warm.Expires) {
					warmLock.Unlock()
					continue
				}
				warm.Workspace = workspace.ID
				warm.Principal, warm.Funding = workspace.Owner, "service"
				warm.Expires = lease.Expires
				err := server.saveLease(warm)
				warmLock.Unlock()
				return warm, err
			}
		}
		lease.State = "provisioning"
		if err := server.reserveCloud(lease); err != nil {
			return Lease{}, err
		}
		lock.Unlock()
		locked = false
		return server.provisionCloud(ctx, lease)
	default:
		return Lease{}, errors.New("unknown compute provider")
	}
	return lease, server.saveLease(lease)
}

func (server *Server) reserveCloud(lease Lease) error {
	if _, err := server.cloudClient(); err != nil {
		return err
	}
	return server.Store.Update(func(state *State) error {
		count := 0
		for _, item := range state.Leases {
			if item.Provider == "runta" && item.State != "released" {
				count++
			}
		}
		if count >= server.Config.Cloud.MaxRuntimes {
			return errors.New("Runta runtime budget reached")
		}
		if state.Leases == nil {
			state.Leases = map[string]Lease{}
		}
		state.Leases[lease.ID] = lease
		return nil
	})
}

func (server *Server) provisionCloud(ctx context.Context, lease Lease) (Lease, error) {
	lock := server.workspaceLock("cloud-job-" + lease.ID)
	lock.Lock()
	defer lock.Unlock()
	client, err := server.cloudClient()
	if err != nil {
		return lease, err
	}
	runtime, err := client.CreateIsolated(ctx, "fenbase-"+lease.ID)
	var refused *runta.APIError
	if errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500 {
		lease.State = "released"
		lease.Error = "Runta refused to create the cloud computer: " + refused.Error()
		server.saveLease(lease)
		return lease, err
	}
	if err != nil {
		lease.State = "provisioning-unknown"
		lease.Error = "creation outcome unknown; reconciliation required"
		server.saveLease(lease)
		return lease, err
	}
	lease.Runtime = runtime.ID
	lease.RuntimeOwner = runtime.Owner
	lease.Revision = runtime.Revision
	if err = server.saveLease(lease); err != nil {
		return lease, err
	}
	return server.prepareCloudLocked(ctx, lease)
}

func (server *Server) prepareCloud(ctx context.Context, lease Lease) (Lease, error) {
	lock := server.workspaceLock("cloud-job-" + lease.ID)
	lock.Lock()
	defer lock.Unlock()
	lease = server.Store.Snapshot().Leases[lease.ID]
	if lease.State != "provisioning" && lease.State != "provisioning-unknown" {
		return lease, nil
	}
	return server.prepareCloudLocked(ctx, lease)
}

func (server *Server) prepareCloudLocked(ctx context.Context, lease Lease) (Lease, error) {
	client, err := server.cloudClient()
	if err != nil {
		return lease, err
	}
	if err = client.WaitReady(ctx, lease.Runtime, nil); err != nil {
		return lease, err
	}
	connection, err := client.ConnectOwned(ctx, lease.Runtime, filepath.Join(server.Store.Directory, "machines", lease.ID))
	if err != nil {
		return lease, err
	}
	connection.Close()
	lease = server.Store.Snapshot().Leases[lease.ID]
	if lease.State == "released" || lease.State == "releasing" {
		return lease, nil
	}
	lease.State = "ready"
	lease.Error = ""
	return lease, server.saveLease(lease)
}

func uploadWorker(connection *ssh.Client, id string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := os.Open(executable)
	if err != nil {
		return err
	}
	defer file.Close()
	session, err := connection.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	session.Stdin = file
	path := "/tmp/fenbase-" + id
	return session.Run("umask 077; mkdir -p '" + path + "' && cat > '" + path + "/fenbase' && chmod 700 '" + path + "/fenbase'")
}

func (server *Server) releaseLease(ctx context.Context, lease Lease, expiredOnly ...bool) error {
	lock := server.workspaceLock("cloud-job-" + lease.ID)
	lock.Lock()
	defer lock.Unlock()
	lease = server.Store.Snapshot().Leases[lease.ID]
	if len(expiredOnly) > 0 && expiredOnly[0] && lease.State != "releasing" && time.Now().Before(lease.Expires) {
		return nil
	}
	if lease.State == "released" {
		return nil
	}
	if lease.Provider == "runta" {
		client, err := server.cloudClient()
		if err != nil {
			return err
		}
		if lease.Runtime == "" {
			return errors.New("unknown cloud creation must be reconciled before release")
		}
		runtime, err := client.Get(ctx, lease.Runtime)
		if err != nil {
			if gone, check := client.RuntimeGone(ctx, lease.RuntimeOwner, lease.Runtime); check == nil && gone {
				lease.State = "released"
				lease.Error = ""
				return server.saveLease(lease)
			}
			return err
		}
		if runtime.Owner != lease.RuntimeOwner || runtime.Environment["FENNEC_PURPOSE"] != runta.PurposeIsolated || runtime.Name != "fenbase-"+lease.ID {
			return errors.New("cloud runtime identity changed; deletion refused")
		}
		if lease.State != "releasing" {
			lease.Revision = runtime.Revision
		}
		lease.State = "releasing"
		if err = server.saveLease(lease); err != nil {
			return err
		}
		if err = client.DeleteOwnedIsolated(ctx, runtime.ID, lease.RuntimeOwner, lease.Revision, "fenbase-"+lease.ID); err != nil {
			return err
		}
	}
	lease.State = "released"
	lease.Error = ""
	return server.saveLease(lease)
}

func (server *Server) maintainLeases(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		server.reconcileLeases(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (server *Server) reconcileLeases(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.State == "released" {
			continue
		}
		if lease.Provider == "runta" && lease.Runtime == "" {
			client, err := server.cloudClient()
			if err != nil {
				continue
			}
			runtimes, err := client.List(ctx)
			if err != nil {
				continue
			}
			for _, runtime := range runtimes {
				if runtime.Name == "fenbase-"+lease.ID && runtime.Environment["FENNEC_PURPOSE"] == runta.PurposeIsolated {
					lease.Runtime = runtime.ID
					lease.RuntimeOwner = runtime.Owner
					_ = server.Store.Update(func(state *State) error {
						current := state.Leases[lease.ID]
						if current.Runtime == "" && current.State != "released" {
							current.Runtime, current.RuntimeOwner, current.Revision = runtime.ID, runtime.Owner, runtime.Revision
							state.Leases[lease.ID] = current
						}
						return nil
					})
					break
				}
			}
		}
		if lease.Expires.Before(time.Now()) || lease.State == "releasing" {
			if err := server.releaseLease(ctx, lease, true); err != nil {
				server.leaseError(lease.ID, fmt.Sprintf("lease cleanup: %v", err))
			} else if session, ok := server.Store.Snapshot().Sessions[lease.Session]; ok && lease.Session != "" {
				// The session's ssh config must stop naming the machine.
				server.Store.AppendEvent(session, "machine.released", map[string]string{"machine": lease.Name, "lease": lease.ID, "reason": "lease expired"})
				server.writeSSHConfig(ctx, session)
			}
		} else if lease.Provider == "runta" && lease.Runtime != "" && (lease.State == "provisioning" || lease.State == "provisioning-unknown") {
			if _, err := server.prepareCloud(ctx, lease); err != nil {
				server.leaseError(lease.ID, "preparing execution endpoint: "+err.Error())
			}
		}
	}
	warm := 0
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Provider == "runta" && lease.Workspace == "" && lease.State != "released" {
			warm++
		}
	}
	if warm < server.Config.Cloud.WarmRuntimes && ctx.Err() == nil {
		lease := Lease{ID: uuid.NewString(), Provider: "runta", State: "provisioning", Expires: time.Now().Add(time.Hour)}
		if server.reserveCloud(lease) == nil {
			server.provisionCloud(ctx, lease)
		}
	}
}

func (server *Server) leaseError(id, message string) {
	_ = server.Store.Update(func(state *State) error {
		lease := state.Leases[id]
		if lease.State != "released" {
			lease.Error = audit.Redact(message, 512)
			state.Leases[id] = lease
		}
		return nil
	})
}
