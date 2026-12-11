package fenbase

import (
	"encoding/json"
	"fennec/internal/tailnet"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPanelWorkspaceOwnerAndMetrics(t *testing.T) {
	server, owner, guest, workspace := setupGroup5Fixture(t)
	for _, method := range panelMethods {
		if _, err := server.dispatch(guest, Message{Type: method, Workspace: workspace.ID, Data: json.RawMessage(`{}`)}); err == nil {
			t.Fatalf("guest accepted for %s", method)
		}
	}
	result, err := server.dispatch(owner, Message{Type: "machines.list", Workspace: workspace.ID})
	if err != nil {
		t.Fatal(err)
	}
	machines := result.(map[string]any)
	cloud := machines["cloud"].(map[string]any)
	if cloud["ready"] != true || cloud["sampled_unix_ms"] == nil || cloud["cpu_percent"] == nil || cloud["disk_total_bytes"] == nil {
		t.Fatalf("missing resident metrics: %v", cloud)
	}
	status := machines["tailnet"].(tailnet.Status)
	if status.State != "not_installed" || len(status.Devices) != 0 {
		t.Fatalf("unexpected unconfigured workspace: %+v", status)
	}
	if _, err := server.dispatch(owner, Message{Type: "magpie.providers", Data: json.RawMessage(`{"method":"GET","path":"/api/signin/export"}`)}); err == nil {
		t.Fatal("credential export accepted")
	}
}

func TestWorkerChangesRefreshLiveSessionSSH(t *testing.T) {
	fixture := newMachineFixture(t)
	if err := fixture.server.refreshMachineSessions(t.Context(), fixture.workspace.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(fixture.home, ".ssh", "config")
	before, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(before), "Host box\n") {
		t.Fatal("registered machine missing from live session")
	}
	fixture.server.Config.SSHHosts = nil
	if err := fixture.server.refreshMachineSessions(t.Context(), fixture.workspace.ID); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(after), "Host box\n") {
		t.Fatal("removed machine remains in live session")
	}
}
