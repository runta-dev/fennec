package telemetry

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
)

// However many callers ask at once and whatever the stored source holds,
// they all get one valid preference source, the one left on disk, and a
// valid stored source is kept.
func TestPropertyConcurrentPreferencesShareOneSource(t *testing.T) {
	t.Cleanup(func() { Configure(Options{}) })
	proptest.Run(t, 80, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		path := filepath.Join(home, ".config/fennec/telemetry-preference-id")
		stored := proptest.Pick(r, "", "missing", "missing", proptest.Printable(r, 40), strings.ToUpper(newID()), newID(), " "+newID()+"\n")
		if r.Intn(2) == 0 {
			stored = "missing"
		}
		if stored != "missing" {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		Configure(Options{Home: home})
		n := 16 + r.Intn(48)
		sources := make([]string, n)
		var start, done sync.WaitGroup
		start.Add(1)
		for i := range n {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				sources[i] = Preferences().SourceID
			}()
		}
		start.Done()
		done.Wait()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		onDisk := strings.TrimSpace(string(raw))
		for i, source := range sources {
			if !validID(source) || source != onDisk {
				t.Fatalf("caller %d of %d got source %q, disk has %q (stored %q)", i, n, source, onDisk, stored)
			}
		}
		if trimmed := strings.TrimSpace(stored); validID(trimmed) && onDisk != trimmed {
			t.Fatalf("valid stored source %q replaced by %q", trimmed, onDisk)
		}
	})
}
