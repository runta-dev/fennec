package localssh

import (
	"fmt"
	"strings"
	"time"
)

// relayExecLimit caps an ordinary relay command.
const relayExecLimit = 10 * time.Minute

// BuildExecLimit caps a build that `fennec-terminal build-exec` sends to
// this Mac. Builds routinely run past relayExecLimit (FEN-1225); the cap only
// stops a build that would otherwise never end. A caller that disconnects or
// signals still has the build's process group killed at once.
const BuildExecLimit = 6 * time.Hour

// BuildExecPrefix starts a command that build-exec sends to a worker. It is
// an ordinary environment assignment, so a regular sshd runs the command
// unchanged; the relay reads it as "this is a build" and uses BuildExecLimit.
const BuildExecPrefix = "FENNEC_BUILD_EXEC=1 "

// RelayTimeoutMarker begins the stderr line the relay writes when it stops a
// command at its time limit, so a caller can tell that from its own failure.
const RelayTimeoutMarker = "Fennec: the Mac relay stopped this command at its time limit"

// relayExecLimitFor returns the time limit for a relay command.
func relayExecLimitFor(command string) time.Duration {
	if strings.HasPrefix(command, BuildExecPrefix) {
		return BuildExecLimit
	}
	return relayExecLimit
}

// relayTimeoutNotice is the stderr line for a command stopped at limit.
func relayTimeoutNotice(limit time.Duration) string {
	return fmt.Sprintf("%s (%s); its process group was killed.\n", RelayTimeoutMarker, formatLimit(limit))
}

func formatLimit(limit time.Duration) string {
	if limit%time.Hour == 0 {
		return fmt.Sprintf("%d h", limit/time.Hour)
	}
	return fmt.Sprintf("%d min", limit/time.Minute)
}
