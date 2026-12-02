package launcher

import (
	"fennec/internal/cloudtarget"
	"fennec/internal/runta"
	"fennec/internal/sshtransport"
	"os"
	"path/filepath"
	"strings"
)

// SSHTransportOptions returns low-latency OpenSSH client flags for the active
// Runta gateway, using an HTTP CONNECT stdio ProxyCommand when a proxy applies
// or fd-passing with TCP_NODELAY=1 when enabled.
func SSHTransportOptions(home string) []string {
	return SSHTransportOptionsForTarget(home, cloudtarget.Target{Host: runta.ActiveSSHHost(home), Port: 22})
}

// SSHTransportOptionsForTarget returns OpenSSH client transport flags for
// target. For Runta targets when an HTTP CONNECT proxy applies, it uses the
// shared stdio proxy helper (without ProxyUseFdpass so bytes buffered after
// the CONNECT response header are preserved). Otherwise it keeps fd-passing
// when TCP_NODELAY is enabled.
func SSHTransportOptionsForTarget(home string, target cloudtarget.Target) []string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	address := ""
	if target.User == "" && target.Host != "" {
		address = target.Address()
	}
	return sshTransportOptions(home, address, exe)
}

func sshTransportOptions(home, address, exe string) []string {
	opts := []string{"-o", "IPQoS=ef"}
	proxyApplies := address != "" && sshtransport.HasProxy(address)
	if !proxyApplies && !runta.SSHNoDelayEnabled(home) {
		return opts
	}
	if exe == "" || !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\x00\r\n%") {
		return opts
	}
	base := filepath.Base(exe)
	if base != "fen" && base != "fennec-daemon" && base != "fennec" {
		return opts
	}
	quoted := "'" + strings.ReplaceAll(exe, "'", "'\"'\"'") + "'"
	if proxyApplies {
		return append(opts, "-o", "ProxyCommand="+quoted+" ssh-proxy %h %p")
	}
	return append(opts, "-o", "ProxyUseFdpass=yes", "-o", "ProxyCommand="+quoted+" ssh-dial %h %p")
}
