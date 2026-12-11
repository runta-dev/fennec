package fenbase

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"fennec/internal/localssh"
	"fennec/internal/sshtransport"
	"fennec/internal/tailnet"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Agents use their own shell and plain ssh to work on machines (FEN-1235).
// Fenbase never reroutes a harness's tools and offers no machine tool of its
// own: each session's ~/.ssh/config lists the machines it may use (the
// workspace's connected machines and the Runta cloud computers it got with
// `fenbase machine new`), the private keys stay in Fenbase behind a
// per-session ssh-agent socket, and each Host's ProxyCommand asks Fenbase to
// open the TCP stream, so ssh reaches those machines and nothing else.

// SSHHost is an operator-registered machine reachable over SSH. It is offered
// to the listed workspaces as a connected machine.
type SSHHost struct {
	Name         string   `json:"name"`
	Address      string   `json:"address"`
	User         string   `json:"user"`
	HostKey      string   `json:"host_key"`
	IdentityFile string   `json:"identity_file"`
	Workspaces   []string `json:"workspaces"`
}

// agentMachine is one machine a session can SSH to.
type agentMachine struct {
	dial    func(context.Context) (net.Conn, error)
	Name    string    `json:"machine"`
	Kind    string    `json:"kind"`
	State   string    `json:"state"`
	Expires time.Time `json:"expires,omitzero"`
	Error   string    `json:"error,omitempty"`
	user    string
	hostKey ssh.PublicKey
	signer  ssh.Signer
	address string
	lease   Lease
}

func (server *Server) sessionLease(session, name string) (Lease, bool) {
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Session == session && lease.Name == name && lease.State != "released" {
			return lease, true
		}
	}
	return Lease{}, false
}

// connectedMachines are the workspace's own machines: the paired machine and
// the operator's SSH hosts. Every session of the workspace may use them.
func (server *Server) connectedMachines(ctx context.Context, workspace Workspace, resolve bool) []agentMachine {
	state := server.Store.Snapshot()
	machines := []agentMachine{}
	if machine, ok := state.Machines[workspace.ID]; ok && validName(machine.Alias) {
		item := agentMachine{Name: machine.Alias, Kind: "connected", State: "ready", user: "fennec"}
		if resolve {
			item.State = "unavailable"
			if state.Users[machine.User].Epoch == machine.Epoch && canAccess(state.Users[machine.User], workspace) {
				if service, err := server.service(machine.User, workspace.ID); err == nil {
					address, signer, key, err := localssh.PairedRelayEndpoint(ctx, service.Scope.Home, machine.Device)
					if err == nil {
						item.State, item.address, item.signer, item.hostKey = "ready", address, signer, key
					} else {
						item.Error = err.Error()
					}
				}
			}
		}
		machines = append(machines, item)
	}
	if workerHome, err := server.workerHome(workspace.Owner, workspace.ID); err == nil {
		for _, worker := range tailnet.Workers(workerHome) {
			if !validName(worker.Alias) {
				continue
			}
			item := agentMachine{Name: worker.Alias, Kind: "tailnet", State: "ready", user: worker.User}
			if resolve {
				entry, signer, key, err := tailnet.WorkerEndpoint(workerHome, worker.ID)
				if err != nil {
					item.State, item.Error = "unavailable", "worker identity unavailable"
				} else {
					item.signer, item.hostKey = signer, key
					port := entry.Port
					if port == 0 {
						port = 22
					}
					item.address = net.JoinHostPort(entry.Host, fmt.Sprint(port))
					home, id := workerHome, worker.ID
					item.dial = func(ctx context.Context) (net.Conn, error) { return tailnet.DialWorker(ctx, home, id) }
				}
			}
			machines = append(machines, item)
		}
	}
	for _, host := range server.Config.SSHHosts {
		if !validName(host.Name) || !(slices.Contains(host.Workspaces, workspace.Name) || slices.Contains(host.Workspaces, workspace.ID)) {
			continue
		}
		item := agentMachine{Name: host.Name, Kind: "connected", State: "ready", user: host.User, address: host.Address}
		if resolve {
			key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(host.HostKey))
			if err == nil {
				item.hostKey = key
				var data []byte
				if data, err = os.ReadFile(host.IdentityFile); err == nil {
					item.signer, err = ssh.ParsePrivateKey(data)
				}
			}
			if err != nil {
				item.State, item.Error = "unavailable", err.Error()
			}
		}
		machines = append(machines, item)
	}
	return machines
}

// sessionMachines lists what the session can SSH to. With resolve, ready
// machines carry their address, host key and signer (this may call Runta).
func (server *Server) sessionMachines(ctx context.Context, session Session, resolve bool) []agentMachine {
	workspace := server.Store.Snapshot().Workspaces[session.Workspace]
	machines := server.connectedMachines(ctx, workspace, resolve)
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Session != session.ID || lease.State == "released" || lease.Provider != "runta" {
			continue
		}
		item := agentMachine{Name: lease.Name, Kind: "runta", State: lease.State, Expires: lease.Expires, Error: lease.Error, user: lease.Runtime, lease: lease}
		if item.State == "ready" && time.Now().After(lease.Expires) {
			item.State = "expired"
		}
		if resolve && item.State == "ready" {
			resolveCloud := server.resolveRunta
			if server.resolveCloud != nil {
				resolveCloud = server.resolveCloud
			}
			if err := resolveCloud(ctx, &item); err != nil {
				item.State, item.Error = "unavailable", err.Error()
			}
		}
		machines = append(machines, item)
	}
	slices.SortFunc(machines, func(a, b agentMachine) int { return strings.Compare(a.Name, b.Name) })
	return machines
}

func (server *Server) resolveRunta(ctx context.Context, item *agentMachine) error {
	client, err := server.cloudClient()
	if err != nil {
		return err
	}
	directory := filepath.Join(server.Store.Directory, "machines", item.lease.ID)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	prepared, err := client.PrepareOwnedSSH(ctx, item.lease.Runtime, directory)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(directory, "runtime_key"))
	if err != nil {
		return err
	}
	if item.signer, err = ssh.ParsePrivateKey(data); err != nil {
		return err
	}
	item.address, item.hostKey, item.user = prepared.Address, prepared.HostKey, prepared.Config.User
	return nil
}

func (server *Server) findMachine(ctx context.Context, session Session, name string, resolve bool) (agentMachine, bool) {
	for _, machine := range server.sessionMachines(ctx, session, resolve) {
		if machine.Name == name {
			return machine, true
		}
	}
	return agentMachine{}, false
}

// writeSSHConfig rewrites the session's ~/.ssh/config and known_hosts with
// one Host per usable machine. HOME is the session's own directory
// (sessions/<id>/home), so each session's ssh and scp read only its own
// config: the workspace's connected machines plus the cloud computers this
// session created. Called at session start and whenever the session gets or
// returns a machine (including lease expiry).
func (server *Server) writeSSHConfig(ctx context.Context, session Session) error {
	lock := server.workspaceLock("ssh-config-" + session.ID)
	lock.Lock()
	defer lock.Unlock()
	home := filepath.Join(server.Store.SessionPath(session.Workspace, session.ID), "home")
	config := "# Written by Fenbase for this session only: the machines it can use. `fenbase machine ls` shows them;\n# `fenbase machine new <name>` adds a Runta cloud computer. Run commands with: ssh <machine> '<command>'\n"
	known := ""
	for _, machine := range server.sessionMachines(ctx, session, true) {
		if machine.State != "ready" {
			continue
		}
		config += fmt.Sprintf("\nHost %s\n  HostName %s\n  User %s\n  ProxyCommand %s machine connect %s\n  HostKeyAlias %s\n  IdentityAgent %s\n  IdentitiesOnly no\n  StrictHostKeyChecking yes\n  UserKnownHostsFile ~/.ssh/known_hosts\n  ServerAliveInterval 30\n", machine.Name, machine.Name, machine.user, sandboxFenbase, machine.Name, machine.Name, sandboxAgentSock)
		known += machine.Name + " " + string(ssh.MarshalAuthorizedKey(machine.hostKey))
	}
	if err := privateConfig(home, ".ssh/config", []byte(config)); err != nil {
		return err
	}
	return privateConfig(home, ".ssh/known_hosts", []byte(known))
}

// sessionAgent is the ssh-agent behind each session's SSH_AUTH_SOCK. It signs
// with the keys of the session's ready machines and never exports them.
type sessionAgent struct {
	server  *Server
	session string
}

func (keys sessionAgent) signers() ([]ssh.Signer, error) {
	session, ok := keys.server.Store.Snapshot().Sessions[keys.session]
	if !ok {
		return nil, errors.New("session ended")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	signers := []ssh.Signer{}
	for _, machine := range keys.server.sessionMachines(ctx, session, true) {
		if machine.State == "ready" && machine.signer != nil {
			signers = append(signers, machine.signer)
		}
	}
	return signers, nil
}

func (keys sessionAgent) List() ([]*agent.Key, error) {
	signers, err := keys.signers()
	if err != nil {
		return nil, err
	}
	list := []*agent.Key{}
	for _, signer := range signers {
		public := signer.PublicKey()
		list = append(list, &agent.Key{Format: public.Type(), Blob: public.Marshal(), Comment: "fenbase"})
	}
	return list, nil
}

func (keys sessionAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return keys.SignWithFlags(key, data, 0)
}

func (keys sessionAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	signers, err := keys.signers()
	if err != nil {
		return nil, err
	}
	for _, signer := range signers {
		if string(signer.PublicKey().Marshal()) != string(key.Marshal()) {
			continue
		}
		algorithm := ""
		switch {
		case flags&agent.SignatureFlagRsaSha256 != 0:
			algorithm = ssh.KeyAlgoRSASHA256
		case flags&agent.SignatureFlagRsaSha512 != 0:
			algorithm = ssh.KeyAlgoRSASHA512
		}
		if signer, ok := signer.(ssh.AlgorithmSigner); ok && algorithm != "" {
			return signer.SignWithAlgorithm(rand.Reader, data, algorithm)
		}
		return signer.Sign(rand.Reader, data)
	}
	return nil, errors.New("key not held for this session")
}

func (keys sessionAgent) Signers() ([]ssh.Signer, error) { return nil, errors.New("not supported") }
func (keys sessionAgent) Add(agent.AddedKey) error       { return errors.New("this agent is read-only") }
func (keys sessionAgent) Remove(ssh.PublicKey) error     { return errors.New("this agent is read-only") }
func (keys sessionAgent) RemoveAll() error               { return errors.New("this agent is read-only") }
func (keys sessionAgent) Lock([]byte) error              { return errors.New("this agent is read-only") }
func (keys sessionAgent) Unlock([]byte) error            { return errors.New("this agent is read-only") }
func (keys sessionAgent) Extension(string, []byte) ([]byte, error) {
	return nil, agent.ErrExtensionUnsupported
}

// startSessionAgent listens on a short private socket path (unix socket paths
// are limited to 108 bytes); the sandbox binds it at /run/fenbase/ssh-agent.sock.
func (server *Server) startSessionAgent(session Session) (string, func(), error) {
	directory, err := os.MkdirTemp("", "fba-")
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(directory, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		os.RemoveAll(directory)
		return "", nil, err
	}
	os.Chmod(path, 0600)
	keys := sessionAgent{server: server, session: session.ID}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				agent.ServeAgent(keys, connection)
			}()
		}
	}()
	return path, func() { listener.Close(); os.RemoveAll(directory) }, nil
}

// serveMachines is the fenbase CLI's endpoint inside the sandbox:
// POST /mcp/machines {"action":"ls|new|renew|rm","machine","seconds"} and
// GET /mcp/machines/<name>/connect (Upgrade), the ssh ProxyCommand stream.
func (server *Server) serveMachines(writer http.ResponseWriter, request *http.Request) {
	if request.Header.Get("Origin") != "" {
		http.Error(writer, "origin denied", http.StatusForbidden)
		return
	}
	session, err := server.tokenSession(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	if err != nil {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	state := server.Store.Snapshot()
	if !canAccess(state.Users[session.Owner], state.Workspaces[session.Workspace]) {
		http.Error(writer, "access revoked", http.StatusForbidden)
		return
	}
	if name, ok := strings.CutSuffix(strings.TrimPrefix(request.URL.Path, "/mcp/machines/"), "/connect"); ok && request.Method == http.MethodGet {
		server.connectMachine(writer, request, session, name)
		return
	}
	if request.URL.Path != "/mcp/machines" || request.Method != http.MethodPost {
		http.Error(writer, "not found", http.StatusNotFound)
		return
	}
	var input struct {
		Action  string `json:"action"`
		Machine string `json:"machine"`
		Seconds int    `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 64<<10)).Decode(&input); err != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	var value any
	switch input.Action {
	case "ls":
		value = server.sessionMachines(request.Context(), session, false)
	case "new":
		value, err = server.acquireMachine(request.Context(), session, input.Machine, input.Seconds)
	case "renew":
		value, err = server.renewMachine(session, input.Machine, input.Seconds)
	case "rm":
		value, err = server.releaseMachine(request.Context(), session, input.Machine)
	default:
		err = errors.New("unknown action")
	}
	writer.Header().Set("Content-Type", "application/json")
	if err != nil {
		writer.WriteHeader(http.StatusConflict)
		json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(writer).Encode(value)
}

// acquireMachine starts (or keeps waiting for) a Runta cloud computer named
// name for this session. It waits up to 25 seconds; the CLI asks again while
// the state is still "provisioning".
func (server *Server) acquireMachine(ctx context.Context, session Session, name string, seconds int) (agentMachine, error) {
	if !validName(name) {
		return agentMachine{}, errors.New("machine names use letters, digits, '.', '_' and '-'")
	}
	if seconds <= 0 {
		seconds = 3600
	}
	if seconds > 4*3600 {
		return agentMachine{}, errors.New("a lease lasts at most 4 hours; renew it while in use")
	}
	state := server.Store.Snapshot()
	workspace := state.Workspaces[session.Workspace]
	for _, machine := range server.connectedMachines(ctx, workspace, false) {
		if machine.Name == name {
			return agentMachine{}, fmt.Errorf("%q is already a connected machine of this workspace: ssh %s '<command>'", name, name)
		}
	}
	lock := server.workspaceLock("leases")
	lock.Lock()
	lease, exists := server.sessionLease(session.ID, name)
	if !exists {
		if session.Owner != workspace.Owner {
			lock.Unlock()
			return agentMachine{}, errors.New("only the workspace owner's sessions can create cloud computers")
		}
		limit := server.Config.Cloud.MaxRuntimesPerUser
		if limit <= 0 {
			limit = 1
		}
		count := 0
		for _, item := range state.Leases {
			if item.Provider == "runta" && item.State != "released" && item.Principal == session.Owner {
				count++
			}
		}
		if count >= limit {
			lock.Unlock()
			return agentMachine{}, fmt.Errorf("cloud computer budget reached (%d per user); release one with fenbase machine rm <name>", limit)
		}
		now := time.Now().UTC()
		lease = Lease{ID: uuid.NewString(), Workspace: workspace.ID, Session: session.ID, Name: name, Provider: "runta", Principal: session.Owner, Funding: "service", State: "provisioning", Created: now, Expires: now.Add(time.Duration(seconds) * time.Second)}
		if err := server.reserveCloud(lease); err != nil {
			lock.Unlock()
			return agentMachine{}, err
		}
		lock.Unlock()
		server.Store.AppendEvent(session, "machine.acquired", map[string]string{"machine": name, "lease": lease.ID, "provider": "runta"})
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if _, err := server.provisionCloud(ctx, lease); err != nil {
				server.leaseError(lease.ID, "provisioning: "+err.Error())
			}
		}()
	} else {
		lock.Unlock()
	}
	deadline := time.Now().Add(25 * time.Second)
	for {
		current, ok := server.Store.Snapshot().Leases[lease.ID]
		if !ok {
			return agentMachine{}, errors.New("lease disappeared")
		}
		if current.State == "released" {
			if current.Error != "" {
				return agentMachine{}, errors.New(current.Error)
			}
			return agentMachine{}, errors.New("machine was released")
		}
		if current.State == "ready" {
			if err := server.writeSSHConfig(ctx, session); err != nil {
				return agentMachine{}, err
			}
			machine, _ := server.findMachine(ctx, session, name, false)
			return machine, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return agentMachine{Name: name, Kind: "runta", State: current.State, Expires: current.Expires}, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (server *Server) renewMachine(session Session, name string, seconds int) (agentMachine, error) {
	lease, ok := server.sessionLease(session.ID, name)
	if !ok {
		return agentMachine{}, fmt.Errorf("%q is not a cloud computer of this session", name)
	}
	if seconds <= 0 {
		seconds = 3600
	}
	if seconds > 4*3600 {
		return agentMachine{}, errors.New("renew for at most 4 hours at a time")
	}
	lock := server.workspaceLock("cloud-job-" + lease.ID)
	lock.Lock()
	lease = server.Store.Snapshot().Leases[lease.ID]
	if lease.State == "released" || lease.State == "releasing" || time.Now().After(lease.Expires) {
		lock.Unlock()
		return agentMachine{}, errors.New("the lease has ended; fenbase machine new gets another machine")
	}
	lease.Expires = time.Now().UTC().Add(time.Duration(seconds) * time.Second)
	err := server.saveLease(lease)
	lock.Unlock()
	if err != nil {
		return agentMachine{}, err
	}
	return agentMachine{Name: name, Kind: "runta", State: lease.State, Expires: lease.Expires}, nil
}

func (server *Server) releaseMachine(ctx context.Context, session Session, name string) (any, error) {
	lease, ok := server.sessionLease(session.ID, name)
	if !ok {
		return nil, fmt.Errorf("%q is not a cloud computer of this session", name)
	}
	if err := server.releaseLease(ctx, lease); err != nil {
		return nil, err
	}
	server.Store.AppendEvent(session, "machine.released", map[string]string{"machine": name, "lease": lease.ID})
	server.writeSSHConfig(ctx, session)
	return map[string]any{"machine": name, "released": true}, nil
}

// releaseSessionMachines returns every cloud computer a session still holds.
// It runs when the session's host exits so a stopped session never keeps paying.
func (server *Server) releaseSessionMachines(session Session) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Session != session.ID || lease.State == "released" {
			continue
		}
		if err := server.releaseLease(ctx, lease); err != nil {
			server.leaseError(lease.ID, "release after session stop: "+err.Error())
			continue
		}
		server.Store.AppendEvent(session, "machine.released", map[string]string{"machine": lease.Name, "lease": lease.ID, "reason": "session stopped"})
	}
}

// connectMachine opens the TCP stream behind one ssh ProxyCommand. The agent's
// own ssh runs end to end over it; Fenbase only checks that the session may
// use the machine and records the connection.
func (server *Server) connectMachine(writer http.ResponseWriter, request *http.Request, session Session, name string) {
	machine, ok := server.findMachine(request.Context(), session, name, true)
	if !ok {
		http.Error(writer, fmt.Sprintf("%q is not one of this session's machines (fenbase machine ls)", name), http.StatusNotFound)
		return
	}
	if machine.State != "ready" {
		http.Error(writer, fmt.Sprintf("machine %q is %s %s", name, machine.State, machine.Error), http.StatusConflict)
		return
	}
	var upstream net.Conn
	var err error
	if machine.dial != nil {
		upstream, err = machine.dial(request.Context())
	} else if machine.Kind == "runta" {
		// Direct TCP, or Runta's HTTPS tunnel where port 22 is filtered.
		upstream, err = sshtransport.DialStream(request.Context(), machine.address)
	} else {
		upstream, err = (&net.Dialer{Timeout: 20 * time.Second}).DialContext(request.Context(), "tcp", machine.address)
	}
	if err != nil {
		http.Error(writer, "machine unreachable: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	client, buffer, err := http.NewResponseController(writer).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	client.SetDeadline(time.Time{})
	if _, err = buffer.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: fenbase-ssh\r\nConnection: Upgrade\r\n\r\n"); err != nil {
		return
	}
	if err = buffer.Flush(); err != nil {
		return
	}
	server.Store.AppendEvent(session, "machine.ssh", map[string]string{"machine": name, "kind": machine.Kind})
	var sent, received atomic.Int64
	done := make(chan struct{})
	go func() {
		count, _ := io.Copy(upstream, buffer)
		sent.Store(count)
		if half, ok := upstream.(interface{ CloseWrite() error }); ok {
			half.CloseWrite()
		} else {
			upstream.Close()
		}
		close(done)
	}()
	count, _ := io.Copy(client, upstream)
	received.Store(count)
	client.Close()
	<-done
	server.Store.AppendEvent(session, "machine.ssh.closed", map[string]any{"machine": name, "sent": sent.Load(), "received": received.Load()})
}

// ensureWorker uploads the execute-job helper to a cloud computer only when an
// explicit client execution (compute.execute or a script monitor) needs it.
func ensureWorker(connection *ssh.Client, id string) error {
	probe, err := connection.NewSession()
	if err != nil {
		return err
	}
	err = probe.Run("test -x '/tmp/fenbase-" + id + "/fenbase'")
	probe.Close()
	if err == nil {
		return nil
	}
	return uploadWorker(connection, id)
}
