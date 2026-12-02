package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSSHTransportOptionsProxyConsistency(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"FENNEC_SSH_PROXY", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "FENNEC_SSH_NODELAY"} {
		t.Setenv(name, "")
	}

	const fakeExe = "/usr/local/bin/fen"

	// No proxy: keeps ProxyUseFdpass=yes and ssh-dial when nodelay is enabled.
	direct := strings.Join(sshTransportOptions(home, "ssh.runta.com:22", fakeExe), " ")
	if !strings.Contains(direct, "ProxyUseFdpass=yes") || !strings.Contains(direct, "ProxyCommand='/usr/local/bin/fen' ssh-dial %h %p") {
		t.Fatalf("unexpected direct options: %q", direct)
	}

	// Proxy set: uses stdio ssh-proxy without ProxyUseFdpass, even if nodelay is off.
	t.Setenv("FENNEC_SSH_PROXY", "http://127.0.0.1:8080")
	t.Setenv("FENNEC_SSH_NODELAY", "0")
	proxied := strings.Join(sshTransportOptions(home, "ssh.runta.com:22", fakeExe), " ")
	if strings.Contains(proxied, "ProxyUseFdpass=yes") {
		t.Fatalf("proxied OpenSSH options must not use ProxyUseFdpass: %q", proxied)
	}
	if !strings.Contains(proxied, "ProxyCommand='/usr/local/bin/fen' ssh-proxy %h %p") {
		t.Fatalf("missing ssh-proxy ProxyCommand: %q", proxied)
	}

	// Self-hosted target (empty address) does not get Runta proxy command.
	byoc := strings.Join(sshTransportOptions(home, "", fakeExe), " ")
	if strings.Contains(byoc, "ssh-proxy") {
		t.Fatalf("unexpected ssh-proxy for non-Runta target: %q", byoc)
	}

	// NO_PROXY bypasses HTTPS_PROXY and returns to direct transport options.
	t.Setenv("FENNEC_SSH_PROXY", "")
	t.Setenv("FENNEC_SSH_NODELAY", "1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:8080")
	t.Setenv("NO_PROXY", "ssh.runta.com")
	bypassed := strings.Join(sshTransportOptions(home, "ssh.runta.com:22", fakeExe), " ")
	if !strings.Contains(bypassed, "ssh-dial %h %p") || strings.Contains(bypassed, "ssh-proxy") {
		t.Fatalf("NO_PROXY did not bypass ssh-proxy: %q", bypassed)
	}

	// No proxy and no_ssh_nodelay=true in settings: IPQoS only.
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("FENNEC_SSH_NODELAY", "")
	if err := os.MkdirAll(filepath.Join(home, ".config/fennec"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config/fennec/settings.json"), []byte(`{"no_ssh_nodelay":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	plain := strings.Join(sshTransportOptions(home, "ssh.runta.com:22", fakeExe), " ")
	if plain != "-o IPQoS=ef" {
		t.Fatalf("expected plain IPQoS option, got %q", plain)
	}
}
