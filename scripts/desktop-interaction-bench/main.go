package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type sample struct {
	Operation               string  `json:"operation"`
	Project                 string  `json:"project"`
	Milliseconds            float64 `json:"milliseconds"`
	Cached                  bool    `json:"cached"`
	At                      string  `json:"at"`
	Boundary                string  `json:"boundary"`
	GPUPresentationMeasured bool    `json:"gpu_presentation_measured"`
}

func main() {
	shot := flag.String("shot", "", "Background Desktop screenshot path")
	frames := flag.String("background-frames", "", "FENNEC_DESKTOP_BACKGROUND_FRAMES output path (60 Hz test-only frame delivery)")
	project := flag.String("project", "", "Real project for channel opens")
	other := flag.String("other-project", "", "Second real project for switches")
	send := flag.String("send-project", "", "Project receiving ten real benchmark messages")
	output := flag.String("output", "interaction-results.json", "Raw report path")
	version := flag.String("source", "", "Desktop source commit")
	count := flag.Int("count", 10, "Samples per operation")
	budget := flag.Float64("budget-ms", 200, "Per-sample paint budget")
	coldProjects := flag.String("cold-projects", "", "Optional comma-separated projects to measure on first switch before warm runs")
	flag.Parse()
	if *shot == "" || *project == "" || *other == "" || *send == "" || *version == "" || *count < 1 || *other == *project {
		fmt.Fprintln(os.Stderr, "shot, two distinct projects, send-project, source and positive count are required")
		os.Exit(2)
	}
	var samples []sample
	if err := os.MkdirAll(filepath.Dir(*output), 0700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	run := func(command string, measured bool) error {
		if *frames != "" {
			request := (*frames)[:len(*frames)-len(filepath.Ext(*frames))] + ".request"
			if err := os.WriteFile(request, nil, 0600); err != nil {
				return err
			}
		}
		for _, path := range []string{*shot, *shot + ".interaction.json"} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		temporary := *shot + ".request.tmp"
		if err := os.WriteFile(temporary, []byte(command), 0600); err != nil {
			return err
		}
		if err := os.Rename(temporary, *shot+".request"); err != nil {
			return err
		}
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			_, requestErr := os.Stat(*shot + ".request")
			_, screenshotErr := os.Stat(*shot)
			if os.IsNotExist(requestErr) && screenshotErr == nil {
				if !measured {
					return nil
				}
				data, err := os.ReadFile(*shot + ".interaction.json")
				if err == nil {
					var result sample
					if err := json.Unmarshal(data, &result); err != nil {
						return err
					}
					samples = append(samples, result)
					image, err := os.ReadFile(*shot)
					if err != nil {
						return err
					}
					if err := os.WriteFile(fmt.Sprintf("%s.%s-%02d.png", *output, result.Operation, len(samples)), image, 0600); err != nil {
						return err
					}
					fmt.Printf("%s %s %.2f ms cached=%v\n", result.Operation, result.Project, result.Milliseconds, result.Cached)
					return nil
				}
				if !os.IsNotExist(err) {
					return err
				}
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
	var coldList []string
	if strings.TrimSpace(*coldProjects) != "" {
		for _, item := range strings.Split(*coldProjects, ",") {
			if id := strings.TrimSpace(item); id != "" {
				coldList = append(coldList, id)
			}
		}
	}
	for _, id := range coldList {
		step("measure-interaction:switch:"+id, true)
	}
	step("main:"+*project, false)
	step("main:"+*other, false)
	for index := 0; index < *count; index++ {
		step("settings:"+*project+":general", false)
		step("measure-interaction:open:"+*project, true)
	}
	for index := 0; index < *count; index++ {
		target := *other
		if index%2 == 1 {
			target = *project
		}
		step("measure-interaction:switch:"+target, true)
	}
	step("main:"+*send, false)
	for index := 0; index < *count; index++ {
		step(fmt.Sprintf("measure-interaction:send:FEN-518 latency sample %d/%d (%s)", index+1, *count, time.Now().Format(time.RFC3339Nano)), true)
	}
	summary := map[string]any{}
	expectedSamples := *count*3 + len(coldList)
	passed := failure == nil && len(samples) == expectedSamples
	if len(coldList) > 0 && len(samples) >= len(coldList) {
		var coldValues []float64
		allCached := true
		for _, result := range samples[:len(coldList)] {
			coldValues = append(coldValues, result.Milliseconds)
			allCached = allCached && result.Cached
		}
		sort.Float64s(coldValues)
		median := (coldValues[(len(coldValues)-1)/2] + coldValues[len(coldValues)/2]) / 2
		worst := coldValues[len(coldValues)-1]
		summary["cold_switch"] = map[string]any{"count": len(coldValues), "median_ms": median, "worst_ms": worst, "all_cached": allCached}
		fmt.Printf("cold_switch n=%d median=%.2f ms worst=%.2f ms all_cached=%v\n", len(coldValues), median, worst, allCached)
		passed = passed && worst <= *budget && allCached
	}
	warmSamples := samples
	if len(coldList) > 0 && len(samples) >= len(coldList) {
		warmSamples = samples[len(coldList):]
	}
	for _, operation := range []string{"open", "switch", "send"} {
		var values []float64
		for _, result := range warmSamples {
			if result.Operation == operation {
				values = append(values, result.Milliseconds)
			}
		}
		sort.Float64s(values)
		if len(values) == 0 {
			continue
		}
		median := (values[(len(values)-1)/2] + values[len(values)/2]) / 2
		worst := values[len(values)-1]
		summary[operation] = map[string]any{"count": len(values), "median_ms": median, "worst_ms": worst}
		fmt.Printf("%s n=%d median=%.2f ms worst=%.2f ms\n", operation, len(values), median, worst)
		passed = passed && worst <= *budget && len(values) == *count
	}
	host, _ := os.Hostname()
	report := map[string]any{
		"source": *version, "client_host": host, "client_location_network_provider": "unknown",
		"server_environment_provider_region_zone": "unknown; capture board provenance alongside report",
		"workload":  "warm real channels; background window; actual sends to explicit send-project",
		"budget_ms": *budget, "paint_budget_passed": passed, "samples": samples, "summary": summary,
		"boundary_limit": "CPU paint after programmatic dispatch of the UI action; excludes OS input delivery and GPU presentation; not photon latency",
	}
	if *frames != "" {
		report["frame_delivery"] = "test-only AppKit displayLayer callbacks paced at 60 Hz in a background window; not physical display FPS"
	} else {
		report["frame_delivery"] = "native background window delivery; occlusion may suspend callbacks"
	}
	if failure != nil {
		report["failure"] = failure.Error()
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(*output), 0700)
	}
	if err == nil {
		err = os.WriteFile(*output, append(data, '\n'), 0600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !passed {
		fmt.Fprintln(os.Stderr, "Incomplete or over-budget run:", failure)
		os.Exit(1)
	}
}
