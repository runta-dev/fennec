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

func dialTarget(ctx context.Context, settings Settings, target fenbase.ConnectionURI) (*fenbase.Client, error) {
	if target.SSH == nil {
		return fenbase.Dial(ctx, target)
	}
	return dialViaSSH(ctx, settings, target)
}

// sshChannelConn wraps a direct-tcpip channel so closing the WebSocket also
// closes its dedicated SSH client and prevents leaked gateway connections.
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
	if gw.Port != "" && gw.Port != "22" {
		return nil, fmt.Errorf("Runta SSH gateway %s uses port 22, got %s", gw.Host, gw.Port)
	}
	apiEndpoint, ok := runtaAPIEndpointForSSHHost(home, gw.Host)
	if !ok {
		return nil, fmt.Errorf("unsupported SSH gateway host %q", gw.Host)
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
	return client.Connect(ctx, gw.User, cloudtarget.RuntaDir(home))
}
