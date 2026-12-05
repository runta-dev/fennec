// agent-text-eval runs the blinded ablation of agent-facing text recorded in
// docs/agent-text-audit/preregistration.md: it stages one clean tree per run,
// drives a fresh headless agent as its own Unix user, then collects diffs,
// probe results, transcript audits and judge scores.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type task struct {
	Name         string            `json:"name"`
	Base         string            `json:"base"`
	Reference    string            `json:"reference"`
	ProbeFiles   map[string]string `json:"probe_files"`
	ProbeRun     string            `json:"probe_run"`
	Suite        []string          `json:"suite"`
	Vet          []string          `json:"vet"`
	BaseFailures []string          `json:"base_failures"`
	UIFile       string            `json:"ui_file"`
	Prompt       string            `json:"prompt"`
}

type spec struct {
	PreAudit string `json:"pre_audit"`
	Tasks    []task `json:"tasks"`
}

// run is one replicate. Its ID and user name carry no condition or task.
type run struct {
	ID    string `json:"id"`
	User  string `json:"user"`
	Task  string `json:"task"`
	Arm   string `json:"arm"`
	Rep   int    `json:"rep"`
	Pilot bool   `json:"pilot,omitempty"`
}

var (
	repo = flag.String("repo", ".", "fennec checkout holding the harness")
	work = flag.String("work", filepath.Join(os.Getenv("HOME"), "eval-work"), "private harness directory")
	post = flag.String("post", "", "commit holding the post-audit text (condition B) and the checks")
)

func loadSpec() spec {
	data, err := os.ReadFile(filepath.Join(*repo, "docs/agent-text-audit/tasks.json"))
	if err != nil {
		fatal(err)
	}
	var s spec
	if err := json.Unmarshal(data, &s); err != nil {
		fatal(err)
	}
	return s
}

func (s spec) task(name string) task {
	for _, t := range s.Tasks {
		if t.Name == name {
			return t
		}
	}
	fatal(fmt.Errorf("unknown task %q", name))
	return task{}
}

func loadRuns() []run {
	var runs []run
	data, err := os.ReadFile(filepath.Join(*work, "runs.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || json.Unmarshal(data, &runs) != nil {
		fatal(fmt.Errorf("runs.json: %v", err))
	}
	return runs
}

func saveRuns(runs []run) {
	sort.Slice(runs, func(i, j int) bool { return runs[i].ID < runs[j].ID })
	writeJSON(filepath.Join(*work, "runs.json"), runs)
}

func writeJSON(path string, value any) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "agent-text-eval:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, strings.TrimSpace(`
usage: agent-text-eval [flags] <command> [args]
  plan                         assign run IDs and users for every task, arm and replicate
  pilot <task> <arm>           add one pilot run
  stage <task> <arm> <dir>     build a condition tree
  launch <run-id>...           stage, then drive a fresh agent for each run
  collect <run-id>...          save the diff and run the probes
  audit <run-id>...            summarize which files each transcript opened and flag leaks
  judge <task> <pass>          score all collected runs of a task in one blinded pass
  pairwise <task>              order-swapped pairwise judgments
  report                       write the scorecard
  inventory                    write the before/after inventory of agent-facing text`))
	os.Exit(2)
}

func main() {
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		usage()
	}
	s := loadSpec()
	switch args[0] {
	case "plan":
		plan(s)
	case "pilot":
		if len(args) != 3 {
			usage()
		}
		addPilot(s, args[1], args[2])
	case "stage":
		if len(args) != 4 {
			usage()
		}
		stage(s, s.task(args[1]), args[2], args[3])
	case "launch":
		for _, id := range args[1:] {
			launch(s, find(id))
		}
	case "collect":
		for _, id := range args[1:] {
			collect(s, find(id))
		}
	case "audit":
		for _, id := range args[1:] {
			audit(find(id))
		}
	case "judge":
		if len(args) != 3 {
			usage()
		}
		judge(s, s.task(args[1]), args[2])
	case "pairwise":
		if len(args) != 2 {
			usage()
		}
		pairwise(s, s.task(args[1]))
	case "report":
		report(s)
	case "inventory":
		inventory(s)
	default:
		usage()
	}
}

func find(id string) run {
	for _, r := range loadRuns() {
		if r.ID == id {
			return r
		}
	}
	fatal(fmt.Errorf("unknown run %q", id))
	return run{}
}
