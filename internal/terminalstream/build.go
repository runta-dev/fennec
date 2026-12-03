package terminalstream

import (
	"crypto/sha256"
	"encoding/hex"
	"fennec/internal/updater"
	"io"
	"os"
	"runtime"
	"sync"
)

type BuildInfo struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256,omitempty"`
}

var executableSHA256 = sync.OnceValue(func() string {
	path, err := os.Executable()
	if runtime.GOOS == "linux" {
		// Follow the kernel's reference even if the file has been replaced.
		path = "/proc/self/exe"
	} else if err != nil {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})

func ExecutableBuild() BuildInfo {
	return BuildInfo{Version: updater.BuildVersion, SHA256: executableSHA256()}
}
