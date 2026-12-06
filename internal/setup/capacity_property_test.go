package setup

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A guest with two or more CPUs and the MemTotal a 4 GiB guest reports after
// kernel reservations is verified; anything smaller fails with the observed
// memory and CPU count in the message.
func TestPropertyGuestCapacityAcceptsReservedFourGiB(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		ready := r.Intn(2) == 0
		memory, cpus := 3_700_000+r.Intn(4_194_305-3_700_000), 2+r.Intn(63)
		if ready && r.Intn(2) == 0 {
			memory = 3_600_000 + r.Intn(3_891_200-3_600_000)
		}
		if !ready {
			if r.Intn(2) == 0 {
				memory = r.Intn(2_000_000)
			} else {
				cpus = r.Intn(2)
			}
		}
		dir := t.TempDir()
		meminfo := filepath.Join(dir, "meminfo")
		if err := os.WriteFile(meminfo, []byte(fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\n", memory, r.Intn(memory+1))), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-s")
		cmd.Stdin = strings.NewReader(GuestCapacityScript)
		cmd.Env = append(os.Environ(), "FENNEC_PROC_MEMINFO="+meminfo, fmt.Sprintf("FENNEC_CPU_COUNT=%d", cpus), "FENNEC_CAPACITY_ATTEMPTS=1")
		output, err := cmd.CombinedOutput()
		if ready {
			if err != nil || !strings.Contains(string(output), "guest_capacity_verified") {
				t.Fatalf("MemTotal=%d cpus=%d rejected: %v %s", memory, cpus, err, output)
			}
			return
		}
		if err == nil {
			t.Fatalf("MemTotal=%d cpus=%d accepted", memory, cpus)
		}
		for _, want := range []string{fmt.Sprintf("MemTotal=%dKiB", memory), fmt.Sprintf("online_cpus=%d", cpus)} {
			if !strings.Contains(string(output), want) {
				t.Fatalf("failure %q does not report %s", output, want)
			}
		}
	})
}
