package uninstall

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Uninstall finds every installer backup of Fennec beside the app, whatever
// the case of its .app extension, never another bundle, and removes a backup
// directory only once it is empty.
func TestPropertyUninstallFindsInstallerBackupsOnly(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		home, _ := filepath.EvalSymlinks(t.TempDir())
		applications := filepath.Join(home, "Applications")
		source := fixtureApp(t, filepath.Join(applications, proptest.Pick(r, "Fennec.app", "Fennec.APP", "Fennec.App")), "com.runta.fennec")
		var ours, others, kept []string
		for i := range r.Intn(5) {
			dir := filepath.Join(applications, fmt.Sprintf(".fennec-update-%d%s", i, proptest.Word(r, 6)))
			app := filepath.Join(dir, "Fennec.app")
			if r.Intn(3) == 0 {
				fixtureApp(t, app, "other.application")
				others = append(others, app)
				continue
			}
			fixtureApp(t, app, "com.runta.fennec")
			ours = append(ours, app)
			if r.Intn(3) == 0 {
				if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				kept = append(kept, dir)
			}
		}
		plan, err := DiscoverLocal(home, source, nil, "", "")
		if err != nil {
			t.Fatalf("source %s: %v", source, err)
		}
		app := filepath.Dir(filepath.Dir(filepath.Dir(source)))
		if !slices.Contains(plan.Apps, app) {
			t.Fatalf("plan %v lacks the running app %s", plan.Apps, app)
		}
		for _, backup := range ours {
			if !slices.Contains(plan.Apps, backup) {
				t.Fatalf("plan %v lacks installer backup %s", plan.Apps, backup)
			}
		}
		for _, other := range others {
			if slices.Contains(plan.Apps, other) {
				t.Fatalf("plan %v includes unrelated bundle %s", plan.Apps, other)
			}
		}
		if err := RemoveLocalApps(ours); err != nil {
			t.Fatal(err)
		}
		for _, backup := range ours {
			dir := filepath.Dir(backup)
			_, err := os.Stat(dir)
			if slices.Contains(kept, dir) != (err == nil) {
				t.Fatalf("backup directory %s after removal: %v (holds other files %v)", dir, err, slices.Contains(kept, dir))
			}
		}
		for _, other := range others {
			if _, err := os.Stat(other); err != nil {
				t.Fatalf("unrelated bundle %s removed: %v", other, err)
			}
		}
	})
}
