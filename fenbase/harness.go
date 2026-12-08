package fenbase

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/agentservice"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type HarnessInfo = agent.Harness
type HarnessConfig struct {
	Version         string            `json:"version,omitempty"`
	Command         []string          `json:"command"`
	ReadOnly        []string          `json:"read_only"`
	Environment     map[string]string `json:"environment,omitempty"`
	RemoteToolsOnly bool              `json:"remote_tools_only"`
	NetworkAllow    []string          `json:"network_allow"`
	Files           map[string]string `json:"files,omitempty"`
	SessionModel    map[string]any    `json:"session_model,omitempty"`
	ThoughtLevel    string            `json:"thought_level,omitempty"`
}

func HarnessCatalog() []HarnessInfo {
	return agent.HarnessCatalog()
}
func knownHarness(id string) bool {
	for _, harness := range HarnessCatalog() {
		if harness.ID == id {
			return true
		}
	}
	return false
}
func harnessProtocol(id string) string {
	for _, harness := range HarnessCatalog() {
		if harness.ID == id {
			return harness.Protocol
		}
	}
	return ""
}

type Host struct {
	command        *exec.Cmd
	input          io.WriteCloser
	mu             sync.Mutex
	session        Session
	protocol       string
	remote         string
	sequence       int
	ready          bool
	cleanup        func()
	server         *Server
	terminals      map[string]*remoteTerminal
	token          string
	mcpURL         string
	done           chan struct{}
	secrets        []string
	profile        HarnessConfig
	key            agentservice.RuntimeKey
	turn           string
	unloaded       bool
	generation     string
	trajectoryTurn string
	promptID       string
	itemSequence   uint64
	itemIDs        map[string]int64
	streamKind     string
	streamItem     string
	approvals      map[string]nativeApproval
	lastActive     time.Time
	started        time.Time
}

type remoteTerminal struct {
	done   chan struct{}
	cancel context.CancelFunc
	result ToolResult
}

func (server *Server) startHost(connection *peer, session Session) (any, error) {
	service, err := server.service(session.Owner, session.Workspace)
	if err != nil {
		return nil, err
	}
	serviceLock := server.workspaceLock("services/" + service.Scope.Key())
	serviceLock.Lock()
	defer serviceLock.Unlock()
	if _, err := server.authorize(connection, session.Workspace); err != nil {
		return nil, err
	}
	session, err = server.Store.LoadSession(context.Background(), service.Scope, session.ID)
	if err != nil {
		return nil, err
	}
	if session.State == "archived" {
		return nil, errors.New("unarchive session before starting")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.closing {
		return nil, errors.New("server is shutting down")
	}
	if _, exists := server.hosts[session.ID]; exists {
		return nil, errors.New("session already running")
	}
	if _, err := server.Store.Attach(session, 0, ""); err != nil {
		return nil, err
	}
	state := server.Store.Snapshot()
	owner, exists := state.Users[session.Owner]
	if !exists || !canAccess(owner, state.Workspaces[session.Workspace]) {
		return nil, errors.New("session owner's workspace access revoked")
	}
	config, exists := server.Config.Harnesses[session.Harness]
	if !exists || len(config.Command) == 0 {
		return nil, errors.New("harness launch profile not configured")
	}
	if !config.RemoteToolsOnly {
		return nil, errors.New("harness native tools must be disabled or explicitly routed remotely; profile is not certified")
	}
	home := filepath.Join(server.Store.SessionPath(session.Workspace, session.ID), "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	work := server.Store.WorkPath(session.Workspace)
	token := randomToken()
	mcpURL := server.Config.MCPURL
	if mcpURL == "" {
		scheme := "https"
		if server.Config.InsecureLoopback {
			scheme = "http"
		}
		mcpURL = scheme + "://" + server.Config.Listen + "/mcp/"
	}
	render := strings.NewReplacer("{home}", home, "{workspace}", work, "{mcp_url}", mcpURL, "{mcp_token}", token)
	if !server.Config.InsecureLoopback && len(config.Files) > 0 {
		return nil, errors.New("provider files must be configured per user and workspace")
	}
	for name, content := range config.Files {
		if err := privateConfig(home, name, []byte(render.Replace(content))); err != nil {
			return nil, err
		}
	}
	command := append([]string{}, config.Command...)
	if session.Harness == "claude" && session.NativeID != "" {
		resume, err := agentcmd.ClaudeResume(session.NativeID)
		if err != nil {
			return nil, err
		}
		command = append(command, resume...)
	}
	for index, value := range command {
		command[index] = render.Replace(value)
	}
	if !filepath.IsAbs(command[0]) {
		return nil, errors.New("harness executable must be an absolute pinned path")
	}
	readOnly := append([]string{}, config.ReadOnly...)
	for _, directory := range []string{"/usr", "/lib", "/lib64", "/etc/ssl", "/etc/ld.so.cache", "/dev/null", "/dev/urandom", work} {
		if _, err := os.Stat(directory); err == nil {
			readOnly = append(readOnly, directory)
		}
	}
	environment := []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=/tmp", "CODEX_HOME=" + home, "XDG_CONFIG_HOME=" + home, "XDG_CACHE_HOME=" + home, "FENBASE_SESSION_TOKEN=" + token, "FENBASE_WORKSPACE=" + work, "FENNEC_PURPOSE=isolated-v1"}
	for key, value := range config.Environment {
		if strings.HasPrefix(value, "env:") {
			return nil, errors.New("host environment credentials are not available to tenant harnesses")
		}
		if !server.Config.InsecureLoopback && providerEnvironment(key) {
			return nil, errors.New("provider credentials must be configured per user and workspace")
		}
		if key == "HOME" || key == "FENBASE_SESSION_TOKEN" || key == "FENBASE_WORKSPACE" {
			return nil, errors.New("reserved harness environment")
		}
		environment = append(environment, key+"="+render.Replace(value))
	}
	profile, err := service.Profile(session.Harness)
	if err != nil {
		return nil, err
	}
	provenance, err := runtimeProvenance(service, session, profile, config, connection.epoch)
	if err != nil {
		return nil, err
	}
	var prepared agentservice.Prepared
	if profile.Revision > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		prepared, err = service.Prepare(ctx, session.Harness, home, environment)
		cancel()
		if err != nil {
			return nil, err
		}
		environment = prepared.Environment
		for name, data := range prepared.Configuration.Files {
			if err := privateConfig(home, name, data); err != nil {
				return nil, err
			}
		}
		if prepared.Configuration.SessionModel != nil {
			config.SessionModel = prepared.Configuration.SessionModel
		}
	}
	command, err = wireHarnessToolsEnvironment(session.Harness, home, mcpURL, token, command, environment)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(mcpURL)
	if err != nil {
		return nil, err
	}
	port := endpoint.Port()
	if port == "" {
		port = "443"
		if endpoint.Scheme == "http" {
			port = "80"
		}
	}
	network := append(append([]string{}, config.NetworkAllow...), net.JoinHostPort(endpoint.Hostname(), port))
	if profile.Mode == "magpie" {
		gateway, err := url.Parse(profile.Gateway)
		if err != nil {
			return nil, errors.New("invalid gateway")
		}
		gatewayPort := gateway.Port()
		if gatewayPort == "" {
			gatewayPort = "443"
			if gateway.Scheme == "http" {
				gatewayPort = "80"
			}
		}
		network = append(network, net.JoinHostPort(gateway.Hostname(), gatewayPort))
	}
	var sidecar []string
	if session.Harness == "opencode" {
		readOnly = append(readOnly, command[0])
		sidecar = []string{command[0], "serve", "--hostname", "127.0.0.1", "--port", "29999"}
		executable, _ := os.Executable()
		command = []string{executable, "_opencode"}
		environment = append(environment, "OPENCODE_PASSWORD="+token, "OPENCODE_SERVER_PASSWORD="+token)
	}
	process, cleanup, err := sandboxCommand(sandboxProfile{Command: command, Directory: work, ReadOnly: readOnly, Writable: []string{home}, Environment: environment, NetworkAllow: network, Sidecar: sidecar, SidecarReady: "127.0.0.1:29999"})
	if err != nil {
		return nil, err
	}
	input, err := process.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	output, err := process.StdoutPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stderr, err := process.StderrPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	host := &Host{command: process, input: input, session: session, protocol: harnessProtocol(session.Harness), cleanup: cleanup, server: server, terminals: map[string]*remoteTerminal{}, token: token, mcpURL: mcpURL, done: make(chan struct{}), lastActive: time.Now().UTC(), started: time.Now().UTC()}
	host.generation = randomToken()
	host.profile = config
	host.key = provenance.Key
	host.secrets = append([]string{token}, prepared.Secrets...)
	for _, entry := range environment {
		key, value, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if len(value) >= 8 && (strings.Contains(key, "TOKEN") || strings.Contains(key, "PASSWORD") || strings.Contains(key, "API_KEY") || strings.Contains(key, "SECRET")) {
			host.secrets = append(host.secrets, value)
		}
	}
	if _, err = server.authorize(connection, session.Workspace); err != nil {
		cleanup()
		return nil, err
	}
	if err = server.recordRuntime(service, session, provenance); err != nil {
		cleanup()
		return nil, err
	}
	if err = process.Start(); err != nil {
		cleanup()
		return nil, err
	}
	server.hosts[session.ID] = host
	server.hostWG.Add(1)
	server.tokens[token] = session.ID
	credentialContext, cancelCredentials := context.WithCancel(context.Background())
	approvalDone := make(chan struct{})
	go func() { defer close(approvalDone); host.watchApprovalDeadlines(credentialContext) }()
	credentialDone := make(chan struct{})
	go func() {
		defer close(credentialDone)
		if profile.Revision == 0 || profile.Mode != "native" {
			return
		}
		err := agentservice.WatchRuntimeCredentials(credentialContext, home, func(secrets []string) error {
			host.mu.Lock()
			host.secrets = append(host.secrets, secrets...)
			host.mu.Unlock()
			serviceLock.Lock()
			defer serviceLock.Unlock()
			return service.Collect(credentialContext, prepared, home)
		})
		if err != nil && credentialContext.Err() == nil {
			server.Store.AppendEvent(session, "provider.sync.deferred", map[string]string{"message": "live credential synchronization deferred"})
		}
	}()
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); host.read(output, false) }()
	go func() { defer readers.Done(); host.read(stderr, true) }()
	go func() {
		defer server.hostWG.Done()
		defer close(host.done)
		readers.Wait()
		err := process.Wait()
		cleanup()
		cancelCredentials()
		<-credentialDone
		<-approvalDone
		host.finishRuntime()
		if profile.Revision > 0 {
			serviceLock.Lock()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			collectErr := service.Collect(ctx, prepared, home)
			cancel()
			serviceLock.Unlock()
			if collectErr != nil {
				server.Store.AppendEvent(session, "provider.sync.deferred", map[string]string{"message": "credential refresh synchronization deferred"})
			}
		}
		state := "stopped"
		host.mu.Lock()
		unloaded := host.unloaded
		host.mu.Unlock()
		if err != nil && !unloaded {
			state = "failed"
		}
		server.Store.AppendEvent(session, "host.exit", map[string]any{"state": state})
		server.Store.Update(func(next *State) error {
			item, exists := next.Sessions[session.ID]
			if !exists {
				return nil
			}
			item.State = state
			next.Sessions[item.ID] = item
			return nil
		})
		server.mu.Lock()
		delete(server.hosts, session.ID)
		delete(server.tokens, token)
		delete(server.controllers, session.ID)
		server.mu.Unlock()
	}()
	if err = host.initialize(); err != nil {
		host.Stop()
		return nil, err
	}
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		select {
		case <-host.done:
			return
		case <-timer.C:
			host.mu.Lock()
			ready := host.ready
			host.mu.Unlock()
			if !ready {
				server.Store.AppendEvent(session, "session.error", map[string]string{"message": "harness initialization timed out"})
				host.Stop()
			}
		}
	}()
	return map[string]any{"state": "starting", "pid": process.Process.Pid}, nil
}

func (host *Host) write(value any) error {
	host.mu.Lock()
	defer host.mu.Unlock()
	return host.writeLocked(value)
}

func (host *Host) writeLocked(value any) error {
	if err := host.authorized(); err != nil {
		return err
	}
	if writer, ok := host.input.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if err := writer.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return err
		}
	}
	return json.NewEncoder(host.input).Encode(value)
}
func (host *Host) initialize() error {
	switch host.protocol {
	case "codex":
		return host.write(map[string]any{"id": "init", "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "fenbase", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}})
	case "acp":
		return host.write(map[string]any{"jsonrpc": "2.0", "id": "init", "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": true, "writeTextFile": true}, "terminal": true}}})
	case "claude":
		return host.write(map[string]any{"type": "control_request", "request_id": "init", "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}}})
	case "pi":
		return host.write(map[string]string{"type": "get_state", "id": "init"})
	case "zcode":
		work := host.server.Store.WorkPath(host.session.Workspace)
		params := map[string]any{"workspace": map[string]string{"workspacePath": work, "workspaceKey": work}, "titleGenerationEnabled": false, "mcpServers": host.mcpServers(), "toolAllowlist": []string{"mcp__fenbase__remote_exec", "mcp__fenbase__workspace_read", "mcp__fenbase__workspace_write", "mcp__fenbase__thread_report", "mcp__fenbase__thread_ask"}}
		config := host.profile
		if config.SessionModel != nil {
			params["model"] = config.SessionModel
		}
		if config.ThoughtLevel != "" {
			params["thoughtLevel"] = config.ThoughtLevel
		}
		method, params := agentcmd.SessionRequest("zcode", host.session.NativeID, params)
		return host.write(map[string]any{"id": "new", "method": method, "params": params})
	default:
		return errors.New("installed protocol needs a verified adapter; central execution remains denied")
	}
}

func (host *Host) read(reader io.Reader, stderr bool) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		host.touchActivity()
		line := scanner.Text()
		line = host.redact(line)
		kind := "harness.output"
		if stderr {
			kind = "harness.stderr"
		}
		if _, err := host.server.Store.AppendEvent(host.session, kind, map[string]string{"line": line}); err != nil {
			host.Stop()
			return
		}
		if stderr {
			continue
		}
		var message map[string]any
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			continue
		}
		if err := host.recordTrajectory(line, message); err != nil {
			host.Stop()
			return
		}
		host.observeTurn(message)
		if (message["id"] == "init" || message["id"] == "new") && message["error"] != nil {
			detail := string(payload(message["error"]))
			detail = host.redact(detail)
			host.server.Store.AppendEvent(host.session, "session.error", map[string]string{"message": detail})
			host.server.Store.Update(func(state *State) error {
				session := state.Sessions[host.session.ID]
				session.Error = detail
				session.State = "failed"
				state.Sessions[session.ID] = session
				return nil
			})
			host.Stop()
			return
		}
		if message["id"] == "init" && message["error"] == nil {
			switch host.protocol {
			case "codex":
				host.write(map[string]string{"method": "initialized"})
				params := map[string]any{"cwd": host.server.Store.WorkPath(host.session.Workspace), "approvalPolicy": "never", "sandbox": "read-only"}
				method, params := agentcmd.SessionRequest("codex", host.session.NativeID, params)
				host.write(map[string]any{"id": "new", "method": method, "params": params})
			case "acp":
				params := map[string]any{"cwd": host.server.Store.WorkPath(host.session.Workspace), "mcpServers": host.mcpServers()}
				method, params := agentcmd.SessionRequest("acp", host.session.NativeID, params)
				host.write(map[string]any{"jsonrpc": "2.0", "id": "new", "method": method, "params": params})
			case "pi":
				host.markReady("")
			}
		}
		if message["id"] == "new" && message["error"] == nil {
			result, _ := message["result"].(map[string]any)
			remote, _ := result["sessionId"].(string)
			if thread, ok := result["thread"].(map[string]any); ok {
				remote, _ = thread["id"].(string)
			}
			if session, ok := result["session"].(map[string]any); ok {
				remote, _ = session["id"].(string)
				if remote == "" {
					remote, _ = session["sessionId"].(string)
				}
			}
			if remote == "" {
				remote = host.session.NativeID
			}
			if remote != "" {
				host.markReady(remote)
			}
			if remote != "" && host.protocol == "zcode" {
				host.write(map[string]any{"id": "subscribe", "method": "session/subscribe", "params": map[string]any{"sessionId": remote, "deliveryKind": "desktop-continuous"}})
			}
		}
		if host.protocol == "claude" && message["type"] == "control_response" {
			host.markReady(host.session.NativeID)
		}
		if host.protocol == "claude" && message["type"] == "system" && message["subtype"] == "init" {
			if native, ok := message["session_id"].(string); ok && agentcmd.ConversationID(native) {
				host.markReady(native)
			}
		}
		if method, ok := message["method"].(string); ok && message["id"] != nil {
			if approvalMethod(method) {
				if err := host.queueApproval(message["id"], method, message["params"]); err != nil {
					host.Stop()
					return
				}
			} else {
				go host.clientRequest(message["id"], method, message["params"])
			}
		}
	}
	if scanner.Err() != nil {
		host.server.Store.AppendEvent(host.session, "session.error", map[string]string{"message": "native output exceeded limit or could not be read"})
		host.Stop()
	}
}

func (host *Host) markReady(native string) {
	host.mu.Lock()
	host.remote = native
	host.ready = true
	host.mu.Unlock()
	host.server.Store.Update(func(state *State) error {
		session := state.Sessions[host.session.ID]
		session.State = "running"
		session.Error = ""
		if native != "" {
			session.NativeID = native
		}
		state.Sessions[session.ID] = session
		return nil
	})
	host.server.Store.AppendEvent(host.session, "session.ready", map[string]string{"native_id": native})
}

func (host *Host) mcpServers() []any {
	return []any{map[string]any{"name": "fenbase", "type": "http", "url": host.mcpURL, "headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + host.token}}}}
}

func (host *Host) Input(text string) error {
	if err := host.authorized(); err != nil {
		return err
	}
	host.mu.Lock()
	ready, remote := host.ready, host.remote
	if !ready || host.trajectoryTurn != "" {
		host.mu.Unlock()
		return errors.New("harness is not ready or a turn is already active")
	}
	host.sequence++
	id := randomToken()
	if err := host.beginTurnLocked(host.redactInput(text), id); err != nil {
		host.mu.Unlock()
		return err
	}
	if host.session.Harness == "opencode" {
		host.turn = id
	}
	host.mu.Unlock()
	switch host.protocol {
	case "codex":
		return host.write(map[string]any{"id": id, "method": "turn/start", "params": map[string]any{"threadId": remote, "input": []any{map[string]string{"type": "text", "text": text}}}})
	case "acp":
		return host.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/prompt", "params": map[string]any{"sessionId": remote, "prompt": []any{map[string]string{"type": "text", "text": text}}}})
	case "claude":
		return host.write(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": text}})
	case "pi":
		return host.write(map[string]string{"type": "prompt", "message": text, "id": id})
	case "zcode":
		return host.write(map[string]any{"id": id, "method": "session/send", "params": map[string]any{"sessionId": remote, "content": text}})
	}
	return errors.New("unsupported prompt protocol")
}

func (host *Host) Stop() {
	if host.server != nil {
		host.server.cancelExecutions(host.session.ID, "")
	}
	host.mu.Lock()
	for _, terminal := range host.terminals {
		terminal.cancel()
	}
	host.mu.Unlock()
	if host.command.Process != nil {
		syscall.Kill(-host.command.Process.Pid, syscall.SIGKILL)
	}
}

func (host *Host) clientRequest(id any, method string, raw any) {
	if err := host.authorized(); err != nil {
		host.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": "session authority revoked"}})
		return
	}
	params, _ := raw.(map[string]any)
	name, _ := params["path"].(string)
	work := host.server.Store.WorkPath(host.session.Workspace)
	if filepath.IsAbs(name) {
		name, _ = filepath.Rel(work, name)
	}
	var result any
	var err error
	lock := host.server.workspaceLock(host.session.Workspace)
	switch method {
	case "session/requestRuntimePreferences":
		result = map[string]any{"nativeSearchEnhancementsEnabled": false, "toolSearchMode": "off", "memoryEnabled": false, "agentAlwaysBackgroundEnabled": false}
	case "terminal/create":
		command, _ := params["command"].(string)
		arguments := []string{command}
		if values, ok := params["args"].([]any); ok {
			for _, value := range values {
				if text, ok := value.(string); ok {
					arguments = append(arguments, text)
				} else {
					err = errors.New("invalid terminal argv")
				}
			}
		}
		if command == "" {
			err = errors.New("missing remote command")
		}
		if cwd, _ := params["cwd"].(string); cwd != "" && cwd != work {
			err = errors.New("remote terminal cwd must be workspace root")
		}
		if values, ok := params["env"].([]any); ok && len(values) > 0 {
			err = errors.New("remote environment overrides are not supported")
		}
		if err == nil {
			id := randomToken()
			ctx, cancel := context.WithCancel(context.Background())
			terminal := &remoteTerminal{done: make(chan struct{}), cancel: cancel}
			host.mu.Lock()
			host.terminals[id] = terminal
			host.mu.Unlock()
			go func() {
				defer close(terminal.done)
				defer cancel()
				owner := host.server.Store.Snapshot().Users[host.session.Owner]
				var failure error
				terminal.result, failure = host.server.execute(ctx, &peer{user: owner, epoch: host.key.PrincipalEpoch}, host.session, arguments)
				if failure != nil {
					terminal.result.Error = failure.Error()
				}
			}()
			result = map[string]string{"terminalId": id}
		}
	case "terminal/output", "terminal/wait_for_exit", "terminal/release", "terminal/kill":
		id, _ := params["terminalId"].(string)
		host.mu.Lock()
		terminal := host.terminals[id]
		host.mu.Unlock()
		if terminal == nil {
			err = errors.New("unknown terminal")
			break
		}
		switch method {
		case "terminal/kill", "terminal/release":
			terminal.cancel()
			if method == "terminal/release" {
				host.mu.Lock()
				delete(host.terminals, id)
				host.mu.Unlock()
			}
			result = map[string]any{}
		case "terminal/wait_for_exit":
			<-terminal.done
			if terminal.result.Error != "" {
				err = errors.New(terminal.result.Error)
			} else {
				result = map[string]int{"exitCode": terminal.result.Exit}
			}
		case "terminal/output":
			result = map[string]any{"output": "", "truncated": false}
			select {
			case <-terminal.done:
				if terminal.result.Error != "" {
					err = errors.New(terminal.result.Error)
				} else {
					result = map[string]any{"output": terminal.result.Output, "truncated": false, "exitStatus": map[string]int{"exitCode": terminal.result.Exit}}
				}
			default:
			}
		}
	case "fs/read_text_file":
		lock.Lock()
		var data []byte
		if err = host.authorized(); err == nil {
			data, err = readFile(work, name, 0, MaxFileBytes)
		}
		lock.Unlock()
		result = map[string]string{"content": string(data)}
	case "fs/write_text_file":
		content, _ := params["content"].(string)
		lock.Lock()
		if err = host.authorized(); err != nil {
			lock.Unlock()
			break
		}
		var previous []byte
		previous, err = readFile(work, name, 0, MaxFileBytes)
		base := ""
		if err == nil {
			base = digest(previous)
		}
		workspace := host.server.Store.Snapshot().Workspaces[host.session.Workspace]
		if err == nil || os.IsNotExist(err) {
			err = writeFile(work, workspace.Quota, FileWrite{Path: name, Data: []byte(content), Base: base})
		}
		lock.Unlock()
		result = map[string]any{}
	default:
		err = errors.New("local tool execution denied; use the explicit Fenbase remote executor")
	}
	response := map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
	if host.protocol == "zcode" {
		delete(response, "jsonrpc")
	}
	if err != nil {
		delete(response, "result")
		response["error"] = map[string]any{"code": -32000, "message": err.Error()}
	}
	host.write(response)
}
