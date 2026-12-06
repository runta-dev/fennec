package tailnet

import (
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A workload sample that fails over the alias's shared SSH connection is
// retried exactly once over a fresh connection, and a good shared sample is
// never retried.
func TestPropertyFailedSharedSampleRetriesOnAFreshConnection(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
cat >/dev/null
case "$*" in
*ControlPath=none*) kind=fresh; outcome="$FAKE_FRESH"; cpus=4 ;;
*) kind=shared; outcome="$FAKE_SHARED"; cpus=2 ;;
esac
echo "$kind" >>"$FAKE_CALLS"
case "$outcome" in
ok) printf 'os_name=Linux\ncpu_count=%s\ncpu_percent=20\nload_1=2.5\nmemory_total_bytes=16000000000\nmemory_used_bytes=8000000000\n' "$cpus" ;;
garbage) echo 'cpu_count=oops' ;;
*) exit 255 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	proptest.Run(t, 16, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		alias := "fennec-" + strings.ToLower(proptest.Word(r, 10))
		data, err := json.Marshal([]Computer{{ID: "w1", Name: "worker", Alias: alias, Host: "worker.example", User: "dev"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".config/fennec"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths{home}.computers(), data, 0o600); err != nil {
			t.Fatal(err)
		}
		shared, fresh := proptest.Pick(r, "ok", "garbage", "fail"), proptest.Pick(r, "ok", "garbage", "fail")
		calls := filepath.Join(home, "calls")
		t.Setenv("FAKE_SHARED", shared)
		t.Setenv("FAKE_FRESH", fresh)
		t.Setenv("FAKE_CALLS", calls)
		metrics, err := WorkloadMetrics(context.Background(), home, alias)
		log, _ := os.ReadFile(calls)
		attempts := strings.Fields(string(log))
		switch {
		case shared == "ok":
			if err != nil || metrics.CPUCount != 2 || len(attempts) != 1 {
				t.Fatalf("good shared sample: metrics=%+v err=%v attempts=%v", metrics, err, attempts)
			}
		case fresh == "ok":
			if err != nil || metrics.CPUCount != 4 || strings.Join(attempts, " ") != "shared fresh" {
				t.Fatalf("shared %s then fresh ok: metrics=%+v err=%v attempts=%v", shared, metrics, err, attempts)
			}
		default:
			if err == nil || strings.Join(attempts, " ") != "shared fresh" {
				t.Fatalf("shared %s then fresh %s: metrics=%+v err=%v attempts=%v", shared, fresh, metrics, err, attempts)
			}
		}
	})
}
