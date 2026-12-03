package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type buildEvent struct {
	Event     string    `json:"event"`
	At        time.Time `json:"at"`
	ID        string    `json:"build_id"`
	Duration  int64     `json:"duration_ms"`
	Cache     string    `json:"cache_state"`
	Threads   []string  `json:"covered_threads"`
	Exit      int       `json:"exit_code"`
	Preempted bool      `json:"preempted"`
	Desktop   bool      `json:"desktop"`
	Failure   string    `json:"failure_reason"`
	Waiting   int       `json:"waiting_count"`
}

type request struct {
	Thread   string    `json:"thread"`
	QueuedAt time.Time `json:"queued_at"`
	PushedAt time.Time `json:"pushed_at"`
}

func lines(path string, consume func(buildEvent)) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var event buildEvent
		if err := json.Unmarshal(line, &event); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		consume(event)
	}
}

func percentile(values []int64) *int64 {
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(left, right int) bool { return values[left] < values[right] })
	value := values[int(math.Ceil(float64(len(values))*0.95))-1]
	return &value
}

func run() error {
	state := flag.String("state", "", "build state directory")
	window := flag.Duration("window", 24*time.Hour, "observation window")
	flag.Parse()
	if *state == "" || *window <= 0 {
		return fmt.Errorf("state and a positive window are required")
	}
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	since := now.Add(-*window)
	requests := map[string]request{}
	files, err := filepath.Glob(filepath.Join(*state, "requests", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var entry request
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		requests[entry.Thread] = entry
	}
	var warm, pushReady []int64
	ready := map[string]time.Time{}
	seen := map[string]bool{}
	completed, failed, preemptions, queueSamples, peak := 0, 0, 0, 0, 0
	err = lines(filepath.Join(*state, "builds.jsonl"), func(event buildEvent) {
		if event.At.Before(since) || event.At.After(now) || !event.Desktop {
			return
		}
		if event.Event != "finish" && event.Event != "reuse" {
			return
		}
		if event.Event == "finish" && !seen[event.ID] {
			seen[event.ID] = true
			completed++
			if event.Preempted {
				preemptions++
			} else if event.Exit != 0 || event.Failure != "" {
				failed++
			}
			if event.Exit == 0 && event.Failure == "" && !event.Preempted && event.Cache == "warm" && event.Duration > 0 {
				warm = append(warm, event.Duration)
			}
		}
		if event.Preempted || event.Exit != 0 || event.Failure != "" {
			return
		}
		for _, thread := range event.Threads {
			entry, exists := requests[thread]
			if !exists || entry.PushedAt.IsZero() || event.At.Before(entry.PushedAt) || event.At.Before(entry.QueuedAt) {
				continue
			}
			if previous, exists := ready[thread]; !exists || event.At.Before(previous) {
				ready[thread] = event.At
			}
		}
	})
	if err != nil {
		return err
	}
	for thread, at := range ready {
		pushReady = append(pushReady, at.Sub(requests[thread].PushedAt).Milliseconds())
	}
	err = lines(filepath.Join(*state, "batch-events.jsonl"), func(event buildEvent) {
		if event.Event != "queue" || event.At.Before(since) || event.At.After(now) {
			return
		}
		queueSamples++
		if event.Waiting > peak {
			peak = event.Waiting
		}
	})
	if err != nil {
		return err
	}
	var peakValue *int
	if queueSamples > 0 {
		peakValue = &peak
	}
	missingPush := 0
	for _, entry := range requests {
		if entry.PushedAt.IsZero() {
			missingPush++
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"schema": 1, "at": now, "since": since, "state": *state,
		"completed_builds": completed, "failed_builds": failed, "preemptions": preemptions,
		"warm_build_p95_ms": percentile(warm), "warm_build_samples": len(warm),
		"push_to_ready_p95_ms": percentile(pushReady), "push_to_ready_samples": len(pushReady),
		"requests_missing_push_time": missingPush, "registered_requests": len(requests),
		"observed_waiting_peak": peakValue, "queue_samples": queueSamples,
		"continuous_queue_coverage": false, "ready_boundary": "successful signed artifact publication; excludes installation",
	})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
