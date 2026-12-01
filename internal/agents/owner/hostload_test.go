package owner

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// cpuTimes is the host-wide CPU counters from /proc/stat, in clock ticks.
type cpuTimes struct {
	busy, steal, total uint64
	cpus               int
}

func readCPUTimes() (cpuTimes, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	lines := strings.Split(string(b), "\n")
	f := strings.Fields(lines[0])
	if len(f) < 9 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	// user nice system idle iowait irq softirq steal [guest guest_nice]
	var t cpuTimes
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, "cpu") {
			t.cpus++
		}
	}
	for i, s := range f[1:9] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		t.total += v
		switch i {
		case 3, 4: // idle, iowait
		case 7:
			t.steal = v
		default:
			t.busy += v
		}
	}
	return t, true
}

// hostLoad describes how busy the machine was between two samples, so a
// failed latency budget shows whether the host or the code was slow.
// Busy includes this test's own work. Steal is time the hypervisor gave
// this VM's CPUs to someone else. Empty where /proc is not available.
func hostLoad(before cpuTimes, ok bool) string {
	after, ok2 := readCPUTimes()
	if !ok || !ok2 || after.total <= before.total {
		return ""
	}
	d := float64(after.total - before.total)
	s := fmt.Sprintf("host CPU during the posts: %.0f%% busy, %.1f%% steal across %d CPUs (this test may run on %d)",
		100*float64(after.busy-before.busy)/d, 100*float64(after.steal-before.steal)/d, after.cpus, runtime.NumCPU())
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) >= 3 {
			s += "; load average " + strings.Join(f[:3], " ")
		}
	}
	return s
}
