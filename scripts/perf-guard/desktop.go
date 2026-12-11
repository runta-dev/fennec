package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// desktop runs the Desktop suite on a Mac: a separate Desktop process in a
// background window (it never takes focus or touches the person's window,
// drafts or selection) on a preview fixture of the account (fixture.go),
// driven through the same shot requests as desktop-interaction-bench.
func desktop(args []string) error {
	fs := flag.NewFlagSet("desktop", flag.ExitOnError)
	binary := fs.String("binary", "", "fennec-desktop binary (inside the built Fennec.app)")
	fixturePath := fs.String("fixture", "", "preview fixture from `perf-guard fixture`")
	dir := fs.String("dir", "", "work directory for shots, logs and frames")
	out := fs.String("out", "", "results JSON to write")
	source := fs.String("source", "", "Desktop source commit")
	count := fs.Int("count", 10, "samples per operation")
	inputReady := fs.String("input-ready", "", "VM-only: prepare system-input measurement and wait for this path plus .done")
	only := fs.String("only", "", "comma-separated operations; default original suite, open_first uses its own fixture process")
	asUser := fs.Bool("as-console-user", false, "start Desktop through launchctl asuser (needs root); by default it starts directly, which works over ssh as the console user")
	fs.Parse(args)
	if *binary == "" || *fixturePath == "" || *dir == "" || *out == "" {
		return fmt.Errorf("-binary, -fixture, -dir and -out are required")
	}
	if *inputReady != "" {
		model, err := exec.Command("/usr/sbin/sysctl", "-n", "hw.model").Output()
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(model)), "VirtualMac") {
			return fmt.Errorf("input preparation may activate a window and requires a VirtualMac guest")
		}
	}
	var meta struct {
		PerfGuard struct {
			Project         string `json:"project"`
			Other           string `json:"other_project"`
			Threads         []int  `json:"threads"`
			Projects        int    `json:"projects"`
			ChannelMessages int    `json:"channel_messages"`
			FormMessageID   int    `json:"form_message_id"`
		} `json:"perf_guard"`
	}
	data, err := os.ReadFile(*fixturePath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return err
	}
	g := meta.PerfGuard
	want := func(op string) bool {
		return (*only == "" && op != "open_first") || strings.Contains(","+*only+",", ","+op+",")
	}
	if g.Project == "" || g.Other == "" {
		return fmt.Errorf("fixture names no two projects")
	}
	os.RemoveAll(*dir)
	if err := os.MkdirAll(*dir, 0700); err != nil {
		return err
	}
	if want("open_first") {
		data, err = firstVisitFixture(data, *count)
		if err != nil {
			return err
		}
		*fixturePath = filepath.Join(*dir, "fixture.json")
		if err := os.WriteFile(*fixturePath, data, 0600); err != nil {
			return err
		}
		defer os.Remove(*fixturePath)
	}
	shot := filepath.Join(*dir, "shot.png")
	frames := filepath.Join(*dir, "frames.json")
	benchLog := filepath.Join(*dir, "bench.jsonl")
	logFile, err := os.Create(filepath.Join(*dir, "desktop.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	env := []string{
		"FENNEC_DESKTOP_PREVIEW=" + *fixturePath,
		"FENNEC_DESKTOP_SHOT=" + shot,
		"FENNEC_DESKTOP_SHOT_BACKGROUND=1",
		"FENNEC_DESKTOP_BACKGROUND_FRAMES=" + frames,
		"FENNEC_DESKTOP_CHANNEL_CACHE_DIR=" + filepath.Join(*dir, "channel-cache"),
		"HERDR_APP_BENCH=" + benchLog,
		"FENNEC_DESKTOP_LOG=warn,fennec_desktop=info",
	}
	if want("cold_start") {
		env = append(env, "FENNEC_DESKTOP_MEASURE_COLD_START=1")
	}
	if *inputReady != "" {
		env = append(env, "FENNEC_DESKTOP_INPUT_BENCH=1")
	}
	var cmd *exec.Cmd
	if *asUser {
		cmd = exec.Command("/bin/launchctl", append([]string{"asuser", strconv.Itoa(os.Getuid()), "/usr/bin/env"}, append(env, *binary)...)...)
	} else {
		cmd = exec.Command(*binary)
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// The test frame driver draws an occluded background window; it runs 10 s
	// per request, so ask before launch (the cold start needs frames too).
	frameRequest := strings.TrimSuffix(frames, filepath.Ext(frames)) + ".request"
	if err := os.WriteFile(frameRequest, nil, 0600); err != nil {
		return err
	}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		cmd.Process.Kill()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
		}
	}()

	var samples []map[string]any
	readSample := func() (map[string]any, error) {
		raw, err := os.ReadFile(shot + ".interaction.json")
		if err != nil {
			return nil, err
		}
		var s map[string]any
		return s, json.Unmarshal(raw, &s)
	}
	if want("cold_start") {
		// Cold start: the first channel row drawn, from process start (the
		// sample starts in main(); launch overhead before it is added here).
		deadline := time.Now().Add(90 * time.Second)
		for asked := time.Now(); ; {
			if time.Since(asked) > 9*time.Second {
				os.WriteFile(frameRequest, nil, 0600)
				asked = time.Now()
			}
			if s, err := readSample(); err == nil {
				samples = append(samples, s)
				break
			}
			select {
			case err := <-exited:
				return fmt.Errorf("Desktop exited during cold start: %v (see %s)", err, logFile.Name())
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("no cold start sample after 90 s (see %s)", logFile.Name())
			}
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Printf("cold_start %.1f ms (process up %.0f ms)\n", samples[0]["milliseconds"], float64(time.Since(started).Milliseconds()))

	} else {
		time.Sleep(5 * time.Second)
	}
	run := func(command string, measured bool) error {
		if err := os.WriteFile(frameRequest, nil, 0600); err != nil {
			return err
		}
		for _, p := range []string{shot, shot + ".interaction.json"} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		if err := os.WriteFile(shot+".request.tmp", []byte(command), 0600); err != nil {
			return err
		}
		if err := os.Rename(shot+".request.tmp", shot+".request"); err != nil {
			return err
		}
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			_, requestErr := os.Stat(shot + ".request")
			_, shotErr := os.Stat(shot)
			if os.IsNotExist(requestErr) && shotErr == nil {
				if !measured {
					return nil
				}
				if s, err := readSample(); err == nil {
					samples = append(samples, s)
					fmt.Printf("%s %.1f ms\n", s["operation"], s["milliseconds"])
					return nil
				}
			}
			select {
			case err := <-exited:
				return fmt.Errorf("Desktop exited: %v", err)
			default:
			}
			time.Sleep(20 * time.Millisecond)
		}
		return fmt.Errorf("timed out: %s", command)
	}
	var failure error
	step := func(command string, measured bool) {
		if failure == nil {
			failure = run(command, measured)
		}
	}
	step("main:"+g.Project, false)
	step("main:"+g.Other, false)
	for index := 0; want("open_first") && index < *count; index++ {
		step("settings:"+g.Project+":general", false)
		step(fmt.Sprintf("measure-interaction:open_first:perf-first-%d", index), true)
	}
	if *inputReady != "" {
		step("main:"+g.Project, false)
		step("input-benchmark", false)
		if failure == nil {
			os.Remove(frameRequest)
			time.Sleep(11 * time.Second)
			failure = os.WriteFile(*inputReady, []byte(shot), 0600)
		}
		deadline := time.Now().Add(5 * time.Minute)
		for failure == nil {
			if _, err := os.Stat(*inputReady + ".done"); err == nil {
				break
			}
			if time.Now().After(deadline) {
				failure = errors.New("system input runner timed out")
				break
			}
			time.Sleep(time.Second)
		}
	}
	for i := 0; want("open") && i < *count; i++ {
		step("settings:"+g.Project+":general", false)
		step("measure-interaction:open:"+g.Project, true)
	}
	for i := 0; want("open_cold") && i < *count; i++ {
		step("settings:"+g.Project+":general", false)
		step("measure-interaction:open-cold:"+g.Project, true)
	}
	for i := 0; want("switch") && i < *count; i++ {
		target := g.Other
		if i%2 == 1 {
			target = g.Project
		}
		step("measure-interaction:switch:"+target, true)
	}
	step("main:"+g.Project, false)
	for i := 0; want("send") && i < *count; i++ {
		step(fmt.Sprintf("measure-interaction:send:perf-guard sample %d/%d", i+1, *count), true)
	}
	tabs := []string{"monitors", "ingestions", "sessions", "usage"}
	tabSamples := max(6, *count/2)
	for i := 0; want("tabs") && i < tabSamples*len(tabs); i++ {
		step("measure-interaction:tab:"+tabs[i%len(tabs)], true)
	}
	for i := 0; want("settings") && i < *count; i++ {
		step("main:"+g.Project, false)
		step("measure-interaction:settings:app", true)
	}
	step("main:"+g.Project, false)
	for i := 0; want("form") && g.FormMessageID > 0 && i < *count; i++ {
		step(fmt.Sprintf("measure-interaction:form-submit:%d", g.FormMessageID), true)
	}
	for i := 0; want("thread") && i < *count && len(g.Threads) > 0; i++ {
		step("measure-interaction:thread:"+strconv.Itoa(g.Threads[i%len(g.Threads)]), true)
	}
	for i := 0; want("scroll") && i < 3; i++ {
		step("main:"+g.Other, false)
		step("main:"+g.Project, false)
		step("measure-interaction:scroll:180", true)
	}
	// Idle: the test frame driver stops 10 s after the last request; then
	// whatever the window does is its own.
	idle := map[string]float64{}
	if failure == nil && want("idle") {
		time.Sleep(12 * time.Second)
		mark := countLines(benchLog)
		time.Sleep(10 * time.Second)
		idle, err = idleStats(benchLog, mark)
		if err != nil {
			failure = err
		}
	}
	host, _ := os.Hostname()
	report := map[string]any{
		"kind": "desktop", "source": *source, "host": host, "at": time.Now().UTC().Format(time.RFC3339),
		"fixture": g, "samples": samples, "idle": idle,
		"boundary": "programmatic UI action to CPU paint end of the frame showing the result, in a background window on a preview fixture of the account (no network); scroll is main-thread time per frame; idle counts the window's own animation-frame requests and main-thread CPU",
	}
	if want("open_first") {
		firstCount := 0
		for _, sample := range samples {
			if sample["operation"] == "open_first" {
				firstCount++
			}
		}
		report["first_visit_complete"] = failure == nil && firstCount == *count
		report["synthetic_first_visit_projects"] = *count
		report["local_channel_cache"] = "fresh isolated directory; preview disables disk writes; each synthetic ID visited once"
	}
	if failure != nil {
		report["failure"] = failure.Error()
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(*out, append(raw, '\n'), 0600); err != nil {
		return err
	}
	return failure
}

func countLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<20), 1<<22)
	for s.Scan() {
		n++
	}
	return n
}

// idleStats sums the bench lines after `skip`: animation frames the window
// asked for, frames drawn and main-thread CPU, per second.
func idleStats(path string, skip int) (map[string]float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<20), 1<<22)
	var seconds, raf, fps, mainUS float64
	for i := 0; s.Scan(); i++ {
		if i < skip {
			continue
		}
		var line struct {
			FPS       float64            `json:"fps"`
			Raf       map[string]float64 `json:"raf"`
			ThreadsUS map[string]float64 `json:"threads_us"`
		}
		if json.Unmarshal(s.Bytes(), &line) != nil {
			continue
		}
		seconds++
		fps += line.FPS
		for _, n := range line.Raf {
			raf += n
		}
		mainUS += line.ThreadsUS["main"]
	}
	if seconds == 0 {
		return nil, errors.New("no bench lines while idle (HERDR_APP_BENCH)")
	}
	return map[string]float64{
		"seconds":                seconds,
		"animation_frames_per_s": raf / seconds,
		"frames_per_s":           fps / seconds,
		"main_thread_cpu_pct":    mainUS / seconds / 1e4,
	}, nil
}
