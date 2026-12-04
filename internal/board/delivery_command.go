package board

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// The delivery lane's commands (FEN-878, delivery.go). They run from a
// checkout of the project's repository, which answers which threads' commits
// a build contains; the board itself never runs git.
//
//	thread delivered <project> <installed-sha> [version] [build]
//	thread build-failed <project> <failed-sha> <last-good-sha|-> <build> (log on stdin)
const deliveryUsage = "usage: thread delivered <project> <installed-sha> [version] [build] | thread build-failed <project> <failed-sha> <last-good-sha|-> <build> (build log on stdin); run from a checkout of the project's repository"

func deliveryCommand(s Store, args []string, in io.Reader, out io.Writer) (bool, error) {
	if len(args) == 0 || (args[0] != "delivered" && args[0] != "build-failed") {
		return false, nil
	}
	if args[0] == "delivered" && (len(args) < 3 || len(args) > 5) || args[0] == "build-failed" && len(args) != 5 {
		return true, errors.New(deliveryUsage)
	}
	project, sha := args[1], args[2]
	if !ValidCommit(sha) {
		return true, errors.New(deliveryUsage)
	}
	waiting, err := s.Delivering(project)
	if err != nil {
		return true, err
	}
	git := gitAncestry{}
	if args[0] == "delivered" {
		d := Delivery{Installed: sha, At: time.Now()}
		if len(args) > 3 {
			d.Version = args[3]
		}
		if len(args) > 4 {
			d.Build = args[4]
		}
		contains := map[int]string{}
		for n, commit := range waiting {
			if git.contains(sha, commit) {
				contains[n] = commit
			}
		}
		moved, err := s.Delivered(project, contains, d)
		if err != nil {
			return true, err
		}
		slices.Sort(moved)
		return true, json.NewEncoder(out).Encode(map[string]any{"review": moved, "waiting": len(waiting) - len(moved)})
	}
	good, build := args[3], args[4]
	if good != "-" && !ValidCommit(good) {
		return true, errors.New(deliveryUsage)
	}
	b, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return true, err
	}
	log := string(b)
	// The threads whose commits this build was the first to include.
	candidates := map[int]string{}
	for n, commit := range waiting {
		if git.contains(sha, commit) && (good == "-" || !git.contains(good, commit)) {
			candidates[n] = commit
		}
	}
	// Only commits whose files the log names: a compile error points at its
	// file, while an infrastructure failure (a lost worker, a full disk)
	// names none and wakes no thread.
	culprits := map[int]string{}
	for n, commit := range candidates {
		for _, file := range git.files(commit) {
			if strings.Contains(log, file) {
				culprits[n] = commit
				break
			}
		}
	}
	woken, err := s.BuildFailed(project, culprits, build, log)
	if err != nil {
		return true, err
	}
	slices.Sort(woken)
	result := map[string]any{"woken": woken, "candidates": len(candidates)}
	if len(candidates) > 0 && len(culprits) == 0 {
		result["note"] = "the log names no file of the new commits (likely an infrastructure failure); no thread woken"
	}
	return true, json.NewEncoder(out).Encode(result)
}

// gitAncestry answers from the current directory's repository, fetching
// main once when it does not know a commit yet.
type gitAncestry struct{ fetched bool }

func (g *gitAncestry) run(args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "git", args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", exit.ExitCode()
	}
	if err != nil {
		return "", -1
	}
	return string(output), 0
}

func (g *gitAncestry) known(sha string) bool {
	if _, code := g.run("cat-file", "-e", sha+"^{commit}"); code == 0 {
		return true
	}
	if !g.fetched {
		g.fetched = true
		g.run("fetch", "--quiet", "origin", "main")
		_, code := g.run("cat-file", "-e", sha+"^{commit}")
		return code == 0
	}
	return false
}

// contains reports whether build includes commit.
func (g *gitAncestry) contains(build, commit string) bool {
	if !g.known(build) || !g.known(commit) {
		return false
	}
	_, code := g.run("merge-base", "--is-ancestor", commit, build)
	return code == 0
}

// files are the paths commit changed.
func (g *gitAncestry) files(commit string) []string {
	output, code := g.run("show", "--name-only", "--format=", commit)
	if code != 0 {
		return nil
	}
	var out []string
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
