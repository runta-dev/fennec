package fenbase

import (
	"os"
	"os/exec"
)

func ConfinedCommand(command []string, work, home string, readOnly, environment, network, sidecar []string) (*exec.Cmd, func(), error) {
	paths := append([]string{}, readOnly...)
	for _, path := range []string{"/usr", "/lib", "/lib64", "/etc/ssl", "/etc/ld.so.cache", "/dev/null", "/dev/urandom", work} {
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return sandboxCommand(sandboxProfile{Command: command, Directory: work, ReadOnly: paths, Writable: []string{home}, Environment: environment, NetworkAllow: network, Sidecar: sidecar, SidecarReady: "127.0.0.1:29999"})
}
