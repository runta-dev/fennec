package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type record struct {
	Path string
	Result
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return (values[middle-1] + values[middle]) / 2
	}
	return values[middle]
}

func reading(result Result, phase string, seconds float64) (Sample, bool) {
	for _, sample := range result.Samples {
		if sample.Phase == phase && sample.Seconds >= seconds && sample.Seconds < seconds+2 {
			return sample, true
		}
	}
	return Sample{}, false
}

func memory(records []record, phase string, seconds float64, average bool) string {
	var rss, pss []float64
	for _, record := range records {
		sample, exists := reading(record.Result, phase, seconds)
		if !exists {
			return "missing"
		}
		for _, process := range sample.Processes {
			if process.Error != "" {
				return "invalid"
			}
		}
		rss = append(rss, float64(sample.RSSKiB)/1024)
		pss = append(pss, float64(sample.PSSKiB)/1024)
	}
	if len(rss) == 0 {
		return "missing"
	}
	if average {
		var sumRSS, sumPSS float64
		for index := range rss {
			sumRSS += rss[index]
			sumPSS += pss[index]
		}
		return fmt.Sprintf("%.1f / %.1f", sumRSS/float64(len(rss)), sumPSS/float64(len(pss)))
	}
	return fmt.Sprintf("%.1f / %.1f", median(rss), median(pss))
}

func report(pattern string) error {
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return err
	}
	groups := map[string][]record{}
	versions := map[string]string{}
	var all []record
	for _, path := range paths {
		name := filepath.Base(path)
		category := ""
		for _, prefix := range []string{"base-", "opt-", "five-", "lever-", "control-", "sharedlean-"} {
			if strings.HasPrefix(name, prefix) {
				category = strings.TrimSuffix(prefix, "-")
			}
		}
		if category == "" || strings.Contains(name, "pilot") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var result Result
		if err := json.Unmarshal(data, &result); err != nil {
			return err
		}
		if result.Error != "" {
			return fmt.Errorf("%s: %s", path, result.Error)
		}
		if category == "lever" {
			category += "/" + result.Config.Variant
		}
		entry := record{Path: name, Result: result}
		if result.Config.Version != "" {
			if previous := versions[result.Config.Agent]; previous != "" && previous != result.Config.Version {
				return fmt.Errorf("%s: mixed versions %s and %s", result.Config.Agent, previous, result.Config.Version)
			}
			versions[result.Config.Agent] = result.Config.Version
		}
		groups[result.Config.Agent+"/"+category] = append(groups[result.Config.Agent+"/"+category], entry)
		all = append(all, entry)
	}
	agents := []string{"claude", "codex", "pi", "agy"}
	for _, agent := range agents {
		for category, count := range map[string]int{"base": 3, "opt": 3, "five": 5} {
			if len(groups[agent+"/"+category]) != count {
				return fmt.Errorf("%s/%s: expected %d complete records, found %d", agent, category, count, len(groups[agent+"/"+category]))
			}
			phases := []string{"after_reply"}
			if category != "opt" {
				phases = append(phases, "untouched")
			}
			for _, entry := range groups[agent+"/"+category] {
				for _, phase := range phases {
					for _, seconds := range []float64{30, 300} {
						sample, exists := reading(entry.Result, phase, seconds)
						if !exists || len(sample.Processes) == 0 {
							return fmt.Errorf("%s: missing %s %.0fs sample", entry.Path, phase, seconds)
						}
						for _, process := range sample.Processes {
							if process.Error != "" {
								return fmt.Errorf("%s: invalid process sample: %s", entry.Path, process.Error)
							}
						}
					}
				}
			}
		}
	}
	fmt.Println("## Baseline, five sessions and combined optimization\n\nMemory is MiB; each cell is RSS / PSS. Individual conditions are three-trial medians; the five-session cohort is a mean.")
	fmt.Println("\n| Agent | Version | Cold start, s | Untouched 30s RSS/PSS | Untouched 300s RSS/PSS | Replied 30s RSS/PSS | Replied 300s RSS/PSS | Five sessions, replied 300s mean RSS/PSS | Optimized replied 300s RSS/PSS |")
	fmt.Println("|---|---|---:|---:|---:|---:|---:|---:|---:|")
	for _, agent := range agents {
		baseline := groups[agent+"/base"]
		var cold []float64
		for _, entry := range baseline {
			cold = append(cold, entry.ColdSeconds)
		}
		fmt.Printf("| %s | %s | %.3f | %s | %s | %s | %s | %s | %s |\n", agent, versions[agent], median(cold), memory(baseline, "untouched", 30, false), memory(baseline, "untouched", 300, false), memory(baseline, "after_reply", 30, false), memory(baseline, "after_reply", 300, false), memory(groups[agent+"/five"], "after_reply", 300, true), memory(groups[agent+"/opt"], "after_reply", 300, false))
	}
	fmt.Println("\n| Agent | Process role | Replied 300s RSS/PSS, median MiB | Present trials |")
	fmt.Println("|---|---|---:|---:|")
	for _, agent := range agents {
		baseline := groups[agent+"/base"]
		roles := map[string]bool{}
		for _, entry := range baseline {
			sample, _ := reading(entry.Result, "after_reply", 300)
			for _, process := range sample.Processes {
				roles[process.Role] = true
			}
		}
		var names []string
		for role := range roles {
			names = append(names, role)
		}
		sort.Strings(names)
		for _, role := range names {
			var rss, pss []float64
			present := 0
			for _, entry := range baseline {
				sample, _ := reading(entry.Result, "after_reply", 300)
				var sumRSS, sumPSS int64
				found := false
				for _, process := range sample.Processes {
					if process.Role == role {
						sumRSS += process.RSSKiB
						sumPSS += process.PSSKiB
						found = true
					}
				}
				if found {
					present++
				}
				rss = append(rss, float64(sumRSS)/1024)
				pss = append(pss, float64(sumPSS)/1024)
			}
			fmt.Printf("| %s | %s | %.1f / %.1f | %d/3 |\n", agent, role, median(rss), median(pss), present)
		}
	}
	if err := reportLevers(groups); err != nil {
		return err
	}
	reportStability(groups, agents)
	encoded, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if output := os.Getenv("BENCH_REPORT_JSON"); output != "" {
		return os.WriteFile(output, encoded, 0600)
	}
	return nil
}

func reportStability(groups map[string][]record, agents []string) {
	fmt.Println("\n## Thirty seconds to five minutes")
	fmt.Println("\nPaired changes in baseline trials, MiB. A positive change means growth; three short trials do not establish a leak. Ranges preserve outliers hidden by medians.")
	fmt.Println("\n| Agent | Phase | Median RSS/PSS change | RSS change range | PSS change range |")
	fmt.Println("|---|---|---:|---:|---:|")
	for _, agent := range agents {
		for _, phase := range []string{"untouched", "after_reply"} {
			var rss, pss []float64
			for _, entry := range groups[agent+"/base"] {
				first, _ := reading(entry.Result, phase, 30)
				last, _ := reading(entry.Result, phase, 300)
				rss = append(rss, float64(last.RSSKiB-first.RSSKiB)/1024)
				pss = append(pss, float64(last.PSSKiB-first.PSSKiB)/1024)
			}
			rssMedian, pssMedian := median(rss), median(pss)
			fmt.Printf("| %s | %s | %+.1f / %+.1f | %+.1f to %+.1f | %+.1f to %+.1f |\n", agent, phase, rssMedian, pssMedian, rss[0], rss[len(rss)-1], pss[0], pss[len(pss)-1])
		}
	}
	fmt.Println("\n## Matched TUI control variation")
	fmt.Println("\nThree immediate-prompt trials, five-minute replied idle, MiB.")
	fmt.Println("\n| Agent | Median RSS/PSS | RSS range | PSS range |")
	fmt.Println("|---|---:|---:|---:|")
	for _, agent := range agents {
		var rss, pss []float64
		for _, entry := range groups[agent+"/control"] {
			last, _ := reading(entry.Result, "after_reply", 300)
			rss = append(rss, float64(last.RSSKiB)/1024)
			pss = append(pss, float64(last.PSSKiB)/1024)
		}
		if len(rss) == 0 {
			continue
		}
		rssMedian, pssMedian := median(rss), median(pss)
		fmt.Printf("| %s | %.1f / %.1f | %.1f to %.1f | %.1f to %.1f |\n", agent, rssMedian, pssMedian, rss[0], rss[len(rss)-1], pss[0], pss[len(pss)-1])
	}
}
