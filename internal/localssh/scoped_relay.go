package localssh

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

func pairedIdentity(home, device string) (ssh.Signer, error) {
	if !deviceIDPattern.MatchString(device) {
		return nil, fmt.Errorf("invalid device")
	}
	file, err := os.OpenFile(filepath.Join(home, ".ssh", "fennec", device), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return nil, fmt.Errorf("invalid pairing identity")
	}
	data, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(data)
}

func EnrollExistingRelay(ctx context.Context, home string, request LinkBootstrap) (LinkBootstrapResult, error) {
	if err := request.Validate(); err != nil {
		return LinkBootstrapResult{}, err
	}
	state, err := inspectExistingRelay(ctx, home, request.Device, os.ReadFile)
	if err != nil || !state.Ready {
		return state, err
	}
	identity, err := pairedIdentity(home, request.Device)
	if err != nil {
		return LinkBootstrapResult{}, err
	}
	state.PublicKey = string(ssh.MarshalAuthorizedKey(identity.PublicKey()))
	_, err = RegisterAlias(home, AliasRegistration{Alias: request.Alias, Device: request.Device, HostKey: request.HostKey, Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(state.AgentPort))})
	return state, err
}

func DialPairedRelay(ctx context.Context, home, device string) (*ssh.Client, error) {
	identity, err := pairedIdentity(home, device)
	if err != nil {
		return nil, err
	}
	key, err := knownHostKey(filepath.Join(home, ".ssh", "fennec", device+".known_hosts"), "fennec-"+device)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	upstream := &macUpstream{options: MacRelayOptions{Identity: identity, MacHostKey: key, Dial: func(ctx context.Context) (net.Conn, error) {
		state, err := inspectExistingRelay(ctx, home, device, os.ReadFile)
		if err != nil {
			return nil, err
		}
		if !state.Ready {
			return nil, fmt.Errorf("paired relay unavailable")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(state.AgentPort)))
	}}}
	return upstream.dialSSH(ctx)
}

// PairedRelayEndpoint returns what a plain SSH client needs to reach a paired
// machine through its relay: the local relay address, the pairing identity
// (user "fennec") and the machine's pinned host key. Fenbase serves the
// identity from an ssh-agent and forwards the agent's own ssh to the address
// (FEN-1235).
func PairedRelayEndpoint(ctx context.Context, home, device string) (string, ssh.Signer, ssh.PublicKey, error) {
	identity, err := pairedIdentity(home, device)
	if err != nil {
		return "", nil, nil, err
	}
	key, err := knownHostKey(filepath.Join(home, ".ssh", "fennec", device+".known_hosts"), "fennec-"+device)
	if err != nil {
		return "", nil, nil, err
	}
	state, err := inspectExistingRelay(ctx, home, device, os.ReadFile)
	if err != nil {
		return "", nil, nil, err
	}
	if !state.Ready {
		return "", nil, nil, fmt.Errorf("paired relay unavailable")
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(state.AgentPort)), identity, key, nil
}
