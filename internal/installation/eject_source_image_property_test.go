package installation

import (
	"context"
	"encoding/json"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// After installing from a disk image, the deepest mounted image holding the
// source is ejected exactly once, and only if it is still the same image.
func TestPropertyInstallEjectsTheSourceDiskImageOnce(t *testing.T) {
	type entity struct {
		MountPoint string `json:"mount-point,omitempty"`
		Device     string `json:"dev-entry,omitempty"`
	}
	type image struct {
		Entities []entity `json:"system-entities"`
	}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		volume := "/Volumes/Fennec " + proptest.Word(r, 6)
		source := filepath.Join(volume, "Fennec.app")
		candidates := []string{volume, "/Volumes", "/", "/Volumes/Other" + proptest.Word(r, 4), "Volumes/relative", source + "-copy", volume + "/Fennec.app/Contents"}
		var images []image
		wantMount, wantDevice := "", ""
		for i := range r.Intn(5) {
			var entities []entity
			for range 1 + r.Intn(3) {
				e := entity{MountPoint: proptest.Pick(r, candidates...)}
				if r.Intn(5) != 0 {
					e.Device = "/dev/disk" + string(rune('2'+i)) + "s" + proptest.Word(r, 2)
				}
				entities = append(entities, e)
				root := filepath.Clean(e.MountPoint)
				holds := root == source || strings.HasPrefix(source, root+"/")
				if filepath.IsAbs(root) && root != "/" && e.Device != "" && holds && len(root) > len(wantMount) {
					wantMount, wantDevice = root, e.Device
				}
			}
			images = append(images, image{Entities: entities})
		}
		first, _ := json.Marshal(map[string]any{"images": images})
		second := first
		changed := r.Intn(4) == 0
		if changed {
			second, _ = json.Marshal(map[string]any{"images": []image{{Entities: []entity{{MountPoint: volume, Device: "/dev/disk9s9"}}}}})
		}
		reads := 0
		var ejected []string
		ejectAfterExit(context.Background(), source, func() bool { return false }, func(context.Context) ([]byte, error) {
			reads++
			if reads == 1 {
				return first, nil
			}
			return second, nil
		}, func(_ context.Context, mount string) error {
			ejected = append(ejected, mount)
			return nil
		})
		stillSame := !changed || wantMount == volume && wantDevice == "/dev/disk9s9"
		if wantMount != "" && stillSame {
			if len(ejected) != 1 || ejected[0] != wantMount {
				t.Fatalf("images %s: ejected %q, want %q", first, ejected, wantMount)
			}
		} else if len(ejected) != 0 {
			t.Fatalf("images %s then %s: ejected %q", first, second, ejected)
		}
	})
}
