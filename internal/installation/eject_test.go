package installation

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const installationImages = `{"images":[{"system-entities":[{"dev-entry":"/dev/disk4"},{"mount-point":"/Volumes/Other","dev-entry":"/dev/disk4s1"}]},{"system-entities":[{"mount-point":"/Volumes/Fennec","dev-entry":"/dev/disk5s1"}]}]}`

func TestSourceImageSelectsOnlyContainingDiskImage(t *testing.T) {
	for _, test := range []struct {
		name, source, data, mount, device string
	}{
		{"installer", "/Volumes/Fennec/Fennec.app", installationImages, "/Volumes/Fennec", "/dev/disk5s1"},
		{"dragged application", "/Applications/Fennec.app", installationImages, "", ""},
		{"downloaded zip", "/Users/admin/Downloads/Fennec.app", installationImages, "", ""},
		{"different volume", "/Volumes/Fennec 1/Fennec.app", installationImages, "", ""},
		{"path traversal", "/Volumes/Fennec/../Other.app", installationImages, "", ""},
		{"relative path", "Volumes/Fennec/Fennec.app", installationImages, "", ""},
		{"invalid response", "/Volumes/Fennec/Fennec.app", "invalid", "", ""},
		{"root volume", "/Applications/Fennec.app", `{"images":[{"system-entities":[{"mount-point":"/","dev-entry":"/dev/disk1"}]}]}`, "", ""},
		{"missing device", "/Volumes/Fennec/Fennec.app", `{"images":[{"system-entities":[{"mount-point":"/Volumes/Fennec"}]}]}`, "", ""},
		{"spaces and quotes", "/Volumes/Fennec's Installer/Fennec.app", strings.ReplaceAll(installationImages, "/Volumes/Fennec", "/Volumes/Fennec's Installer"), "/Volumes/Fennec's Installer", "/dev/disk5s1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mount, device := sourceImage(test.source, []byte(test.data))
			if mount != test.mount || device != test.device {
				t.Fatalf("got %q %q, want %q %q", mount, device, test.mount, test.device)
			}
		})
	}
}

func TestEjectWaitsForInstallerAndIgnoresBusyImage(t *testing.T) {
	aliveChecks, inspections, attempts := 0, 0, 0
	ejectAfterExit(context.Background(), "/Volumes/Fennec/Fennec.app", func() bool {
		aliveChecks++
		return aliveChecks == 1
	}, func(context.Context) ([]byte, error) {
		inspections++
		return []byte(installationImages), nil
	}, func(_ context.Context, mount string) error {
		attempts++
		if aliveChecks != 2 || inspections != 2 || mount != "/Volumes/Fennec" {
			t.Fatalf("unsafe eject: checks=%d inspections=%d mount=%q", aliveChecks, inspections, mount)
		}
		return errors.New("resource busy")
	})
	if attempts != 1 {
		t.Fatalf("got %d eject attempts", attempts)
	}
}

func TestEjectSkipsMissingChangedOrUnavailableImage(t *testing.T) {
	for _, scenario := range []string{"not an image", "inspection failed", "removed", "replaced device", "installer still running"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			ejectAfterExit(ctx, "/Volumes/Fennec/Fennec.app", func() bool {
				if scenario == "installer still running" {
					cancel()
					return true
				}
				return false
			}, func(context.Context) ([]byte, error) {
				calls++
				if scenario == "inspection failed" {
					return nil, errors.New("hdiutil unavailable")
				}
				if scenario == "not an image" || (scenario == "removed" && calls == 2) {
					return []byte(`{"images":[]}`), nil
				}
				data := installationImages
				if scenario == "replaced device" && calls == 2 {
					data = strings.ReplaceAll(data, "disk5s1", "disk6s1")
				}
				return []byte(data), nil
			}, func(context.Context, string) error {
				t.Fatal("must not eject")
				return nil
			})
		})
	}
}
