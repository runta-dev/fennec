package main

import (
	"fmt"
	"sort"
	"strings"
)

func statistic(records []record, extract func(Result) float64) string {
	var values []float64
	for _, entry := range records {
		if value := extract(entry.Result); value > 0 {
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return "not recorded"
	}
	return fmt.Sprintf("%.3f (n=%d)", median(values), len(values))
}

func reportLevers(groups map[string][]record) error {
	var keys []string
	for key, records := range groups {
		if strings.HasSuffix(key, "/sharedlean") {
			if len(records) != 5 {
				return fmt.Errorf("%s: expected 5 shared lean sessions", key)
			}
			for _, entry := range records {
				if _, exists := reading(entry.Result, "after_reply", 300); !exists || entry.Finished.IsZero() {
					return fmt.Errorf("%s: incomplete shared lean cohort", entry.Path)
				}
			}
			continue
		}
		if strings.Contains(key, "/five") {
			continue
		}
		keys = append(keys, key)
		if strings.HasSuffix(key, "/control") {
			if len(records) != 3 {
				return fmt.Errorf("%s: expected 3 matched controls, found %d", key, len(records))
			}
			for _, entry := range records {
				if entry.ResponseSeconds <= 0 || entry.Finished.IsZero() {
					return fmt.Errorf("%s: incomplete matched control", entry.Path)
				}
			}
		}
		if !strings.Contains(key, "/lever/") && !strings.HasSuffix(key, "/control") {
			continue
		}
		if len(records) != 3 {
			return fmt.Errorf("%s: expected 3 trials, found %d", key, len(records))
		}
		for _, entry := range records {
			if entry.Finished.IsZero() {
				return fmt.Errorf("%s: collector has not finished", entry.Path)
			}
			if entry.Config.ReclaimHighMiB > 0 && entry.WakeResponseSeconds <= 0 {
				return fmt.Errorf("%s: wake response missing", entry.Path)
			}
			if entry.Config.ReclaimHighMiB > 0 {
				found := false
				for _, snapshot := range entry.Samples {
					if snapshot.Phase == "after_wake" && len(snapshot.Processes) > 0 {
						found = true
					}
				}
				if !found {
					return fmt.Errorf("%s: after-wake memory missing", entry.Path)
				}
			}
			if entry.Config.LogicalSessions > 1 && entry.FirstSessionResumeSeconds <= 0 {
				return fmt.Errorf("%s: first session was not resumed", entry.Path)
			}
			phases := []string{"after_reply"}
			if entry.Config.Variant == "lite" || entry.Config.Variant == "jitless" {
				phases = []string{"untouched"}
			}
			if entry.Config.ReclaimHighMiB > 0 {
				phases = append(phases, "reclaimed")
			}
			if entry.Config.LogicalSessions > 1 {
				phases = append(phases, fmt.Sprintf("logical_sessions_%d", entry.Config.LogicalSessions))
			}
			for _, phase := range phases {
				for _, seconds := range []float64{30, 300} {
					snapshot, exists := reading(entry.Result, phase, seconds)
					if !exists || len(snapshot.Processes) == 0 {
						return fmt.Errorf("%s: missing %s %.0fs", entry.Path, phase, seconds)
					}
					for _, process := range snapshot.Processes {
						if process.Error != "" {
							return fmt.Errorf("%s: %s", entry.Path, process.Error)
						}
					}
				}
			}
		}
	}
	sort.Strings(keys)
	fmt.Println("\n## Independent conditions and timing")
	fmt.Println("\nMemory is RSS / PSS in MiB at 300 seconds. Time is median seconds; n excludes unrecorded values. Lite/jitless rows are untouched startup only: requests fail.")
	fmt.Println("\n| Condition | Idle RSS/PSS | Input-ready wall | Startup CPU | Reply wall | Reply CPU |")
	fmt.Println("|---|---:|---:|---:|---:|---:|")
	for _, key := range keys {
		records := groups[key]
		phase := "after_reply"
		if records[0].Config.Variant == "lite" || records[0].Config.Variant == "jitless" {
			phase = "untouched"
		}
		idle := memory(records, phase, 300, false)
		fmt.Printf("| %s | %s | %s | %s | %s | %s |\n", key, idle,
			statistic(records, func(result Result) float64 { return result.ColdSeconds }),
			statistic(records, func(result Result) float64 { return result.StartupCPUSeconds }),
			statistic(records, func(result Result) float64 { return result.ResponseSeconds }),
			statistic(records, func(result Result) float64 { return result.ResponseCPUSeconds }))
	}
	fmt.Println("\n## Reclaim and wake")
	fmt.Println("\n| Agent | First reply, 300s RSS/PSS | Reclaimed RSS/PSS | Swapped MiB | Reclaim wall s | Awake reply wall s | Wake reply wall s | Awake CPU s | Wake CPU s | Wake major faults |")
	fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, key := range keys {
		records := groups[key]
		if records[0].Config.ReclaimHighMiB == 0 {
			continue
		}
		var swaps, faults []float64
		for _, entry := range records {
			snapshot, _ := reading(entry.Result, "reclaimed", 300)
			swaps = append(swaps, float64(snapshot.SwapKiB)/1024)
			faults = append(faults, float64(entry.WakeMajorFaults))
		}
		fmt.Printf("| %s | %s | %s | %.1f | %s | %s | %s | %s | %s | %.0f |\n", records[0].Config.Agent,
			memory(records, "after_reply", 300, false), memory(records, "reclaimed", 300, false), median(swaps),
			statistic(records, func(result Result) float64 { return result.ReclaimSeconds }),
			statistic(records, func(result Result) float64 { return result.ControlResponseSeconds }),
			statistic(records, func(result Result) float64 { return result.WakeResponseSeconds }),
			statistic(records, func(result Result) float64 { return result.ControlCPUSeconds }),
			statistic(records, func(result Result) float64 { return result.WakeCPUSeconds }), median(faults))
	}
	fmt.Println("\nPaired wake delta is the median of each trial's wake-minus-awake reply time, not a difference of medians. These are complete model replies, not pure page-in latency.")
	fmt.Println("\n| Agent | Paired wake delta, s | Delta range, s | Immediately after wake RSS/PSS |")
	fmt.Println("|---|---:|---:|---:|")
	for _, key := range keys {
		records := groups[key]
		if records[0].Config.ReclaimHighMiB == 0 {
			continue
		}
		var deltas, rss, pss []float64
		for _, entry := range records {
			deltas = append(deltas, entry.WakeResponseSeconds-entry.ControlResponseSeconds)
			for _, snapshot := range entry.Samples {
				if snapshot.Phase == "after_wake" {
					rss = append(rss, float64(snapshot.RSSKiB)/1024)
					pss = append(pss, float64(snapshot.PSSKiB)/1024)
				}
			}
		}
		deltaMedian := median(deltas)
		fmt.Printf("| %s | %+.3f | %+.3f to %+.3f | %.1f / %.1f |\n", records[0].Config.Agent, deltaMedian, deltas[0], deltas[len(deltas)-1], median(rss), median(pss))
	}
	fmt.Println("\n## Multiple logical sessions in one process")
	fmt.Println("\n| Agent | One session RSS/PSS | Five sessions total RSS/PSS | Extra session RSS/PSS, paired (five minus one)/4 | First session resumed, reply s |")
	fmt.Println("|---|---:|---:|---:|---:|")
	for _, key := range keys {
		records := groups[key]
		if records[0].Config.LogicalSessions != 5 {
			continue
		}
		var rss, pss []float64
		for _, entry := range records {
			one, _ := reading(entry.Result, "after_reply", 300)
			five, _ := reading(entry.Result, "logical_sessions_5", 300)
			rss = append(rss, float64(five.RSSKiB-one.RSSKiB)/4096)
			pss = append(pss, float64(five.PSSKiB-one.PSSKiB)/4096)
		}
		agent := records[0].Config.Agent
		if records[0].Config.Protocol == "pi-sdk" {
			agent += " SDK (Node REPL fixture)"
		}
		fmt.Printf("| %s | %s | %s | %.1f / %.1f | %s |\n", agent, memory(records, "after_reply", 300, false), memory(records, "logical_sessions_5", 300, false), median(rss), median(pss), statistic(records, func(result Result) float64 { return result.FirstSessionResumeSeconds }))
	}
	reportClaudeMappings(groups)
	if records := groups["claude/sharedlean"]; len(records) > 0 {
		fmt.Println("\n## Combined Claude headless/bare with five processes")
		fmt.Println("\nOne cohort, five independent replied sessions, all alive through the 300-second samples. This combines headless, bare/nonessential controls and executable-page sharing; it is not an independent lever estimate.")
		fmt.Printf("\nMean per-session RSS / PSS: **%s MiB**.\n", memory(records, "after_reply", 300, true))
	}
	return nil
}

func reportClaudeMappings(groups map[string][]record) {
	conditions := []string{"claude/base", "claude/control", "claude/lever/headless", "claude/opt", "claude/lever/headless-bare"}
	categories := map[string]bool{}
	for _, condition := range conditions {
		for _, entry := range groups[condition] {
			snapshot, _ := reading(entry.Result, "after_reply", 300)
			for _, process := range snapshot.Processes {
				for category := range process.Mappings {
					categories[category] = true
				}
			}
		}
	}
	var names []string
	for category := range categories {
		names = append(names, category)
	}
	sort.Strings(names)
	fmt.Println("\n## Claude mapping categories")
	fmt.Println("\nEach cell is median RSS / PSS MiB with its available sample count. Anonymous data is not a JS-heap measurement; anonymous executable mappings do not separate JIT and wasm.")
	fmt.Println("\n| Mapping category | TUI baseline | Matched TUI control | Headless | Combined TUI optimization | Headless/bare |")
	fmt.Println("|---|---:|---:|---:|---:|---:|")
	for _, category := range names {
		fmt.Printf("| %s", category)
		for _, condition := range conditions {
			var rss, pss []float64
			for _, entry := range groups[condition] {
				snapshot, _ := reading(entry.Result, "after_reply", 300)
				var total Mapping
				available := false
				for _, process := range snapshot.Processes {
					if len(process.Mappings) > 0 {
						available = true
					}
					total.RSSKiB += process.Mappings[category].RSSKiB
					total.PSSKiB += process.Mappings[category].PSSKiB
				}
				if available {
					rss = append(rss, float64(total.RSSKiB)/1024)
					pss = append(pss, float64(total.PSSKiB)/1024)
				}
			}
			if len(rss) == 0 {
				fmt.Print(" | not recorded")
			} else {
				fmt.Printf(" | %.1f / %.1f (n=%d)", median(rss), median(pss), len(rss))
			}
		}
		fmt.Println(" |")
	}
}
