package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

type request struct {
	Thread   string    `json:"thread"`
	SHA      string    `json:"source_sha"`
	QueuedAt time.Time `json:"queued_at"`
	PushedAt string    `json:"pushed_at,omitempty"`
}

type record struct {
	Schema         int       `json:"schema"`
	Event          string    `json:"event"`
	At             time.Time `json:"at"`
	BuildID        string    `json:"build_id,omitempty"`
	SourceSHA      string    `json:"source_sha"`
	Machine        string    `json:"machine"`
	StartedAt      string    `json:"started_at,omitempty"`
	FinishedAt     string    `json:"finished_at,omitempty"`
	DurationMS     int64     `json:"duration_ms,omitempty"`
	CacheState     string    `json:"cache_state"`
	CoveredThreads []string  `json:"covered_threads"`
	Slot           string    `json:"slot,omitempty"`
	Artifact       string    `json:"artifact,omitempty"`
	Preempted      bool      `json:"preempted"`
	FailureReason  string    `json:"failure_reason,omitempty"`
	ExitCode       int       `json:"exit_code"`
	Desktop        bool      `json:"desktop"`
	PreviousSHA    string    `json:"previous_sha,omitempty"`
	// Compile is set on finish when the build directory is known.
	Compile *compileAttribution `json:"compile,omitempty"`
}

var threadPattern = regexp.MustCompile(`^FEN-[0-9]+$`)
var shaPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flag := flag.NewFlagSet("dev-build-record", flag.ContinueOnError)
	state := flag.String("state", "", "internal state directory")
	repo := flag.String("repo", ".", "repository used for ancestor checks")
	event := flag.String("event", "", "request, start, finish or reuse")
	sha := flag.String("sha", "", "full source SHA")
	thread := flag.String("thread", "", "request key")
	pushedAt := flag.String("pushed-at", "", "verified push time in RFC3339; omitted when unknown")
	buildID := flag.String("build-id", "", "unique build attempt")
	started := flag.Int64("started", 0, "build start Unix seconds")
	cache := flag.String("cache", "unknown", "cold, warm, reused or unknown")
	slot := flag.String("slot", "", "allocated slot")
	artifact := flag.String("artifact", "", "published bundle path")
	preempted := flag.Bool("preempted", false, "cancelled by the batch scheduler")
	reason := flag.String("failure", "", "failure reason")
	exitCode := flag.Int("exit-code", 0, "command exit status")
	desktop := flag.Bool("desktop", false, "artifact includes Desktop")
	previousSHA := flag.String("previous-sha", "", "commit the build directory held before this build; empty for a new worktree")
	buildDir := flag.String("build-dir", "", "build directory; on finish, attribute rebuilt Rust units to commits")
	if err := flag.Parse(args); err != nil {
		return err
	}
	if *state == "" || !shaPattern.MatchString(*sha) {
		return fmt.Errorf("state directory and full source SHA are required")
	}
	if *pushedAt != "" {
		if _, err := time.Parse(time.RFC3339, *pushedAt); err != nil {
			return err
		}
	}
	if *cache != "cold" && *cache != "warm" && *cache != "reused" && *cache != "unknown" {
		return fmt.Errorf("invalid cache state")
	}
	if err := os.MkdirAll(*state, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(*state, "build-record.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	requests := filepath.Join(*state, "requests")
	if err := os.MkdirAll(requests, 0700); err != nil {
		return err
	}
	if *event == "request" {
		key := strings.ToUpper(*thread)
		if !threadPattern.MatchString(key) {
			return fmt.Errorf("invalid request key")
		}
		entry := request{Thread: key, SHA: *sha, QueuedAt: now, PushedAt: *pushedAt}
		path := filepath.Join(requests, key+".json")
		var previous request
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &previous) == nil {
			entry.QueuedAt = previous.QueuedAt
			if entry.SHA == previous.SHA && entry.PushedAt == "" {
				entry.PushedAt = previous.PushedAt
			}
		}
		data, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path+".tmp", data, 0600); err != nil {
			return err
		}
		return os.Rename(path+".tmp", path)
	}
	if *event != "start" && *event != "finish" && *event != "reuse" {
		return fmt.Errorf("invalid build event")
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	entry := record{Schema: 1, Event: *event, At: now, BuildID: *buildID, SourceSHA: *sha, Machine: host,
		CacheState: *cache, CoveredThreads: []string{}, Slot: *slot, Artifact: *artifact,
		Preempted: *preempted, FailureReason: *reason, ExitCode: *exitCode, Desktop: *desktop}
	if *previousSHA != "" && !shaPattern.MatchString(*previousSHA) {
		*previousSHA = ""
	}
	entry.PreviousSHA = *previousSHA
	if *event == "finish" && *buildDir != "" && *started > 0 {
		entry.Compile = attribute(*repo, *buildDir, *previousSHA, *sha, time.Unix(*started, 0))
	}
	if *started > 0 {
		begin := time.Unix(*started, 0).In(now.Location())
		entry.StartedAt = begin.Format(time.RFC3339)
		if *event != "start" {
			entry.FinishedAt = now.Format(time.RFC3339)
			entry.DurationMS = now.Sub(begin).Milliseconds()
		}
	}
	if *exitCode == 0 && !*preempted {
		entries, err := os.ReadDir(requests)
		if err != nil {
			return err
		}
		for _, file := range entries {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			var candidate request
			data, err := os.ReadFile(filepath.Join(requests, file.Name()))
			if err != nil || json.Unmarshal(data, &candidate) != nil || !shaPattern.MatchString(candidate.SHA) {
				return fmt.Errorf("invalid request record %s", file.Name())
			}
			command := exec.Command("git", "-C", *repo, "merge-base", "--is-ancestor", candidate.SHA, *sha)
			if err := command.Run(); err == nil {
				entry.CoveredThreads = append(entry.CoveredThreads, candidate.Thread)
			} else if failed, ok := err.(*exec.ExitError); !ok || failed.ExitCode() != 1 {
				return fmt.Errorf("cannot check ancestry for %s: %w", candidate.Thread, err)
			}
		}
		sort.Strings(entry.CoveredThreads)
	}
	output, err := os.OpenFile(filepath.Join(*state, "builds.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	if err := json.NewEncoder(output).Encode(entry); err != nil {
		return err
	}
	return output.Sync()
}
