package tailnet

import (
	"context"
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
