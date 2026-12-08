package fenbase

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"fennec/internal/localssh"

	shlex "github.com/anmitsu/go-shlex"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// Agents acquire machines themselves and SSH to them (FEN-1235). Fenbase never
// reroutes a harness's own tools: the central machine runs only the agent loop
// and the workspace's files, and every command the agent wants to run goes to a
// machine it explicitly acquired, through an SSH session it explicitly asked for.

// MachineGuidance is the text each harness receives (system prompt where the
// harness accepts one, MCP server instructions and tool descriptions otherwise).
const MachineGuidance = `Fenbase machines: this central machine runs only your agent loop. Use your own file tools to read and write files in the workspace directory; you cannot run local commands here. To run commands, acquire a machine yourself and SSH to it:
1. machine_acquire {"machine":"build"} gets a machine named "build" (provider "runta" for a new Runta cloud computer, "connected" for a machine connected to this workspace; the default is the connected machine when there is one). A cloud computer takes about a minute: while the state is "provisioning", call machine_acquire again with the same name to keep waiting.
2. ssh {"machine":"build","command":"uname -a"} runs the command on that machine over SSH and returns its output and exit status. ACP terminals accept the same as "ssh build uname -a". The machine has its own filesystem: fetch what you need there yourself (for example git clone), and nothing is copied back to the workspace unless you write it with your file tools.
3. machine_renew {"machine":"build","seconds":900} extends the lease (at most 3600 seconds at a time); machine_release {"machine":"build"} returns it when you are done. machine_list shows your machines. Machines are released when the session stops.`

// SSHHost is an operator-registered machine reachable over SSH. It is offered
// to the listed workspaces as a "connected" machine.
type SSHHost struct {
	Name         string   `json:"name"`
	Address      string   `json:"address"`
	User         string   `json:"user"`
	HostKey      string   `json:"host_key"`
	IdentityFile string   `json:"identity_file"`
	Workspaces   []string `json:"workspaces"`
}

type machineRequest struct {
	Machine  string `json:"machine"`
	Provider string `json:"provider"`
	Target   string `json:"target"`
	Seconds  int    `json:"seconds"`
	Wait     int    `json:"wait_seconds"`
	Command  string `json:"command"`
	Timeout  int    `json:"timeout_seconds"`
}

// SSHEndpoint describes how the machine is reached. The private key never
// leaves Fenbase; the agent uses the ssh tool, which can only reach machines
// this session acquired.
type SSHEndpoint struct {
	Host       string `json:"host"`
	Port       int    `json:"port,omitempty"`
	User       string `json:"user,omitempty"`
	Via        string `json:"via"`
	HostKey    string `json:"host_key,omitempty"`
	ClientKey  string `json:"client_key_fingerprint,omitempty"`
	Credential string `json:"credential"`
}

type MachineView struct {
	Machine  string       `json:"machine"`
	Lease    string       `json:"lease"`
	Provider string       `json:"provider"`
	Target   string       `json:"target,omitempty"`
	Runtime  string       `json:"runtime,omitempty"`
	State    string       `json:"state"`
	Expires  time.Time    `json:"expires"`
	Error    string       `json:"error,omitempty"`
	SSH      *SSHEndpoint `json:"ssh,omitempty"`
	Next     string       `json:"next"`
}

type SSHResult struct {
	Machine   string `json:"machine"`
	Exit      int    `json:"exit"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (server *Server) sessionMachine(session, name string) (Lease, bool) {
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Session == session && lease.Name == name && lease.State != "released" {
			return lease, true
		}
	}
	return Lease{}, false
}

func (server *Server) connectedTarget(workspace Workspace, want string) (string, error) {
	if machine, ok := server.Store.Snapshot().Machines[workspace.ID]; ok && (want == "" || want == machine.Alias) {
		return "paired:" + machine.Alias, nil
	}
	for _, host := range server.Config.SSHHosts {
		if (want == "" || want == host.Name) && (slices.Contains(host.Workspaces, workspace.Name) || slices.Contains(host.Workspaces, workspace.ID)) {
			return "host:" + host.Name, nil
		}
	}
	if want != "" {
		return "", fmt.Errorf("no connected machine named %q for this workspace", want)
	}
	return "", errors.New("this workspace has no connected machine; use provider \"runta\" for a cloud computer")
}

func (server *Server) acquireMachine(ctx context.Context, session Session, request machineRequest) (MachineView, error) {
	name := request.Machine
	if name == "" {
		name = "machine"
	}
	if !validName(name) {
		return MachineView{}, errors.New("machine names use letters, digits, '.', '_' and '-'")
	}
	seconds := request.Seconds
	if seconds <= 0 {
		seconds = 900
	}
	if seconds > 3600 {
		return MachineView{}, errors.New("maximum lease is 3600 seconds; renew while in use")
	}
	wait := time.Duration(request.Wait) * time.Second
	if request.Wait <= 0 || request.Wait > 50 {
		wait = 25 * time.Second
	}
	state := server.Store.Snapshot()
	workspace, owner := state.Workspaces[session.Workspace], state.Users[session.Owner]
	if !canAccess(owner, workspace) {
		return MachineView{}, errors.New("workspace access revoked")
	}
	lock := server.workspaceLock("leases")
	lock.Lock()
	if existing, ok := server.sessionMachine(session.ID, name); ok {
		lock.Unlock()
		return server.awaitMachine(ctx, existing, wait)
	}
	provider := request.Provider
	if provider == "" {
		provider = "runta"
		if _, err := server.connectedTarget(workspace, request.Target); err == nil {
			provider = "connected"
		}
	}
	now := time.Now().UTC()
	lease := Lease{ID: uuid.NewString(), Workspace: workspace.ID, Session: session.ID, Name: name, Provider: provider, Principal: session.Owner, Created: now, Expires: now.Add(time.Duration(seconds) * time.Second)}
	switch provider {
	case "connected":
		target, err := server.connectedTarget(workspace, request.Target)
		if err != nil {
			lock.Unlock()
			return MachineView{}, err
		}
		lease.Target, lease.State = target, "ready"
		err = server.saveLease(lease)
		lock.Unlock()
		if err != nil {
			return MachineView{}, err
		}
		server.Store.AppendEvent(session, "machine.acquired", map[string]string{"machine": name, "lease": lease.ID, "provider": provider, "target": lease.Target})
		return server.machineView(ctx, lease), nil
	case "runta":
		if session.Owner != workspace.Owner {
			lock.Unlock()
			return MachineView{}, errors.New("only the workspace owner's sessions can acquire cloud computers")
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
			return MachineView{}, errors.New("cloud computer budget for this user reached; release a machine first")
		}
		lease.Funding = "service"
		for _, warm := range state.Leases {
			if warm.Workspace != "" || warm.State != "ready" || warm.Provider != "runta" || !time.Now().Before(warm.Expires) {
				continue
			}
			warmLock := server.workspaceLock("cloud-job-" + warm.ID)
			warmLock.Lock()
			warm = server.Store.Snapshot().Leases[warm.ID]
			if warm.Workspace == "" && warm.State == "ready" && time.Now().Before(warm.Expires) {
				warm.Workspace, warm.Session, warm.Name = workspace.ID, session.ID, name
				warm.Principal, warm.Funding, warm.Expires = session.Owner, "service", lease.Expires
				err := server.saveLease(warm)
				warmLock.Unlock()
				lock.Unlock()
				if err != nil {
					return MachineView{}, err
				}
				server.Store.AppendEvent(session, "machine.acquired", map[string]string{"machine": name, "lease": warm.ID, "provider": "runta", "runtime": warm.Runtime})
				return server.machineView(ctx, warm), nil
			}
			warmLock.Unlock()
		}
		lease.State = "provisioning"
		if err := server.reserveCloud(lease); err != nil {
			lock.Unlock()
			return MachineView{}, err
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
		return server.awaitMachine(ctx, lease, wait)
	}
	lock.Unlock()
	return MachineView{}, errors.New("unknown provider; use \"runta\" or \"connected\"")
}

func (server *Server) awaitMachine(ctx context.Context, lease Lease, wait time.Duration) (MachineView, error) {
	deadline := time.Now().Add(wait)
	for {
		current, ok := server.Store.Snapshot().Leases[lease.ID]
		if !ok {
			return MachineView{}, errors.New("lease disappeared")
		}
		if current.State == "released" {
			if current.Error != "" {
				return MachineView{}, errors.New(current.Error)
			}
			return MachineView{}, errors.New("machine was released")
		}
		if current.State == "ready" || time.Now().After(deadline) {
			return server.machineView(ctx, current), nil
		}
		select {
		case <-ctx.Done():
			return server.machineView(context.Background(), current), nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (server *Server) machineView(ctx context.Context, lease Lease) MachineView {
	view := MachineView{Machine: lease.Name, Lease: lease.ID, Provider: lease.Provider, Target: lease.Target, Runtime: lease.Runtime, State: lease.State, Expires: lease.Expires, Error: lease.Error}
	switch lease.State {
	case "ready":
		view.Next = fmt.Sprintf(`run commands with ssh {"machine":%q,"command":"..."}; machine_release {"machine":%q} when done`, lease.Name, lease.Name)
		view.SSH = server.machineEndpoint(ctx, lease)
	case "provisioning", "provisioning-unknown":
		view.Next = fmt.Sprintf(`still provisioning; call machine_acquire {"machine":%q} again to keep waiting`, lease.Name)
	default:
		view.Next = "acquire a new machine"
	}
	return view
}

func (server *Server) machineEndpoint(ctx context.Context, lease Lease) *SSHEndpoint {
	held := "private key held by Fenbase; use the ssh tool"
	kind, name, _ := strings.Cut(lease.Target, ":")
	switch {
	case lease.Provider == "runta":
		client, err := server.cloudClient()
		if err != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		prepared, err := client.PrepareOwnedSSH(ctx, lease.Runtime, filepath.Join(server.Store.Directory, "machines", lease.ID))
		if err != nil {
			return &SSHEndpoint{Via: "runta-gateway", User: lease.Runtime, Credential: held}
		}
		host, port, _ := net.SplitHostPort(prepared.Address)
		number, _ := strconv.Atoi(port)
		return &SSHEndpoint{Host: host, Port: number, User: lease.Runtime, Via: "runta-gateway", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(prepared.HostKey))), ClientKey: ssh.FingerprintSHA256(prepared.ClientKey), Credential: held}
	case kind == "paired":
		return &SSHEndpoint{Host: name, Via: "fennec-relay", Credential: "paired relay identity held by Fenbase; use the ssh tool"}
	case kind == "host":
		for _, host := range server.Config.SSHHosts {
			if host.Name == name {
				address, port, _ := net.SplitHostPort(host.Address)
				number, _ := strconv.Atoi(port)
				return &SSHEndpoint{Host: address, Port: number, User: host.User, Via: "direct", HostKey: strings.TrimSpace(host.HostKey), Credential: held}
			}
		}
	}
	return nil
}

func (server *Server) listMachines(ctx context.Context, session Session) []MachineView {
	views := []MachineView{}
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Session == session.ID && lease.State != "released" {
			views = append(views, server.machineView(ctx, lease))
		}
	}
	slices.SortFunc(views, func(a, b MachineView) int { return strings.Compare(a.Machine, b.Machine) })
	return views
}

func (server *Server) renewMachine(ctx context.Context, session Session, request machineRequest) (MachineView, error) {
	lease, ok := server.sessionMachine(session.ID, request.Machine)
	if !ok {
		return MachineView{}, fmt.Errorf("machine %q is not acquired by this session", request.Machine)
	}
	if request.Seconds <= 0 || request.Seconds > 3600 {
		return MachineView{}, errors.New("renewal must be between 1 and 3600 seconds")
	}
	lock := server.workspaceLock("cloud-job-" + lease.ID)
	lock.Lock()
	lease = server.Store.Snapshot().Leases[lease.ID]
	if lease.State == "released" || lease.State == "releasing" || time.Now().After(lease.Expires) {
		lock.Unlock()
		return MachineView{}, errors.New("lease is not renewable; acquire again")
	}
	lease.Expires = time.Now().UTC().Add(time.Duration(request.Seconds) * time.Second)
	err := server.saveLease(lease)
	lock.Unlock()
	if err != nil {
		return MachineView{}, err
	}
	return server.machineView(ctx, lease), nil
}

func (server *Server) releaseMachine(ctx context.Context, session Session, name string) (any, error) {
	lease, ok := server.sessionMachine(session.ID, name)
	if !ok {
		return nil, fmt.Errorf("machine %q is not acquired by this session", name)
	}
	if err := server.releaseLease(ctx, lease); err != nil {
		return nil, err
	}
	server.Store.AppendEvent(session, "machine.released", map[string]string{"machine": name, "lease": lease.ID})
	return map[string]any{"machine": name, "released": true}, nil
}

// releaseSessionMachines returns every machine a session still holds. It runs
// when the session's host exits so a stopped session never keeps paying.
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

func (server *Server) dialMachine(ctx context.Context, lease Lease) (*ssh.Client, error) {
	kind, name, _ := strings.Cut(lease.Target, ":")
	switch {
	case lease.Provider == "runta":
		client, err := server.cloudClient()
		if err != nil {
			return nil, err
		}
		return client.ConnectOwned(ctx, lease.Runtime, filepath.Join(server.Store.Directory, "machines", lease.ID))
	case kind == "paired":
		state := server.Store.Snapshot()
		machine, ok := state.Machines[lease.Workspace]
		if !ok || machine.Alias != name {
			return nil, errors.New("connected machine is no longer enrolled")
		}
		if state.Users[machine.User].Epoch != machine.Epoch || !canAccess(state.Users[machine.User], state.Workspaces[lease.Workspace]) {
			return nil, errors.New("machine enrollment revoked")
		}
		service, err := server.service(machine.User, lease.Workspace)
		if err != nil {
			return nil, err
		}
		return localssh.DialPairedRelay(ctx, service.Scope.Home, machine.Device)
	case kind == "host":
		for _, host := range server.Config.SSHHosts {
			if host.Name == name {
				return dialSSHHost(ctx, host)
			}
		}
		return nil, errors.New("connected SSH host is no longer configured")
	}
	return nil, errors.New("unknown machine provider")
}

func dialSSHHost(ctx context.Context, host SSHHost) (*ssh.Client, error) {
	key, err := os.ReadFile(host.IdentityFile)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, err
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(host.HostKey))
	if err != nil {
		return nil, fmt.Errorf("invalid host key for %s", host.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", host.Address)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		connection.SetDeadline(deadline)
	}
	client, channels, requests, err := ssh.NewClientConn(connection, host.Address, &ssh.ClientConfig{User: host.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(hostKey)})
	if err != nil {
		connection.Close()
		return nil, err
	}
	connection.SetDeadline(time.Time{})
	return ssh.NewClient(client, channels, requests), nil
}

// sshMachine runs one command on a machine the session acquired. It is the
// only way a harness reaches a shell, and it only reaches leased machines.
func (server *Server) sshMachine(ctx context.Context, session Session, request machineRequest) (SSHResult, error) {
	lease, ok := server.sessionMachine(session.ID, request.Machine)
	if !ok {
		return SSHResult{}, fmt.Errorf("machine %q is not acquired by this session; call machine_acquire first", request.Machine)
	}
	if lease.State != "ready" {
		return SSHResult{}, fmt.Errorf("machine %q is %s; call machine_acquire again to wait for it", request.Machine, lease.State)
	}
	if time.Now().After(lease.Expires) {
		return SSHResult{}, fmt.Errorf("lease for machine %q expired; acquire it again", request.Machine)
	}
	command := strings.TrimSpace(request.Command)
	if command == "" {
		return SSHResult{}, errors.New("command required; interactive shells are not supported")
	}
	if len(command) > 64<<10 {
		return SSHResult{}, errors.New("command exceeds 64 KiB")
	}
	timeout := time.Duration(request.Timeout) * time.Second
	if request.Timeout <= 0 || request.Timeout > 3600 {
		timeout = 10 * time.Minute
	}
	if remaining := time.Until(lease.Expires); remaining < timeout {
		timeout = remaining
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, err := server.Store.AppendEvent(session, "machine.ssh", map[string]string{"machine": lease.Name, "lease": lease.ID, "command": command}); err != nil {
		return SSHResult{}, err
	}
	client, err := server.dialMachine(ctx, lease)
	if err != nil {
		return SSHResult{}, fmt.Errorf("ssh to machine %q: %w", lease.Name, err)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	channel, err := client.NewSession()
	if err != nil {
		return SSHResult{}, err
	}
	defer channel.Close()
	result := SSHResult{Machine: lease.Name}
	output := &limitedOutput{onOverflow: func() { result.Truncated = true }}
	channel.Stdout, channel.Stderr = output, output
	err = channel.Run(command)
	result.Output = output.data.String()
	var exit *ssh.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		result.Exit = exit.ExitStatus()
	case ctx.Err() != nil:
		return result, fmt.Errorf("ssh command on %q timed out or was cancelled; its outcome is unknown", lease.Name)
	default:
		return result, err
	}
	server.Store.AppendEvent(session, "machine.ssh.result", map[string]any{"machine": lease.Name, "lease": lease.ID, "exit": result.Exit, "bytes": len(result.Output), "truncated": result.Truncated})
	return result, nil
}

// terminalSSH maps an ACP terminal request onto the ssh tool. The only
// accepted form is "ssh <machine> <command...>", either as argv or as one
// command line (also wrapped in "sh -c"/"bash -lc"). Remaining words are
// joined with spaces exactly as OpenSSH joins them for the remote shell.
func terminalSSH(command string, args []string) (string, string, error) {
	words := append([]string{command}, args...)
	if len(args) == 0 {
		parsed, err := shlex.Split(command, true)
		if err != nil {
			return "", "", errors.New("could not parse the command line")
		}
		words = parsed
	}
	if len(words) == 3 && slices.Contains([]string{"sh", "bash", "zsh", "/bin/sh", "/bin/bash", "/usr/bin/bash", "/bin/zsh"}, words[0]) && (words[1] == "-c" || words[1] == "-lc") {
		return terminalSSH(words[2], nil)
	}
	usage := "the central machine cannot run local commands; acquire a machine with machine_acquire and run: ssh <machine> <command>"
	if len(words) == 0 || filepath.Base(words[0]) != "ssh" {
		return "", "", errors.New(usage)
	}
	if len(words) < 2 || strings.HasPrefix(words[1], "-") {
		return "", "", errors.New("ssh options are not supported; use: ssh <machine> <command>")
	}
	if len(words) < 3 {
		return "", "", errors.New("interactive shells are not supported; use: ssh <machine> <command>")
	}
	for _, word := range words[2:] {
		if slices.Contains([]string{"|", "||", "&&", ";", "&", ">", ">>", "<"}, word) {
			return "", "", errors.New("pipes and redirections would run on the central machine; quote the remote command: ssh <machine> 'a | b'")
		}
	}
	return words[1], strings.Join(words[2:], " "), nil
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
