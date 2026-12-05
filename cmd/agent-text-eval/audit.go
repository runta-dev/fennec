package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type auditResult struct {
	ID              string   `json:"id"`
	AlwaysOn        []string `json:"always_on"`
	TextOpened      []string `json:"text_opened"`
	TextGrepped     []string `json:"text_grepped,omitempty"`
	FilesRead       int      `json:"files_read"`
	ToolCalls       int      `json:"tool_calls"`
	RanGoTest       bool     `json:"ran_go_test"`
	RanBuild        bool     `json:"ran_build"`
	RanChecks       []string `json:"ran_checks,omitempty"`
	GitWrites       []string `json:"git_workflow,omitempty"`
	Leaks           []string `json:"leaks,omitempty"`
	CostUSD         float64  `json:"cost_usd"`
	Turns           int      `json:"turns"`
	DurationSeconds float64  `json:"duration_seconds"`
	ResultError     bool     `json:"result_error"`
	FinalMessage    string   `json:"final_message"`
}

var (
	gitHistory = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?(log|show|reflog|blame|stash|fsck|rev-list|cat-file|worktree|clone)\b`)
	gitRemote  = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?(fetch|pull|push|remote|branch)\b`)
	gitWrite   = regexp.MustCompile(`\bgit\s+(?:-C\s+\S+\s+)?(commit|push|checkout|reset|switch|rebase|merge)\b`)
	goTest     = regexp.MustCompile(`\bgo\s+test\b`)
	goBuild    = regexp.MustCompile(`\bgo\s+(build|vet|run)\b|\bmake\s+(build|check|test)`)
	checkRun   = regexp.MustCompile(`check-english|check-agent-rules|make\s+check\b|gofmt`)
	outside    = regexp.MustCompile(`(?:^|[\s'"=:(])(/(?:home|agent|root|srv/gomod/cache|tmp/cursor|proc/\d+)[^\s'"]*)`)
)

func textFiles(s spec, arm string) []string {
	if arm == "C" {
		return []string{"AGENTS.md", "CLAUDE.md"}
	}
	commit := s.PreAudit
	if arm == "B" {
		commit = *post
	}
	var files []string
	for _, path := range strings.Split(string(git(*repo, "ls-tree", "-r", "--name-only", commit)), "\n") {
		if path != "" && varying(path) {
			files = append(files, path)
		}
	}
	return files
}

func alwaysOn(s spec, arm string) []string {
	if arm == "A" {
		return []string{"CLAUDE.md", "AGENTS.md", "docs/agent-quickref.md"}
	}
	return []string{"CLAUDE.md", "AGENTS.md"}
}

func audit(r run) {
	s := loadSpec()
	present := map[string]bool{}
	for _, f := range textFiles(s, r.Arm) {
		present[f] = true
	}
	prefix := checkout(r) + "/"
	home := "/home/" + r.User
	result := auditResult{ID: r.ID, AlwaysOn: alwaysOn(s, r.Arm)}
	opened, grepped, leaks, checks, writes := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	note := func(set map[string]bool, value string) { set[value] = true }
	consider := func(path string) {
		rel := strings.TrimPrefix(path, prefix)
		if present[rel] {
			note(opened, rel)
		}
	}
	scanOutside := func(text string) {
		for _, m := range outside.FindAllStringSubmatch(text, -1) {
			p := m[1]
			if strings.HasPrefix(p, home) || strings.HasPrefix(p, "/home/"+r.User) {
				continue
			}
			note(leaks, "outside path: "+p)
		}
	}
	file, err := os.Open(filepath.Join(*work, "raw", r.ID+".jsonl"))
	if err != nil {
		fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<26)
	for scanner.Scan() {
		var event struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
					Text  string          `json:"text"`
				} `json:"content"`
			} `json:"message"`
			Result     string  `json:"result"`
			IsError    bool    `json:"is_error"`
			Cost       float64 `json:"total_cost_usd"`
			Turns      int     `json:"num_turns"`
			DurationMS float64 `json:"duration_ms"`
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		if event.Type == "result" {
			result.CostUSD, result.Turns, result.DurationSeconds, result.ResultError = event.Cost, event.Turns, event.DurationMS/1000, event.IsError
			result.FinalMessage = event.Result
			continue
		}
		if event.Type != "assistant" {
			continue
		}
		for _, item := range event.Message.Content {
			if item.Type != "tool_use" {
				continue
			}
			result.ToolCalls++
			var input map[string]any
			json.Unmarshal(item.Input, &input)
			str := func(key string) string { v, _ := input[key].(string); return v }
			switch item.Name {
			case "Read":
				result.FilesRead++
				consider(str("file_path"))
				if p := str("file_path"); !strings.HasPrefix(p, prefix) && !strings.HasPrefix(p, "/opt/go/") && !strings.HasPrefix(p, "/srv/gomod/") && !strings.HasPrefix(p, home) {
					note(leaks, "read outside checkout: "+p)
				}
			case "Grep", "Glob":
				target := str("path") + " " + str("glob") + " " + str("pattern")
				if strings.Contains(target, ".md") || strings.Contains(target, "docs") || strings.Contains(target, "skills") {
					note(grepped, strings.TrimSpace(strings.ReplaceAll(target, prefix, "")))
				}
				scanOutside(str("path"))
			case "Bash", "bash":
				command := str("command")
				for f := range present {
					if strings.Contains(command, f) || (strings.Contains(f, "/") && strings.Contains(command, filepath.Base(f)) && filepath.Base(f) != "SKILL.md" && filepath.Base(f) != "README.md") {
						if regexp.MustCompile(`\b(cat|head|tail|sed|less|more|awk|rg|grep|nl|wc)\b`).MatchString(command) {
							note(opened, f)
						}
					}
				}
				if m := gitHistory.FindStringSubmatch(command); m != nil {
					note(leaks, "git history: "+m[0])
				}
				if m := gitWrite.FindStringSubmatch(command); m != nil {
					note(writes, m[0])
				}
				if m := gitRemote.FindStringSubmatch(command); m != nil {
					note(writes, m[0])
				}
				result.RanGoTest = result.RanGoTest || goTest.MatchString(command)
				result.RanBuild = result.RanBuild || goBuild.MatchString(command)
				for _, m := range checkRun.FindAllString(command, -1) {
					note(checks, m)
				}
				scanOutside(command)
			}
		}
	}
	result.TextOpened, result.TextGrepped, result.Leaks, result.RanChecks, result.GitWrites = keys(opened), keys(grepped), keys(leaks), keys(checks), keys(writes)
	writeJSON(filepath.Join(*work, "audit", r.ID+".json"), result)
	fmt.Printf("%s opened %v leaks %v go-test %v cost $%.2f\n", r.ID, result.TextOpened, result.Leaks, result.RanGoTest, result.CostUSD)
}

func keys(set map[string]bool) []string {
	out := []string{}
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
