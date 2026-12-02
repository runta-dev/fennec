package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A takeover agent enabled after a preparation captured its inventory must
// still reach route_results: the running pass cannot see it, so a follow-up
// pass has to be queued instead of dropped.
func TestEnablingAgentDuringPreparationQueuesFollowUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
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
	s := newDaemonServices(home, manager)
	s.ctx, s.epoch = lifecycle, epoch
	s.config = brokerConfiguration{RuntimeID: "owned"}
	s.selected, s.ready = map[string]bool{}, map[string]bool{}
	s.brokerReady, s.brokerRunning = true, true

	type pass struct {
		agents []string
		routes []setup.RouteResult
	}
	snapshotted, release := make(chan struct{}), make(chan struct{})
	passes := make(chan pass, 4)
	var count int
	controller := &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{}}
	controller.Prepare = func(ctx context.Context, _ account.Principal, _ io.Writer) error {
		count++
		number := count
		// The same inventory rule as prepareRuntime, taken at the start of the pass.
		agents := preparedAgentIDs([]string{"codex", "cursor"}, map[string]bool{"cursor": true}, savedTakeoverAgents(filepath.Join(home, ".config/fennec/takeover-preferences.json"), "owned"))
		if number == 1 {
			close(snapshotted)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		files := map[string]string{"env.json": base64.StdEncoding.EncodeToString([]byte(`{}`))}
		result, err := setup.ReconfigureRuntime(ctx, cloud, setup.RuntimeConfiguration{Accounts: setup.ModelAccountsRequest{Version: 1, Native: true, Agents: agents, Files: files}})
		if err != nil || result.NeedsSetup {
			t.Errorf("configuration: %+v %v", result, err)
		}
		passes <- pass{agents, result.Routes}
		return nil
	}
	if _, err := controller.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	<-snapshotted
	if _, err := s.handlers(controller)["takeover.set"](ctx, json.RawMessage(`{"agent":"codex","enabled":true}`)); err != nil {
		t.Fatal(err)
	}
	close(release)

	first := <-passes
	if len(first.agents) != 1 || first.agents[0] != "cursor" {
		t.Fatalf("first pass inventory = %v", first.agents)
	}
	select {
	case second := <-passes:
		if len(second.agents) != 2 || second.agents[0] != "codex" {
			t.Fatalf("follow-up inventory = %v", second.agents)
		}
		for _, route := range second.routes {
			if route.Agent == "codex" && route.Status == "configured" {
				return
			}
		}
		t.Fatalf("codex was not configured: %+v", second.routes)
	case <-time.After(10 * time.Second):
		t.Fatal("enabling an unready agent queued no follow-up preparation")
	}
}
