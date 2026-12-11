package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/fenbase"
	"fennec/internal/account"
	"fennec/internal/audit"
	"fennec/internal/control"
	"fennec/internal/fenbaselink"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFenbaseSettingDefaultsOffAndPersists(t *testing.T) {
	home := t.TempDir()
	settings := newDesktopSettings(home)
	view := desktopSettingsResponse(home, settings.value, audit.Summary{})
	if view["fenbase"] != false {
		t.Fatalf("fresh install fenbase = %v, want false", view["fenbase"])
	}
	if view["fenbase_hosted_create"] != false {
		t.Fatalf("fresh install fenbase_hosted_create = %v, want false", view["fenbase_hosted_create"])
	}

	// settings.import must not enable Fenbase.
	if _, err := settings.set(true)(context.Background(), json.RawMessage(`{"fenbase":true}`)); err != nil {
		t.Fatal(err)
	}
	if settings.fenbaseEnabled() {
		t.Fatal("settings.import enabled fenbase")
	}

	// Explicit settings.set enables and persists across restart, while hosted create stays off.
	if _, err := settings.set(false)(context.Background(), json.RawMessage(`{"fenbase":true}`)); err != nil {
		t.Fatal(err)
	}
	restored := newDesktopSettings(home)
	view = desktopSettingsResponse(home, restored.value, audit.Summary{})
	if view["fenbase"] != true {
		t.Fatalf("restarted fenbase = %v, want true", view["fenbase"])
	}
	if view["fenbase_hosted_create"] != false {
		t.Fatalf("fenbase_hosted_create = %v, want false even when fenbase=true", view["fenbase_hosted_create"])
	}

	// Turning it back off persists.
	if _, err := restored.set(false)(context.Background(), json.RawMessage(`{"fenbase":false}`)); err != nil {
		t.Fatal(err)
	}
	if newDesktopSettings(home).fenbaseEnabled() {
		t.Fatal("turning fenbase off did not persist")
	}
}

func TestFenbaseDisabledMatrixZeroReadsConnectionsOrRPCs(t *testing.T) {
	switchCases := []struct {
		name         string
		settingsJSON string
	}{
		{
			name:         "switch_missing_upgrade",
			settingsJSON: `{"revision":4,"theme":"dark","language":"en-US","initialized":true}`,
		},
		{
			name:         "switch_false",
			settingsJSON: `{"revision":4,"theme":"dark","language":"en-US","initialized":true,"fenbase":false}`,
		},
	}

	configCases := []string{
		"no_config",
		"valid_legacy_config",
		"bad_json",
		"env_overrides",
	}

	fenbaseMethods := []struct {
		method string
		params string
	}{
		{method: "fenbase.status", params: `{}`},
		{method: "fenbase.connect", params: `{"uri":"fennec://alice:secret@127.0.0.1:7443/demo","insecure_loopback":true}`},
		{method: "fenbase.use", params: `{"name":"legacy"}`},
		{method: "fenbase.logout", params: `{"name":"legacy"}`},
		{method: "fenbase.reload", params: `{}`},
		{method: "fenbase.call", params: `{"op":"sessions.list"}`},
		{method: "fenbase.hosted.create", params: `{}`},
	}

	for _, sw := range switchCases {
		for _, cfgCase := range configCases {
			t.Run(sw.name+"/"+cfgCase, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv(fenbaselink.EnvConfig, "")
				t.Setenv(fenbaselink.EnvURI, "")
				t.Setenv(fenbaselink.EnvContext, "")

				var hits atomic.Int64
				probeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.WriteHeader(http.StatusInternalServerError)
				}))
				defer probeServer.Close()
				parsedProbe, err := url.Parse(probeServer.URL)
				if err != nil {
					t.Fatal(err)
				}
				probeURI := "fennec://alice:secret@" + parsedProbe.Host + "/demo"

				settingsPath := filepath.Join(home, ".config/fennec/settings.json")
				if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(settingsPath, []byte(sw.settingsJSON), 0o600); err != nil {
					t.Fatal(err)
				}

				watchedFiles := map[string][]byte{}
				recordFile := func(path string) {
					t.Helper()
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("read %s: %v", path, err)
					}
					watchedFiles[path] = data
				}

				switch cfgCase {
				case "no_config":
				case "valid_legacy_config":
					if _, err := fenbaselink.Login(home, probeURI, "legacy", true, "manual"); err != nil {
						t.Fatal(err)
					}
					recordFile(fenbaselink.ConfigPath(home))
					recordFile(fenbaselink.CredentialsPath(home))
				case "bad_json":
					cfgPath := filepath.Join(home, ".config/fennec/fenbase/config.json")
					credPath := filepath.Join(home, ".config/fennec/fenbase/config.credentials.json")
					if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(cfgPath, []byte(`{not valid json`), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(credPath, []byte(`{also broken`), 0o600); err != nil {
						t.Fatal(err)
					}
					recordFile(cfgPath)
					recordFile(credPath)
				case "env_overrides":
					customCfg := filepath.Join(t.TempDir(), "custom-fenbase.json")
					t.Setenv(fenbaselink.EnvConfig, customCfg)
					if _, err := fenbaselink.Login(home, probeURI, "env-ctx", true, "manual"); err != nil {
						t.Fatal(err)
					}
					recordFile(customCfg)
					recordFile(strings.TrimSuffix(customCfg, ".json") + ".credentials.json")
					t.Setenv(fenbaselink.EnvURI, probeURI)
					t.Setenv(fenbaselink.EnvContext, "env-ctx")
				}

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
				if settings.fenbaseEnabled() {
					t.Fatalf("expected fenbase disabled for %s", sw.name)
				}
				manager := account.New(ctx, account.FileCredentials{Path: filepath.Join(home, "creds")}, "")
				services := newDaemonServices(home, manager)
				controller := registerControlApplication(ctx, services, "/bin/true", settings, audit.NewStore(home))

				// Session hooks must not be installed when disabled.
				if services.activeFenbase() != nil {
					t.Fatal("services.fenbase must be nil when disabled")
				}
				if controller.FenbaseSession != nil {
					t.Fatal("controller.FenbaseSession must be nil when disabled")
				}
				if controller.FenbaseActive != nil {
					t.Fatal("controller.FenbaseActive must be nil when disabled")
				}

				handlers := controller.Handlers()

				// settings.get must report both capabilities off.
				gotSettings, err := handlers["settings.get"](ctx, json.RawMessage(`{}`))
				if err != nil {
					t.Fatalf("settings.get failed: %v", err)
				}
				settingsMap := gotSettings.(map[string]any)
				if settingsMap["fenbase"] != false || settingsMap["fenbase_hosted_create"] != false {
					t.Fatalf("unexpected settings capabilities: fenbase=%v hosted=%v", settingsMap["fenbase"], settingsMap["fenbase_hosted_create"])
				}

				// All fenbase.* RPCs must return fenbase_disabled without touching disk or network.
				for _, tc := range fenbaseMethods {
					_, err := handlers[tc.method](ctx, json.RawMessage(tc.params))
					var fault *control.Fault
					if !errors.As(err, &fault) || fault.Code != "fenbase_disabled" {
						t.Fatalf("%s returned %v, want fenbase_disabled fault", tc.method, err)
					}
				}

				// sessions.list must still require Runta login (not bypassed by Fenbase).
				var fault *control.Fault
				if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "login_required" {
					t.Fatalf("sessions.list returned %v, want login_required", err)
				}

				// sessions.wait must still follow the Runta path (not_ready when no broker).
				if _, err := handlers["sessions.wait"](ctx, json.RawMessage(`{"wait_ms":10}`)); !errors.As(err, &fault) || fault.Code != "not_ready" {
					t.Fatalf("sessions.wait returned %v, want not_ready", err)
				}

				// sessions.start must still follow the Runta path (launch_failed, not Fenbase's not_supported).
				if _, err := handlers["sessions.start"](ctx, json.RawMessage(`{"agent":"shell"}`)); !errors.As(err, &fault) || fault.Code != "launch_failed" {
					t.Fatalf("sessions.start returned %v, want launch_failed", err)
				}

				// Direct installFenbase check: zero Stamp/LoadConfig/ResolveCurrent calls (stamp stays empty, link stays nil).
				probeCtrl := installFenbase(ctx, newDaemonServices(home, manager), controller, settings)
				if probeCtrl.stamp != "" || probeCtrl.current() != nil {
					t.Fatalf("disabled installFenbase touched config or created link: stamp=%q link=%v", probeCtrl.stamp, probeCtrl.current())
				}

				// Give any accidental background dialer a moment, then assert zero HTTP hits.
				time.Sleep(25 * time.Millisecond)
				if got := hits.Load(); got != 0 {
					t.Fatalf("Fenbase server received %d requests while disabled", got)
				}

				// Verify no_config did not create ~/.config/fennec/fenbase.
				if cfgCase == "no_config" {
					if _, err := os.Stat(filepath.Join(home, ".config/fennec/fenbase")); !os.IsNotExist(err) {
						t.Fatalf("disabled daemon created fenbase config directory: err=%v", err)
					}
				}

				// Verify existing Fenbase files were neither modified nor deleted.
				for path, before := range watchedFiles {
					after, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("file %s disappeared or unreadable: %v", path, err)
					}
					if !bytes.Equal(before, after) {
						t.Fatalf("file %s was modified while disabled", path)
					}
				}
			})
		}
	}
}

func TestFenbaseHostedCreateAlwaysDisabledAndRuntimeToggle(t *testing.T) {
	home := t.TempDir()
	t.Setenv(fenbaselink.EnvConfig, "")
	t.Setenv(fenbaselink.EnvURI, "")
	t.Setenv(fenbaselink.EnvContext, "")

	store, err := fenbase.OpenStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.AddUser("alice", "fenbase-test-password", true); err != nil {
		t.Fatal(err)
	}
	var user fenbase.User
	for _, candidate := range store.Snapshot().Users {
		if candidate.Name == "alice" {
			user = candidate
			break
		}
	}
	ws, err := store.CreateWorkspace(user, "demo")
	if err != nil {
		t.Fatal(err)
	}
	server := fenbase.NewServer(store, fenbase.Config{
		InsecureLoopback: true,
		HBA:              []fenbase.HBARule{{CIDR: "127.0.0.1/32", User: "*", Workspace: "*", Method: "scram-sha-256"}},
	})
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	defer server.Close()

	parsed, err := url.Parse(httpServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	uri := "fennec://alice:fenbase-test-password@" + parsed.Host + "/" + ws.Name
	if _, err := fenbaselink.Login(home, uri, "local-demo", true, "manual"); err != nil {
		t.Fatal(err)
	}
	cfgBefore, err := os.ReadFile(fenbaselink.ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	manager := account.New(ctx, account.FileCredentials{Path: filepath.Join(home, "creds")}, "")
	services := newDaemonServices(home, manager)
	controller := registerControlApplication(ctx, services, "/bin/true", settings, audit.NewStore(home))
	handlers := controller.Handlers()

	// Enable via settings.set RPC.
	res, err := handlers["settings.set"](ctx, json.RawMessage(`{"fenbase":true}`))
	if err != nil {
		t.Fatalf("settings.set fenbase=true failed: %v", err)
	}
	resMap := res.(map[string]any)
	if resMap["fenbase"] != true || resMap["fenbase_hosted_create"] != false {
		t.Fatalf("unexpected settings after enable: %+v", resMap)
	}
	if services.activeFenbase() == nil || controller.FenbaseSession == nil || controller.FenbaseActive == nil {
		t.Fatal("expected Fenbase hooks installed after enabling")
	}

	// fenbase.status works and reports hosting=disabled (never available).
	statusRaw, err := handlers["fenbase.status"](ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("fenbase.status failed when enabled: %v", err)
	}
	snapshot := statusRaw.(fenbaseSnapshot)
	if snapshot.Hosting != "disabled" {
		t.Fatalf("fenbase.status hosting = %q, want disabled", snapshot.Hosting)
	}
	if !snapshot.Configured || snapshot.Context != "local-demo" {
		t.Fatalf("expected configured context local-demo, got %+v", snapshot)
	}

	// fenbase.hosted.create stays disabled even when Fenbase is enabled.
	var fault *control.Fault
	if _, err := handlers["fenbase.hosted.create"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "fenbase_hosted_disabled" {
		t.Fatalf("fenbase.hosted.create = %v, want fenbase_hosted_disabled", err)
	}

	// CLI fen context create is also disabled.
	var cliOut bytes.Buffer
	if err := fenContextCreate(home, nil, &cliOut); err == nil || !strings.Contains(strings.ToLower(err.Error()), "disabled") {
		t.Fatalf("fenContextCreate = %v, want disabled error", err)
	}

	// Disable again via settings.set RPC: hooks removed, link closed, files preserved.
	if _, err := handlers["settings.set"](ctx, json.RawMessage(`{"fenbase":false}`)); err != nil {
		t.Fatalf("settings.set fenbase=false failed: %v", err)
	}
	if services.activeFenbase() != nil || controller.FenbaseSession != nil || controller.FenbaseActive != nil {
		t.Fatal("expected Fenbase hooks cleared after disabling")
	}
	if _, err := handlers["fenbase.status"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "fenbase_disabled" {
		t.Fatalf("fenbase.status after disable = %v, want fenbase_disabled", err)
	}
	cfgAfter, err := os.ReadFile(fenbaselink.ConfigPath(home))
	if err != nil {
		t.Fatalf("config file missing after disable: %v", err)
	}
	if !bytes.Equal(cfgBefore, cfgAfter) {
		t.Fatal("config file modified after disabling Fenbase")
	}
}

func TestFenSettingsFenbaseHiddenFromHelp(t *testing.T) {
	if strings.Contains(fenControlHelp, "settings fenbase") || strings.Contains(fenControlHelp, "fenbase on|off") {
		t.Fatal("fen settings fenbase must not appear in fenControlHelp")
	}
	var out bytes.Buffer
	handled, err := fenControlCommand([]string{"settings", "fenbase", "maybe"}, &out)
	if !handled || err == nil || !strings.Contains(err.Error(), "usage: fen settings fenbase on|off") {
		t.Fatalf("fen settings fenbase maybe = handled:%v err:%v", handled, err)
	}
}
