package localssh

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fennec/internal/sandbox"
)

// Credentials for approved escalations (FEN-1185).
//
// On a Mac that keeps git and gh credentials in the login Keychain
// (git-credential-osxkeychain, gh's keyring), an approved escalation still
// cannot read ~/Library/Keychains: that Seatbelt deny is a locked invariant
// (cmd/verify-permissions). Instead the connector, which runs outside the
// sandbox, supplies credentials to that one command only:
//
//   - git: the command's credential helper list is replaced (command-scope
//     GIT_CONFIG_*) by `fen git-credential-relay`, which asks this connector
//     over a per-command Unix socket guarded by a random token. The connector
//     answers HTTPS `get` requests with the user's own `git credential fill`
//     run outside the sandbox. The socket closes when the command exits.
//   - gh: gh has no helper protocol, so GH_TOKEN carries the token from
//     `gh auth token` for github.com, in this command's environment only.
//
// Only commands that run git or gh and whose escalation was approved (by the
// user, by auto-review, or by an Activity Allow) get this. Unapproved or
// refused commands never reach it, and ordinary workspace commands keep no
// network, so they cannot reach a relay either.

const (
	credentialSocketEnv = "FENNEC_CREDENTIAL_SOCKET"
	credentialTokenEnv  = "FENNEC_CREDENTIAL_TOKEN"
	// GitCredentialRelayCommand is the private fen entrypoint git runs as its
	// credential helper inside an approved escalation.
	GitCredentialRelayCommand = "git-credential-relay"
	maxCredentialRequests     = 16
)

// CredentialSource resolves credentials outside the sandbox. Tests replace it.
type CredentialSource interface {
	// GitFill returns username and password for an HTTPS host, or ok=false.
	GitFill(ctx context.Context, host, path, username string) (user, password string, ok bool)
	// GHToken returns the gh token for github.com, or "".
	GHToken(ctx context.Context) string
}

// systemCredentials uses the user's own git and gh outside the sandbox, so
// whatever they configured (osxkeychain, gh keyring, a credential manager)
// answers, and never prompts.
type systemCredentials struct{}

func credentialEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == credentialSocketEnv || name == credentialTokenEnv,
			name == "GIT_ASKPASS" || name == "SSH_ASKPASS",
			strings.HasPrefix(name, "GIT_CONFIG_"):
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GH_PROMPT_DISABLED=1")
}

func (systemCredentials) GitFill(ctx context.Context, host, path, username string) (string, string, bool) {
	git, err := lookTool("git")
	if err != nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request := "protocol=https\nhost=" + host + "\n"
	if path != "" {
		request += "path=" + path + "\n"
	}
	if username != "" {
		request += "username=" + username + "\n"
	}
	cmd := exec.CommandContext(ctx, git, "credential", "fill")
	cmd.Env = credentialEnv()
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Stdin = strings.NewReader(request + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "", "", false
	}
	fields := parseCredential(strings.NewReader(string(out)))
	if fields["password"] == "" {
		return "", "", false
	}
	return fields["username"], fields["password"], true
}

func (systemCredentials) GHToken(ctx context.Context) string {
	gh, err := lookTool("gh")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, "auth", "token", "--hostname", "github.com")
	cmd.Env = credentialEnv()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	token := strings.TrimSpace(string(out))
	if strings.ContainsAny(token, " \n\r\t") {
		return ""
	}
	return token
}

// lookTool finds a tool on PATH, then where Homebrew installs it (a launchd
// daemon's PATH often lacks /opt/homebrew/bin).
func lookTool(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"} {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", exec.ErrNotFound
}

// parseCredential reads git credential key=value lines up to a blank line or EOF.
func parseCredential(r io.Reader) map[string]string {
	fields := map[string]string{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			fields[key] = value
		}
	}
	return fields
}

// credentialRelay serves one approved command.
type credentialRelay struct {
	dir      string
	listener net.Listener
	token    string
	env      []string
	source   CredentialSource
	ctx      context.Context
	mu       sync.Mutex
	served   map[string]bool
	requests int
	wg       sync.WaitGroup
}

// startCredentialRelay prepares credentials for an approved escalation that
// runs git or gh. It returns nil when the command runs neither. helper is the
// fen executable git runs as its credential helper; env is the command's
// current environment (GIT_CONFIG_COUNT entries already there are kept).
func startCredentialRelay(ctx context.Context, command, helper string, env []string, source CredentialSource) *credentialRelay {
	runsGit, runsGH := false, false
	for _, program := range sandbox.InvokedPrograms(command) {
		runsGit = runsGit || program == "git"
		runsGH = runsGH || program == "gh"
	}
	if !runsGit && !runsGH {
		return nil
	}
	if source == nil {
		source = systemCredentials{}
	}
	relay := &credentialRelay{source: source, ctx: ctx, served: map[string]bool{}}
	if runsGH && !hasEnv(env, "GH_TOKEN") && !hasEnv(env, "GITHUB_TOKEN") && !assignsEnv(command, "GH_TOKEN") && !assignsEnv(command, "GITHUB_TOKEN") {
		if token := source.GHToken(ctx); token != "" {
			relay.env = append(relay.env, "GH_TOKEN="+token)
			relay.served["gh github.com"] = true
		}
	}
	if runsGit && helper != "" {
		if err := relay.listen(); err != nil {
			fmt.Fprintf(os.Stderr, "fennec credentials: relay unavailable: %v\n", err)
		} else {
			count := 0
			if value, ok := lookupEnv(env, "GIT_CONFIG_COUNT"); ok {
				if n, err := strconv.Atoi(value); err == nil && n >= 0 {
					count = n
				}
			}
			// An empty credential.helper clears every helper configured
			// before it (system, global, repository): inside the sandbox the
			// Keychain helpers cannot work, so the relay is the only helper.
			relay.env = append(relay.env,
				credentialSocketEnv+"="+relay.listener.Addr().String(),
				credentialTokenEnv+"="+relay.token,
				fmt.Sprintf("GIT_CONFIG_KEY_%d=credential.helper", count),
				fmt.Sprintf("GIT_CONFIG_VALUE_%d=", count),
				fmt.Sprintf("GIT_CONFIG_KEY_%d=credential.helper", count+1),
				fmt.Sprintf("GIT_CONFIG_VALUE_%d=!%s %s", count+1, sandbox.ShellQuote(helper), GitCredentialRelayCommand),
				fmt.Sprintf("GIT_CONFIG_COUNT=%d", count+2),
			)
		}
	}
	if len(relay.env) == 0 {
		relay.Close()
		return nil
	}
	return relay
}

func (r *credentialRelay) listen() error {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	r.token = hex.EncodeToString(secret)
	dir, err := os.MkdirTemp("", "fennec-cred-")
	if err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		os.RemoveAll(dir)
		return err
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	r.dir, r.listener = dir, listener
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				r.serve(conn)
			}()
		}
	}()
	return nil
}

func (r *credentialRelay) serve(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(45 * time.Second))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSuffix(line, "\n")), []byte(r.token)) != 1 {
		return
	}
	fields := parseCredential(reader)
	host := fields["host"]
	if fields["protocol"] != "https" || !validCredentialHost(host) || strings.ContainsAny(fields["path"]+fields["username"], "\n\r\x00") {
		return
	}
	r.mu.Lock()
	r.requests++
	over := r.requests > maxCredentialRequests
	r.mu.Unlock()
	if over {
		return
	}
	user, password, ok := r.source.GitFill(r.ctx, host, fields["path"], fields["username"])
	if !ok || strings.ContainsAny(user+password, "\n\r\x00") {
		return
	}
	r.mu.Lock()
	r.served["git https://"+host] = true
	r.mu.Unlock()
	fmt.Fprintf(conn, "username=%s\npassword=%s\n", user, password)
}

func validCredentialHost(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	for _, c := range host {
		if !(c == '.' || c == '-' || c == ':' || c == '[' || c == ']' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// Env returns the variables to add to the approved command.
func (r *credentialRelay) Env() []string {
	if r == nil {
		return nil
	}
	return r.env
}

// Summary names what was supplied, for the private audit detail. It never
// contains a secret.
func (r *credentialRelay) Summary() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.served) == 0 {
		return ""
	}
	names := make([]string, 0, len(r.served))
	for name := range r.served {
		names = append(names, name)
	}
	sort.Strings(names)
	return "Fennec supplied credentials: " + strings.Join(names, ", ")
}

// Close stops the relay; later helper calls find no socket.
func (r *credentialRelay) Close() {
	if r == nil {
		return
	}
	if r.listener != nil {
		r.listener.Close()
	}
	r.wg.Wait()
	if r.dir != "" {
		os.RemoveAll(r.dir)
	}
}

func lookupEnv(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if key, value, ok := strings.Cut(env[i], "="); ok && key == name {
			return value, true
		}
	}
	return "", false
}

func hasEnv(env []string, name string) bool {
	value, ok := lookupEnv(env, name)
	return ok && value != ""
}

// assignsEnv reports whether the script itself sets name (NAME=... or export NAME=...).
func assignsEnv(command, name string) bool {
	return strings.Contains(command, name+"=")
}

// RunGitCredentialRelay is `fen git-credential-relay <operation>`: git's
// credential helper inside an approved escalation. Only `get` is answered;
// `store` and `erase` are accepted and ignored so nothing is written.
func RunGitCredentialRelay(args []string, stdin io.Reader, stdout io.Writer) error {
	request, _ := io.ReadAll(io.LimitReader(stdin, 64<<10))
	if len(args) != 1 || args[0] != "get" {
		return nil
	}
	socket, token := os.Getenv(credentialSocketEnv), os.Getenv(credentialTokenEnv)
	if socket == "" || token == "" {
		return nil
	}
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	body := strings.TrimRight(string(request), "\n")
	if _, err := io.WriteString(conn, token+"\n"+body+"\n\n"); err != nil {
		return nil
	}
	reply := parseCredential(conn)
	if reply["password"] == "" {
		return nil
	}
	if reply["username"] != "" {
		fmt.Fprintf(stdout, "username=%s\n", reply["username"])
	}
	_, err = fmt.Fprintf(stdout, "password=%s\n", reply["password"])
	return err
}

var errNoHelper = errors.New("no credential helper executable")

// credentialHelperPath is the fen executable git runs as its helper.
func credentialHelperPath() (string, error) {
	self, err := os.Executable()
	if err != nil || self == "" {
		return "", errNoHelper
	}
	return self, nil
}
