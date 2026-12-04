package control

import (
	"fmt"
	"os"
	"time"
)

const (
	// CodeDaemonRestarting is returned by a shutting-down daemon before
	// invoking a handler, so clients know the command was not executed and may
	// safely wait and retry once the replacement daemon is listening.
	CodeDaemonRestarting = "daemon_restarting"

	// RestartMarkerMaxAge bounds how long a restart marker is trusted so a
	// crashed or killed upgrade cannot make clients wait forever.
	RestartMarkerMaxAge = 90 * time.Second
)

// Variables for tests.
var (
	RestartWaitLimit = 60 * time.Second
	RestartPollDelay = 150 * time.Millisecond
)

// RestartMarkerPath returns the sidecar marker path next to control.sock.
func RestartMarkerPath(socket string) string {
	return socket + ".restarting"
}

// MarkRestarting records that the daemon owning socket is undergoing a planned
// restart/upgrade so local clients wait for the replacement instead of failing.
func MarkRestarting(socket string) error {
	if socket == "" {
		return nil
	}
	payload := fmt.Sprintf("pid=%d at=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339Nano))
	return os.WriteFile(RestartMarkerPath(socket), []byte(payload), 0600)
}

// ClearRestarting removes the planned-restart marker once the new daemon is
// listening on socket.
func ClearRestarting(socket string) {
	if socket == "" {
		return
	}
	_ = os.Remove(RestartMarkerPath(socket))
}

// IsRestarting reports whether a fresh planned-restart marker exists for socket.
func IsRestarting(socket string) bool {
	if socket == "" {
		return false
	}
	info, err := os.Stat(RestartMarkerPath(socket))
	if err != nil || info.IsDir() {
		return false
	}
	age := time.Since(info.ModTime())
	return age >= -5*time.Second && age <= RestartMarkerMaxAge
}
