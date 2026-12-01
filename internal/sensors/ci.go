// Package sensors holds ready-made checks for watchers (#546): commands a
// command watcher runs that print one finding per line and their count
// last, so a watcher can be pointed at them without writing a script.
package sensors

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Command runs `fennec-terminal sense <name> …`.
func Command(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: fennec-terminal sense ci --repo owner/name [--branch main] [--workflow Check]")
	}
	switch args[0] {
	case "ci":
		fs := flag.NewFlagSet("sense ci", flag.ContinueOnError)
		repo := fs.String("repo", "", "GitHub repository, owner/name")
		branch := fs.String("branch", "main", "branch")
		workflow := fs.String("workflow", "", "workflow name (default: every workflow)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *repo == "" {
			return errors.New("sense ci: --repo is required")
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		items, err := CI(ctx, GH{}, *repo, *branch, *workflow)
		if err != nil {
			return err
		}
		for _, it := range items {
			fmt.Fprintln(out, it)
		}
		fmt.Fprintln(out, len(items))
		return nil
	}
	return fmt.Errorf("sense: unknown sensor %q", args[0])
}

// Runner runs gh; tests replace it.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// GH runs the gh CLI.
type GH struct{}

func (GH) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("gh %s: %v: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("gh %s: %v", args[0], err)
	}
	return out, nil
}

type ciRun struct {
	ID         int64  `json:"databaseId"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"url"`
	Workflow   string `json:"workflowName"`
	Sha        string `json:"headSha"`
}

// CI lists the failures of the latest completed run of each workflow on
// branch (or only workflow): one line per failure, "what\tlink". A
// passing run lists nothing.
func CI(ctx context.Context, gh Runner, repo, branch, workflow string) ([]string, error) {
	args := []string{"run", "list", "-R", repo, "--branch", branch, "--status", "completed", "--limit", "20",
		"--json", "databaseId,conclusion,url,workflowName,headSha"}
	if workflow != "" {
		args = append(args, "--workflow", workflow)
	}
	raw, err := gh.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var runs []ciRun
	if err := json.Unmarshal(raw, &runs); err != nil {
		return nil, fmt.Errorf("gh run list: %v", err)
	}
	// The newest completed run of each workflow (gh lists newest first).
	latest := map[string]bool{}
	var items []string
	for _, r := range runs {
		if latest[r.Workflow] {
			continue
		}
		latest[r.Workflow] = true
		switch r.Conclusion {
		case "success", "skipped", "neutral", "cancelled":
			continue
		}
		found, err := runFailures(ctx, gh, repo, r)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			items = append(items, f+"\t"+r.URL)
		}
	}
	if len(items) > 15 {
		items = append(items[:14], fmt.Sprintf("and %d more failures", len(items)-14))
	}
	return items, nil
}

var (
	logStamp   = regexp.MustCompile(`^\S*\t[^\t]*\t\d{4}-\d\d-\d\dT[\d:.]+Z ?`)
	testFail   = regexp.MustCompile(`--- FAIL: (\S+)`)
	pkgFail    = regexp.MustCompile(`^FAIL\s+(\S+)\s`)
	fileLine   = regexp.MustCompile(`^([\w./-]+\.(?:go|rs|swift|js|ts|py|sh|json|yml|yaml)):(\d+)(?::\d+)?: (.+)$`)
	makeError  = regexp.MustCompile(`^make: \*\*\* \[[^\]]*: ([\w-]+)\] Error`)
	panicLine  = regexp.MustCompile(`^panic: (.+)$`)
	errorLabel = regexp.MustCompile(`^##\[error\]`)
)

// runFailures reads a failed run's failed steps' log for what failed: go
// test names (with their package), file:line findings, panics, and a
// failed make target with the command that failed it. A run whose log
// names nothing gives its failed job and step.
func runFailures(ctx context.Context, gh Runner, repo string, r ciRun) ([]string, error) {
	raw, err := gh.Run(ctx, "run", "view", fmt.Sprint(r.ID), "-R", repo, "--log-failed")
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	var tests []string
	prev := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(logStamp.ReplaceAllString(line, ""), "\r")
		text := strings.TrimSpace(line)
		switch {
		case testFail.MatchString(text):
			name := testFail.FindStringSubmatch(text)[1]
			if !strings.Contains(name, "/") { // subtests fail with their parent
				tests = append(tests, name)
			}
		case pkgFail.MatchString(text):
			pkg := pkgFail.FindStringSubmatch(text)[1]
			if len(tests) == 0 {
				add("go test " + pkg + " failed")
			}
			for _, t := range tests {
				add("go test " + pkg + " " + t)
			}
			tests = nil
		case fileLine.MatchString(text):
			m := fileLine.FindStringSubmatch(text)
			add(fmt.Sprintf("%s:%s: %s", m[1], m[2], oneLine(m[3], 120)))
		case panicLine.MatchString(text):
			add("panic: " + oneLine(panicLine.FindStringSubmatch(text)[1], 120))
		case makeError.MatchString(text):
			if len(out) == 0 && prev != "" {
				if strings.Contains(prev, "gofmt -l") {
					prev = "gofmt: Go files are not formatted"
				}
				add("make " + makeError.FindStringSubmatch(text)[1] + ": " + oneLine(prev, 120))
			}
		}
		if text != "" && !errorLabel.MatchString(text) && !makeError.MatchString(text) {
			prev = text
		}
	}
	for _, t := range tests {
		add("go test " + t)
	}
	if len(out) == 0 {
		add(r.Workflow + " failed on " + shortSha(r.Sha))
	}
	return out, nil
}

func shortSha(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
