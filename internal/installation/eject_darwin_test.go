package installation

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestEjectInstallationSourceMountedImages(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "stage")
	contents := filepath.Join(stage, "Fennec.app", "Contents")
	if err := os.MkdirAll(contents, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(`<plist><dict><key>CFBundleIdentifier</key><string>com.runta.fennec</string></dict></plist>`), 0644); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if output, err := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...).CombinedOutput(); err != nil {
			t.Fatalf("hdiutil %v: %v\n%s", args, err, output)
		}
	}
	mountImage := func(name string) string {
		t.Helper()
		image := filepath.Join(root, name+".dmg")
		mount := filepath.Join(root, name)
		if err := os.Mkdir(mount, 0755); err != nil {
			t.Fatal(err)
		}
		command("create", "-srcfolder", stage, "-format", "UDRO", "-volname", name, image)
		command("attach", "-readonly", "-nobrowse", "-mountpoint", mount, image)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = exec.CommandContext(ctx, "/usr/bin/hdiutil", "detach", mount).Run()
		})
		return mount
	}
	sourceMount, otherMount := mountImage("Fennec Eject Test"), mountImage("Other Eject Test")
	source := filepath.Join(sourceMount, "Fennec.app")
	holder := exec.Command("/bin/sleep", "60")
	holder.Dir = sourceMount
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	finished := exec.Command("/usr/bin/true")
	if err := finished.Run(); err != nil {
		t.Fatal(err)
	}
	eject := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		EjectInstallationSource(ctx, source, finished.Process.Pid)
	}
	eject()
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("busy image was ejected: %v", err)
	}
	_ = holder.Process.Kill()
	_ = holder.Wait()
	eject()
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("source image remains mounted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(otherMount, "Fennec.app")); err != nil {
		t.Fatalf("unrelated image was affected: %v", err)
	}
}
