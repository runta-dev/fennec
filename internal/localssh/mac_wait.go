package localssh

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// MacWaitHook records on the board that the request run by session is
// waiting for the Mac device, or reached it again (FEN-830). fennec-terminal
// sets it; the relay works without it.
var MacWaitHook func(home, session, device, name string, waiting bool) error

var sessionDir = regexp.MustCompile(`^(?:[a-z]{3,12}-[a-z]{3,12}|[a-f0-9]{16,64})$`)

// macWaitReporter is the relay's MacRelayOptions.Wait for the agent session
// whose command started it. A marker file per session remembers a reported
// wait, so a later connection from that session clears it, and connections
// that never waited do not touch the board.
func macWaitReporter(home, device string) func(bool) {
	return macWaitReporterForSession(home, device, detectCallerSession(home))
}

func macWaitReporterForSession(home, device, session string) func(bool) {
	if MacWaitHook == nil || session == "" {
		return nil
	}
	name := macDisplayName(RegisteredAlias(home, device))
	marker := filepath.Join(home, ".local/fennec/relay-"+device, "waiting-"+session)
	return func(waiting bool) { macWaitReport(home, session, device, name, marker, waiting) }
}

func macOnlineMarkerPath(home, device, session string) string {
	return filepath.Join(home, ".local/fennec/relay-"+device, "mac-online-"+session)
}

// MarkMacOnlineInterest records that session encountered a Mac relay failure
// or wait for device and should receive a mac-online event when device recovers
// (FEN-872).
func MarkMacOnlineInterest(home, device, session string) error {
	if home == "" || !deviceIDPattern.MatchString(device) || !sessionDir.MatchString(session) {
		return nil
	}
	dir := filepath.Join(home, ".local/fennec/relay-"+device)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(macOnlineMarkerPath(home, device, session), nil, 0o600)
}

// ClearMacOnlineInterest removes session's one-shot mac-online interest marker
// for device once the session reaches the Mac again or receives the recovery
// notification.
func ClearMacOnlineInterest(home, device, session string) {
	if home == "" || !deviceIDPattern.MatchString(device) || !sessionDir.MatchString(session) {
		return
	}
	_ = os.Remove(macOnlineMarkerPath(home, device, session))
}

// HasMacOnlineInterest reports whether session has a recorded Mac relay
// failure or wait marker for device.
func HasMacOnlineInterest(home, device, session string) bool {
	if home == "" || !deviceIDPattern.MatchString(device) || !sessionDir.MatchString(session) {
		return false
	}
	if _, err := os.Stat(macOnlineMarkerPath(home, device, session)); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(home, ".local/fennec/relay-"+device, "waiting-"+session)); err == nil {
		return true
	}
	return false
}

// detectCallerSession identifies the Fennec agent session that invoked the
// relay, checking ancestor working directories first and falling back to
// FENNEC_THREAD_RUN (<project>/<number>/<agent>/<session>).
func detectCallerSession(home string) string {
	if session := callerSession(home, os.Getppid(), readProcLink, readProcFile); session != "" {
		return session
	}
	run := os.Getenv("FENNEC_THREAD_RUN")
	if run == "" {
		// FENNEC_QUEUE_RUN is the name before FEN-879, still set in agents
		// started earlier.
		run = os.Getenv("FENNEC_QUEUE_RUN")
	}
	return threadRunSession(run)
}

func threadRunSession(runHandle string) string {
	parts := strings.Split(runHandle, "/")
	if len(parts) != 4 {
		return ""
	}
	if !sessionDir.MatchString(parts[3]) {
		return ""
	}
	return parts[3]
}

func macWaitReport(home, session, device, name, marker string, waiting bool) {
	if !waiting {
		if _, err := os.Stat(marker); err != nil {
			return
		}
	}
	if err := MacWaitHook(home, session, device, name, waiting); err != nil {
		appendRelayLog(filepath.Dir(marker), fmt.Sprintf("mac relay wait %v for %s: %v", waiting, session, err))
		if waiting {
			return
		}
	}
	if waiting {
		_ = os.WriteFile(marker, nil, 0o600)
	} else {
		_ = os.Remove(marker)
	}
}

// callerSession is the Fennec agent session that ran the ssh command: the
// nearest ancestor process working in ~/.fen/<session>, as every agent
// session is started there.
func callerSession(home string, pid int, link func(string) (string, error), read func(string) ([]byte, error)) string {
	root := filepath.Join(home, ".fen")
	for range 64 {
		if pid <= 1 {
			return ""
		}
		proc := filepath.Join("/proc", strconv.Itoa(pid))
		if cwd, err := link(filepath.Join(proc, "cwd")); err == nil && filepath.Dir(cwd) == root && sessionDir.MatchString(filepath.Base(cwd)) {
			return filepath.Base(cwd)
		}
		stat, err := read(filepath.Join(proc, "stat"))
		if err != nil {
			return ""
		}
		pid = parentPID(string(stat))
	}
	return ""
}

// parentPID reads the fourth field of /proc/<pid>/stat; the second, the
// command name, is in parentheses and may contain spaces.
func parentPID(stat string) int {
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 2 {
		return 0
	}
	pid, _ := strconv.Atoi(fields[1])
	return pid
}

// macDisplayName is how people know the Mac: its alias is its local host
// name ("Shiqis-MacBook-Pro.local", with a suffix on a collision).
func macDisplayName(alias string) string {
	if strings.HasPrefix(alias, "fennec-device-") {
		return "Mac"
	}
	if i := strings.Index(alias, ".local"); i > 0 {
		return alias[:i]
	}
	return alias
}

func readProcLink(path string) (string, error) { return os.Readlink(path) }
func readProcFile(path string) ([]byte, error) { return os.ReadFile(path) }
