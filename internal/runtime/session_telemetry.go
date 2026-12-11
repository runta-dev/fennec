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
//
// FEN-1316: a session opened by Get started's Open in Terminal carries that
// click's random attempt ID as the fennec.attempt label; it is sent as
// run_id on the session's started, created and exited events, so they can
// be joined with the click. Other sessions send no run_id.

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
	exitedPath := filepath.Join(home, ".local/fennec/telemetry-sessions-exited")
	exitedSince := readSessionMark(exitedPath)
	if exitedSince.IsZero() {
		exitedSince = time.Now()
		writeSessionMark(exitedPath, exitedSince)
	}
	createdPath := filepath.Join(home, ".local/fennec/telemetry-sessions-created")
	createdSince := readSessionMark(createdPath)
	if createdSince.IsZero() {
		createdSince = time.Now()
		writeSessionMark(createdPath, createdSince)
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
			if runtime.Query != nil {
				listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				// all: finished terminals too, which Herdr keeps for a day.
				raw, err := runtime.Query(listCtx, "terminal.list", map[string]any{"all": true})
				cancel()
				if err == nil {
					if next := reportCreatedSessions(raw, createdSince); next.After(createdSince) {
						createdSince = next
						writeSessionMark(createdPath, createdSince)
					}
					if next := reportSessionExits(raw, exitedSince); next.After(exitedSince) {
						exitedSince = next
						writeSessionMark(exitedPath, exitedSince)
					}
				}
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
		telemetry.Record("cloud_session_started", withAttempt(telemetry.Fields{"step": kind}, launch.Labels))
	}
	return newest
}

// withAttempt adds the launching click's attempt ID as run_id when labels
// carry a valid one (FEN-1316).
func withAttempt(fields telemetry.Fields, labels map[string]string) telemetry.Fields {
	if attempt := labels[AttemptLabel]; ValidAttempt(attempt) {
		fields["run_id"] = attempt
	}
	return fields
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

// FEN-1254: cloud_session_exited says how each agent session on the cloud
// computer ended, from the facts Herdr keeps for a finished terminal (it
// keeps finished terminals for a day, and this looks every 30 seconds): the
// agent, its exit code or signal, Herdr's reason, how long it ran and
// whether it was a person's session or a thread's. Never the title, folder,
// command line, output or session ID. These reason fields are on every exit,
// so a session that ends within its first minute (FEN-1316) is told apart by
// duration_ms with op, exit_code and status beside it.

// sessionExitReasons are the reasons herdr-core records when a terminal
// finishes (runtime.rs finish_reason and record_finish).
var sessionExitReasons = map[string]bool{"exited": true, "killed": true, "signaled": true, "holder_lost": true, "stopped_by_restart": true, "host_shutdown": true, "server_stop": true}

// sessionExitAgents are the agents reported by name; any other is "other".
var sessionExitAgents = map[string]bool{"claude": true, "codex": true, "agy": true, "grok": true, "kimi": true, "cursor": true, "opencode": true, "pi": true, "zcode": true}

// reportSessionExits records cloud_session_exited for each agent session in
// Herdr's terminal.list result that finished after since, and returns the
// newest finish time it saw.
func reportSessionExits(raw json.RawMessage, since time.Time) time.Time {
	var listing struct {
		Terminals []struct {
			ExitCode   *float64          `json:"exit_code"`
			Signal     *float64          `json:"signal"`
			Reason     string            `json:"reason"`
			CreatedMS  float64           `json:"created_ms"`
			FinishedMS float64           `json:"finished_ms"`
			Labels     map[string]string `json:"labels"`
		} `json:"terminals"`
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &listing) != nil {
		return since
	}
	newest := since
	for _, row := range listing.Terminals {
		if row.FinishedMS <= 0 {
			continue
		}
		finished := time.UnixMilli(int64(row.FinishedMS))
		if !finished.After(since) {
			continue
		}
		if finished.After(newest) {
			newest = finished
		}
		agent := row.Labels["fennec.agent"]
		if row.Labels["fennec.session"] == "" || agent == "" || agent == ShellAgent {
			continue
		}
		fields := telemetry.Fields{"step": "interactive", "method": "other", "op": "other"}
		if row.Labels["fennec.request"] != "" {
			fields["step"] = "thread"
		}
		if sessionExitAgents[agent] {
			fields["method"] = agent
		}
		if sessionExitReasons[row.Reason] {
			fields["op"] = row.Reason
		}
		if row.ExitCode != nil {
			fields["exit_code"] = int64(*row.ExitCode)
		}
		if row.Signal != nil {
			fields["status"] = int64(*row.Signal)
		}
		if row.CreatedMS > 0 && row.FinishedMS >= row.CreatedMS {
			fields["duration_ms"] = int64(row.FinishedMS - row.CreatedMS)
		}
		telemetry.Record("cloud_session_exited", withAttempt(fields, row.Labels))
	}
	return newest
}

// reportCreatedSessions uses confirmed terminals, including those already finished,
// instead of launch intents. A separate watermark avoids replaying old launches.
func reportCreatedSessions(raw json.RawMessage, since time.Time) time.Time {
	var listing struct {
		Terminals []struct {
			CreatedMS float64           `json:"created_ms"`
			Labels    map[string]string `json:"labels"`
		} `json:"terminals"`
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &listing) != nil {
		return since
	}
	newest := since
	for _, row := range listing.Terminals {
		created := time.UnixMilli(int64(row.CreatedMS))
		if row.CreatedMS <= 0 || !created.After(since) {
			continue
		}
		if created.After(newest) {
			newest = created
		}
		agent := row.Labels["fennec.agent"]
		if row.Labels["fennec.session"] == "" || agent == "" || agent == ShellAgent || row.Labels[LoginLabel] != "" {
			continue
		}
		if !sessionExitAgents[agent] {
			agent = "other"
		}
		kind := "interactive"
		if row.Labels["fennec.request"] != "" {
			kind = "thread"
		} else if row.Labels[BackgroundLabel] == "1" {
			kind = "background"
		}
		telemetry.Record("agent_session_created", withAttempt(telemetry.Fields{"agent": agent, "location": "cloud", "step": kind}, row.Labels))
	}
	return newest
}
