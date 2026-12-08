package fenbaselink

import (
	"context"
	"errors"
	"fennec/fenbase"
	"fennec/internal/account"
	"fennec/internal/cloudtarget"
	"fennec/internal/runta"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// FenbaseSSHPort is the loopback port on which the cloud computer runs the
// dedicated restricted sshd for the "fenbase" system user.
const FenbaseSSHPort = "2222"

// FenbaseSSHDir holds per-runtime restricted "fenbase" SSH keys and pinned
// host keys (mode 0700 dir, 0600 files).
func FenbaseSSHDir(home string) string {
	return filepath.Join(home, ".config", "fennec", "fenbase", "ssh")
}

// FenbaseSSHKeyPath returns the private key path for the restricted "fenbase"
// SSH user on runtimeID.
func FenbaseSSHKeyPath(home, runtimeID string) string {
	return filepath.Join(FenbaseSSHDir(home), runtimeID+".key")
}

// FenbaseSSHKnownHostsPath returns the pinned host-key file for the restricted
// "fenbase" sshd on runtimeID.
func FenbaseSSHKnownHostsPath(home, runtimeID string) string {
	return filepath.Join(FenbaseSSHDir(home), runtimeID+".known_hosts")
}

func dialTarget(ctx context.Context, settings Settings, target fenbase.ConnectionURI) (*fenbase.Client, error) {
	if target.SSH == nil {
		return fenbase.Dial(ctx, target)
	}
	return dialViaSSH(ctx, settings, target)
}

// DialSSH opens a restricted "fenbase"-user SSH client for an SSH-gateway
// Settings target. Callers (such as fen admin dashboard local port forwarding)
// must Close the returned client when done.
func DialSSH(ctx context.Context, settings Settings) (*ssh.Client, error) {
	target, err := settings.Target()
	if err != nil {
		return nil, err
	}
	if target.SSH == nil {
		return nil, errors.New("Fenbase connection does not use an SSH gateway")
	}
	if settings.DialSSH != nil {
		return settings.DialSSH(ctx, *target.SSH)
	}
	return dialRuntaSSHGateway(ctx, settings.Home, *target.SSH)
}

// sshChannelConn wraps a direct-tcpip channel so closing it also closes its
// owning SSH client, and ignores deadline calls (x/crypto/ssh tcpChan rejects
// SetDeadline, which gorilla/websocket invokes during handshake and I/O).
type sshChannelConn struct {
	net.Conn
	sshClient *ssh.Client
	once      sync.Once
}

func (c *sshChannelConn) SetDeadline(time.Time) error      { return nil }
func (c *sshChannelConn) SetReadDeadline(time.Time) error  { return nil }
func (c *sshChannelConn) SetWriteDeadline(time.Time) error { return nil }

func (c *sshChannelConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Conn.Close()
		if c.sshClient != nil {
			_ = c.sshClient.Close()
		}
	})
	return err
}

func dialViaSSH(ctx context.Context, settings Settings, target fenbase.ConnectionURI) (*fenbase.Client, error) {
	gw := *target.SSH
	if gw.User != fenbase.RestrictedSSHUser {
		return nil, fmt.Errorf("SSH gateway login must use the restricted %q user, got %q", fenbase.RestrictedSSHUser, gw.User)
	}
	dialSSH := settings.DialSSH
	if dialSSH == nil {
		dialSSH = func(ctx context.Context, gw fenbase.SSHGateway) (*ssh.Client, error) {
			return dialRuntaSSHGateway(ctx, settings.Home, gw)
		}
	}
	sshClient, err := dialSSH(ctx, gw)
	if err != nil {
		return nil, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = sshClient.Close()
		}
	}()
	var dialErr error
	client, err := fenbase.DialWithDialer(ctx, target, func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		conn, err := sshClient.DialContext(dialCtx, network, addr)
		if err != nil {
			dialErr = fmt.Errorf("SSH port forward to %s via %s: %w", addr, gw.Destination(), err)
			return nil, dialErr
		}
		handedOff = true
		return &sshChannelConn{Conn: conn, sshClient: sshClient}, nil
	})
	if err != nil {
		if dialErr != nil {
			return nil, dialErr
		}
		return nil, err
	}
	return client, nil
}

// runtaAPIEndpointForSSHHost maps a Runta SSH gateway hostname (such as
// ssh.runta.com or ssh.runta.xyz) to its paired Runta HTTPS API endpoint.
func runtaAPIEndpointForSSHHost(home, host string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(host))
	switch lower {
	case "ssh.runta.com":
		return runta.ProductionEnvironment().API, true
	case "ssh.runta.xyz":
		return runta.IntegrationEnvironment().API, true
	case "ssh.runta.me":
		return "https://api.runta.me", true
	}
	active := runta.ActiveEnvironment(home)
	if strings.EqualFold(active.SSHHost, lower) && active.API != "" {
		return active.API, true
	}
	if strings.HasPrefix(lower, "ssh.") && len(lower) > len("ssh.") {
		return "https://api." + strings.TrimPrefix(lower, "ssh."), true
	}
	return "", false
}

// parseRuntaGatewayHost parses "<runtime-id>.ssh.<zone>" into (runtimeID,
// gatewayHost, apiEndpoint).
func parseRuntaGatewayHost(home, host string) (runtimeID, gatewayHost, apiEndpoint string, ok bool) {
	lower := strings.ToLower(strings.TrimSpace(host))
	idx := strings.Index(lower, ".ssh.")
	if idx <= 0 {
		return "", "", "", false
	}
	runtimeID = host[:idx]
	gatewayHost = host[idx+1:]
	apiEndpoint, ok = runtaAPIEndpointForSSHHost(home, gatewayHost)
	if !ok {
		return "", "", "", false
	}
	return runtimeID, gatewayHost, apiEndpoint, true
}

// loadRuntaToken reads the signed-in Runta device token for apiEndpoint using
// Fennec's existing ScopedCredentials store (Keychain helper on macOS, or
// ~/.config/fennec/credentials / FENNEC_CREDENTIALS_FILE).
func loadRuntaToken(ctx context.Context, home, apiEndpoint string) (string, error) {
	var base account.Credentials
	if customFile := os.Getenv("FENNEC_CREDENTIALS_FILE"); customFile != "" && filepath.IsAbs(customFile) {
		base = account.FileCredentials{Path: customFile}
	} else {
		if runtime.GOOS == "darwin" {
			if exe, err := os.Executable(); err == nil {
				helper := filepath.Join(filepath.Dir(exe), "fennec-credentials")
				if info, statErr := os.Stat(helper); statErr == nil && !info.IsDir() {
					base = account.HelperCredentials{Path: helper}
				}
			}
		}
		if base == nil {
			base = account.FileCredentials{Path: filepath.Join(home, ".config/fennec/credentials")}
		}
	}
	scoped := &account.ScopedCredentials{
		Base:  base,
		Scope: func() string { return apiEndpoint },
	}
	return scoped.Read(ctx)
}

func dialRuntaSSHGateway(ctx context.Context, home string, gw fenbase.SSHGateway) (*ssh.Client, error) {
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}
	if gw.User != fenbase.RestrictedSSHUser {
		return nil, fmt.Errorf("SSH gateway login must use the restricted %q user, got %q", fenbase.RestrictedSSHUser, gw.User)
	}
	if gw.Port != "" && gw.Port != "22" {
		return nil, fmt.Errorf("Runta SSH gateway %s uses port 22, got %s", gw.Host, gw.Port)
	}
	runtimeID, _, apiEndpoint, ok := parseRuntaGatewayHost(home, gw.Host)
	if !ok {
		return nil, fmt.Errorf("unsupported Runta SSH gateway host %q (expected <runtime-id>.ssh.runta.com)", gw.Host)
	}
	keyPath := FenbaseSSHKeyPath(home, runtimeID)
	keyBytes, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read restricted fenbase SSH key %s: %w", keyPath, err)
	}
	signer, err := ssh.ParsePrivateKey(keyBytes)
	if err != nil {
		return nil, fmt.Errorf("parse restricted fenbase SSH key: %w", err)
	}
	knownPath := FenbaseSSHKnownHostsPath(home, runtimeID)
	knownBytes, err := os.ReadFile(knownPath)
	if err != nil {
		return nil, fmt.Errorf("read pinned fenbase host key %s: %w", knownPath, err)
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey(knownBytes)
	if err != nil {
		return nil, fmt.Errorf("parse pinned fenbase host key: %w", err)
	}

	token, err := loadRuntaToken(ctx, home, apiEndpoint)
	if err != nil || strings.TrimSpace(token) == "" {
		if errors.Is(err, account.ErrNotFound) || token == "" {
			return nil, fmt.Errorf("Runta account not signed in for %s: run fen login first", apiEndpoint)
		}
		return nil, fmt.Errorf("read Runta credentials for %s: %w", apiEndpoint, err)
	}
	client := &runta.Client{
		Endpoint:     apiEndpoint,
		Token:        strings.TrimSpace(token),
		NoSSHNoDelay: !runta.SSHNoDelayEnabled(home),
	}
	// Hop 1: connect through Runta's SSH gateway to the cloud computer.
	outerSSH, err := client.Connect(ctx, runtimeID, cloudtarget.RuntaDir(home))
	if err != nil {
		return nil, err
	}
	// Hop 2: authenticate as the restricted "fenbase" system user on the
	// cloud computer's dedicated loopback sshd (127.0.0.1:2222).
	hop2Addr := net.JoinHostPort("127.0.0.1", FenbaseSSHPort)
	rawHop2, err := outerSSH.DialContext(ctx, "tcp", hop2Addr)
	if err != nil {
		_ = outerSSH.Close()
		return nil, fmt.Errorf("dial restricted fenbase sshd at %s: %w", hop2Addr, err)
	}
	wrappedHop2 := &sshChannelConn{Conn: rawHop2, sshClient: outerSSH}
	innerCfg := &ssh.ClientConfig{
		User:            fenbase.RestrictedSSHUser,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         20 * time.Second,
	}
	conn, chans, reqs, err := ssh.NewClientConn(wrappedHop2, hop2Addr, innerCfg)
	if err != nil {
		_ = wrappedHop2.Close()
		return nil, fmt.Errorf("restricted fenbase SSH handshake failed: %w", err)
	}
	return ssh.NewClient(conn, chans, reqs), nil
}
