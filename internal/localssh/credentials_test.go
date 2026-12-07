package localssh

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"fennec/internal/sandbox"
)

// TestMain lets this test binary act as `fen git-credential-relay`, the
// helper git runs inside an approved escalation.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == GitCredentialRelayCommand {
		if err := RunGitCredentialRelay(os.Args[2:], os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeCredentials struct {
	mu       sync.Mutex
	hosts    []string
	ghCalls  int
	password string
	token    string
}

func (f *fakeCredentials) GitFill(_ context.Context, host, _, _ string) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, host)
	return "octocat", f.password, f.password != ""
}

func (f *fakeCredentials) GHToken(context.Context) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ghCalls++
	return f.token
}

func (f *fakeCredentials) calls() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hosts), f.ghCalls
}

func TestInvokedPrograms(t *testing.T) {
	cases := map[string][]string{
		`cd /repo && GIT_TERMINAL_PROMPT=0 git push origin feature`:    {"cd", "git"},
		`set -e; /opt/homebrew/bin/gh pr create --draft --title "x;y"`: {"set", "gh"},
		`env FOO=1 command git -C /r push`:                             {"git"},
		`sh -c 'git fetch && echo done'`:                               {"git", "echo"},
		`echo "$(gh auth status)"`:                                     {"echo", "gh"},
		`ls ~/Library/Keychains`:                                       {"ls"},
		`echo git push`:                                                {"echo"},
	}
	for command, want := range cases {
		if got := sandbox.InvokedPrograms(command); !reflect.DeepEqual(got, want) {
			t.Errorf("InvokedPrograms(%q) = %v, want %v", command, got, want)
		}
	}
}

func withEnv(t *testing.T, env []string) {
	t.Helper()
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		t.Setenv(name, value)
	}
}

func relayGet(t *testing.T, request string) string {
	t.Helper()
	var out strings.Builder
	if err := RunGitCredentialRelay([]string{"get"}, strings.NewReader(request), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestCredentialRelayOnlyForGitAndGH(t *testing.T) {
	source := &fakeCredentials{password: "pw", token: "tok"}
	for _, command := range []string{"ls ~/Library/Keychains", "curl https://example.com", "echo git push"} {
		if relay := startCredentialRelay(context.Background(), command, "/bin/fen", nil, source); relay != nil {
			relay.Close()
			t.Fatalf("%q got credentials", command)
		}
	}
	if hosts, gh := source.calls(); hosts != 0 || gh != 0 {
		t.Fatalf("credentials were resolved for unrelated commands: %d %d", hosts, gh)
	}
}

func TestCredentialRelayAnswersHTTPSGetForThisCommandOnly(t *testing.T) {
	source := &fakeCredentials{password: "s3cret"}
	relay := startCredentialRelay(context.Background(), "cd /repo && git push origin feature", "/Applications/Fennec.app/Contents/MacOS/fen", []string{"GIT_CONFIG_COUNT=1"}, source)
	if relay == nil {
		t.Fatal("git command got no relay")
	}
	env := strings.Join(relay.Env(), "\n")
	for _, want := range []string{"GIT_CONFIG_KEY_1=credential.helper", "GIT_CONFIG_VALUE_1=\n", "GIT_CONFIG_VALUE_2=!'/Applications/Fennec.app/Contents/MacOS/fen' git-credential-relay", "GIT_CONFIG_COUNT=3"} {
		if !strings.Contains(env+"\n", want) {
			t.Fatalf("env %q lacks %q", env, want)
		}
	}
	if strings.Contains(env, "s3cret") || strings.Contains(env, "GH_TOKEN") {
		t.Fatalf("secret in the command environment: %q", env)
	}
	withEnv(t, relay.Env())

	if got := relayGet(t, "protocol=https\nhost=github.com\n"); got != "username=octocat\npassword=s3cret\n" {
		t.Fatalf("https get = %q", got)
	}
	for _, request := range []string{"protocol=http\nhost=github.com\n", "protocol=https\nhost=evil.com/x\n", "protocol=https\n"} {
		if got := relayGet(t, request); got != "" {
			t.Fatalf("%q answered %q", request, got)
		}
	}
	var out strings.Builder
	RunGitCredentialRelay([]string{"store"}, strings.NewReader("protocol=https\nhost=github.com\nusername=a\npassword=b\n"), &out)
	if out.Len() != 0 {
		t.Fatal("store produced output")
	}
	t.Setenv(credentialTokenEnv, "wrong")
	if got := relayGet(t, "protocol=https\nhost=github.com\n"); got != "" {
		t.Fatalf("wrong token answered %q", got)
	}
	if summary := relay.Summary(); summary != "Fennec supplied credentials: git https://github.com" {
		t.Fatalf("summary %q", summary)
	}
	socket := os.Getenv(credentialSocketEnv)
	relay.Close()
	if _, err := os.Stat(filepath.Dir(socket)); !os.IsNotExist(err) {
		t.Fatal("relay directory survived the command")
	}
	t.Setenv(credentialTokenEnv, relay.token)
	if got := relayGet(t, "protocol=https\nhost=github.com\n"); got != "" {
		t.Fatal("closed relay still answered")
	}
	if hosts, _ := source.calls(); hosts != 1 {
		t.Fatalf("source consulted %d times, want 1", hosts)
	}
}

func TestCredentialRelayGHToken(t *testing.T) {
	source := &fakeCredentials{token: "gho_x"}
	relay := startCredentialRelay(context.Background(), "gh pr create --draft", "", nil, source)
	defer relay.Close()
	if got := relay.Env(); !reflect.DeepEqual(got, []string{"GH_TOKEN=gho_x"}) {
		t.Fatalf("gh env %v", got)
	}
	// A token the command or environment already chose is left alone.
	for _, tc := range []struct {
		command string
		env     []string
	}{{"GH_TOKEN=mine gh pr list", nil}, {"gh pr list", []string{"GH_TOKEN=env"}}} {
		if relay := startCredentialRelay(context.Background(), tc.command, "", tc.env, source); relay != nil {
			relay.Close()
			t.Fatalf("%q overrode an existing token", tc.command)
		}
	}
}

// Real git: the relay replaces every configured helper and answers fill.
func TestCredentialRelayWithRealGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	// A configured helper that would fail must not be consulted.
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\n\thelper = !echo broken-helper >&2; exit 1\n"), 0o600)
	source := &fakeCredentials{password: "s3cret"}
	relay := startCredentialRelay(context.Background(), "git push", self, nil, source)
	defer relay.Close()
	cmd := exec.Command(git, "credential", "fill")
	cmd.Env = append(append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "GIT_TERMINAL_PROMPT=0"), relay.Env()...)
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "username=octocat\npassword=s3cret\n") || strings.Contains(string(out), "broken-helper") {
		t.Fatalf("git credential fill: %v\n%s", err, out)
	}
}

// macOS end to end through the real connector and Seatbelt: an approved
// escalation running git or gh gets credentials, a refused one does not, and
// an ordinary sandboxed command never does.
func TestApprovedEscalationGetsGitAndGHCredentials(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("Seatbelt unavailable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	out := filepath.Join(workspace, "out")
	fakeGH := filepath.Join(workspace, "gh")
	os.WriteFile(fakeGH, []byte("#!/bin/sh\nprintf 'token=%s\\n' \"$GH_TOKEN\" > "+sandbox.ShellQuote(out)+"\n"), 0o755)
	source := &fakeCredentials{password: "s3cret", token: "gho_secret"}
	var calls atomic.Int32
	outcome := `{"outcome":"allow"}`
	broker := NewBroker("", io.Discard)
	broker.Credentials = source
	broker.CredentialHelper = self
	broker.Reviewer = countingReviewer(t, "", &calls)
	broker.Reviewer.Respond = func(context.Context, string, string, string) (string, error) {
		calls.Add(1)
		return outcome, nil
	}
	broker.Policy = func() sandbox.Policy { return sandbox.PolicyForPreset(sandbox.PresetAuto, []string{workspace}) }
	run := startConnector(t, broker)
	fill := "printf 'protocol=https\\nhost=github.com\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill > " + sandbox.ShellQuote(out)
	read := func() string {
		data, _ := os.ReadFile(out)
		os.Remove(out)
		return string(data)
	}

	// Ordinary workspace command: sandboxed, no relay.
	run(fill)
	if got := read(); strings.Contains(got, "s3cret") {
		t.Fatalf("unescalated command got credentials: %q", got)
	}
	// Refused escalation: never runs, nothing resolved.
	outcome = `{"risk_level":"high","user_authorization":"unknown","outcome":"deny","rationale":"no"}`
	if code, _ := run(`fennec-escalate --reason "push" -- ` + sandbox.ShellQuote(fill)); code != 126 {
		t.Fatalf("refused escalation exit %d", code)
	}
	if hosts, gh := source.calls(); hosts != 0 || gh != 0 {
		t.Fatal("credentials resolved for a refused command")
	}
	// Approved escalation: git gets the credential through the relay.
	outcome = `{"outcome":"allow"}`
	if code, stderr := run(`fennec-escalate --reason "push" -- ` + sandbox.ShellQuote(fill)); code != 0 {
		t.Fatalf("approved escalation: %d %s", code, stderr)
	}
	if got := read(); !strings.Contains(got, "password=s3cret") {
		t.Fatalf("approved git got %q", got)
	}
	// Approved gh gets GH_TOKEN.
	if code, stderr := run(`fennec-escalate --reason "open PR" -- ` + sandbox.ShellQuote(fakeGH+" pr create --draft")); code != 0 {
		t.Fatalf("approved gh: %d %s", code, stderr)
	}
	if got := read(); got != "token=gho_secret\n" {
		t.Fatalf("approved gh got %q", got)
	}
	// The Keychain itself stays unreadable.
	home, _ := os.UserHomeDir()
	if code, _ := run(`fennec-escalate --reason "inspect" -- ` + sandbox.ShellQuote("git --version >/dev/null; ls "+filepath.Join(home, "Library/Keychains"))); code == 0 {
		t.Fatal("approved escalation read the Keychain")
	}
}
