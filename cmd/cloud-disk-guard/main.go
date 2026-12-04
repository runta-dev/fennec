package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/diskguard"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	fs := flag.NewFlagSet(sub, flag.ExitOnError)
	threshold := fs.Int("threshold", 85, "disk usage percent threshold for pressure cleanup and alerting")
	dryRun := fs.Bool("dry-run", false, "report what would be removed without deleting anything")
	force := fs.Bool("force", false, "run pressure cleanup even below threshold")
	asJSON := fs.Bool("json", false, "print full JSON report")
	routineJSON := fs.Bool("routine-json", false, "emit Fennec Monitor fire JSON line if still >= threshold after cleanup")
	logFile := fs.String("log", "", "optional path to append summary log lines")
	sharedGo := fs.String("shared-go-cache", "/var/lib/fennec-ci/.cache/go-build", "comma-separated Go build caches of other accounts (CI runner) trimmed within the Go budget")
	_ = fs.Parse(os.Args[2:])

	home, _ := os.UserHomeDir()
	lockPath := filepath.Join(home, ".local", "state", "cloud-disk-guard.lock")
	unlock, err := diskguard.AcquireLock(lockPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cloud-disk-guard: %v\n", err)
		os.Exit(0)
	}
	defer unlock()

	var sharedGoCaches []string
	for _, dir := range strings.Split(*sharedGo, ",") {
		if dir = strings.TrimSpace(dir); dir != "" {
			sharedGoCaches = append(sharedGoCaches, dir)
		}
	}
	cfg := diskguard.Config{
		Home:           home,
		MountPath:      "/",
		ThresholdPct:   *threshold,
		DryRun:         *dryRun,
		ForcePressure:  *force,
		SharedGoCaches: sharedGoCaches,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	switch sub {
	case "sweep":
		rep, err := diskguard.Run(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cloud-disk-guard sweep: %v\n", err)
			os.Exit(1)
		}
		appendLog(*logFile, rep)
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
			return
		}
		fmt.Println(rep.FormatSummary())
	case "check":
		rep, err := diskguard.Run(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cloud-disk-guard check: %v\n", err)
			os.Exit(1)
		}
		appendLog(*logFile, rep)
		fmt.Println(rep.FormatSummary())
		if rep.StillOverThreshold && *routineJSON {
			var topParts []string
			for _, d := range rep.TopDirs {
				topParts = append(topParts, fmt.Sprintf("%s=%dMB", d.Path, d.Bytes/(1024*1024)))
			}
			day := rep.Timestamp.UTC().Format("20060102")
			payload := map[string]any{
				"fire": fmt.Sprintf("Cloud disk still %d%% after auto-cleanup (was %d%%, freed %dMB)", rep.After.UsePct, rep.Before.UsePct, rep.FreedMB),
				"detail": fmt.Sprintf("before=%d%% (%dMB avail) after=%d%% (%dMB avail) freed=%dMB held=%s top=%s",
					rep.Before.UsePct, rep.Before.AvailMB, rep.After.UsePct, rep.After.AvailMB, rep.FreedMB, rep.HeldSummary(), strings.Join(topParts, ", ")),
				"key":      "disk-guard-" + day,
				"failures": []string{fmt.Sprintf("Cloud disk %d%% remains >= %d%% after automatic reclaim", rep.After.UsePct, rep.ThresholdPct)},
			}
			line, _ := json.Marshal(payload)
			fmt.Println(string(line))
		}
	case "report":
		reportCfg := cfg
		reportCfg.DryRun = true
		reportCfg.ForcePressure = false
		rep, err := diskguard.Run(ctx, reportCfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cloud-disk-guard report: %v\n", err)
			os.Exit(1)
		}
		rep.TopDirs = diskguard.TopConsumers(cfg)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	default:
		usage()
		os.Exit(2)
	}
}

func appendLog(path string, rep diskguard.Report) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", rep.Timestamp.Format(time.RFC3339), rep.FormatSummary())
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: cloud-disk-guard <sweep|check|report> [--threshold=85] [--dry-run] [--force] [--json] [--routine-json] [--log=PATH] [--shared-go-cache=DIR[,DIR]]")
}
