package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fennec/internal/telemetry"
)

// FEN-1115: the last step of the funnel (sign in → an agent's run location
// switched to the cloud computer → agent sessions on the cloud computer) is
// counted here, on the cloud computer, where every agent session runs however
// it was started: a Mac's agent command, Desktop, iOS, Codex Desktop or a
// thread. The always-on resident reports each new launch record as
// cloud_session_started and, once an hour, how many agent sessions are
// running as cloud_sessions_active. Only the kind of session and counts are
// sent: never the agent, folder, prompt, title or session ID.

// sessionTelemetryEvery is how often launch records are looked at.
var sessionTelemetryEvery = 30 * time.Second

// sessionActiveEvery is how often running sessions are counted.
var sessionActiveEvery = time.Hour

// WatchSessionTelemetry reports cloud agent sessions until ctx ends.
func WatchSessionTelemetry(ctx context.Context, home string) {
	seen := filepath.Join(home, ".local/fennec/telemetry-sessions-seen")
	since := readSessionMark(seen)
	if since.IsZero() {
		// The first run reports what starts from now, not every past launch.
		since = time.Now()
		writeSessionMark(seen, since)
	}
	runtime := NewLocalRuntime(home)
	scan := time.NewTicker(sessionTelemetryEvery)
	defer scan.Stop()
	count := time.NewTicker(sessionActiveEvery)
	defer count.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-scan.C:
			if next := reportSessionLaunches(home, since); next.After(since) {
				since = next
				writeSessionMark(seen, since)
			}
		case <-count.C:
			listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			raw, err := runtime.List(listCtx)
			cancel()
			if err != nil {
				continue
			}
			if counts := runningSessionKinds(raw); len(counts) > 0 {
				for kind, n := range counts {
					telemetry.Record("cloud_sessions_active", telemetry.Fields{"step": kind, "in_flight": n})
				}
			}
		}
	}
}

// reportSessionLaunches records cloud_session_started for each launch record
// written after since, and returns the newest record's time.
func reportSessionLaunches(home string, since time.Time) time.Time {
	root := filepath.Join(home, ".local/fennec/launches")
	entries, err := os.ReadDir(root)
	if err != nil {
		return since
	}
	newest := since
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().After(since) {
			continue
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		launch, err := ReadLaunch(home, strings.TrimSuffix(name, ".json"))
		if err != nil {
			continue
		}
		kind := launchKind(launch)
		if kind == "" {
			continue
		}
		telemetry.Record("cloud_session_started", telemetry.Fields{"step": kind})
	}
	return newest
}

// launchKind is the step of a cloud session: interactive (a person's agent
// session), background (an agent a program started with no terminal, such
// as Codex Desktop's) or thread (a board thread's run). A login shell is not
// an agent session and is not reported.
func launchKind(launch LocalLaunch) string {
	switch {
	case launch.Agent == ShellAgent || launch.Agent == "":
		return ""
	case launch.ThreadRun != "" || launch.Labels["fennec.request"] != "":
		return "thread"
	case launch.Background:
		return "background"
	}
	return "interactive"
}

// runningSessionKinds counts the listing's running agent sessions by kind.
func runningSessionKinds(raw json.RawMessage) map[string]int {
	var listing struct {
		Terminals []struct {
			State      string            `json:"state"`
			FinishedMS float64           `json:"finished_ms"`
			Labels     map[string]string `json:"labels"`
		} `json:"terminals"`
	}
	if json.Unmarshal(raw, &listing) != nil {
		return nil
	}
	counts := map[string]int{}
	for _, row := range listing.Terminals {
		agent := row.Labels["fennec.agent"]
		if row.Labels["fennec.session"] == "" || agent == "" || agent == ShellAgent || row.State == "finished" || row.FinishedMS > 0 {
			continue
		}
		kind := "interactive"
		if row.Labels["fennec.request"] != "" {
			kind = "thread"
		}
		counts[kind]++
	}
	return counts
}

// The mark is the newest reported launch record's mtime in Unix nanoseconds.
// FEN-1159: it used to be kept in milliseconds, which cut the sub-millisecond
// part off a nanosecond mtime, so each resident restart found the newest
// launch "after" the mark and reported it again.
//
// legacyMarkBelow tells an old millisecond mark from a nanosecond one: today
// is about 1.8e12 in milliseconds and 1.8e18 in nanoseconds.
const legacyMarkBelow = 1e15

func readSessionMark(path string) time.Time {
	raw, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	if n < legacyMarkBelow {
		// An old millisecond mark stands for a launch somewhere inside that
		// millisecond; read it as the millisecond's last nanosecond so the
		// launch it covers is not reported again after the upgrade.
		return time.UnixMilli(n).Add(time.Millisecond - time.Nanosecond)
	}
	return time.Unix(0, n)
}

func writeSessionMark(path string, at time.Time) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(strconv.FormatInt(at.UnixNano(), 10)), 0o600)
}
