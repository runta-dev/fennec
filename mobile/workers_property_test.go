package fennecmobile

import (
	"fmt"
	"maps"
	"math/rand"
	"sort"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/tailnet"
)

// The iPhone's worker list is exactly the tailnet devices added as workers
// (a saved computer with an alias), primary first, then online, then by name.
func TestPropertyWorkerComputersAreExactlyAddedDevices(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		status := tailnet.Status{State: proptest.Pick(r, "running", "running", "needs_login", "stopped")}
		added := map[string]bool{}
		for i := range r.Intn(8) {
			device := tailnet.Device{ID: fmt.Sprintf("device-%d-%s", i, proptest.Word(r, 4)), Name: proptest.Pick(r, "", proptest.Word(r, 5)), Online: r.Intn(2) == 0}
			switch r.Intn(3) {
			case 0:
				device.Computer = &tailnet.Computer{Name: proptest.Word(r, 5), Alias: proptest.Word(r, 4), Error: proptest.Pick(r, "", tailnet.ErrAuthFailed), Metrics: &tailnet.Metrics{CPUCount: 4}}
				added[device.ID] = true
			case 1:
				device.Computer = &tailnet.Computer{Name: proptest.Word(r, 5)}
			}
			status.Devices = append(status.Devices, device)
		}
		if len(status.Devices) > 0 && r.Intn(2) == 0 {
			status.Primary = status.Devices[r.Intn(len(status.Devices))].ID
		}
		state := workerComputers(status)
		if !state.Running {
			if len(state.Workers) != 0 {
				t.Fatalf("not running yet lists %+v", state.Workers)
			}
			return
		}
		listed := map[string]bool{}
		for _, worker := range state.Workers {
			listed[worker.ID] = true
			if worker.Primary && worker.ID != status.Primary {
				t.Fatalf("%q marked primary, primary is %q", worker.ID, status.Primary)
			}
			if worker.Metrics != nil && (!worker.Online || worker.Error != "") {
				t.Fatalf("worker keeps metrics while offline or failing: %+v", worker)
			}
		}
		if len(state.Workers) != len(added) || !maps.Equal(listed, added) {
			t.Fatalf("listed %+v, added %v", state.Workers, added)
		}
		if !sort.SliceIsSorted(state.Workers, func(i, j int) bool {
			a, b := state.Workers[i], state.Workers[j]
			if a.Primary != b.Primary {
				return a.Primary
			}
			if a.Online != b.Online {
				return a.Online
			}
			return a.Name < b.Name
		}) {
			t.Fatalf("workers out of order: %+v", state.Workers)
		}
	})
}
