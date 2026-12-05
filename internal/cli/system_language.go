package cli

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// systemPreferredLanguage is the user's first preferred language: macOS
// AppleLanguages, else $LANG.
var systemPreferredLanguage = func() string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if line = strings.Trim(strings.TrimSpace(line), `(),"`); line != "" {
					return line
				}
			}
		}
	}
	return os.Getenv("LANG")
}

