package tailnet

import (
	"strings"
	"testing"
)

func TestWorkloadMetricsRequireCompleteFiniteSample(t *testing.T) {
	sample := "os_name=Linux\ncpu_count=8\ncpu_percent=20\nload_1=2.5\nmemory_total_bytes=16000000000\nmemory_used_bytes=8000000000\n"
	metrics := parseWorkloadMetrics([]byte(sample))
	if metrics == nil || metrics.Load1 != 2.5 {
		t.Fatal(metrics)
	}
	for _, invalid := range []string{
		strings.ReplaceAll(sample, "load_1=2.5\n", ""),
		strings.ReplaceAll(sample, "cpu_percent=20", "cpu_percent=NaN"),
		strings.ReplaceAll(sample, "load_1=2.5", "load_1=-1"),
		strings.ReplaceAll(sample, "memory_used_bytes=8000000000", "memory_used_bytes=oops"),
	} {
		if parseWorkloadMetrics([]byte(invalid)) != nil {
			t.Fatal("accepted incomplete or invalid sample")
		}
	}
}
