package tailnetpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fennec/internal/tailnet"
)

func TestQATCPListener(t *testing.T) {
	if os.Getenv("FENNEC_QA_LISTENER") != "1" {
		t.Skip("container-only listener helper")
	}
	server := &http.Server{Addr: ":18080", ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = response.Write([]byte("qa\n"))
	})}
	t.Fatal(server.ListenAndServe())
}

func TestIsolatedTailnetLive(t *testing.T) {
	if os.Getenv("FENNEC_TAILNET_QA") != "1" {
		t.Skip("set FENNEC_TAILNET_QA=1 for an isolated Docker network with real Tailscale clients")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	run := func(arguments ...string) (string, error) {
		command := exec.CommandContext(ctx, "docker", arguments...)
		output, err := command.CombinedOutput()
		return string(output), err
	}
	require := func(arguments ...string) string {
		t.Helper()
		output, err := run(arguments...)
		if err != nil {
			t.Fatalf("Docker operation %s failed: %v: %s", arguments[0], err, output)
		}
		return output
	}
	binaries := os.Getenv("FENNEC_TAILNET_QA_BIN")
	if binaries != "" {
		for _, name := range []string{"tailscale", "tailscaled"} {
			if _, err := os.Stat(filepath.Join(binaries, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	image := os.Getenv("FENNEC_TAILNET_QA_IMAGE")
	if image == "" {
		image = "fennec-tailnet-qa:local"
	}
	prefix := fmt.Sprintf("fen839-%d", time.Now().UnixNano())
	network, controller := prefix+"-network", prefix+"-control"
	require("network", "create", "--internal", "--label", "fennec.task=FEN-839", network)
	var containers []string
	t.Cleanup(func() {
		if t.Failed() {
			if output, err := exec.Command("docker", "logs", "--tail", "20", controller).CombinedOutput(); err == nil {
				t.Logf("isolated control plane diagnostics: %s", output)
			}
		}
		for _, name := range containers {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = exec.CommandContext(cleanupCtx, "docker", "rm", "-f", name).Run()
			cleanupCancel()
		}
		_ = exec.Command("docker", "network", "rm", network).Run()
	})
	directory := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := fmt.Sprintf(`server_url: http://%s:8080
listen_addr: 0.0.0.0:8080
noise:
  private_key_path: /var/lib/headscale/noise_private.key
prefixes:
  v4: 100.64.0.0/24
  v6: fd7a:115c:a1e0::/64
database:
  type: sqlite
  sqlite:
    path: /var/lib/headscale/db.sqlite
policy:
  mode: file
  path: /etc/headscale/policy.json
dns:
  override_local_dns: false
  magic_dns: true
  base_domain: fen839.test
  nameservers:
    global: []
derp:
  server:
    enabled: true
    region_id: 999
    region_code: qa839
    region_name: FEN-839
    stun_listen_addr: 0.0.0.0:3478
    private_key_path: /var/lib/headscale/derp.key
    automatically_add_embedded_derp_region: true
  urls: []
  paths: []
  auto_update_enabled: false
log:
  level: warn
unix_socket: /var/run/headscale/headscale.sock
`, controller)
	write("config.yaml", []byte(config))
	write("policy.json", []byte(`{"grants":[],"ssh":[]}`))
	require("create", "--name", controller, "--network", network, "--label", "fennec.task=FEN-839", "headscale/headscale@sha256:f549a444481d7ab0ad8b506a7ee43cadb00001a20fbaec34b56f8ccb136735e0", "serve")
	containers = append(containers, controller)
	require("cp", directory, controller+":/etc/headscale")
	require("start", controller)
	ready := false
	for attempt := 0; attempt < 30; attempt++ {
		if _, err := run("exec", controller, "headscale", "users", "list", "-o", "json"); err == nil {
			ready = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		t.Fatal("isolated control plane did not start")
	}
	inventory := Inventory{Administrators: []string{"qa-admin@example.com"}, Tenants: []Tenant{
		{ID: "qa-a", Users: []string{"qa-a@example.com"}, SSHUsers: []string{"root"}},
		{ID: "qa-b", Users: []string{"qa-b@example.com"}, SSHUsers: []string{"root"}},
	}}
	if path := os.Getenv("FENNEC_TAILNET_QA_INVENTORY"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &inventory) != nil || len(inventory.Tenants) != 2 {
			t.Fatal("live QA requires an inventory with exactly two independent tenants")
		}
	}
	policy, err := Generate(inventory)
	if err != nil {
		t.Fatal(err)
	}
	users := map[string]string{}
	identities := []string{inventory.Administrators[0], inventory.Tenants[0].Users[0], inventory.Tenants[1].Users[0]}
	for index, email := range identities {
		output := require("exec", controller, "headscale", "users", "create", fmt.Sprintf("qa%d", index), "--email", email, "-o", "json")
		var user struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal([]byte(output), &user) != nil || len(user.ID) == 0 {
			t.Fatal("could not obtain isolated user ID")
		}
		users[email] = strings.Trim(string(user.ID), `"`)
	}
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	write("policy.json", data)
	require("cp", filepath.Join(directory, "policy.json"), controller+":/etc/headscale/policy.json")
	require("restart", controller)
	type endpoint struct{ name, ip, ip6, tenant, role string }
	var endpoints []endpoint
	runtimeTenants := append(append([]Tenant(nil), inventory.Tenants...), Tenant{ID: "unassigned-admin", Users: []string{inventory.Administrators[0]}})
	for _, tenant := range runtimeTenants {
		_, cloud, worker := Names(tenant.ID)
		roles := []string{"cloud", "personal", "worker"}
		if tenant.ID == "unassigned-admin" {
			roles = []string{"personal", "personal"}
		}
		for _, role := range roles {
			name := fmt.Sprintf("%s-%d-%s", prefix, len(endpoints), role)
			arguments := []string{"exec", controller, "headscale", "preauthkeys", "create", "--user", users[tenant.Users[0]], "--expiration", "30m", "-o", "json"}
			if role == "cloud" {
				arguments = append(arguments, "--tags", cloud)
			} else if role == "worker" {
				arguments = append(arguments, "--tags", worker)
			}
			var auth struct {
				Key string `json:"key"`
			}
			if json.Unmarshal([]byte(require(arguments...)), &auth) != nil || auth.Key == "" {
				t.Fatal("isolated preauth key not issued")
			}
			write(name+".key", []byte(auth.Key))
			launch := []string{"run", "-d", "--name", name, "--hostname", name, "--network", network, "--label", "fennec.task=FEN-839"}
			if binaries != "" {
				launch = append(launch, "-v", binaries+":/qa-bin:ro")
			}
			launch = append(launch, "--entrypoint", "sh", image, "-c", `mkdir -p /run/sshd /root/.ssh; chmod 700 /root/.ssh; ssh-keygen -A >/dev/null 2>&1; /usr/sbin/sshd -p 2222 -o PasswordAuthentication=no -o LogLevel=VERBOSE -E /tmp/sshd.log; /qa-bin/tailscaled --tun=userspace-networking --state=/tmp/qa.state --socket=/tmp/qa.sock >/tmp/qa.log 2>&1 & exec sleep infinity`)
			require(launch...)
			containers = append(containers, name)
			require("cp", filepath.Join(directory, name+".key"), name+":/tmp/authkey")
			_, err := run("exec", name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "up", "--login-server=http://"+controller+":8080", "--auth-key=file:/tmp/authkey", "--accept-dns=false", "--accept-routes=false", "--ssh", "--timeout=25s")
			if err != nil {
				t.Fatal("isolated node enrollment failed (credential output suppressed)")
			}
			require("exec", name, "rm", "/tmp/authkey")
			ip := strings.TrimSpace(require("exec", name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "ip", "-4"))
			ip6 := strings.TrimSpace(require("exec", name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "ip", "-6"))
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			require("cp", executable, name+":/tmp/qa-listener.test")
			require("exec", "-d", "-e", "FENNEC_QA_LISTENER=1", name, "/tmp/qa-listener.test", "-test.run=^TestQATCPListener$")
			if output := require("exec", name, "curl", "--retry", "5", "--retry-connrefused", "--max-time", "5", "-fsS", "http://127.0.0.1:18080/"); !strings.HasSuffix(output, "qa\n") {
				t.Fatal("test listener is not healthy")
			}
			endpoints = append(endpoints, endpoint{name, ip, ip6, tenant.ID, role})
		}
	}
	require("exec", controller, "headscale", "policy", "check", "--file", "/etc/headscale/policy.json")
	for _, source := range endpoints {
		var status struct {
			Peer map[string]struct{ HostName string }
		}
		output := require("exec", source.name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "status", "--json")
		if json.Unmarshal([]byte(output), &status) != nil {
			t.Fatal("invalid node status")
		}
		var expected, visible []string
		for _, target := range endpoints {
			if target.tenant == source.tenant && target.name != source.name {
				expected = append(expected, target.name)
			}
		}
		for _, peer := range status.Peer {
			visible = append(visible, peer.HostName)
		}
		slices.Sort(expected)
		slices.Sort(visible)
		if !slices.Equal(expected, visible) {
			t.Fatalf("peer isolation failed for %s: got %v want %v", source.name, visible, expected)
		}
		t.Logf("%s %s: exactly %d own-tenant peers", source.tenant, source.role, len(visible))
		for _, target := range endpoints {
			if target.name == source.name {
				continue
			}
			allowed := target.tenant == source.tenant
			if allowed {
				require("exec", source.name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "ping", "--timeout=10s", "--c=3", target.ip)
			}
			for _, address := range []string{target.ip, target.ip6} {
				var output string
				var err error
				for attempt := 0; attempt < 3; attempt++ {
					output, err = run("exec", source.name, "sh", "-c", `(printf 'GET / HTTP/1.0\r\n\r\n'; sleep 2) | timeout 4 /qa-bin/tailscale --socket=/tmp/qa.sock nc "$1" 18080`, "sh", address)
					if !allowed || err == nil {
						break
					}
				}
				if (err == nil) != allowed {
					t.Log(require("exec", target.name, "sh", "-c", "ss -lnt"))
					for _, name := range []string{source.name, target.name} {
						var diagnostic map[string]json.RawMessage
						raw, _ := run("exec", name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "debug", "netmap")
						if json.Unmarshal([]byte(raw), &diagnostic) == nil {
							t.Logf("%s filter=%s filters=%s", name, diagnostic["PacketFilter"], diagnostic["PacketFilters"])
						}
						log, _ := run("exec", name, "cat", "/tmp/qa.log")
						for _, line := range strings.Split(log, "\n") {
							if strings.Contains(line, "netstack:") || strings.Contains(line, "Drop:") {
								t.Log(line)
							}
						}
					}
					local, localErr := run("exec", target.name, "curl", "--max-time", "3", "-sS", "http://127.0.0.1:18080")
					t.Logf("listener local health: %q %v", local, localErr)
					ping, _ := run("exec", source.name, "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "ping", "--timeout=3s", "--c=1", target.ip)
					t.Logf("probe output %s; node ping %s", output, ping)
					t.Fatalf("port reachability mismatch: %s -> %s (%s), allow=%t, error=%v", source.tenant, target.tenant, address, allowed, err)
				}
				if allowed && !strings.HasSuffix(output, "qa\n") {
					t.Fatalf("own-tenant listener did not return its expected payload: %q", output)
				}
			}
			sshAllowed := allowed && target.role != "personal"
			_, err := run("exec", source.name, "timeout", "5", "/qa-bin/tailscale", "--socket=/tmp/qa.sock", "ssh", "root@"+target.ip, "true")
			if (err == nil) != sshAllowed {
				t.Fatalf("Tailscale SSH mismatch: %s -> %s %s allow=%t error=%v", source.tenant, target.tenant, target.role, sshAllowed, err)
			}
			t.Logf("%s %s -> %s %s: IPv4/IPv6 port allowed=%t; Tailscale SSH allowed=%t", source.tenant, source.role, target.tenant, target.role, allowed, sshAllowed)
			if !allowed || source.role != "cloud" {
				continue
			}
			home, err := os.MkdirTemp("/tmp", "fq-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(home) })
			sshDirectory := filepath.Join(home, ".ssh/fennec")
			binDirectory := filepath.Join(home, ".local/fennec/tailscale")
			for _, path := range []string{sshDirectory, binDirectory} {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			key := filepath.Join(sshDirectory, "tailnet_ed25519")
			if output, err := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
				t.Fatalf("QA key generation: %v %s", err, output)
			}
			require("cp", key+".pub", target.name+":/root/.ssh/authorized_keys")
			require("cp", key, source.name+":/root/.ssh/id_ed25519")
			require("exec", target.name, "chown", "0:0", "/root/.ssh/authorized_keys")
			require("exec", source.name, "chown", "0:0", "/root/.ssh/id_ed25519")
			shim := "#!/bin/sh\nshift\nexec docker exec -i " + source.name + " /qa-bin/tailscale --socket=/tmp/qa.sock \"$@\"\n"
			for name, script := range map[string]string{"tailscale": shim, "tailscaled": "#!/bin/sh\nexit 0\n"} {
				if err := os.WriteFile(filepath.Join(binDirectory, name), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			status := tailnet.ReadStatus(ctx, home, false)
			var workerID string
			for _, device := range status.Devices {
				if slices.Contains(device.IPs, target.ip) {
					workerID = device.ID
				}
			}
			if workerID == "" {
				t.Fatal("own worker not found through Fennec status")
			}
			device, err := tailnet.Add(ctx, home, tailnet.Request{ID: workerID, User: "root", Port: 2222})
			if err != nil || device.Computer == nil || device.Computer.Error != "" {
				t.Log(require("exec", target.name, "cat", "/tmp/sshd.log"))
				t.Fatalf("Fennec SSH add failed: %v %+v", err, device.Computer)
			}
			if _, err := tailnet.Remove(ctx, home, tailnet.Request{ID: workerID}); err != nil {
				t.Fatalf("Fennec worker removal failed: %v", err)
			}
			_, err = run("exec", source.name, "timeout", "5", "ssh", "-p", "2222", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no", "-o", "ProxyCommand=/qa-bin/tailscale --socket=/tmp/qa.sock nc %h %p", "root@"+target.ip, "true")
			if err == nil {
				t.Fatal("removed cloud key still authenticates a fresh SSH session")
			}
			t.Logf("%s: real Fennec Add/Remove succeeded; fresh ordinary SSH with revoked key denied", source.tenant)
		}
	}
}
