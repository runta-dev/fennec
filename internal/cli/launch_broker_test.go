package cli

import (
	"context"
	"fennec/internal/launcher"
	cloudruntime "fennec/internal/runtime"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProjectLaunchReturnsActionableError(t *testing.T) {
	original := brokerProjectCommand
	t.Cleanup(func() { brokerProjectCommand = original })
	brokerProjectCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "echo 'cloud agent model is not configured' >&2; exit 1")
	}
	_, err := launchBrokerProject(context.Background(), "fennec", brokerConfiguration{}, launchProjectRequest{}, launcher.LaunchIntent{}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "cloud agent model is not configured") {
		t.Fatal("project launch error was hidden", err)
	}
}

func TestBrokerEnforcesParentGrants(t *testing.T) {
	root := t.TempDir()
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "src")
	os.Mkdir(sub, 0700)
	cfg := brokerConfiguration{Token: "parent-token", RuntimeID: "parent-runtime", Device: "device", Agents: []string{"codex"}, Roots: []string{root}}
	intent := launcher.LaunchIntent{RequestID: strings.Repeat("a", 32), Agent: "codex", Directory: sub}
	req, err := brokerRequest(cfg, intent)
	if err != nil || req.Token != cfg.Token || req.RuntimeID != cfg.RuntimeID || req.Version != "" {
		t.Fatal("parent identity not preserved", err)
	}
	narrow := cfg
	narrow.Roots = []string{sub}
	if _, err := brokerRequest(narrow, intent); err == nil {
		t.Fatal("subdirectory grant expanded to repository root")
	}
	intent.Agent = "pi"
	if _, err = brokerRequest(cfg, intent); err == nil {
		t.Fatal("disabled agent accepted")
	}
	intent.Agent = "codex"
	intent.Directory = t.TempDir()
	if _, err = brokerRequest(cfg, intent); err == nil {
		t.Fatal("ungranted directory accepted")
	}
	link := filepath.Join(root, "escape")
	os.Symlink(intent.Directory, link)
	intent.Directory = link
	if _, err = brokerRequest(cfg, intent); err == nil {
		t.Fatal("symlink bypassed grant")
	}
}

func TestBrokerRejectsBroadHomeGrant(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "project")
	os.MkdirAll(root, 0700)
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	cfg := brokerConfiguration{Token: "test", RuntimeID: "r", Device: "d", Agents: []string{"codex"}, Roots: []string{home}}
	intent := launcher.LaunchIntent{RequestID: strings.Repeat("a", 32), Agent: "codex", Directory: root}
	if _, err := brokerRequest(cfg, intent); err == nil {
		t.Fatal("home-wide grant accepted")
	}
	cfg.Roots = []string{root}
	if _, err := brokerRequest(cfg, intent); err != nil {
		t.Fatal("scoped project rejected", err)
	}
}

func TestSelectedButUnreadyAgentCannotLaunch(t *testing.T) {
	root := t.TempDir()
	if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	cfg := brokerConfiguration{Token: "parent", RuntimeID: "runtime", Device: "device", Agents: []string{"claude"}, Selected: []string{"claude", "opencode"}, Roots: []string{root}}
	request := launcher.LaunchIntent{RequestID: strings.Repeat("c", 32), Agent: "claude", Directory: root}
	if _, err := brokerRequest(cfg, request); err != nil {
		t.Fatal("ready peer blocked", err)
	}
	request.Agent = "opencode"
	if _, err := brokerRequest(cfg, request); err == nil || !strings.Contains(err.Error(), "model or runtime is not ready") {
		t.Fatal("unready selection was authorized or misreported as disabled", err)
	}
	path := filepath.Join(root, "takeover.json")
	if err := launcher.PublishEnabled(path, cfg.Selected); err != nil {
		t.Fatal(err)
	}
	selected, err := launcher.EnabledAgents(path)
	if err != nil || !selected["opencode"] || !selected["claude"] {
		t.Fatal("unready agent silently changed to local", selected, err)
	}
}

func TestAgentTakeoverDiscoversEachSessionProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := brokerConfiguration{Token: "test", RuntimeID: "runtime", Device: "device", Agents: []string{"claude"}, AutoProjects: true}
	for _, name := range []string{"app", "sdk"} {
		root := filepath.Join(home, name)
		os.Mkdir(root, 0700)
		if err := exec.Command("git", "-C", root, "init", "-q").Run(); err != nil {
			t.Fatal(err)
		}
		intent := launcher.LaunchIntent{RequestID: strings.Repeat("a", 32), Agent: "claude", Directory: root}
		if req, err := brokerRequest(cfg, intent); err != nil || !req.CloudWorkspace {
			t.Fatal("agent startup must not wait for implicit sync", err)
		}
	}
	if err := exec.Command("git", "-C", home, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	intent := launcher.LaunchIntent{RequestID: strings.Repeat("b", 32), Agent: "claude", Directory: home}
	if request, err := brokerRequest(cfg, intent); err != nil || !request.CloudWorkspace {
		t.Fatal("home must launch without whole-home sync", err)
	}
	intent.Agent = "codex"
	intent.Directory = filepath.Join(home, "app")
	if _, err := brokerRequest(cfg, intent); err == nil {
		t.Fatal("disabled agent accepted")
	}
}

func TestNonGitSessionUsesCloudWorkspace(t *testing.T) {
	root := t.TempDir()
	cfg := brokerConfiguration{Token: "test", RuntimeID: "r", Device: "d", Agents: []string{"claude"}, AutoProjects: true}
	req, err := brokerRequest(cfg, launcher.LaunchIntent{RequestID: strings.Repeat("d", 32), Agent: "claude", Directory: root})
	if err != nil || !req.CloudWorkspace {
		t.Fatal(req, err)
	}
}

// FEN-773: a run started with no terminal attached reaches the cloud marked,
// so session lists leave it out.
func TestBrokerCloudLaunchCarriesBackground(t *testing.T) {
	intent := launcher.LaunchIntent{RequestID: "graceful-copper", Agent: "codex", Arguments: []string{"exec", "hi"}, Background: true}
	launch := brokerCloudLaunch(brokerConfiguration{Device: "5d4282fd"}, launchProjectRequest{Directory: "/Users/me"}, intent)
	if !launch.Background || launch.ID != intent.RequestID || launch.LocalDirectory != "/Users/me" || launch.Device != "5d4282fd" || len(launch.Arguments) != 2 {
		t.Fatalf("launch %+v", launch)
	}
	intent.Background = false
	if brokerCloudLaunch(brokerConfiguration{}, launchProjectRequest{}, intent).Background {
		t.Fatal("interactive run marked background")
	}
}

// FEN-1316: the Get started click's attempt ID reaches the cloud launch as a
// label; a run without one, or with a malformed one, sets no label.
func TestBrokerCloudLaunchCarriesAttempt(t *testing.T) {
	const attempt = "3f2b8c1e-5a7d-4e9f-8b1c-2d3e4f5a6b7c"
	intent := launcher.LaunchIntent{RequestID: "graceful-copper", Agent: "claude", Attempt: attempt}
	if got := brokerCloudLaunch(brokerConfiguration{}, launchProjectRequest{}, intent).Labels[cloudruntime.AttemptLabel]; got != attempt {
		t.Fatalf("attempt label = %q", got)
	}
	for _, bad := range []string{"", "not-an-id"} {
		intent.Attempt = bad
		if labels := brokerCloudLaunch(brokerConfiguration{}, launchProjectRequest{}, intent).Labels; len(labels) != 0 {
			t.Fatalf("labels for %q = %v", bad, labels)
		}
	}
}

func TestBrokerSaysWhyALaunchIsRefused(t *testing.T) {
	root := t.TempDir()
	intent := launcher.LaunchIntent{RequestID: strings.Repeat("b", 32), Agent: "codex", Directory: root}
	for name, c := range map[string]struct {
		config brokerConfiguration
		want   string
	}{
		"not taken over":  {brokerConfiguration{Roots: []string{root}}, "run `fen takeover codex on`"},
		"needs a sign-in": {brokerConfiguration{Roots: []string{root}, Selected: []string{"codex"}, Waiting: map[string]string{"codex": "consent_required"}}, "run `fen agent login codex`"},
		"needs a login":   {brokerConfiguration{Roots: []string{root}, Selected: []string{"codex"}, Waiting: map[string]string{"codex": "credentials_required"}}, "run `fen agent login codex`"},
		"still preparing": {brokerConfiguration{Roots: []string{root}, Selected: []string{"codex"}}, "run `fen runtime retry`"},
	} {
		_, err := brokerRequest(c.config, intent)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it to say %q", name, err, c.want)
		}
		if err != nil && runtime.GOOS != "darwin" && strings.Contains(err.Error(), "Mac") {
			t.Errorf("%s: %v names a Mac on %s", name, err, runtime.GOOS)
		}
	}
}
