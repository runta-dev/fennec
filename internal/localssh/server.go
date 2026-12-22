// Package localssh implements a user-owned SSH exec connector with one-shot approval.
package localssh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fennec/internal/audit"
	"fennec/internal/guardian"
	"fennec/internal/sandbox"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	ssh "github.com/gliderlabs/ssh"
	crypto "golang.org/x/crypto/ssh"
)

// Bound the UTF-8 command bytes, leaving room under the SSH packet limit.
// stdin and file transfers are separate streams and do not share this limit.
const maxExecCommandBytes = 128 << 10

type Event struct {
	Kind        string `json:"kind,omitempty"`
	Type        string `json:"type"`
	ID          string `json:"id,omitempty"`
	Command     string `json:"command,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Address     string `json:"address,omitempty"`
	ExitCode    int    `json:"exit_code,omitempty"`
}
type Decision struct {
	Action   string `json:"action,omitempty"`
	ID       string `json:"id"`
	Allow    bool   `json:"allow"`
	NeverAsk bool   `json:"never_ask"`
}
type Broker struct {
	Policy func() sandbox.Policy
	// Reviewer runs Codex auto-review for "Approve for me".
	Reviewer   *guardian.Reviewer
	breaker    map[string]*breakerState
	Audit      *audit.Store
	mu         sync.Mutex
	pending    map[string]chan Decision
	writeMu    sync.Mutex
	output     io.Writer
	directory  string
	generation uint64
	revoked    bool
	closed     bool
	active     map[string]context.CancelFunc
	done       chan struct{}
	closeOnce  sync.Once
	// Preapproved reports capabilities the user already approved elsewhere, such
	// as moving ChatGPT to the cloud computer, which covers ChatGPT's own desktop
	// tools and continuing its Mac conversations.
	Preapproved func(capability string) bool
	// grants remembers capabilities approved once for this daemon run, keyed by
	// device fingerprint and capability.
	grants map[string]bool
	// Drain coordinates graceful shutdown of in-flight commands and transfers
	// during a planned daemon upgrade restart (FEN-863).
	Drain *RelayDrain
	// Credentials and CredentialHelper supply git/gh credentials to approved
	// escalations (credentials.go). Nil and "" mean the user's git and gh and
	// this executable.
	Credentials      CredentialSource
	CredentialHelper string
}

func NewBroker(directory string, output io.Writer) *Broker {
	return &Broker{pending: map[string]chan Decision{}, directory: directory, output: output, active: map[string]context.CancelFunc{}, done: make(chan struct{})}
}

func (b *Broker) effectivePolicy() sandbox.Policy {
	if b != nil && b.Policy != nil {
		return b.Policy()
	}
	return sandbox.Policy{Mode: sandbox.ModeFull, Network: true}
}

func (b *Broker) recordAudit(e audit.Entry) {
	if b != nil && b.Audit != nil {
		_ = b.Audit.Record(e)
	}
}

func (b *Broker) emit(e Event) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	json.NewEncoder(b.output).Encode(e)
}
func (b *Broker) approve(ctx context.Context, command, fingerprint string) bool {
	return b.authorize(ctx, approvalRequest{Display: command, Fingerprint: fingerprint, Action: guardian.Action{Kind: "exec", Command: command}}).Allowed
}
func (b *Broker) approveKind(ctx context.Context, command, fingerprint, kind string) bool {
	action := guardian.Action{Kind: "exec", Command: command}
	if kind == "hook" {
		action = guardian.Action{Kind: "permissions", Command: command, Justification: command}
	}
	return b.authorize(ctx, approvalRequest{Display: command, Kind: kind, Fingerprint: fingerprint, Action: action}).Allowed
}

// approveWithDecision asks the user. Reviewer routing happens in authorize.
func (b *Broker) approveWithDecision(ctx context.Context, command, fingerprint, kind, reason string) (bool, string) {
	if ctx.Err() != nil {
		return false, "user_denied"
	}
	select {
	case <-b.done:
		return false, "user_denied"
	default:
	}
	b.mu.Lock()
	generation := b.generation
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return false, "user_denied"
	}
	policy := b.effectivePolicy()
	home, _ := os.UserHomeDir()
	if policy.Approval == "never" {
		return true, "auto_sandbox"
	}
	_ = home
	if b.trusted(fingerprint) {
		return true, "auto_sandbox"
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return false, "user_denied"
	}
	id := hex.EncodeToString(raw)
	ch := make(chan Decision, 1)
	b.mu.Lock()
	if len(b.pending) >= 16 || b.closed || generation != b.generation {
		b.mu.Unlock()
		return false, "user_denied"
	}
	b.pending[id] = ch
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.pending, id); b.mu.Unlock(); b.emit(Event{Type: "dismiss", ID: id}) }()
	b.emit(Event{Type: "approval", ID: id, Command: command, Fingerprint: fingerprint, Kind: kind, Reason: reason})
	select {
	case decision := <-ch:
		b.mu.Lock()
		defer b.mu.Unlock()
		if generation != b.generation || ctx.Err() != nil {
			return false, "user_denied"
		}
		if decision.Allow && decision.NeverAsk {
			if err := b.rememberLocked(fingerprint); err != nil {
				return false, "user_denied"
			}
		}
		if decision.Allow {
			return true, "user_approved"
		}
		return false, "user_denied"
	case <-ctx.Done():
		return false, "user_denied"
	case <-b.done:
		return false, "user_denied"
	}
}
func (b *Broker) decide(d Decision) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch := b.pending[d.ID]; ch != nil {
		select {
		case ch <- d:
		default:
		}
	}
}

func RunWithApproval(ctx context.Context, directory string, input io.Reader, output io.Writer, requireApproval bool, shared ...*Broker) error {
	broker := NewBroker(directory, output)
	if len(shared) > 0 && shared[0] != nil {
		broker = shared[0]
	}
	defer broker.shutdown()
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return err
	}
	keyPath := filepath.Join(directory, "host_key")
	key, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		_, private, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		block, e := crypto.MarshalPrivateKey(private, "Fennec local connector")
		if e != nil {
			return e
		}
		key = pem.EncodeToMemory(block)
		if e = os.WriteFile(keyPath, key, 0600); e != nil {
			return e
		}
	} else if err != nil {
		return err
	}
	signer, err := crypto.ParsePrivateKey(key)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	paired := func(key ssh.PublicKey) bool { return authorizedKey(filepath.Join(directory, "authorized_keys"), key) }
	// Shutdown waits for handlers so their commands' process groups are
	// killed before the connector exits; otherwise they outlive it.
	var handlers activeHandlers
	server := &ssh.Server{PublicKeyHandler: func(_ ssh.Context, key ssh.PublicKey) bool { return paired(key) }, Handler: func(session ssh.Session) {
		if !handlers.enter() {
			session.Exit(126)
			return
		}
		defer handlers.leave()
		operation, cancelOperation := context.WithCancel(session.Context())
		defer cancelOperation()
		watchPairing(operation, cancelOperation, func() bool { return paired(session.PublicKey()) }, time.Second)
		stop := context.AfterFunc(ctx, cancelOperation)
		defer stop()
		if !paired(session.PublicKey()) {
			session.Exit(126)
			return
		}
		command := session.RawCommand()
		if session.Subsystem() == "" && HealthReply(command, session) {
			session.Exit(0)
			return
		}
		var requestError string
		switch {
		case session.Subsystem() != "":
			requestError = "Fennec: SSH subsystems are not supported by the exec connector.\n"
		case command == "":
			requestError = "Fennec: an explicit command is required; interactive shells are not supported.\n"
		case len(command) > maxExecCommandBytes:
			requestError = "Fennec: command exceeds 128 KiB (131072 bytes); send the script through stdin or upload it as a file.\n"
		}
		if requestError != "" {
			io.WriteString(session.Stderr(), requestError)
			session.Exit(126)
			return
		}
		// Persistent ChatGPT desktop MCP stdio servers live for hours and do
		// not self-exit on drain; ChatGPT's in-flight requests are drained by
		// chatgptBridge.drain before server cancellation (FEN-1107).
		if serveDesktopMCP(operation, session, broker, command, crypto.FingerprintSHA256(session.PublicKey()), requireApproval) {
			return
		}
		broker.Drain.BeginCommand()
		defer broker.Drain.EndCommand()
		if serveCodexRollout(operation, session, broker, command, crypto.FingerprintSHA256(session.PublicKey()), requireApproval) {
			return
		}
		policy := broker.effectivePolicy()
		decisionType := "auto_sandbox"
		fingerprint := crypto.FingerprintSHA256(session.PublicKey())
		home, _ := os.UserHomeDir()
		// Codex parity: ordinary commands run in the workspace sandbox without
		// review; an explicit escalation request or a dangerous command is
		// reviewed; Full access never asks and refuses only catastrophic deletions
		// (root, home, system directories, unresolved targets).
		inner, reason, escalated := sandbox.ParseEscalation(command)
		full := policy.Approval == "never"
		onRequest := policy.Approval == sandbox.PresetAsk || policy.Approval == sandbox.PresetAuto
		dangerous := sandbox.IsDangerousCommand(inner)
		runPolicy := policy
		rationale := ""
		grant := GrantKey(fingerprint, inner)
		grantKeys := GrantKeys(fingerprint, inner)
		refuse := func(decision, message, detail string) {
			entry := audit.Entry{
				Kind:           "exec",
				Command:        inner,
				Reason:         reason,
				SandboxMode:    sandbox.NormalizeMode(policy.Mode),
				NetworkAllowed: policy.Network,
				Decision:       decision,
				Blocked:        true,
				ExitCode:       126,
				Detail:         detail,
			}
			if Grantable(decision) {
				entry.Grant = grant
				entry.GrantKeys = grantKeys
			}
			broker.recordAudit(entry)
			io.WriteString(session.Stderr(), message)
			session.Exit(126)
		}
		if requireApproval {
			switch {
			case full && sandbox.IsCatastrophicDeletion(inner, home):
				refuse(decisionForbidden, "Fennec: this command was rejected by policy: it would delete the filesystem root, the home directory, a system directory, or an unresolved target. Name the exact path to delete.\n", "Catastrophic deletion forbidden in Full access")
				return
			case !full && (escalated || dangerous || !sandbox.Available() || !onRequest):
				approval, cancelApproval := context.WithTimeout(operation, 2*time.Minute)
				defer cancelApproval()
				if policy.Approval != sandbox.PresetAuto || broker.Reviewer == nil {
					io.WriteString(session.Stderr(), "Fennec: waiting for approval on your computer.\n")
				}
				outcome := broker.authorize(approval, approvalRequest{Display: inner, Fingerprint: fingerprint, Action: guardian.Action{Kind: "exec", Command: inner, Cwd: home, Justification: reason}})
				decisionType = outcome.Decision
				rationale = outcome.Rationale
				if !outcome.Allowed {
					message := "Fennec: denied, disconnected or expired.\n"
					if outcome.Message != "" {
						message = "Fennec: " + strings.ReplaceAll(strings.TrimRight(outcome.Message, "\n"), "\n", "\nFennec: ") + "\n"
					}
					detail := "Denied or expired during approval prompt"
					if outcome.Rationale != "" {
						detail = outcome.Rationale
					}
					refuse(outcome.Decision, message, detail)
					return
				}
				if escalated {
					runPolicy = sandbox.ForApprovedEscalation(policy)
				}
			}
		}
		command = inner
		// Approval never overrides pairing revoked while the prompt was open.
		if !paired(session.PublicKey()) {
			session.Exit(126)
			return
		}
		started := time.Now()
		// Commands from `fennec-server run` get a longer cap than ordinary commands; both are
		// killed as soon as the caller disconnects or signals (FEN-1225).
		limit := relayExecLimitFor(command)
		runCtx, cancelRun := context.WithTimeout(operation, limit)
		defer cancelRun()
		cmd, effectiveMode := sandbox.Command(runCtx, runPolicy, home, "", command)
		// The cloud computer runs this command on the Mac: a selected agent it
		// starts runs here, not back on the cloud computer (launcher.RelayEnv).
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, relayEnv+"=1")
		// An approved escalation cannot read the login Keychain; supply git
		// and gh credentials from outside the sandbox for this command only.
		var credentials *credentialRelay
		if runPolicy.Mode == sandbox.ModeEscalated && effectiveMode == sandbox.ModeEscalated {
			helper := broker.CredentialHelper
			if helper == "" {
				helper, _ = credentialHelperPath()
			}
			credentials = startCredentialRelay(runCtx, command, helper, cmd.Env, broker.Credentials)
			cmd.Env = append(cmd.Env, credentials.Env()...)
		}
		var stderrPreview boundedCapture
		cmd.Stdout = session
		cmd.Stderr = io.MultiWriter(session.Stderr(), &stderrPreview)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return nil
			}
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		cmd.WaitDelay = time.Second
		signals := make(chan ssh.Signal, 1)
		session.Signals(signals)
		go func() {
			select {
			case <-signals:
				cancelRun()
			case <-runCtx.Done():
			}
		}()
		code := 0
		runErr := runWithSessionStdin(cmd, session)
		credentials.Close()
		logRelayExec(command, started, code, runErr, operation.Err() != nil, runCtx.Err())
		if e := runErr; e != nil {
			code = 1
			var exit *exec.ExitError
			if errors.As(e, &exit) {
				code = exit.ExitCode()
			}
			if code < 0 {
				code = 130
			}
		}
		if runErr != nil && operation.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			io.WriteString(session.Stderr(), relayTimeoutNotice(limit))
		}
		errSnippet := stderrPreview.String()
		blocked := false
		if sandbox.DetectSandboxViolation(effectiveMode, code, errSnippet) {
			decisionType = "sandbox_blocked"
			blocked = true
		}
		// Codex returns a sandbox denial to the agent, which may re-request the
		// command with escalation; tell the agent how over this transport.
		if !escalated && !full && effectiveMode == sandbox.ModeWorkspace && sandbox.IsLikelySandboxDenied(code, errSnippet) {
			io.WriteString(session.Stderr(), sandbox.EscalationHint(command))
		}
		detail := errSnippet
		if rationale != "" {
			detail = strings.TrimSpace(rationale + "\n" + errSnippet)
		}
		if supplied := credentials.Summary(); supplied != "" {
			detail = strings.TrimSpace(supplied + "\n" + detail)
		}
		broker.recordAudit(audit.Entry{
			Kind:           "exec",
			Command:        command,
			Reason:         reason,
			Workdir:        cmd.Dir,
			SandboxMode:    effectiveMode,
			NetworkAllowed: runPolicy.Network || effectiveMode == sandbox.ModeFull,
			Decision:       decisionType,
			Blocked:        blocked,
			ExitCode:       code,
			DurationMS:     time.Since(started).Milliseconds(),
			Detail:         detail,
		})
		session.Exit(code)
	}}
	server.ChannelHandlers = map[string]ssh.ChannelHandler{
		"session":      ssh.DefaultSessionHandler,
		"direct-tcpip": directForward(ctx, paired, broker, requireApproval),
	}
	sftp := fileTransfer(ctx, paired, broker, requireApproval)
	server.SubsystemHandlers = map[string]ssh.SubsystemHandler{"sftp": func(session ssh.Session) {
		if !handlers.enter() {
			session.Exit(126)
			return
		}
		defer handlers.leave()
		broker.Drain.BeginCommand()
		defer broker.Drain.EndCommand()
		sftp(session)
	}}
	reverse := reverseForward(ctx, paired, broker, requireApproval)
	health := connectionHealth(ctx, paired)
	server.RequestHandlers = map[string]ssh.RequestHandler{
		"tcpip-forward":          reverse,
		"cancel-tcpip-forward":   reverse,
		registerConnectionHealth: health,
		probeConnectionHealth:    health,
	}
	server.AddHostKey(signer)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 16384)
		for scanner.Scan() {
			var d Decision
			if json.Unmarshal(scanner.Bytes(), &d) == nil {
				if d.Action == "clear_trust" {
					if err := broker.clearTrust(); err != nil {
						broker.emit(Event{Type: "trust_clear_failed"})
					} else {
						broker.emit(Event{Type: "trust_cleared"})
					}
					continue
				}
				broker.decide(d)
			}
		}
		cancel()
	}()
	go func() {
		<-ctx.Done()
		_ = listener.Close()
		server.Close()
	}()
	if broker.Drain != nil {
		go func() {
			select {
			case <-broker.Drain.Channel():
				// Stop accepting new connections while keeping active SSH
				// sessions and child commands alive until Drain finishes.
				listener.Close()
			case <-ctx.Done():
			}
		}()
	}
	if ctx.Err() == nil {
		broker.emit(Event{Type: "listening", Address: listener.Addr().String(), Fingerprint: crypto.FingerprintSHA256(signer.PublicKey())})
		err = server.Serve(listener)
	}
	if broker.Drain != nil && broker.Drain.Draining() {
		select {
		case <-ctx.Done():
		case <-broker.Drain.Done():
		}
	}
	requested := ctx.Err() != nil || (broker.Drain != nil && broker.Drain.Draining())
	cancel()
	server.Close()
	handlers.wait(10 * time.Second)
	if requested {
		return nil
	}
	return fmt.Errorf("SSH service stopped: %w", err)
}

// activeHandlers counts running session handlers; once wait starts it
// refuses new ones, so wait cannot miss a late arrival.
type activeHandlers struct {
	mu      sync.Mutex
	closed  bool
	running sync.WaitGroup
}

func (a *activeHandlers) enter() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	a.running.Add(1)
	return true
}

func (a *activeHandlers) leave() { a.running.Done() }

func (a *activeHandlers) wait(limit time.Duration) {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	done := make(chan struct{})
	go func() { a.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// Re-read pairing on every exec, including requests on an existing connection.
func authorizedKey(path string, key ssh.PublicKey) bool {
	if key == nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return false
	}
	keys, ok := authorizedKeysOf(path, info)
	if !ok {
		return false
	}
	for _, pub := range keys {
		if ssh.KeysEqual(pub, key) {
			return true
		}
	}
	return false
}

type parsedAuthorizedKeys struct {
	size, mtime int64
	inode       uint64
	keys        []ssh.PublicKey
	ok          bool
}

var authorizedKeysCache sync.Map // path -> parsedAuthorizedKeys

// authorizedKeysOf parses path's keys (those without options) once per
// version of the file; every ssh command from the cloud authenticates
// (FEN-468: each re-read and re-parsed the file). ok is false for a file
// that doesn't parse, which then authorizes nothing, as before.
func authorizedKeysOf(path string, info os.FileInfo) ([]ssh.PublicKey, bool) {
	version := parsedAuthorizedKeys{size: info.Size(), mtime: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		version.inode = uint64(st.Ino)
	}
	if v, ok := authorizedKeysCache.Load(path); ok {
		c := v.(parsedAuthorizedKeys)
		if c.size == version.size && c.mtime == version.mtime && c.inode == version.inode {
			return c.keys, c.ok
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	// An earlier parse stopped at the first bad entry: keys before it still
	// matched. Keep that.
	version.ok = true
	for len(data) > 0 {
		pub, _, options, rest, err := crypto.ParseAuthorizedKey(data)
		if err != nil {
			break
		}
		if len(options) == 0 {
			version.keys = append(version.keys, pub)
		}
		data = rest
	}
	// A file changed within the clock's granularity could change again
	// without a new time: don't keep it yet.
	if time.Since(info.ModTime()) > time.Second {
		authorizedKeysCache.Store(path, version)
	}
	return version.keys, version.ok
}

func (b *Broker) trusted(fingerprint string) bool {
	if b.directory == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.revoked || b.closed {
		return false
	}
	data, err := os.ReadFile(filepath.Join(b.directory, "trusted_devices.json"))
	if err != nil {
		return false
	}
	var trusted map[string]bool
	if json.Unmarshal(data, &trusted) != nil {
		return false
	}
	return trusted[fingerprint]
}
func (b *Broker) remember(fingerprint string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rememberLocked(fingerprint)
}
func (b *Broker) rememberLocked(fingerprint string) error {
	if b.directory == "" {
		return fmt.Errorf("trust directory unavailable")
	}
	path := filepath.Join(b.directory, "trusted_devices.json")
	trusted := map[string]bool{}
	if data, err := os.ReadFile(path); err == nil && !b.revoked {
		if json.Unmarshal(data, &trusted) != nil {
			return fmt.Errorf("invalid trust store")
		}
	}
	trusted[fingerprint] = true
	data, _ := json.Marshal(trusted)
	file, err := os.CreateTemp(b.directory, "trust-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return err
	}
	b.revoked = false
	return nil
}

func (b *Broker) clearTrust() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.generation++
	b.revoked = true
	for _, decision := range b.pending {
		select {
		case decision <- Decision{}:
		default:
		}
	}
	for _, cancel := range b.active {
		cancel()
	}
	b.active = map[string]context.CancelFunc{}
	if b.directory == "" {
		return fmt.Errorf("trust directory unavailable")
	}
	if err := clearAllowList(b.directory); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(b.directory, "trusted_devices.json"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

type boundedCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *boundedCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	const limit = 1024
	if c.buf.Len() < limit {
		rem := limit - c.buf.Len()
		if len(p) > rem {
			_, _ = c.buf.Write(p[:rem])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *boundedCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// runWithSessionStdin copies SSH session stdin through a caller-owned pipe so
// cmd.Wait does not block in os/exec.awaitGoroutines on session.Read after the
// command exits when the client has not sent stdin EOF (FEN-1188).
func runWithSessionStdin(cmd *exec.Cmd, stdin io.Reader) error {
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = pipe.Close()
		return err
	}
	go func() {
		defer pipe.Close()
		_, _ = io.Copy(pipe, stdin)
	}()
	return cmd.Wait()
}
