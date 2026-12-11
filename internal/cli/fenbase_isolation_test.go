package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/audit"
	"fennec/internal/control"
	"fennec/internal/fenbaselink"
	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
	"log"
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

func TestFenbaseDisabledNegativeMatrix(t *testing.T) {
	switchCases := []struct {
		name         string
		settingsJSON string
	}{
		{
			name:         "switch_missing_upgrade",
			settingsJSON: `{"revision":4,"theme":"dark","language":"en-US","permission_mode":"ask","initialized":true}`,
		},
		{
			name:         "switch_false",
			settingsJSON: `{"revision":4,"theme":"dark","language":"en-US","permission_mode":"ask","initialized":true,"fenbase":false}`,
		},
	}

	configCases := []string{
		"no_config",
		"valid_legacy_config",
		"bad_json",
		"missing_password",
		"unreadable_credentials",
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
				t.Setenv("HOME", home)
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

				// Seed legacy settings, Runta credentials, and legacy board/session data
				// to verify nothing is migrated or rewritten while Fenbase is disabled.
				type fileSnapshot struct {
					data  []byte
					mtime time.Time
				}
				watchedFiles := map[string]fileSnapshot{}
				seedAndWatch := func(path, content string) {
					t.Helper()
					if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					watchedFiles[path] = fileSnapshot{data: []byte(content), mtime: info.ModTime()}
				}
				watchExisting := func(path string) {
					t.Helper()
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("read %s: %v", path, err)
					}
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					watchedFiles[path] = fileSnapshot{data: data, mtime: info.ModTime()}
				}

				settingsPath := filepath.Join(home, ".config/fennec/settings.json")
				credsPath := filepath.Join(home, ".config/fennec/credentials.json")
				boardProjectsPath := filepath.Join(home, ".fen/board/projects.json")
				boardRequestPath := filepath.Join(home, ".fen/board/projects/proj-1/requests/REQ-1.json")
				legacySessionsPath := filepath.Join(home, ".config/fennec/sessions.json")

				seedAndWatch(settingsPath, sw.settingsJSON)
				seedAndWatch(credsPath, `{"token":"private-runta-token"}`)
				seedAndWatch(boardProjectsPath, `[{"id":"proj-1","name":"Legacy Project"}]`)
				seedAndWatch(boardRequestPath, `{"id":"REQ-1","title":"Legacy request","status":"working"}`)
				seedAndWatch(legacySessionsPath, `{"sessions":[{"id":"calm-fox","agent":"codex"}]}`)

				var unreadableCredsDir string
				switch cfgCase {
				case "no_config":
				case "valid_legacy_config":
					if _, err := fenbaselink.Login(home, probeURI, "legacy", true, "manual"); err != nil {
						t.Fatal(err)
					}
					watchExisting(fenbaselink.ConfigPath(home))
					watchExisting(fenbaselink.CredentialsPath(home))
				case "bad_json":
					cfgPath := filepath.Join(home, ".config/fennec/fenbase/config.json")
					credPath := filepath.Join(home, ".config/fennec/fenbase/config.credentials.json")
					seedAndWatch(cfgPath, `{not valid json`)
					seedAndWatch(credPath, `{also broken`)
				case "missing_password":
					cfgPath := filepath.Join(home, ".config/fennec/fenbase/config.json")
					credPath := filepath.Join(home, ".config/fennec/fenbase/config.credentials.json")
					seedAndWatch(cfgPath, `{"current-context":"legacy","contexts":[{"name":"legacy","server":"fennec://alice@`+parsedProbe.Host+`/demo","insecure_loopback":true}]}`)
					seedAndWatch(credPath, `{"passwords":{}}`)
				case "unreadable_credentials":
					cfgPath := filepath.Join(home, ".config/fennec/fenbase/config.json")
					credPath := filepath.Join(home, ".config/fennec/fenbase/config.credentials.json")
					seedAndWatch(cfgPath, `{"current-context":"legacy","contexts":[{"name":"legacy","server":"fennec://alice@`+parsedProbe.Host+`/demo","insecure_loopback":true}]}`)
					// Use a 0000 directory at the credentials path so both os.ReadFile (even
					// under root) and loadCredentials' regular-file/perm check fail if read.
					if err := os.MkdirAll(credPath, 0o000); err != nil {
						t.Fatal(err)
					}
					unreadableCredsDir = credPath
					t.Cleanup(func() { _ = os.Chmod(credPath, 0o700) })
				case "env_overrides":
					customCfg := filepath.Join(t.TempDir(), "custom-fenbase.json")
					t.Setenv(fenbaselink.EnvConfig, customCfg)
					if _, err := fenbaselink.Login(home, probeURI, "env-ctx", true, "manual"); err != nil {
						t.Fatal(err)
					}
					watchExisting(customCfg)
					watchExisting(strings.TrimSuffix(customCfg, ".json") + ".credentials.json")
					t.Setenv(fenbaselink.EnvURI, probeURI)
					t.Setenv(fenbaselink.EnvContext, "env-ctx")
				}

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
				if settings.fenbaseEnabled() {
					t.Fatalf("expected fenbase disabled for %s", sw.name)
				}
				manager := account.New(ctx, account.FileCredentials{Path: credsPath}, "")
				if err := manager.Restore(ctx); err != nil {
					t.Fatalf("restore Runta credentials: %v", err)
				}
				services := newDaemonServices(home, manager)
				controller := registerControlApplication(ctx, services, "/bin/true", settings, audit.NewStore(home))
				handlers := controller.Handlers()

				// 1. settings.get reports both Fenbase capabilities off.
				gotSettings, err := handlers["settings.get"](ctx, json.RawMessage(`{}`))
				if err != nil {
					t.Fatalf("settings.get failed: %v", err)
				}
				settingsMap := gotSettings.(map[string]any)
				if settingsMap["fenbase"] != false || settingsMap["fenbase_hosted_create"] != false {
					t.Fatalf("unexpected capabilities: fenbase=%v hosted=%v", settingsMap["fenbase"], settingsMap["fenbase_hosted_create"])
				}

				// 2. All fenbase.* RPCs return fenbase_disabled without touching disk or network.
				var fault *control.Fault
				for _, tc := range fenbaseMethods {
					if _, err := handlers[tc.method](ctx, json.RawMessage(tc.params)); !errors.As(err, &fault) || fault.Code != "fenbase_disabled" {
						t.Fatalf("%s returned %v, want fenbase_disabled", tc.method, err)
					}
				}

				// 3. Ordinary sessions.* route to the legacy Runta handler (authenticated
				// principal reaches Runta's runtime_unavailable check, never Fenbase).
				sessionCalls := []struct {
					method string
					params string
				}{
					{"sessions.list", `{}`},
					{"sessions.refresh", `{}`},
					{"sessions.read", `{"session_id":"calm-fox"}`},
					{"sessions.send", `{"session_id":"calm-fox","text":"hello"}`},
					{"sessions.stop", `{"session_id":"calm-fox"}`},
					{"sessions.resume", `{"session_id":"calm-fox"}`},
				}
				for _, tc := range sessionCalls {
					if _, err := handlers[tc.method](ctx, json.RawMessage(tc.params)); !errors.As(err, &fault) || fault.Code != "runtime_unavailable" {
						t.Fatalf("%s(%s) = %v, want legacy Runta runtime_unavailable fault", tc.method, tc.params, err)
					}
				}

				// sessions.wait and sessions.start stay on the legacy Runta path.
				if _, err := handlers["sessions.wait"](ctx, json.RawMessage(`{"wait_ms":10}`)); !errors.As(err, &fault) || fault.Code != "not_ready" {
					t.Fatalf("sessions.wait = %v, want legacy not_ready", err)
				}
				if _, err := handlers["sessions.start"](ctx, json.RawMessage(`{"agent":"shell"}`)); !errors.As(err, &fault) || fault.Code != "launch_failed" {
					t.Fatalf("sessions.start = %v, want legacy launch_failed", err)
				}

				// Ordinary CLI attach/login/logout are not intercepted by Fenbase.
				for _, args := range [][]string{{"calm-fox"}, {"--json", "calm-fox"}, {"--after", "1", "calm-fox"}} {
					if fenbaseAttachWanted(home, args) {
						t.Fatalf("fenbaseAttachWanted(%v) = true while disabled", args)
					}
				}
				for _, args := range []string{"attach", "attach calm-fox", "login", "logout"} {
					var out bytes.Buffer
					if handled, err := fenbaseDispatch(strings.Fields(args), &out); handled || err != nil || out.Len() != 0 {
						t.Fatalf("fenbaseDispatch(%q) intercepted: handled=%v err=%v out=%q", args, handled, err, out.String())
					}
				}

				// 4. installFenbase did not read config or create a Link.
				probeCtrl := installFenbase(ctx, newDaemonServices(home, manager), controller, settings)
				if probeCtrl.stamp != "" || probeCtrl.current() != nil {
					t.Fatalf("disabled installFenbase touched config or created link: stamp=%q link=%v", probeCtrl.stamp, probeCtrl.current())
				}

				// 5. Zero Fenbase dials or retries.
				time.Sleep(25 * time.Millisecond)
				if got := hits.Load(); got != 0 {
					t.Fatalf("Fenbase probe server received %d requests while disabled", got)
				}

				// 6. No ~/.config/fennec/fenbase created for no_config, and all watched
				// Fenbase + legacy settings/credentials/board/session files are untouched.
				if cfgCase == "no_config" {
					if _, err := os.Stat(filepath.Join(home, ".config/fennec/fenbase")); !os.IsNotExist(err) {
						t.Fatalf("disabled daemon created fenbase config dir: err=%v", err)
					}
				}
				if unreadableCredsDir != "" {
					info, err := os.Stat(unreadableCredsDir)
					if err != nil || !info.IsDir() {
						t.Fatalf("unreadable credentials directory altered: info=%v err=%v", info, err)
					}
				}
				for path, before := range watchedFiles {
					after, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("watched file %s unreadable: %v", path, err)
					}
					if !bytes.Equal(before.data, after) {
						t.Fatalf("watched file %s modified while disabled:\nbefore: %q\nafter:  %q", path, before.data, after)
					}
					info, err := os.Stat(path)
					if err != nil {
						t.Fatalf("stat %s: %v", path, err)
					}
					if !info.ModTime().Equal(before.mtime) {
						t.Fatalf("watched file %s mtime changed while disabled: %v -> %v", path, before.mtime, info.ModTime())
					}
				}
			})
		}
	}
}

func TestFenbaseUpgradeFromLegacySettingsAndResidualConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(fenbaselink.EnvConfig, "")
	t.Setenv(fenbaselink.EnvURI, "")
	t.Setenv(fenbaselink.EnvContext, "")

	var hits atomic.Int64
	probeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer probeServer.Close()
	parsed, err := url.Parse(probeServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	probeURI := "fennec://alice:secret@" + parsed.Host + "/demo"

	// Legacy pre-fenbase settings fixture (no "fenbase" field).
	settingsPath := filepath.Join(home, ".config/fennec/settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacySettings := `{"revision":7,"theme":"dark","language":"zh-CN","permission_mode":"auto","initialized":true}`
	if err := os.WriteFile(settingsPath, []byte(legacySettings), 0o600); err != nil {
		t.Fatal(err)
	}

	// Residual experimental Fenbase config with active current-context.
	if _, err := fenbaselink.Login(home, probeURI, "residual", true, "manual"); err != nil {
		t.Fatal(err)
	}
	cfgBefore, err := os.ReadFile(fenbaselink.ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	credBefore, err := os.ReadFile(fenbaselink.CredentialsPath(home))
	if err != nil {
		t.Fatal(err)
	}

	// First boot after upgrade: switch must default off despite residual config.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if settings.fenbaseEnabled() {
		t.Fatal("upgrade from legacy settings auto-enabled fenbase")
	}
	manager := account.New(ctx, account.FileCredentials{Path: filepath.Join(home, "creds")}, "")
	services := newDaemonServices(home, manager)
	controller := registerControlApplication(ctx, services, "/bin/true", settings, audit.NewStore(home))
	handlers := controller.Handlers()

	got, err := handlers["settings.get"](ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("settings.get: %v", err)
	}
	view := got.(map[string]any)
	if view["fenbase"] != false || view["fenbase_hosted_create"] != false {
		t.Fatalf("upgrade settings capabilities = fenbase:%v hosted:%v, want false/false", view["fenbase"], view["fenbase_hosted_create"])
	}
	if view["theme"] != "dark" || view["language"] != "zh-CN" {
		t.Fatalf("legacy settings lost on upgrade: %+v", view)
	}

	// Saving an ordinary setting must not flip fenbase on.
	if _, err := handlers["settings.set"](ctx, json.RawMessage(`{"theme":"light"}`)); err != nil {
		t.Fatalf("settings.set theme: %v", err)
	}

	// Simulate daemon restart after saving ordinary settings.
	restartedSettings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if restartedSettings.fenbaseEnabled() {
		t.Fatal("fenbase auto-enabled after saving ordinary setting and restarting")
	}
	restartedServices := newDaemonServices(home, manager)
	restartedCtrl := registerControlApplication(ctx, restartedServices, "/bin/true", restartedSettings, audit.NewStore(home))
	restartedView, err := restartedCtrl.Handlers()["settings.get"](ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("restarted settings.get: %v", err)
	}
	if restartedView.(map[string]any)["fenbase"] != false || restartedView.(map[string]any)["theme"] != "light" {
		t.Fatalf("unexpected restarted settings: %+v", restartedView)
	}

	time.Sleep(25 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatalf("residual Fenbase server was dialed %d times after upgrade", hits.Load())
	}
	cfgAfter, _ := os.ReadFile(fenbaselink.ConfigPath(home))
	credAfter, _ := os.ReadFile(fenbaselink.CredentialsPath(home))
	if !bytes.Equal(cfgBefore, cfgAfter) || !bytes.Equal(credBefore, credAfter) {
		t.Fatal("residual Fenbase config or credentials modified during upgrade")
	}
}

func TestFenbaseDisabledTelemetryMatchesMainAndRedactsSecrets(t *testing.T) {
	const secretPass = "super-secret-fenbase-pass-9876"
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(fenbaselink.EnvConfig, "")
	t.Setenv(fenbaselink.EnvContext, "")

	fbSrv := startTestFenbaseServer(t, "demo")
	parsed, err := url.Parse(fbSrv.httpServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	secretURI := "fennec://alice:" + secretPass + "@" + parsed.Host + "/demo"
	t.Setenv(fenbaselink.EnvURI, secretURI)

	// Capture both telemetry events and standard library logs.
	telemetryReceiver := telemetrytest.Start(t)
	var logBuf bytes.Buffer
	origLogOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origLogOut)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	manager := account.New(ctx, account.FileCredentials{Path: filepath.Join(home, "creds")}, "")
	services := newDaemonServices(home, manager)
	controller := registerControlApplication(ctx, services, "/bin/true", settings, audit.NewStore(home))
	telemetry.SetUser("11111111-2222-4333-8444-555555555555")
	t.Cleanup(func() { telemetry.SetUser("") })
	handlers := controller.Handlers()

	// 1. Disabled sessions.start for an agent emits the exact same onboarding
	// events as main (start + failed/launch_failed), and shell emits none.
	var fault *control.Fault
	if _, err := handlers["sessions.start"](ctx, json.RawMessage(`{"agent":"codex"}`)); !errors.As(err, &fault) || fault.Code != "launch_failed" {
		t.Fatalf("sessions.start(codex) = %v, want launch_failed", err)
	}
	events := telemetryReceiver.Take()
	var startCount, failedCount int
	for _, ev := range events {
		if ev["event"] == "onboarding_action" && ev["step"] == "session_request" && ev["agent"] == "codex" {
			switch ev["action"] {
			case "start":
				startCount++
			case "failed":
				failedCount++
			}
		}
	}
	if startCount != 1 || failedCount != 1 {
		t.Fatalf("disabled sessions.start(codex) onboarding events: start=%d failed=%d (events=%+v), want 1/1", startCount, failedCount, events)
	}

	if _, err := handlers["sessions.start"](ctx, json.RawMessage(`{"agent":"shell"}`)); !errors.As(err, &fault) || fault.Code != "launch_failed" {
		t.Fatalf("sessions.start(shell) = %v, want launch_failed", err)
	}
	if shellEvents := telemetryReceiver.Take(); len(shellEvents) != 0 {
		t.Fatalf("disabled sessions.start(shell) emitted unexpected telemetry: %+v", shellEvents)
	}

	// 2. Disabled fenbase.* calls emit zero telemetry and never leak secret URI/password.
	connectPayload := `{"uri":"` + secretURI + `","insecure_loopback":true}`
	for _, tc := range []struct {
		method string
		params string
	}{
		{"fenbase.status", `{}`},
		{"fenbase.connect", connectPayload},
		{"fenbase.hosted.create", `{}`},
	} {
		_, err := handlers[tc.method](ctx, json.RawMessage(tc.params))
		if err != nil && strings.Contains(err.Error(), secretPass) {
			t.Fatalf("%s error leaked password: %v", tc.method, err)
		}
	}
	if fbEvents := telemetryReceiver.Take(); len(fbEvents) != 0 {
		t.Fatalf("disabled fenbase.* RPCs emitted unexpected telemetry: %+v", fbEvents)
	}

	// 3. Even when enabled, failed and succeeded fenbase.connect + fenbase.status
	// must never leak the password or raw user:password@ URI into errors, status,
	// config.json, logs, or telemetry.
	if _, err := handlers["settings.set"](ctx, json.RawMessage(`{"fenbase":true}`)); err != nil {
		t.Fatalf("enable fenbase: %v", err)
	}
	_, badAuthErr := handlers["fenbase.connect"](ctx, json.RawMessage(connectPayload))
	if badAuthErr == nil {
		t.Fatal("expected authentication_failed for wrong password")
	}
	if strings.Contains(badAuthErr.Error(), secretPass) || strings.Contains(badAuthErr.Error(), "alice:"+secretPass) {
		t.Fatalf("fenbase.connect auth error leaked secret: %v", badAuthErr)
	}

	validPayload := `{"uri":"` + fbSrv.uri + `","insecure_loopback":true}`
	statusRes, err := handlers["fenbase.connect"](ctx, json.RawMessage(validPayload))
	if err != nil {
		t.Fatalf("fenbase.connect valid failed: %v", err)
	}
	statusBytes, err := json.Marshal(statusRes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(statusBytes), "fenbase-test-password") || strings.Contains(string(statusBytes), "alice:fenbase-test-password") {
		t.Fatalf("fenbase.connect snapshot leaked password: %s", statusBytes)
	}
	cfgBytes, err := os.ReadFile(fenbaselink.ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfgBytes), "fenbase-test-password") {
		t.Fatalf("config.json leaked password: %s", cfgBytes)
	}

	allTelemetry, _ := json.Marshal(telemetryReceiver.Take())
	for _, needle := range []string{secretPass, "fenbase-test-password", "alice:" + secretPass, "alice:fenbase-test-password"} {
		if strings.Contains(string(allTelemetry), needle) {
			t.Fatalf("telemetry leaked secret %q: %s", needle, allTelemetry)
		}
		if strings.Contains(logBuf.String(), needle) {
			t.Fatalf("logs leaked secret %q: %s", needle, logBuf.String())
		}
	}
}
