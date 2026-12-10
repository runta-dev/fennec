package localssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestHealthReplyIsBoundedAndNotShell(t *testing.T) {
	for _, command := range []string{"true", healthCommand + "a", healthCommand + strings.Repeat("a", 32) + "; touch x", healthCommand + strings.Repeat("x", 32)} {
		var out bytes.Buffer
		if HealthReply(command, &out) || out.Len() != 0 {
			t.Fatalf("accepted %q", command)
		}
	}
	var out bytes.Buffer
	command := healthCommand + strings.Repeat("a", 32)
	if !HealthReply(command, &out) || out.String() != command+"\n" {
		t.Fatal("nonce failed")
	}
}

func TestLinkHealthDoesNotPublishUnverifiedOrLateSuccess(t *testing.T) {
	for _, late := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		var published, notified atomic.Int32
		config := LinkConfig{Health: func(context.Context, LinkHealth) error {
			if late {
				cancel()
				return nil
			}
			return fmt.Errorf("relay down")
		}, Notify: func(context.Context, LinkHealth) { notified.Add(1) }}
		err := monitorLink(ctx, config, "aabbccdd", "Mac.local", func(string, string) { published.Add(1) })
		cancel()
		if err == nil || published.Load() != 0 || notified.Load() != 0 {
			t.Fatal("unverified online", err)
		}
	}
}

// Real OpenSSH alias -> ProxyCommand -> Go relay -> reverse bridge -> authenticated
// Mac connector. The fixture kills only its own relay, then reuses the existing
// ControlMaster after reconciliation. No real user session or keys are touched.
func TestGoRelayEndToEndRecoveryAndHealthAuthorization(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cloud relay uses Linux process identity")
	}
	home, err := os.MkdirTemp("/tmp", "fg-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	device := "aabbccdd"
	binary := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
	os.MkdirAll(filepath.Dir(binary), 0700)
	if out, e := exec.Command("go", "build", "-o", binary, "../../cmd/fennec-terminal").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	macDir := filepath.Join(home, "mac")
	os.MkdirAll(macDir, 0700)
	_, identityPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := ssh.NewSignerFromKey(identityPrivate)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(macDir, "authorized_keys"), ssh.MarshalAuthorizedKey(identity.PublicKey()), 0600)
	in, writer := io.Pipe()
	defer writer.Close()
	events, output := io.Pipe()
	defer events.Close()
	serverDone := make(chan error, 1)
	go func() { serverDone <- RunWithApproval(ctx, macDir, in, output, true); output.Close() }()
	decoder := json.NewDecoder(events)
	var listening Event
	if e := decoder.Decode(&listening); e != nil || listening.Type != "listening" {
		t.Fatal("connector start", e, listening)
	}
	dir := filepath.Join(home, ".ssh/fennec")
	os.MkdirAll(dir, 0700)
	private, _ := ssh.MarshalPrivateKey(identityPrivate, "fixture")
	os.WriteFile(filepath.Join(dir, device), pem.EncodeToMemory(private), 0600)
	macPrivate, _ := os.ReadFile(filepath.Join(macDir, "host_key"))
	macKey, _ := ssh.ParsePrivateKey(macPrivate)
	var owned []int
	defer func() {
		for _, pid := range owned {
			if pid > 1 {
				syscall.Kill(pid, syscall.SIGTERM)
			}
		}
	}()
	setup := func() LinkBootstrapResult {
		state, e := EnsureRelay(ctx, home, device)
		if e != nil {
			logRaw, _ := os.ReadFile(filepath.Join(home, ".local/fennec/relay-"+device, "log"))
			stateRaw, _ := os.ReadFile(filepath.Join(home, ".local/fennec/relay-"+device, "state.json"))
			t.Fatalf("ensure: %v log=%s state=%s", e, logRaw, stateRaw)
		}
		owned = append(owned, state.PID)
		_, e = RegisterAlias(home, AliasRegistration{Alias: "Mac.local", Address: fmt.Sprintf("127.0.0.1:%d", state.AgentPort), Device: device, HostKey: string(ssh.MarshalAuthorizedKey(macKey.PublicKey())), Default: true})
		if e != nil {
			t.Fatal(e)
		}
		// OpenSSH expands ~ using passwd, not HOME. Keep fixture config isolated.
		for _, path := range []string{filepath.Join(home, ".ssh/config"), filepath.Join(dir, device+".conf")} {
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			os.WriteFile(path, bytes.ReplaceAll(raw, []byte("~/"), []byte(home+"/")), 0600)
		}
		return state
	}
	state := setup()
	bridgeCtx, stopBridge := context.WithCancel(ctx)
	defer stopBridge()
	go serveResidentRelay(bridgeCtx, func(c context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(c, "tcp", fmt.Sprintf("127.0.0.1:%d", state.BridgePort))
	}, listening.Address)
	if e := ProbeMac(ctx, home, LinkHealth{Device: device, Fresh: true}); e != nil {
		t.Fatal("initial alias", e)
	}
	// An ordinary command must still ask; the probe never grants shell access.
	cmd := exec.CommandContext(ctx, "ssh", "-F", filepath.Join(home, ".ssh/config"), "Mac.local", "printf forbidden")
	cmd.Env = append(os.Environ(), "HOME="+home)
	result := make(chan error, 1)
	go func() { result <- cmd.Run() }()
	var approval Event
	if e := decoder.Decode(&approval); e != nil || approval.Type != "approval" {
		t.Fatal("ordinary command bypassed approval", e, approval)
	}
	go io.Copy(io.Discard, events)
	json.NewEncoder(writer).Encode(Decision{ID: approval.ID, Allow: false})
	if e := <-result; e == nil {
		t.Fatal("denied command executed")
	}

	stopBridge()
	syscall.Kill(state.PID, syscall.SIGTERM)
	// Wait for the old listener to close before asking the reconciler to reuse it.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", state.BridgePort), 50*time.Millisecond)
		if e != nil {
			break
		}
		c.Close()
		time.Sleep(10 * time.Millisecond)
	}
	recovered := setup()
	if recovered.PID == state.PID {
		t.Fatal("dead service reused")
	}
	go serveResidentRelay(ctx, func(c context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(c, "tcp", fmt.Sprintf("127.0.0.1:%d", recovered.BridgePort))
	}, listening.Address)
	if e := ProbeMac(ctx, home, LinkHealth{Device: device, Fresh: true}); e != nil {
		t.Fatal("recovered alias", e)
	}
	stop := exec.Command("ssh", "-F", filepath.Join(home, ".ssh/config"), "-O", "exit", "Mac.local")
	_ = stop.Run()
	cancel()
	writer.Close()
	select {
	case <-serverDone:
	case <-time.After(3 * time.Second):
		t.Fatal("connector leaked")
	}
}

func TestLinkAutomaticallyRequestsRepairBeforePublishingConnected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	directory := t.TempDir()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.MarshalPrivateKey(private, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "host_key"), pem.EncodeToMemory(key), 0600); err != nil {
		t.Fatal(err)
	}
	identity := newSigner(t)
	var preparations, checks int
	var connected bool
	config := LinkConfig{Directory: directory, RuntimeID: "owned", VerifiedOwner: "owner", Name: "Mac.local", LocalAddress: "127.0.0.1:1"}
	config.SharedSSH = func(context.Context) (*ssh.Client, error) { return &ssh.Client{}, nil }
	config.Bootstrap = func(_ context.Context, r LinkBootstrap) (LinkBootstrapResult, error) {
		preparations++
		if r.Repair != (preparations > 1) {
			t.Errorf("repair=%v on attempt %d", r.Repair, preparations)
		}
		return LinkBootstrapResult{Ready: true, BridgePort: 1234, AgentPort: 1235, PublicKey: string(ssh.MarshalAuthorizedKey(identity.PublicKey()))}, nil
	}
	config.RelayDial = func(c context.Context, _ string, _ int) (net.Conn, error) {
		a, b := net.Pipe()
		context.AfterFunc(c, func() { b.Close() })
		return a, nil
	}
	config.Health = func(context.Context, LinkHealth) error {
		checks++
		if checks == 1 {
			return fmt.Errorf("dead relay")
		}
		return nil
	}
	if err = Link(ctx, nil, config, func(stage, _ string) {
		if stage == "connected" {
			connected = true
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !connected || preparations != 2 || checks != 2 {
		t.Fatalf("connected=%v prepares=%d probes=%d", connected, preparations, checks)
	}
}

func TestLinkCooldownSuppressesRepeatedForcedRepair(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	directory := t.TempDir()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.MarshalPrivateKey(private, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "host_key"), pem.EncodeToMemory(key), 0600); err != nil {
		t.Fatal(err)
	}
	identity := newSigner(t)
	var repairs []bool
	var checks int
	config := LinkConfig{Directory: directory, RuntimeID: "owned", VerifiedOwner: "owner", Name: "Mac.local", LocalAddress: "127.0.0.1:1"}
	config.SharedSSH = func(context.Context) (*ssh.Client, error) { return &ssh.Client{}, nil }
	config.Bootstrap = func(_ context.Context, r LinkBootstrap) (LinkBootstrapResult, error) {
		repairs = append(repairs, r.Repair)
		return LinkBootstrapResult{Ready: true, BridgePort: 1234, AgentPort: 1235, PublicKey: string(ssh.MarshalAuthorizedKey(identity.PublicKey()))}, nil
	}
	config.RelayDial = func(c context.Context, _ string, _ int) (net.Conn, error) {
		a, b := net.Pipe()
		context.AfterFunc(c, func() { b.Close() })
		return a, nil
	}
	config.Health = func(context.Context, LinkHealth) error {
		checks++
		if checks <= 2 {
			return fmt.Errorf("transient probe failure")
		}
		return nil
	}
	if err = Link(ctx, nil, config, func(stage, _ string) {
		if stage == "connected" {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(repairs) != 3 || repairs[0] || !repairs[1] || repairs[2] {
		t.Fatalf("repairs=%v want [false true false]", repairs)
	}
}

func TestMonitorLinkSuppressesShortOutageNotifications(t *testing.T) {
	for _, seconds := range []int{0, 29, 31} {
		t.Run(fmt.Sprint(seconds), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			batch := onlineBatch{Runtime: "runtime"}
			if seconds > 0 {
				batch.LastHealthy = time.Now().Add(-time.Minute).UnixNano()
				batch.OfflineSince = time.Now().Add(-time.Duration(seconds) * time.Second).UnixNano()
			}
			var notified atomic.Int32
			config := LinkConfig{RuntimeID: "runtime", Directory: t.TempDir(), onlineBatch: &batch, Health: func(context.Context, LinkHealth) error { return nil }, Notify: func(context.Context, LinkHealth) { notified.Add(1) }}
			_ = monitorLink(ctx, config, "aabbccdd", "Mac.local", func(string, string) {})
			want := int32(0)
			if seconds > 30 {
				want = 1
			}
			if got := notified.Load(); got != want {
				t.Fatalf("outage=%ds notifications=%d want=%d", seconds, got, want)
			}
		})
	}
}

// A verified link survives isolated failed probes (congestion from a user
// transfer shares the probe's path) and is torn down only after
// linkUnhealthyAfter consecutive failures.
func TestMonitorLinkToleratesIsolatedProbeFailures(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// ok, fail, fail, ok, fail x linkUnhealthyAfter
	script := []bool{true, false, false, true}
	for range linkUnhealthyAfter {
		script = append(script, false)
	}
	previous := linkProbeInterval
	linkProbeInterval = time.Millisecond
	defer func() { linkProbeInterval = previous }()
	var calls int
	config := LinkConfig{Health: func(context.Context, LinkHealth) error {
		calls++
		if calls > len(script) {
			t.Error("probed after the link should have been torn down")
			cancel()
			return nil
		}
		if script[calls-1] {
			return nil
		}
		return fmt.Errorf("probe timed out")
	}}
	err := monitorLink(ctx, config, "aabbccdd", "Mac.local", func(string, string) {})
	if !errors.Is(err, errMacUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if calls != len(script) {
		t.Fatalf("torn down after %d probes, want %d", calls, len(script))
	}
}

func TestProbeMacRebuildUsesColdHandshakeBudget(t *testing.T) {
	calls := 0
	err := probeMac(context.Background(), t.TempDir(), LinkHealth{Device: "aabbccdd"}, func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("unbounded SSH operation")
		}
		remaining := time.Until(deadline)
		switch calls {
		case 1:
			if !strings.Contains(strings.Join(args, " "), "ConnectTimeout=4") {
				t.Fatal("warm SSH handshake budget does not match probe budget")
			}
			if remaining > macProbeTimeout {
				t.Fatal("warm probe deadline widened")
			}
			return nil, errors.New("stale master")
		case 2:
			if !strings.Contains(strings.Join(args, " "), "ConnectTimeout=10") {
				t.Fatal("fresh SSH handshake budget cuts short the cold probe")
			}
			if remaining < macFreshProbeTimeout-time.Second || !strings.Contains(strings.Join(args, " "), "ControlMaster=no") {
				t.Fatal("fresh verification missing")
			}
		case 3:
			if !strings.Contains(strings.Join(args, " "), "-O stop") {
				t.Fatal("old master was not retired")
			}
			return nil, nil
		case 4:
			if !strings.Contains(strings.Join(args, " "), "ConnectTimeout=10") {
				t.Fatal("replacement SSH handshake budget cuts short the cold probe")
			}
			if remaining < macFreshProbeTimeout-time.Second {
				return nil, fmt.Errorf("cold handshakes exceed warm deadline: %s", remaining)
			}
			if strings.Contains(strings.Join(args, " "), "ControlMaster=no") {
				t.Fatal("replacement master was not checked")
			}
		default:
			t.Fatal("unexpected retry")
		}
		return []byte(args[len(args)-1] + "\n"), nil
	})
	if err != nil || calls != 4 {
		t.Fatalf("recovery failed: calls=%d error=%v", calls, err)
	}
}

func TestProbeMacPreservesCancellationCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := probeMac(ctx, t.TempDir(), LinkHealth{Device: "aabbccdd"}, func(context.Context, ...string) ([]byte, error) {
		cancel()
		return nil, errors.New("signal: killed")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("probe lost its cancellation cause: %v", err)
	}
}

func TestClassifyProbeErrorOmitsHostDetails(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
		{&exec.ExitError{Stderr: []byte("ssh: connect to host 192.0.2.10 port 22: Connection refused\n")}, "refused"},
		{&exec.ExitError{Stderr: []byte("alice@Mac.local: Permission denied (publickey).\n")}, "auth"},
		{&exec.ExitError{Stderr: []byte("kex_exchange_identification: Connection closed by remote host\n")}, "network"},
		{&exec.ExitError{Stderr: []byte("ssh: connect to host 192.0.2.10 port 22: Operation timed out\n")}, "timeout"},
		{&exec.ExitError{Stderr: []byte("unexpected ssh failure\n")}, "remote_command"},
	}
	for _, tc := range cases {
		if got := classifyProbeError(tc.err); got != tc.want {
			t.Errorf("classifyProbeError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// A first probe that only ran out of time is retried on the same link, still
// marked as the first; the link is not torn down and rebuilt for it (FEN-1291).
func TestMonitorLinkRetriesFirstProbeTimeoutInPlace(t *testing.T) {
	previous := linkProbeInterval
	linkProbeInterval = time.Millisecond
	defer func() { linkProbeInterval = previous }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var firsts []bool
	config := LinkConfig{Health: func(_ context.Context, h LinkHealth) error {
		firsts = append(firsts, h.First)
		switch len(firsts) {
		case 1:
			return fmt.Errorf("Mac SSH probe failed (fresh=false, rebuilding=true, reason=timeout): context deadline exceeded")
		case 2:
			return nil
		}
		cancel()
		return nil
	}}
	connected := 0
	err := monitorLink(ctx, config, "aabbccdd", "Mac.local", func(stage, _ string) {
		if stage == "connected" {
			connected++
		}
	})
	if !errors.Is(err, context.Canceled) || connected != 1 || len(firsts) != 3 || !firsts[0] || !firsts[1] || firsts[2] {
		t.Fatalf("err=%v connected=%d first flags=%v", err, connected, firsts)
	}
}

// The first probe of a new link is one cold connection through the master,
// with the cold budget, and no separate fresh connection (FEN-1291).
func TestProbeMacFirstUsesOneColdMasterConnection(t *testing.T) {
	var calls []string
	err := probeMac(context.Background(), t.TempDir(), LinkHealth{Device: "aabbccdd", First: true, Fresh: true}, func(ctx context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < macFreshProbeTimeout-time.Second {
			t.Error("first probe did not get the cold budget")
		}
		return []byte(args[len(args)-1] + "\n"), nil
	})
	if err != nil || len(calls) != 1 || strings.Contains(calls[0], "ControlPath=none") {
		t.Fatalf("err=%v calls=%q", err, calls)
	}
}

// A master that cannot answer the first probe is stopped and replaced once.
func TestProbeMacFirstReplacesAStuckMaster(t *testing.T) {
	var calls []string
	err := probeMac(context.Background(), t.TempDir(), LinkHealth{Device: "aabbccdd", First: true, Fresh: true}, func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 1 {
			return nil, context.DeadlineExceeded
		}
		return []byte(args[len(args)-1] + "\n"), nil
	})
	if err != nil || len(calls) != 3 || !strings.Contains(calls[1], "-O stop") || strings.Contains(calls[2], "ControlPath=none") {
		t.Fatalf("err=%v calls=%q", err, calls)
	}
}
