package launcher

import (
	"fmt"
	"log"
	"os"
	"strings"
	"unicode"

	"fennec/internal/applog"
)

// Shown when Fennec could not confirm a new session started: retrying blindly
// could start the agent twice, so the person is told to look first.
const unconfirmedLaunchMessage = "Couldn't confirm the session started. Check Sessions before starting it again."

// Shown when opening an existing session's terminal failed: the session keeps
// running in the cloud, so trying again is safe.
const unconfirmedAttachMessage = "Couldn't open this session's terminal. The session is still running; try again."

// unconfirmed logs the internal detail with the request ID to the local
// Fennec log and returns a message a person can act on (FEN-534). The request
// ID used to be in the message itself, which told the person nothing.
func unconfirmed(intent LaunchIntent, resume bool, detail string) error {
	logUnconfirmed(intent, resume, detail)
	if resume {
		return fmt.Errorf("%s", unconfirmedAttachMessage)
	}
	return fmt.Errorf("%s", unconfirmedLaunchMessage)
}

// remoteFailure is unconfirmed for an error frame from the cloud. Messages
// written for people (a capitalized sentence, e.g. "Update Fennec to use
// local cloud hooks") are kept; internal ones are replaced.
func remoteFailure(intent LaunchIntent, resume bool, message string) error {
	if first := []rune(strings.TrimSpace(message)); len(first) > 0 && unicode.IsUpper(first[0]) {
		logUnconfirmed(intent, resume, message)
		return fmt.Errorf("%s", message)
	}
	return unconfirmed(intent, resume, message)
}

var logUnconfirmed = func(intent LaunchIntent, resume bool, detail string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	kind := "launch"
	if resume {
		kind = "attach"
	}
	logger := log.New(applog.NewWriter(applog.Dir(home)), "", log.LstdFlags|log.Lmicroseconds)
	logger.Printf("terminal %s not confirmed: request %s agent %s: %s", kind, intent.RequestID, intent.Agent, detail)
}
