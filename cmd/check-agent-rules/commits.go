package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

type commit struct {
	hash, subject, body string
	files               []string
}

var fixSubject = regexp.MustCompile(`(?i)^fix\b`)
var goSource = regexp.MustCompile(`^(internal|cmd)/.+\.go$`)

// fixCommitsWithoutTests reports fix commits that change Go source without a
// _test.go change. 87% of this repository's fix commits carry one; the rest
// say why in a trailer.
func fixCommitsWithoutTests(commits []commit) []error {
	var failures []error
	for _, c := range commits {
		if !fixSubject.MatchString(c.subject) || strings.Contains(c.body, "\nNo-regression-test:") || strings.HasPrefix(c.body, "No-regression-test:") {
			continue
		}
		source, tested := false, false
		for _, f := range c.files {
			switch {
			case strings.HasSuffix(f, "_test.go"):
				tested = true
			case goSource.MatchString(f):
				source = true
			}
		}
		if source && !tested {
			failures = append(failures, fmt.Errorf("%.10s %q fixes Go source without a _test.go change; add a regression check in the same commit that fails without the fix, or say why in a 'No-regression-test: <reason>' trailer", c.hash, c.subject))
		}
	}
	return failures
}

func commitsIn(spec string) ([]commit, error) {
	out, err := exec.Command("git", "log", "--no-merges", "--format=%x1e%H%x1f%s%x1f%b%x1f", "--name-only", spec).Output()
	if err != nil {
		return nil, fmt.Errorf("git log %s: %w", spec, err)
	}
	var commits []commit
	for _, record := range strings.Split(string(out), "\x1e") {
		fields := strings.Split(record, "\x1f")
		if len(fields) < 4 {
			continue
		}
		c := commit{hash: fields[0], subject: fields[1], body: strings.TrimSpace(fields[2])}
		for _, f := range strings.Fields(fields[3]) {
			c.files = append(c.files, f)
		}
		commits = append(commits, c)
	}
	return commits, nil
}
