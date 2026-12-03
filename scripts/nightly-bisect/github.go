package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Run is a finished workflow run on main.
type Run struct {
	ID       int64     `json:"databaseId"`
	Result   string    `json:"conclusion"`
	URL      string    `json:"url"`
	Workflow string    `json:"workflowName"`
	SHA      string    `json:"headSha"`
	Title    string    `json:"displayTitle"`
	Created  time.Time `json:"createdAt"`
	Updated  time.Time `json:"updatedAt"`
}

var failed = []string{"failure", "timed_out", "startup_failure"}

func (r Run) Failed() bool { return slices.Contains(failed, r.Result) }

type GitHub struct {
	Repo   string // owner/name
	Branch string
}

func (g GitHub) gh(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", args...).Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return out, fmt.Errorf("gh %v: %v: %s", args[:2], err, ee.Stderr)
	}
	return out, err
}

const runFields = "databaseId,conclusion,url,workflowName,headSha,displayTitle,createdAt,updatedAt"

// NightlyRuns are the newest finished runs on the branch of every workflow
// that include matches and exclude does not.
func (g GitHub) NightlyRuns(ctx context.Context, include, exclude *regexp.Regexp) ([]Run, error) {
	out, err := g.gh(ctx, "run", "list", "-R", g.Repo, "--branch", g.Branch, "--status", "completed", "--limit", "100", "--json", runFields)
	if err != nil {
		return nil, err
	}
	var runs []Run
	if err := json.Unmarshal(out, &runs); err != nil {
		return nil, err
	}
	var keep []Run
	for _, r := range runs {
		if include.MatchString(r.Workflow) && (exclude == nil || !exclude.MatchString(r.Workflow)) {
			keep = append(keep, r)
		}
	}
	return keep, nil
}

// LastGreen is the newest successful run of the workflow created before
// the failed one: its head is the good end of the range.
func (g GitHub) LastGreen(ctx context.Context, bad Run) (Run, bool, error) {
	out, err := g.gh(ctx, "run", "list", "-R", g.Repo, "--branch", g.Branch, "--workflow", bad.Workflow, "--status", "success", "--limit", "20", "--json", runFields)
	if err != nil {
		return Run{}, false, err
	}
	var runs []Run
	if err := json.Unmarshal(out, &runs); err != nil {
		return Run{}, false, err
	}
	for _, r := range runs {
		if r.Created.Before(bad.Created) && r.SHA != bad.SHA {
			return r, true, nil
		}
	}
	return Run{}, false, nil
}

// FailedJobs maps the run's failed job names to their URLs.
func (g GitHub) FailedJobs(ctx context.Context, id int64) (map[string]string, error) {
	out, err := g.gh(ctx, "run", "view", strconv.FormatInt(id, 10), "-R", g.Repo, "--json", "jobs")
	if err != nil {
		return nil, err
	}
	var v struct {
		Jobs []struct {
			Name, URL, Conclusion string
		} `json:"jobs"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	jobs := map[string]string{}
	for _, j := range v.Jobs {
		if slices.Contains(failed, j.Conclusion) {
			jobs[j.Name] = j.URL
		}
	}
	return jobs, nil
}

func (g GitHub) FailedLog(ctx context.Context, id int64) string {
	out, _ := g.gh(ctx, "run", "view", strconv.FormatInt(id, 10), "-R", g.Repo, "--log-failed")
	return string(out)
}
