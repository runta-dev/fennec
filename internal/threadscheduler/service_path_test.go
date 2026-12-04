//go:build linux

package threadscheduler

import (
	"strings"
	"testing"
)

// Sessions started by the thread service inherit its PATH.
func TestServicePathIncludesFennecAndToolchainDirectories(t *testing.T) {
	path := servicePath("/home/u")
	if !strings.HasPrefix(path, "/home/u/.local/fennec/node/bin:/home/u/.local/fennec/agents/bin:/home/u/.local/fennec/bin:/home/u/.local/bin:/usr/local/sbin:") {
		t.Fatalf("PATH = %q", path)
	}
	for _, dir := range []string{"/usr/local/go/bin", "/home/u/go/bin", "/home/u/.cargo/bin", "/usr/bin", "/bin"} {
		if !strings.Contains(":"+path+":", ":"+dir+":") {
			t.Fatalf("%s missing from %q", dir, path)
		}
	}
}
