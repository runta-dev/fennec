package cli

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Starting a session prewarm returns before the upload finishes, and the
// upload reads only a private copy of the terminal artifacts that is removed
// afterwards.
func TestPropertySessionPrewarmUsesPrivateCopyInBackground(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		artifacts := t.TempDir()
		want := map[string]string{}
		for i := range 1 + r.Intn(4) {
			name := "fennec-terminal-linux-" + proptest.Word(r, 6) + string(rune('a'+i))
			data := proptest.Text(r, 64)
			want[name] = data
			if err := os.WriteFile(filepath.Join(artifacts, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for range r.Intn(3) {
			if err := os.WriteFile(filepath.Join(artifacts, "other-"+proptest.Word(r, 6)), []byte(proptest.Text(r, 16)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if r.Intn(2) == 0 {
			if err := os.Mkdir(filepath.Join(artifacts, "fennec-terminal-linux-dir"), 0o700); err != nil {
				t.Fatal(err)
			}
		}

		release := make(chan struct{})
		finished := make(chan struct{})
		var seenDir string
		seen := map[string]string{}
		prewarm := func(_ context.Context, dir string) error {
			seenDir = dir
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				data, _ := os.ReadFile(filepath.Join(dir, entry.Name()))
				seen[entry.Name()] = string(data)
			}
			select {
			case <-release:
			case <-time.After(2 * time.Second):
			}
			return nil
		}
		started := make(chan bool, 1)
		go func() { started <- startSessionPrewarmDone(artifacts, prewarm, func() { close(finished) }) }()
		select {
		case ok := <-started:
			if !ok {
				close(release)
				t.Fatal("prewarm not started")
			}
		case <-time.After(time.Second):
			close(release)
			t.Fatal("staging waited for the prewarm upload")
		}
		close(release)
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Fatal("prewarm never finished")
		}
		if seenDir == artifacts || strings.HasPrefix(seenDir, artifacts+string(filepath.Separator)) {
			t.Fatalf("prewarm read the staged tree %s", seenDir)
		}
		if !reflect.DeepEqual(seen, want) {
			t.Fatalf("prewarm saw %v, want %v", seen, want)
		}
		if _, err := os.Stat(seenDir); !os.IsNotExist(err) {
			t.Fatalf("private copy %s left behind (%v)", seenDir, err)
		}
	})
}
