package installation

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/uninstall"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type mountedImage struct {
	Entities []struct {
		MountPoint string `json:"mount-point"`
		Device     string `json:"dev-entry"`
	} `json:"system-entities"`
}

func sourceImage(source string, data []byte) (mount, device string) {
	var info struct {
		Images []mountedImage `json:"images"`
	}
	if !filepath.IsAbs(source) || json.Unmarshal(data, &info) != nil {
		return "", ""
	}
	for _, image := range info.Images {
		for _, entity := range image.Entities {
			root := filepath.Clean(entity.MountPoint)
			if !filepath.IsAbs(root) || root == "/" || entity.Device == "" {
				continue
			}
			if inside(root, filepath.Clean(source)) && len(root) > len(mount) {
				mount, device = root, entity.Device
			}
		}
	}
	return mount, device
}

func mountedImages(ctx context.Context) ([]byte, error) {
	raw, err := exec.CommandContext(ctx, "/usr/bin/hdiutil", "info", "-plist").Output()
	if err != nil {
		return nil, err
	}
	convert := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	convert.Stdin = bytes.NewReader(raw)
	return convert.Output()
}

func ejectAfterExit(ctx context.Context, source string, alive func() bool, images func(context.Context) ([]byte, error), eject func(context.Context, string) error) {
	data, err := images(ctx)
	if err != nil {
		return
	}
	mount, device := sourceImage(source, data)
	if mount == "" {
		return
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for alive() {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
	data, err = images(ctx)
	if err != nil {
		return
	}
	currentMount, currentDevice := sourceImage(source, data)
	if currentMount != mount || currentDevice != device {
		return
	}
	_ = eject(ctx, mount)
}

func EjectInstallationSource(ctx context.Context, source string, installerPID int) {
	if installerPID <= 1 {
		return
	}
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return
	}
	if id, err := uninstall.BundleID(source); err != nil || id != "com.runta.fennec" {
		return
	}
	ejectAfterExit(ctx, source, func() bool {
		return syscall.Kill(installerPID, 0) != syscall.ESRCH
	}, mountedImages, func(ctx context.Context, mount string) error {
		return exec.CommandContext(ctx, "/usr/bin/hdiutil", "detach", mount).Run()
	})
}
