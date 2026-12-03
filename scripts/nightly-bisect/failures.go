package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Check says how to rerun one nightly job: where it runs and the command
// that reproduces the whole job when no test names the failure.
type Check struct {
	Platform   string `json:"platform"`             // linux | macos | any
	Command    string `json:"command,omitempty"`    // whole-job repro, run from the checkout root
	GoFlags    string `json:"go_flags,omitempty"`   // flags of the job's go test, e.g. -race
	Submodules bool   `json:"submodules,omitempty"` // build-exec --submodules (Desktop needs ghostty)
	Env        string `json:"env,omitempty"`        // set before a narrow repro (tests gated on env)
	// RetryWide: when the narrow repro passes at the bad commit, bisect the
	// whole job before calling it flaky (only for jobs short enough).
	RetryWide bool `json:"retry_wide,omitempty"`
}

// Unit is what one bisection reruns: the failing tests of one Go package or
// of one cargo job, or a whole job when its log names no test.
type Unit struct {
	Job      string   `json:"job"`
	JobURL   string   `json:"job_url,omitempty"`
	Kind     string   `json:"kind"` // go | cargo | job
	Package  string   `json:"package,omitempty"`
	Tests    []string `json:"tests,omitempty"`
	Platform string   `json:"platform"`
	Repro    string   `json:"repro"` // "" = no way to rerun it
	// Wide is the whole-job command, tried when the narrow repro does not
	// fail at the bad commit (it may need the job's environment).
	Wide       string   `json:"wide,omitempty"`
	Submodules bool     `json:"submodules,omitempty"`
	Log        []string `json:"-"` // the nightly log lines worth quoting
}

// Sig identifies the failure across nights: the same tests of the same job.
func (u Unit) Sig() string {
	tests := slices.Clone(u.Tests)
	slices.Sort(tests)
	s := u.Job
	if u.Package != "" {
		s += " / " + u.Package
	}
	if len(tests) > 0 {
		s += ": " + strings.Join(tests, ",")
	}
	return s
}

// TestSigs are the per-test keys (a unit's test set can change between
// nights; each test keeps its thread).
func (u Unit) TestSigs() []string {
	if len(u.Tests) == 0 {
		return []string{u.Sig()}
	}
	out := make([]string, 0, len(u.Tests))
	for _, t := range u.Tests {
		out = append(out, u.Job+" / "+u.Package+": "+t)
	}
	return out
}

func (u Unit) Title() string {
	what := u.Job
	if u.Package != "" {
		what += " / " + strings.TrimPrefix(u.Package, modulePrefix)
	}
	if len(u.Tests) > 0 {
		what += " " + u.Tests[0]
		if len(u.Tests) > 1 {
			what += fmt.Sprintf(" +%d", len(u.Tests)-1)
		}
	}
	return what
}

const modulePrefix = "fennec/"

var (
	// "job<TAB>step<TAB>2026-12-03T15:39:55.1234567Z text" (gh run view --log-failed)
	logPrefix  = regexp.MustCompile(`^([^\t]*)\t([^\t]*)\t\S+Z ?(.*)$`)
	goFailTest = regexp.MustCompile(`--- FAIL: (\S+)`)
	goFailPkg  = regexp.MustCompile(`^FAIL\s+(\S+)\s`)
	cargoFail  = regexp.MustCompile(`^test (\S+) \.\.\. FAILED`)
	notable    = regexp.MustCompile(`--- FAIL|^FAIL\s|panic: |\.\.\. FAILED|^##\[error\]|^[\w./-]+\.\w+:\d+(:\d+)?: |^error: |^mkdir: |(?i)operation not permitted|permission denied|no space left`)
)

// ParseUnits turns a failed run's jobs and its --log-failed output into the
// units to bisect. failedJobs maps job name → job URL. A job with several
// steps that checks.json lists as "job / step" is split per failed step.
func ParseUnits(log string, failedJobs map[string]string, checks map[string]Check) []Unit {
	type jobState struct {
		pending []string // go tests seen, waiting for their FAIL pkg line
		pkgs    map[string][]string
		pkgOrd  []string
		cargo   []string
		lines   []string
	}
	jobs := map[string]*jobState{}
	order := []string{}
	realJob := map[string]string{} // unit key → the job's name
	get := func(job string) *jobState {
		if jobs[job] == nil {
			jobs[job] = &jobState{pkgs: map[string][]string{}}
			order = append(order, job)
		}
		return jobs[job]
	}
	for _, raw := range strings.Split(log, "\n") {
		m := logPrefix.FindStringSubmatch(strings.TrimRight(raw, "\r"))
		if m == nil {
			continue
		}
		job, step, text := m[1], strings.TrimPrefix(m[2], "\ufeff"), strings.TrimSpace(m[3])
		key := job
		if _, ok := checks[job+" / "+step]; ok {
			key = job + " / " + step
		}
		realJob[key] = job
		st := get(key)
		if notable.MatchString(text) && len(st.lines) < 40 {
			st.lines = append(st.lines, clip(text, 300))
		}
		if t := goFailTest.FindStringSubmatch(text); t != nil {
			if !strings.Contains(t[1], "/") { // subtests fail with their parent
				st.pending = appendNew(st.pending, t[1])
			}
		} else if p := goFailPkg.FindStringSubmatch(text); p != nil {
			if _, ok := st.pkgs[p[1]]; !ok {
				st.pkgOrd = append(st.pkgOrd, p[1])
			}
			for _, t := range st.pending {
				st.pkgs[p[1]] = appendNew(st.pkgs[p[1]], t)
			}
			st.pending = nil
		} else if c := cargoFail.FindStringSubmatch(text); c != nil {
			st.cargo = appendNew(st.cargo, c[1])
		}
	}
	// Jobs that failed without a log line still need a unit.
	for job := range failedJobs {
		if !slices.ContainsFunc(order, func(k string) bool { return realJob[k] == job }) {
			realJob[job] = job
			get(job)
		}
	}
	slices.Sort(order)
	var units []Unit
	for _, job := range order {
		if _, failed := failedJobs[realJob[job]]; !failed && len(failedJobs) > 0 {
			continue
		}
		st := jobs[job]
		if job != realJob[job] && len(st.lines) == 0 && len(st.pkgOrd) == 0 && len(st.cargo) == 0 {
			continue // a step that only printed its header
		}
		check := checkFor(job, checks)
		base := Unit{Job: job, JobURL: failedJobs[realJob[job]], Platform: check.Platform, Submodules: check.Submodules, Log: st.lines}
		if check.RetryWide {
			base.Wide = check.Command
		}
		n := len(units)
		for _, pkg := range st.pkgOrd {
			tests := st.pkgs[pkg]
			if len(tests) == 0 || !strings.HasPrefix(pkg, modulePrefix) {
				continue
			}
			u := base
			u.Kind, u.Package, u.Tests = "go", pkg, tests
			u.Repro = withEnv(check.Env, goRepro(pkg, tests, check.GoFlags))
			units = append(units, u)
		}
		if len(st.cargo) > 0 {
			u := base
			u.Kind, u.Tests = "cargo", st.cargo
			u.Repro = cargoRepro(st.cargo)
			u.Submodules = true
			units = append(units, u)
		}
		if len(units) == n { // nothing names a test: rerun the job
			u := base
			u.Kind, u.Repro, u.Wide = "job", check.Command, ""
			units = append(units, u)
		}
	}
	return units
}

// Env: the unit names no test and its log shows an environment failure.
func (u Unit) Env() bool {
	if u.Kind != "job" {
		return false
	}
	for _, l := range u.Log {
		if envWords.MatchString(l) {
			return true
		}
	}
	return false
}

func checkFor(job string, checks map[string]Check) Check {
	if c, ok := checks[job]; ok {
		return c
	}
	l := strings.ToLower(job)
	if strings.Contains(l, "macos") || strings.Contains(l, "ios") || strings.Contains(l, "desktop") {
		return Check{Platform: "macos"}
	}
	return Check{Platform: "linux"}
}

func goRepro(pkg string, tests []string, flags string) string {
	cmd := "go test"
	if flags != "" {
		cmd += " " + flags
	}
	return fmt.Sprintf("%s -count=1 -timeout 15m -run '^(%s)$' ./%s", cmd, strings.Join(tests, "|"), strings.TrimPrefix(pkg, modulePrefix))
}

func cargoRepro(tests []string) string {
	return "cd desktop && cargo test --workspace --locked -- --exact " + strings.Join(tests, " ")
}

func withEnv(env, cmd string) string {
	if env == "" {
		return cmd
	}
	return env + " " + cmd
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
