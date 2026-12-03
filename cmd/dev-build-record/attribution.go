package main

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// compileAttribution explains why a build compiled what it compiled: which
// Rust units cargo actually rebuilt (from fingerprint files written during
// this build) and which commits since the slot's previous checkout changed
// the sources of those units.
type compileAttribution struct {
	PreviousSHA  string    `json:"previous_sha,omitempty"`
	Commits      int       `json:"commits"`
	RebuiltUnits int       `json:"rebuilt_units"`
	Rebuilt      []string  `json:"rebuilt,omitempty"`
	Verdict      string    `json:"verdict"`
	Triggers     []trigger `json:"triggers,omitempty"`
	Indirect     []string  `json:"rebuilt_without_direct_change,omitempty"`
	Error        string    `json:"error,omitempty"`
}

type trigger struct {
	SHA     string   `json:"sha"`
	Subject string   `json:"subject"`
	Crates  []string `json:"crates"`
}

type commitChange struct {
	SHA, Subject string
	Files        []string
}

// Verdicts, in the order a reader should care about them.
const (
	verdictNewWorktree = "new_worktree" // no previous checkout: a cold slot
	verdictNone        = "no_rust_recompile"
	verdictSource      = "source"      // commits changed rebuilt crates
	verdictDependency  = "dependency"  // lockfile/toolchain changes rebuilt registry crates
	verdictEnvironment = "environment" // units rebuilt although no commit touched them
)

var unitHash = regexp.MustCompile(`-[0-9a-f]{16}$`)
var packageName = regexp.MustCompile(`(?m)^\s*name\s*=\s*"([^"]+)"`)

const maxListed = 60

// rebuiltUnits lists cargo units (package names) whose fingerprint files were
// written at or after since, across every target directory of the build.
func rebuiltUnits(buildDir string, since time.Time) ([]string, error) {
	var roots []string
	for _, pattern := range []string{"desktop/target/*/.fingerprint", "desktop/target/*/*/.fingerprint", "desktop/vendor/*/target/*/.fingerprint", "desktop/vendor/*/target/*/*/.fingerprint"} {
		matches, err := filepath.Glob(filepath.Join(buildDir, pattern))
		if err != nil {
			return nil, err
		}
		roots = append(roots, matches...)
	}
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := unitHash.ReplaceAllString(entry.Name(), "")
			if seen[name] {
				continue
			}
			files, err := os.ReadDir(filepath.Join(root, entry.Name()))
			if err != nil {
				continue
			}
			for _, file := range files {
				info, err := file.Info()
				if err == nil && !info.ModTime().Before(since) {
					seen[name] = true
					break
				}
			}
		}
	}
	units := make([]string, 0, len(seen))
	for name := range seen {
		units = append(units, name)
	}
	sort.Strings(units)
	return units, nil
}

// localCrates maps package name to its directory relative to the checkout,
// including crates inside submodules.
func localCrates(buildDir string) (map[string]string, error) {
	output, err := exec.Command("git", "-C", buildDir, "ls-files", "--recurse-submodules", "--", "*Cargo.toml").Output()
	if err != nil {
		return nil, err
	}
	crates := map[string]string{}
	for _, manifest := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if manifest == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(buildDir, manifest))
		if err != nil {
			continue
		}
		section := data
		if index := bytes.Index(data, []byte("[package]")); index >= 0 {
			section = data[index:]
			if next := bytes.Index(section[1:], []byte("\n[")); next >= 0 {
				section = section[:next+1]
			}
		} else {
			continue
		}
		if match := packageName.FindSubmatch(section); match != nil {
			directory := filepath.Dir(manifest)
			if directory == "." {
				directory = ""
			}
			crates[string(match[1])] = directory
		}
	}
	return crates, nil
}

func commitsBetween(repo, previous, current string) ([]commitChange, error) {
	output, err := exec.Command("git", "-C", repo, "log", "--no-merges", "--format=%x1e%H%x1f%s", "--name-only", previous+".."+current).Output()
	if err != nil {
		return nil, err
	}
	var commits []commitChange
	for _, block := range strings.Split(string(output), "\x1e") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		scanner := bufio.NewScanner(strings.NewReader(block))
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		scanner.Scan()
		header := strings.SplitN(scanner.Text(), "\x1f", 2)
		change := commitChange{SHA: header[0]}
		if len(header) == 2 {
			change.Subject = header[1]
		}
		for scanner.Scan() {
			if line := strings.TrimSpace(scanner.Text()); line != "" {
				change.Files = append(change.Files, line)
			}
		}
		commits = append(commits, change)
	}
	return commits, nil
}

func dependencyFile(path string) bool {
	base := filepath.Base(path)
	return base == "Cargo.lock" || base == "Cargo.toml" || strings.HasPrefix(base, "rust-toolchain") ||
		strings.Contains("/"+path, "/.cargo/")
}

// cratesTouched returns the local crates whose sources a file change affects:
// the deepest crate directory containing the file, or every crate inside a
// changed submodule pointer.
func cratesTouched(file string, crates map[string]string) []string {
	best, bestDepth := "", -1
	var inside []string
	for name, directory := range crates {
		if directory == "" || file == directory || strings.HasPrefix(file, directory+"/") {
			if depth := len(directory); depth > bestDepth {
				best, bestDepth = name, depth
			}
		}
		if directory != "" && strings.HasPrefix(directory, file+"/") {
			inside = append(inside, name)
		}
	}
	if len(inside) > 0 {
		return inside
	}
	if best != "" {
		return []string{best}
	}
	return nil
}

func attribute(repo, buildDir, previous, current string, since time.Time) *compileAttribution {
	result := &compileAttribution{PreviousSHA: previous}
	units, err := rebuiltUnits(buildDir, since)
	if err != nil {
		result.Verdict, result.Error = "unknown", err.Error()
		return result
	}
	result.RebuiltUnits = len(units)
	result.Rebuilt = units
	if len(result.Rebuilt) > maxListed {
		result.Rebuilt = result.Rebuilt[:maxListed]
	}
	if previous == "" {
		result.Verdict = verdictNewWorktree
		return result
	}
	commits, err := commitsBetween(repo, previous, current)
	if err != nil {
		result.Verdict, result.Error = "unknown", err.Error()
		return result
	}
	result.Commits = len(commits)
	if len(units) == 0 {
		result.Verdict = verdictNone
		return result
	}
	crates, err := localCrates(buildDir)
	if err != nil {
		result.Error = err.Error()
	}
	rebuilt := map[string]bool{}
	registryRebuilt := false
	for _, unit := range units {
		rebuilt[unit] = true
		if _, local := crates[unit]; !local && !strings.HasPrefix(unit, "build-script") {
			registryRebuilt = true
		}
	}
	direct := map[string]bool{}
	dependency := false
	for _, commit := range commits {
		hit := map[string]bool{}
		for _, file := range commit.Files {
			for _, crate := range cratesTouched(file, crates) {
				if rebuilt[crate] {
					hit[crate] = true
				}
			}
			if dependencyFile(file) && registryRebuilt {
				hit["(dependencies)"] = true
				dependency = true
			}
		}
		if len(hit) == 0 {
			continue
		}
		names := make([]string, 0, len(hit))
		for name := range hit {
			names = append(names, name)
			direct[name] = true
		}
		sort.Strings(names)
		result.Triggers = append(result.Triggers, trigger{SHA: commit.SHA, Subject: commit.Subject, Crates: names})
	}
	for _, unit := range units {
		if !direct[unit] {
			result.Indirect = append(result.Indirect, unit)
		}
	}
	if len(result.Indirect) > maxListed {
		result.Indirect = result.Indirect[:maxListed]
	}
	switch {
	case len(result.Triggers) == 0:
		result.Verdict = verdictEnvironment
	case dependency && len(direct) == 1:
		result.Verdict = verdictDependency
	default:
		result.Verdict = verdictSource
	}
	return result
}
