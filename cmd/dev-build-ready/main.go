package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

type record struct {
	Schema    int      `json:"schema"`
	Event     string   `json:"event"`
	SHA       string   `json:"source_sha"`
	Artifact  string   `json:"artifact"`
	Exit      *int     `json:"exit_code"`
	Failure   string   `json:"failure_reason"`
	Preempted bool     `json:"preempted"`
	Desktop   bool     `json:"desktop"`
	Threads   []string `json:"covered_threads"`
}

func ancestor(repo, before, after string) (bool, error) {
	err := exec.Command("git", "-C", repo, "merge-base", "--is-ancestor", before, after).Run()
	if err == nil {
		return true, nil
	}
	if failed, ok := err.(*exec.ExitError); ok && failed.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func run() error {
	state := flag.String("state", "", "build state directory")
	repo := flag.String("repo", "", "repository with origin/main")
	flag.Parse()
	if *state == "" || *repo == "" {
		return fmt.Errorf("state and repo are required")
	}
	file, err := os.Open(filepath.Join(*state, "builds.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	var selected record
	var selectedLine []byte
	shaPattern := regexp.MustCompile(`^[a-f0-9]{40}$`)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		var candidate record
		if err := json.Unmarshal(line, &candidate); err != nil {
			return err
		}
		if candidate.Schema != 1 || !shaPattern.MatchString(candidate.SHA) || !candidate.Desktop || candidate.Exit == nil || *candidate.Exit != 0 || candidate.Preempted || candidate.Failure != "" || len(candidate.Threads) == 0 || (candidate.Event != "finish" && candidate.Event != "reuse") {
			continue
		}
		info, err := os.Stat(candidate.Artifact)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			continue
		}
		valid, err := ancestor(*repo, candidate.SHA, "origin/main")
		if err != nil {
			return err
		}
		if !valid {
			continue
		}
		if selected.SHA != "" {
			newer, err := ancestor(*repo, selected.SHA, candidate.SHA)
			if err != nil {
				return err
			}
			if !newer {
				continue
			}
		}
		selected, selectedLine = candidate, bytes.Clone(line)
	}
	if len(selectedLine) > 0 {
		_, err = os.Stdout.Write(selectedLine)
	}
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
