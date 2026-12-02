package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/cloudtarget"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// followUpFixture runs a daemon whose preparation passes mirror the production
// ones: they take the agent inventory from the selected computer's saved
// takeover preferences, record it, configure the cloud and publish
// route_results through the daemon's event handler.
type followUpFixture struct {
	s          *daemonServices
	controller *controlplane.Controller
	passes     chan []string
	count      atomic.Int32
	snapshot   chan struct{}
	release    chan struct{}
}

func newFollowUpFixture(t *testing.T, ctx context.Context, blockFirst bool) *followUpFixture {
	t.Helper()
	manager := account.New(ctx, serviceCredentials{}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	lifecycle, _, epoch, _ := manager.Session()

	// The cloud computer has both binaries and a completed Codex cloud login,
	// but no credentials were copied from this Mac.
	cloud, bin := t.TempDir(), t.TempDir()
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{filepath.Join(bin, "codex"), filepath.Join(bin, "cursor-agent"), filepath.Join(cloud, ".local/fennec/node/bin/node"), filepath.Join(cloud, ".local/bin/herdr-core")} {
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(truePath, link); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	login := setup.NativeLogin{ID: "login-fixture", Agent: "codex"}
	if err := setup.PrepareNativeLogin(ctx, cloud, login); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(cloud, ".local/fennec/native-logins", login.ID, "codex/auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auth, []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"cloud-account"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := setup.ActivateNativeLogin(ctx, cloud, login); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	f := &followUpFixture{s: newDaemonServices(home, manager), passes: make(chan []string, 4), snapshot: make(chan struct{}), release: make(chan struct{})}
	s := f.s
	s.ctx, s.epoch = lifecycle, epoch
	s.config = brokerConfiguration{RuntimeID: "owned"}
	s.selected, s.ready = map[string]bool{}, map[string]bool{}
	s.brokerReady, s.brokerRunning = true, true

	f.controller = &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{}}
	f.controller.Prepare = func(ctx context.Context, _ account.Principal, _ io.Writer) error {
		number := f.count.Add(1)
		s.setInventory(epoch, true, nil)
		defer s.setInventory(epoch, false, nil)
		// The same inventory rule as prepareRuntime, taken from the selected
		// computer's preferences file at the start of the pass.
		agents := preparedAgentIDs([]string{"codex", "cursor"}, map[string]bool{"cursor": true}, savedTakeoverAgents(cloudtarget.TakeoverPreferencesPath(home), "owned"))
		s.setInventory(epoch, true, agents)
		if number == 1 && blockFirst {
			close(f.snapshot)
			select {
			case <-f.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		files := map[string]string{"env.json": base64.StdEncoding.EncodeToString([]byte(`{}`))}
		result, err := setup.ReconfigureRuntime(ctx, cloud, setup.RuntimeConfiguration{Accounts: setup.ModelAccountsRequest{Version: 1, Native: true, Agents: agents, Files: files}})
		if err != nil || result.NeedsSetup {
			t.Errorf("configuration: %+v %v", result, err)
		}
		routes, _ := json.Marshal(result.Routes)
		results, _ := json.Marshal(string(routes))
		s.runtimeEvent(epoch, map[string]json.RawMessage{"type": json.RawMessage(`"route_results"`), "runtime_id": json.RawMessage(`"owned"`), "results": results})
		f.passes <- agents
		return nil
	}
	return f
}

func (f *followUpFixture) setTakeover(t *testing.T, ctx context.Context, agent string, enabled bool) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"agent": agent, "enabled": enabled})
	if _, err := f.s.handlers(f.controller)["takeover.set"](ctx, raw); err != nil {
		t.Fatal(err)
	}
}

func (f *followUpFixture) codexReady() bool {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.ready["codex"]
}

// A takeover agent enabled after a preparation captured its inventory must
// still reach route_results: the running pass cannot see it, so a follow-up
// pass has to be queued instead of dropped.
func TestEnablingAgentDuringPreparationQueuesFollowUp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ready bool
	}{
		{"never configured", false},
		// Codex was configured and then disabled, which leaves the last
		// published readiness intact. A pass that snapshots an inventory
		// without it must not let the stale readiness skip the follow-up.
		{"previously configured", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newFollowUpFixture(t, ctx, true)
			if tc.ready {
				f.s.ready["codex"] = true
				f.setTakeover(t, ctx, "codex", true)
				f.setTakeover(t, ctx, "codex", false)
			}
			if _, err := f.controller.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			<-f.snapshot
			f.setTakeover(t, ctx, "codex", true)
			close(f.release)

			first := <-f.passes
			if len(first) != 1 || first[0] != "cursor" {
				t.Fatalf("first pass inventory = %v", first)
			}
			select {
			case second := <-f.passes:
				if len(second) != 2 || second[0] != "codex" {
					t.Fatalf("follow-up inventory = %v", second)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("enabling an agent missing from the running pass queued no follow-up preparation")
			}
			if !f.codexReady() {
				t.Fatal("codex is absent from the published route_results")
			}
			time.Sleep(200 * time.Millisecond)
			if n := f.count.Load(); n != 2 {
				t.Fatalf("passes = %d, want 2", n)
			}
		})
	}
}

// With no pass running, readiness already published is enough: enabling an
// agent that is ready queues no preparation.
func TestEnablingReadyAgentWhileIdleQueuesNoPass(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newFollowUpFixture(t, ctx, false)
	f.s.ready["codex"] = true
	f.setTakeover(t, ctx, "codex", true)
	time.Sleep(300 * time.Millisecond)
	if n := f.count.Load(); n != 0 {
		t.Fatalf("passes = %d, want 0", n)
	}
}
