package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fennec/internal/board"
	"fennec/internal/preview"
)

type buildRecord struct {
	Schema         int      `json:"schema"`
	Event          string   `json:"event"`
	BuildID        string   `json:"build_id"`
	SourceSHA      string   `json:"source_sha"`
	CoveredThreads []string `json:"covered_threads"`
	ExitCode       *int     `json:"exit_code"`
	Preempted      bool     `json:"preempted"`
	FailureReason  string   `json:"failure_reason"`
}

type installation struct {
	BuildID     string   `json:"build_id"`
	SourceSHA   string   `json:"source_sha"`
	Machine     string   `json:"machine"`
	Isolation   string   `json:"isolation"`
	InstalledAt string   `json:"installed_at"`
	App         string   `json:"app"`
	Probe       []string `json:"probe"`
}

type scenario struct {
	Schema         int      `json:"schema"`
	Thread         string   `json:"thread"`
	Session        string   `json:"session"`
	UI             *bool    `json:"ui"`
	HumanReview    bool     `json:"human_review"`
	Steps          []string `json:"steps"`
	Command        []string `json:"command"`
	Screenshots    []string `json:"screenshots"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type result struct {
	Thread      string                `json:"thread"`
	UI          bool                  `json:"ui"`
	Classified  bool                  `json:"classified"`
	Screenshots []string              `json:"screenshots,omitempty"`
	Acceptance  board.BatchAcceptance `json:"acceptance"`
}

type report struct {
	Schema      int      `json:"schema"`
	BuildID     string   `json:"build_id"`
	SourceSHA   string   `json:"source_sha"`
	Machine     string   `json:"machine"`
	InstalledAt string   `json:"installed_at"`
	CompletedAt string   `json:"completed_at"`
	Results     []result `json:"results"`
}

var keyPattern = regexp.MustCompile(`^FEN-[1-9][0-9]*$`)
var shaPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func saveJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func run(args []string) error {
	flags := flag.NewFlagSet("batch-acceptance", flag.ContinueOnError)
	mode := flags.String("mode", "run", "run, publish or audit")
	buildPath := flags.String("build", "", "one successful FEN-789 finish/reuse JSON record")
	installPath := flags.String("installed", "", "installation receipt from the isolated installer")
	repo := flags.String("repo", ".", "clean checkout at the installed source SHA")
	output := flags.String("output", "", "new evidence directory; publish reads report.json here")
	project := flags.String("project", "", "queue project ID for publish")
	previewSession := flags.String("preview-session", "", "cloud session containing copied evidence")
	closePassed := flags.Bool("close-passed", false, "owner-authorized automatic closure of passing threads")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *output == "" {
		return errors.New("--output is required")
	}
	absOutput, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	if *mode == "publish" {
		return publish(absOutput, *project, *previewSession, *closePassed)
	}
	if *mode == "audit" {
		var record report
		if err := readJSON(filepath.Join(absOutput, "report.json"), &record); err != nil {
			return err
		}
		if record.Schema != 1 || record.CompletedAt == "" || !idPattern.MatchString(record.BuildID) || !shaPattern.MatchString(record.SourceSHA) || len(record.Results) == 0 {
			return errors.New("incomplete batch report")
		}
		for _, entry := range record.Results {
			if !keyPattern.MatchString(entry.Thread) || entry.Acceptance.BuildID != record.BuildID || entry.Acceptance.SourceSHA != record.SourceSHA {
				return errors.New("inconsistent batch identity")
			}
			for _, image := range entry.Screenshots {
				if err := validatePNG(absOutput, image); err != nil {
					return err
				}
			}
		}
		return metrics(record)
	}
	if *mode != "run" {
		return errors.New("unknown mode")
	}
	var build buildRecord
	var installed installation
	if err := readJSON(*buildPath, &build); err != nil {
		return err
	}
	if err := readJSON(*installPath, &installed); err != nil {
		return err
	}
	if build.Schema != 1 || (build.Event != "finish" && build.Event != "reuse") || build.ExitCode == nil || *build.ExitCode != 0 || build.Preempted || build.FailureReason != "" || !idPattern.MatchString(build.BuildID) || !shaPattern.MatchString(build.SourceSHA) || len(build.CoveredThreads) == 0 {
		return errors.New("a successful version 1 build with coverage is required")
	}
	if installed.BuildID != build.BuildID || installed.SourceSHA != build.SourceSHA || installed.Machine == "" || installed.App == "" || len(installed.Probe) == 0 || (installed.Isolation != "test-vm" && installed.Isolation != "background-window") || os.Getenv("FENNEC_TEST_MODE") != "1" {
		return errors.New("matching isolated installation receipt and FENNEC_TEST_MODE=1 required")
	}
	if _, err := time.Parse(time.RFC3339, installed.InstalledAt); err != nil {
		return err
	}
	actual, err := exec.Command("git", "-C", *repo, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(actual)) != build.SourceSHA {
		return errors.New("checkout must match installed source")
	}
	dirty, err := exec.Command("git", "-C", *repo, "status", "--porcelain", "--untracked-files=normal").Output()
	if err != nil || len(dirty) != 0 {
		return errors.New("acceptance checkout must be clean")
	}
	if err := os.Mkdir(absOutput, 0700); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	probe := exec.CommandContext(probeCtx, installed.Probe[0], installed.Probe[1:]...)
	probe.Env = append(os.Environ(), "FENNEC_ACCEPTANCE_APP="+installed.App)
	actual, err = probe.Output()
	if err != nil || strings.TrimSpace(string(actual)) != build.SourceSHA {
		return errors.New("installed application source probe failed; no threads failed")
	}
	record := report{Schema: 1, BuildID: build.BuildID, SourceSHA: build.SourceSHA, Machine: installed.Machine, InstalledAt: installed.InstalledAt}
	seen := map[string]bool{}
	for _, thread := range build.CoveredThreads {
		if !keyPattern.MatchString(thread) || seen[thread] {
			return errors.New("invalid or duplicate covered thread")
		}
		seen[thread] = true
	}
	for _, thread := range build.CoveredThreads {
		entry := runScenario(*repo, absOutput, installed, thread)
		entry.Acceptance.Body = fmt.Sprintf("Batch %s (%s): %s", build.BuildID, build.SourceSHA, entry.Acceptance.Body)
		record.Results = append(record.Results, entry)
		if err := saveJSON(filepath.Join(absOutput, "report.json"), record); err != nil {
			return err
		}
	}
	record.CompletedAt = time.Now().In(time.FixedZone("SGT", 8*60*60)).Format(time.RFC3339)
	if err := saveJSON(filepath.Join(absOutput, "report.json"), record); err != nil {
		return err
	}
	return metrics(record)
}

func runScenario(repo, output string, installed installation, thread string) result {
	entry := result{Thread: thread, Acceptance: board.BatchAcceptance{BuildID: installed.BuildID, SourceSHA: installed.SourceSHA, Status: "blocked"}}
	var spec scenario
	if err := readJSON(filepath.Join(repo, "acceptance", thread+".json"), &spec); err != nil {
		entry.Acceptance.Body = "Missing or invalid acceptance manifest: " + err.Error()
		return entry
	}
	entry.Acceptance.Session = spec.Session
	if spec.UI == nil || spec.Schema != 1 || spec.Thread != thread {
		entry.Acceptance.Body = "Manifest must explicitly classify UI changes"
		return entry
	}
	entry.UI, entry.Classified = *spec.UI, true
	if spec.Session == "" || len(spec.Command) == 0 || len(spec.Steps) == 0 || spec.TimeoutSeconds < 1 || spec.TimeoutSeconds > 1800 || len(spec.Screenshots) > 8 || (entry.UI && len(spec.Screenshots) == 0) {
		entry.Acceptance.Body = "Incomplete acceptance manifest"
		return entry
	}
	for _, name := range spec.Screenshots {
		if !filepath.IsLocal(name) || filepath.Ext(name) != ".png" {
			entry.Acceptance.Body = "Invalid screenshot path"
			return entry
		}
	}
	themes := []string{"default"}
	if entry.UI {
		themes = []string{"light", "dark"}
	}
	for _, theme := range themes {
		directory := filepath.Join(output, thread, theme)
		if err := os.MkdirAll(directory, 0700); err != nil {
			entry.Acceptance.Body = err.Error()
			return entry
		}
		log, err := os.Create(filepath.Join(directory, "run.log"))
		if err != nil {
			entry.Acceptance.Body = err.Error()
			return entry
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(spec.TimeoutSeconds)*time.Second)
		command := exec.CommandContext(ctx, spec.Command[0], spec.Command[1:]...)
		command.Dir = repo
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
		command.WaitDelay = 5 * time.Second
		command.Env = append(os.Environ(), "FENNEC_TEST_MODE=1", "FENNEC_ACCEPTANCE_THEME="+theme, "FENNEC_ACCEPTANCE_OUTPUT="+directory, "FENNEC_ACCEPTANCE_APP="+installed.App, "FENNEC_ACCEPTANCE_SHA="+installed.SourceSHA)
		command.Stdout, command.Stderr = log, log
		err = command.Run()
		cancel()
		log.Close()
		missingImage := ""
		for _, name := range spec.Screenshots {
			relative := filepath.Join(thread, theme, name)
			if imageErr := validatePNG(output, relative); imageErr != nil {
				missingImage = relative
				continue
			}
			entry.Screenshots = append(entry.Screenshots, relative)
		}
		if err != nil {
			entry.Acceptance.Status = "failed"
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() == 75 || ctx.Err() == context.DeadlineExceeded {
				entry.Acceptance.Status = "blocked"
			}
			entry.Acceptance.Body = fmt.Sprintf("%s acceptance %s: %v; see %s/run.log", theme, entry.Acceptance.Status, err, filepath.Join(thread, theme))
			return entry
		}
		if missingImage != "" {
			entry.Acceptance.Body = "Missing or invalid screenshot: " + missingImage
			return entry
		}
	}
	entry.Acceptance.Status = "passed"
	if spec.HumanReview {
		entry.Acceptance.Status = "human_review"
	}
	entry.Acceptance.Body = fmt.Sprintf("Batch %s (%s) on %s: %s. Steps: %s", installed.BuildID, installed.SourceSHA, installed.Machine, entry.Acceptance.Status, strings.Join(spec.Steps, "; "))
	return entry
}

func validatePNG(root, relative string) error {
	if !filepath.IsLocal(relative) {
		return errors.New("nonlocal image")
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer directory.Close()
	file, err := directory.Open(relative)
	if err != nil {
		return err
	}
	defer file.Close()
	image, err := png.DecodeConfig(io.LimitReader(file, 64<<20))
	if err != nil {
		return err
	}
	if image.Width < 1 || image.Height < 1 || int64(image.Width)*int64(image.Height) > 32_000_000 {
		return errors.New("empty PNG")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = png.Decode(io.LimitReader(file, 64<<20))
	return err
}

func metrics(record report) error {
	ui, screenshots, passed, failed, blocked, human, unknown := 0, 0, 0, 0, 0, 0, 0
	for _, entry := range record.Results {
		if !entry.Classified {
			unknown++
		}
		if entry.UI {
			ui++
			if len(entry.Screenshots) > 0 && (entry.Acceptance.Status == "passed" || entry.Acceptance.Status == "human_review") {
				screenshots++
			}
		}
		switch entry.Acceptance.Status {
		case "passed":
			passed++
		case "failed":
			failed++
		case "blocked":
			blocked++
		case "human_review":
			human++
		}
	}
	var ratio any
	if ui > 0 && unknown == 0 {
		ratio = float64(screenshots) / float64(ui)
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"schema": 1, "event": "batch_acceptance", "build_id": record.BuildID, "source_sha": record.SourceSHA, "installed_at": record.InstalledAt, "completed_at": record.CompletedAt, "threads": len(record.Results), "ui_threads": ui, "ui_auto_screenshot_threads": screenshots, "ui_auto_screenshot_ratio": ratio, "unclassified_threads": unknown, "passed": passed, "failed": failed, "blocked": blocked, "human_review": human})
}

func publish(output, project, session string, closePassed bool) error {
	if project == "" || session == "" {
		return errors.New("--project and --preview-session required")
	}
	var record report
	if err := readJSON(filepath.Join(output, "report.json"), &record); err != nil {
		return err
	}
	if record.Schema != 1 || record.CompletedAt == "" || !idPattern.MatchString(record.BuildID) || !shaPattern.MatchString(record.SourceSHA) {
		return errors.New("invalid or incomplete report")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	store := board.Store{Home: home, Role: "cloud"}
	var failures []error
	for _, entry := range record.Results {
		if !keyPattern.MatchString(entry.Thread) || entry.Acceptance.BuildID != record.BuildID || entry.Acceptance.SourceSHA != record.SourceSHA {
			return errors.New("invalid result identity")
		}
		if entry.Acceptance.Session == "" {
			failures = append(failures, fmt.Errorf("%s: missing originating session; owner must supply manifest", entry.Thread))
			continue
		}
		var refs []board.PreviewReference
		for _, image := range entry.Screenshots {
			if err := validatePNG(output, image); err != nil {
				return err
			}
			metadata, err := (preview.Store{Home: home}).Register(session, filepath.Join(output, image), entry.Thread+" "+image)
			if err != nil {
				return err
			}
			refs = append(refs, board.PreviewReference{Session: session, Ref: metadata.Ref, Title: metadata.Title})
		}
		entry.Acceptance.Previews = refs
		number, _ := strconv.Atoi(strings.TrimPrefix(entry.Thread, "FEN-"))
		if _, err := store.AcceptBatchThread(project, number, entry.Acceptance, closePassed); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", entry.Thread, err))
		}
	}
	if err := metrics(record); err != nil {
		return err
	}
	return errors.Join(failures...)
}
