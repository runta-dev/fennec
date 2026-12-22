package fennecmobile

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"fennec/internal/cloudops"
	"fennec/internal/tailnet"
	"fennec/internal/toolpath"
)

func TestWorkerComputersKeepsAddedComputersInOrder(t *testing.T) {
	metrics := &tailnet.Metrics{CPUPercent: 12, CPUCount: 10}
	status := tailnet.Status{
		State:   "running",
		Primary: "mac",
		Devices: []tailnet.Device{
			{ID: "phone", Name: "phone", Online: true},
			{ID: "linux", Name: "build-linux", OS: "linux", Online: false,
				Computer: &tailnet.Computer{Alias: "build-linux", Metrics: metrics}},
			{ID: "pc", Name: "pc", OS: "windows", Online: true,
				Computer: &tailnet.Computer{Alias: "pc", Error: tailnet.ErrAuthFailed, Metrics: metrics}},
			{ID: "mac", Name: "studio", OS: "macOS", Online: true,
				Computer: &tailnet.Computer{Alias: "studio", Metrics: metrics, InUse: []string{"FEN-1"}}},
			{ID: "half", Name: "half", Online: true, Computer: &tailnet.Computer{}},
		},
	}
	state := workerComputers(status)
	if !state.Running {
		t.Fatal("a running tailnet is not running")
	}
	var names []string
	for _, worker := range state.Workers {
		names = append(names, worker.Name)
	}
	if got := strings.Join(names, ","); got != "studio,pc,build-linux" {
		t.Fatalf("workers = %s, want studio,pc,build-linux", got)
	}
	studio, pc, linux := state.Workers[0], state.Workers[1], state.Workers[2]
	if !studio.Primary || studio.Metrics == nil || len(studio.InUse) != 1 {
		t.Fatalf("studio = %+v", studio)
	}
	if pc.Primary || pc.Metrics != nil || pc.Error != tailnet.ErrAuthFailed {
		t.Fatalf("a worker that can't be signed in to keeps metrics or loses its error: %+v", pc)
	}
	if linux.Metrics != nil {
		t.Fatalf("an offline worker keeps metrics: %+v", linux)
	}
}

func TestWorkerComputersWithoutTailscaleIsEmpty(t *testing.T) {
	state := workerComputers(tailnet.Status{State: "needs_login", Devices: []tailnet.Device{
		{ID: "mac", Name: "studio", Online: true, Computer: &tailnet.Computer{Alias: "studio"}},
	}})
	if state.Running || len(state.Workers) != 0 {
		t.Fatalf("state = %+v", state)
	}
}

func TestTailnetStatusScriptWaitsOnlyWhenProbing(t *testing.T) {
	for _, probe := range []bool{false, true} {
		script := cloudops.TailnetStatusScript(probe)
		_, encoded, ok := strings.Cut(strings.TrimSpace(script), toolpath.RemoteServer+" operation ")
		if !ok {
			t.Fatalf("script = %q", script)
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		var operation cloudops.Operation
		if err := json.Unmarshal(data, &operation); err != nil {
			t.Fatal(err)
		}
		if operation.Kind != "tailnet_status" || operation.Tailnet == nil ||
			operation.Tailnet.Probe != probe || operation.Tailnet.Wait != probe {
			t.Fatalf("probe %v: operation = %+v", probe, operation)
		}
	}
}
