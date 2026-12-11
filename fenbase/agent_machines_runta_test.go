package fenbase

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRuntaMachinesArePerSession creates two real Runta cloud computers from
// two sessions of one workspace, with each session's own shell. It needs a
// test-account token: FENBASE_RUNTA_TEST_TOKEN and FENBASE_RUNTA_TEST_ENDPOINT
// (for example https://api.runta.xyz), plus FENBASE_SANDBOX_TEST=1.
func TestRuntaMachinesArePerSession(t *testing.T) {
	endpoint := os.Getenv("FENBASE_RUNTA_TEST_ENDPOINT")
	if os.Getenv("FENBASE_SANDBOX_TEST") != "1" || endpoint == "" || os.Getenv("FENBASE_RUNTA_TEST_TOKEN") == "" {
		t.Skip("requires the Linux sandbox and a Runta test-account token")
	}
	fixture := newMachineFixture(t)
	fixture.server.Config.Cloud = CloudConfig{Endpoint: endpoint, TokenEnv: "FENBASE_RUNTA_TEST_TOKEN", MaxRuntimes: 2, MaxRuntimesPerUser: 2}
	other, otherHome := fixture.addSession(t, "token-for-other")
	listener := httptest.NewServer(fixture.server.Handler())
	defer listener.Close()
	defer fixture.server.releaseSessionMachines(fixture.session)
	defer fixture.server.releaseSessionMachines(other)
	work := fixture.store.WorkPath(fixture.workspace.ID)
	shell := func(session Session, home, token, script string) string {
		t.Helper()
		socket, stop, err := fixture.server.startSessionAgent(session)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		profile := sandboxProfile{Command: []string{"/bin/bash", "-c", script}, Directory: work, Writable: []string{home, work}, Environment: []string{"HOME=" + home, "FENBASE_SESSION_TOKEN=" + token, "FENBASE_URL=" + listener.URL + "/mcp/"}, NetworkAllow: []string{strings.TrimPrefix(listener.URL, "http://")}}
		centralShell(&profile, home, socket)
		command, cleanup, err := sandboxCommand(profile)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		data, _ := command.CombinedOutput()
		t.Logf("%s", data)
		return string(data)
	}
	expect := func(output string, want ...string) {
		t.Helper()
		for _, text := range want {
			if !strings.Contains(output, text) {
				t.Fatalf("output lacks %q", text)
			}
		}
	}
	a := shell(fixture.session, fixture.home, "token-for-test", `fenbase machine new a1 && ssh a1 'echo A-ON-$(hostname)'; echo "a=$?"`)
	expect(a, "a1 is ready", "A-ON-", "a=0")
	b := shell(other, otherHome, "token-for-other", `fenbase machine new b1 && ssh b1 'echo B-ON-$(hostname)'; echo "b=$?"
fenbase machine ls
ssh -o ConnectTimeout=5 a1 true 2>&1; echo "b-to-a1=$?"
fenbase machine rm a1 2>&1; echo "b-rm-a1=$?"`)
	expect(b, "b1 is ready", "B-ON-", "b=0", "Could not resolve hostname a1", "b-to-a1=255", "not a cloud computer of this session", "b-rm-a1=1")
	if strings.Contains(b, "a1    runta") {
		t.Fatal("session B lists a1")
	}
	a = shell(fixture.session, fixture.home, "token-for-test", `fenbase machine ls
ssh -o ConnectTimeout=5 b1 true 2>&1; echo "a-to-b1=$?"
fenbase machine rm a1; echo "rm=$?"`)
	expect(a, "a1    runta", "Could not resolve hostname b1", "a-to-b1=255", "a1 released", "rm=0")
	if strings.Contains(a, "b1    runta") {
		t.Fatal("session A lists b1")
	}
	b = shell(other, otherHome, "token-for-other", `fenbase machine rm b1; echo "rm=$?"`)
	expect(b, "b1 released", "rm=0")
	for _, item := range []struct{ home, name string }{{fixture.home, "a1"}, {otherHome, "b1"}} {
		config, _ := os.ReadFile(filepath.Join(item.home, ".ssh", "config"))
		if strings.Contains(string(config), "Host "+item.name+"\n") {
			t.Fatalf("%s still in its session's config:\n%s", item.name, config)
		}
	}
	for _, lease := range fixture.store.Snapshot().Leases {
		if lease.State != "released" {
			t.Fatalf("lease %s (%s) is %s", lease.ID, lease.Name, lease.State)
		}
		t.Logf("lease %s %s runtime %s released", lease.Name, lease.ID, lease.Runtime)
	}
}
