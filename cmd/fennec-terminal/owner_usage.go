package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fennec/internal/agents/owner"
	"fennec/internal/board"
)

func ownerUsageCommand(args []string) error {
	homeDefault, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("owner-usage", flag.ContinueOnError)
	home := flags.String("home", homeDefault, "Board home directory")
	project := flags.String("project", "", "Project ID")
	window := flags.Duration("window", 24*time.Hour, "Trailing window")
	fromText := flags.String("from", "", "Inclusive RFC3339 run start time")
	untilText := flags.String("until", "", "Exclusive RFC3339 run start time (default now)")
	infer := flags.Bool("infer", false, "Infer legacy wake types from archived channel timestamps (reads history)")
	snapshot := flags.Bool("snapshot", false, "Include current fresh prompt text estimates (reads board; no inference)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *project == "" || filepath.Base(*project) != *project || *project == "." || *project == ".." {
		return fmt.Errorf("-project must be a project ID")
	}
	until := time.Now()
	if *untilText != "" {
		until, err = time.Parse(time.RFC3339, *untilText)
		if err != nil {
			return err
		}
	}
	from := until.Add(-*window)
	if *fromText != "" {
		from, err = time.Parse(time.RFC3339, *fromText)
		if err != nil {
			return err
		}
	}
	if !from.Before(until) {
		return fmt.Errorf("from must be before until")
	}
	directory := filepath.Join(*home, ".fen", "board", "main", "projects", *project)
	file, err := os.Open(owner.UsageFile(directory))
	if err != nil {
		return err
	}
	defer file.Close()
	var history []board.MainMessage
	if *infer {
		history, err = owner.TokenHistory(directory)
		if err != nil {
			return err
		}
	}
	report, err := owner.ReadTokenReport(file, from, until, history)
	if err != nil {
		return err
	}
	result := struct {
		owner.TokenReport
		Snapshot map[string]float64 `json:"current_fresh_prompt_estimate,omitempty"`
	}{TokenReport: report}
	if *snapshot {
		result.Snapshot, err = owner.CurrentTokenSnapshot(*home, *project)
		if err != nil {
			return err
		}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}
