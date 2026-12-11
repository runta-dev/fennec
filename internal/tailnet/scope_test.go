package tailnet

import (
	"context"
	"strings"
	"testing"
)

func TestWorkspaceServiceAndMetricsIsolation(t *testing.T) {
	first, second := paths{t.TempDir()}, paths{t.TempDir()}
	if unitName(first.home) == unitName(second.home) || unitPath(first.home) == unitPath(second.home) {
		t.Fatal("workspace daemon units collide")
	}
	c := Computer{ID: "same-node", Name: "worker", Host: "100.64.0.2", User: "user"}
	if err := saveComputers(first, []Computer{c}); err != nil {
		t.Fatal(err)
	}
	if err := saveComputers(second, []Computer{c}); err != nil {
		t.Fatal(err)
	}
	rememberProbe(first.home+"/"+c.ID, &Metrics{CPUCount: 42}, "")
	defer forgetProbe(first.home + "/" + c.ID)
	a, b := Status{Devices: []Device{{ID: c.ID}}}, Status{Devices: []Device{{ID: c.ID}}}
	attachComputers(context.Background(), first, &a, false, false)
	attachComputers(context.Background(), second, &b, false, false)
	if a.Devices[0].Computer.Metrics == nil || b.Devices[0].Computer.Metrics != nil {
		t.Fatal("workspace metrics crossed scopes")
	}
}

func TestScopedSSHControlSocketFits(t *testing.T) {
	p := paths{"/srv/fenbase/workers/0123456789abcdef0123456789abcdef"}
	for _, option := range sshOptions(p) {
		if value, ok := strings.CutPrefix(option, "ControlPath="); ok && len(strings.ReplaceAll(value, "%C", strings.Repeat("a", 40))) >= 104 {
			t.Fatal("SSH control socket path is too long")
		}
	}
}
