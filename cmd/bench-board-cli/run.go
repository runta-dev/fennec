package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
)

type binFlag []string

func (b *binFlag) String() string     { return strings.Join(*b, ",") }
func (b *binFlag) Set(v string) error { *b = append(*b, v); return nil }

type build struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Source string `json:"source,omitempty"`
}

// command is one agent command, run as its own process in a fresh copy of
// the fixture. check verifies its effect, so a build that skipped the work
// fails instead of looking fast.
type command struct {
	Name  string
	Args  []string
	Stdin string
	check func(home string, info fixtureInfo, stdout []byte) error
}

type sample struct {
	Command string  `json:"command"`
	Build   string  `json:"build"`
	Round   int     `json:"round"`
	Ms      float64 `json:"ms"`
	Error   string  `json:"error,omitempty"`
}

type summary struct {
	Command string  `json:"command"`
	Build   string  `json:"build"`
	N       int     `json:"n"`
	Errors  int     `json:"errors"`
	Median  float64 `json:"median_ms"`
	Min     float64 `json:"min_ms"`
	Max     float64 `json:"max_ms"`
}

type environment struct {
	Host        string `json:"host"`
	Kernel      string `json:"kernel"`
	CPU         string `json:"cpu"`
	CPUs        int    `json:"cpus"`
	GoVersion   string `json:"go_version"`
	LoadBefore  string `json:"loadavg_before"`
	LoadAfter   string `json:"loadavg_after"`
	StartedUTC  string `json:"started_utc"`
	FinishedUTC string `json:"finished_utc"`
	Boundary    string `json:"boundary"`
	Client      string `json:"client"`
}

type report struct {
	Environment environment `json:"environment"`
	Fixture     fixtureInfo `json:"fixture"`
	Builds      []build     `json:"builds"`
	Rounds      int         `json:"rounds"`
	DropDigest  bool        `json:"drop_digest"`
	Summaries   []summary   `json:"summaries"`
	Samples     []sample    `json:"samples"`
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fixtureDir := fs.String("fixture", "", "board home made by `fixture` (never modified)")
	var bins, sources, refs binFlag
	fs.Var(&bins, "bin", "name=path of a fennec-terminal build (repeat; alternated each round)")
	fs.Var(&sources, "source", "name=commit the build was made from (repeat)")
	fs.Var(&refs, "build", "name=git ref to build fennec-terminal from, in a temporary worktree (repeat; instead of -bin)")
	rounds := fs.Int("rounds", 7, "rounds; each runs every command once per build, alternating build order")
	only := fs.String("only", "", "comma-separated command names to run (default all)")
	out := fs.String("out", "", "results JSON to write")
	work := fs.String("work", "", "scratch directory for fixture copies (default: a temp dir)")
	dropDigest := fs.Bool("drop-digest", false, "delete .fen/board/cache before each sample: the first command after an upgrade or with the derived cache removed")
	fs.Parse(args)
	if *fixtureDir == "" || len(bins)+len(refs) == 0 {
		return errors.New("-fixture and at least one -bin or -build are required")
	}
	if len(refs) > 0 {
		dir, err := os.MkdirTemp("", "bench-board-cli-builds-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		for _, r := range refs {
			name, ref, ok := strings.Cut(r, "=")
			if !ok || name == "" || ref == "" {
				return fmt.Errorf("-build %q: want name=ref", r)
			}
			path, sha, err := buildRef(dir, name, ref)
			if err != nil {
				return fmt.Errorf("build %s: %w", ref, err)
			}
			bins = append(bins, name+"="+path)
			sources = append(sources, name+"="+sha)
		}
	}
	var info fixtureInfo
	raw, err := os.ReadFile(filepath.Join(*fixtureDir, fixtureInfoFile))
	if err != nil {
		return fmt.Errorf("not a fixture: %w", err)
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return err
	}
	builds := []build{}
	for _, b := range bins {
		name, path, ok := strings.Cut(b, "=")
		if !ok || name == "" || path == "" {
			return fmt.Errorf("-bin %q: want name=path", b)
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return err
		}
		builds = append(builds, build{Name: name, Path: path, SHA256: sum})
	}
	for _, s := range sources {
		name, commit, _ := strings.Cut(s, "=")
		for i := range builds {
			if builds[i].Name == name {
				builds[i].Source = commit
			}
		}
	}
	scratch := *work
	if scratch == "" {
		// Hard links need the same file system as the fixture.
		if scratch, err = os.MkdirTemp(filepath.Dir(filepath.Clean(*fixtureDir)), ".bench-board-cli-"); err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
	}
	manifest, err := fixtureManifest(*fixtureDir)
	if err != nil {
		return err
	}
	commands := agentCommands(info)
	if *only != "" {
		keep := map[string]bool{}
		for _, name := range strings.Split(*only, ",") {
			keep[strings.TrimSpace(name)] = true
		}
		filtered := commands[:0]
		for _, c := range commands {
			if keep[c.Name] {
				filtered = append(filtered, c)
			}
		}
		commands = filtered
	}
	rep := report{Fixture: info, Builds: builds, Rounds: *rounds, DropDigest: *dropDigest}
	rep.Environment = environment{
		Host: hostname(), Kernel: readTrim("/proc/sys/kernel/osrelease"), CPU: cpuModel(), CPUs: runtime.NumCPU(),
		GoVersion: runtime.Version(), LoadBefore: readTrim("/proc/loadavg"), StartedUTC: time.Now().UTC().Format(time.RFC3339),
		Boundary: "fork/exec of the build until it exits (wall clock), one fresh process per command, on a fresh copy of the fixture whose files are in the page cache; copying and verification are outside the timed window",
		Client:   "cloud-local: the build, its board and this harness on the same machine; no network",
	}
	for round := 0; round < *rounds; round++ {
		order := make([]build, len(builds))
		copy(order, builds)
		if round%2 == 1 {
			for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
				order[i], order[j] = order[j], order[i]
			}
		}
		for _, c := range commands {
			for _, b := range order {
				ms, err := runOne(scratch, *fixtureDir, info, b, c, *dropDigest)
				s := sample{Command: c.Name, Build: b.Name, Round: round, Ms: ms}
				if err != nil {
					s.Error = err.Error()
					fmt.Fprintf(os.Stderr, "round %d %s %s: %v\n", round, c.Name, b.Name, err)
				}
				rep.Samples = append(rep.Samples, s)
			}
		}
		fmt.Fprintf(os.Stderr, "round %d/%d done\n", round+1, *rounds)
	}
	rep.Environment.LoadAfter = readTrim("/proc/loadavg")
	rep.Environment.FinishedUTC = time.Now().UTC().Format(time.RFC3339)
	after, err := fixtureManifest(*fixtureDir)
	if err != nil {
		return err
	}
	for name, was := range manifest {
		if after[name] != was {
			return fmt.Errorf("a build changed the fixture's %s in place; its readings are not comparable", name)
		}
	}
	if len(after) != len(manifest) {
		return errors.New("a build added files to the fixture; its readings are not comparable")
	}
	rep.Summaries = summarize(rep.Samples, commands, builds)
	printTable(os.Stdout, rep)
	if *out != "" {
		data, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*out, append(data, '\n'), 0644); err != nil {
			return err
		}
	}
	for _, s := range rep.Summaries {
		if s.Errors > 0 {
			return fmt.Errorf("%d failed samples (%s, %s)", s.Errors, s.Command, s.Build)
		}
	}
	return nil
}

func runOne(scratch, fixtureDir string, info fixtureInfo, b build, c command, dropDigest bool) (float64, error) {
	home := filepath.Join(scratch, "home")
	if err := os.RemoveAll(home); err != nil {
		return 0, err
	}
	if err := linkTree(fixtureDir, home); err != nil {
		return 0, err
	}
	if dropDigest {
		if err := os.RemoveAll(filepath.Join(home, ".fen", "board", "cache")); err != nil {
			return 0, err
		}
	}
	cmd := exec.Command(b.Path, c.Args...)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "FENNEC_TEST_MODE=1", "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(c.Stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	started := time.Now()
	err := cmd.Run()
	ms := float64(time.Since(started).Microseconds()) / 1000
	if err != nil {
		return ms, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if c.check != nil {
		if err := c.check(home, info, stdout.Bytes()); err != nil {
			return ms, fmt.Errorf("check: %w", err)
		}
	}
	return ms, nil
}

const progressBody = "Pushed the fix and started the batch build; verifying on the installed app next."

func agentCommands(info fixtureInfo) []command {
	n := strconv.Itoa(info.Number)
	detail := strconv.Itoa(info.Number + 1)
	return []command{
		{Name: "thread help (process floor)", Args: []string{"thread", "help"}, check: func(_ string, _ fixtureInfo, out []byte) error {
			if !bytes.Contains(out, []byte("thread")) {
				return errors.New("no help text")
			}
			return nil
		}},
		{Name: "thread read", Args: []string{"thread", "read", info.Project, n}, check: func(_ string, info fixtureInfo, out []byte) error {
			var r struct{ Number int }
			if json.Unmarshal(out, &r) != nil || r.Number != info.Number {
				return fmt.Errorf("unexpected reply %.120q", out)
			}
			return nil
		}},
		{Name: "thread list", Args: []string{"thread", "list", info.Project}, check: func(_ string, info fixtureInfo, out []byte) error {
			var items []struct {
				Number int
				Status string
			}
			if json.Unmarshal(out, &items) != nil || len(items) != info.Threads || items[0].Status == "" {
				return fmt.Errorf("want %d threads, got %.120q", info.Threads, out)
			}
			return nil
		}},
		{Name: "board-call projects", Args: []string{"board-call", "GET", "/v1/projects"}, check: func(_ string, info fixtureInfo, out []byte) error {
			var projects []json.RawMessage
			if json.Unmarshal(out, &projects) != nil || len(projects) != info.Projects {
				return fmt.Errorf("want %d projects, got %.120q", info.Projects, out)
			}
			return nil
		}},
		{Name: "board-call thread detail", Args: []string{"board-call", "GET", "/v1/projects/" + info.Project + "/requests/" + detail}, check: func(home string, info fixtureInfo, out []byte) error {
			var r struct {
				Number   int
				Messages []json.RawMessage
			}
			if json.Unmarshal(out, &r) != nil || r.Number != info.Number+1 || len(r.Messages) < 2 {
				return fmt.Errorf("unexpected reply %.120q", out)
			}
			return nil
		}},
		{Name: "thread progress (write)", Args: []string{"thread", "progress", info.Project, n, info.Agent, info.Session}, Stdin: progressBody, check: func(home string, info fixtureInfo, _ []byte) error {
			return checkWrite(home, info, func(r board.Request) error {
				last := r.Messages[len(r.Messages)-1]
				if last.Body != progressBody || r.Status != board.Working {
					return fmt.Errorf("progress not recorded: status %s, last message %.80q", r.Status, last.Body)
				}
				return nil
			})
		}},
		{Name: "thread reply (write)", Args: []string{"thread", "reply", info.Project, n, info.Agent, info.Session, "you"}, Stdin: "Which of the two layouts should ship?", check: func(home string, info fixtureInfo, _ []byte) error {
			return checkWrite(home, info, func(r board.Request) error {
				last := r.Messages[len(r.Messages)-1]
				if r.Status != board.NeedsYou || last.Body != "Which of the two layouts should ship?" {
					return fmt.Errorf("reply not recorded: status %s, last message %.80q", r.Status, last.Body)
				}
				return nil
			})
		}},
	}
}

// checkWrite verifies a write from disk, outside the timed window: the
// journal (the board's source of truth) gained events, every one of them is
// applied, and the materialized request shows the change.
func checkWrite(home string, info fixtureInfo, verify func(board.Request) error) error {
	root := filepath.Join(home, ".fen", "board")
	data, err := os.ReadFile(filepath.Join(root, "replica.json"))
	if err != nil {
		return err
	}
	var state board.ReplicaState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("journal unreadable: %w", err)
	}
	if len(state.Events) <= info.Events {
		return fmt.Errorf("journal has %d events, fixture had %d: nothing journaled", len(state.Events), info.Events)
	}
	if state.Seen[state.ID] != state.Clock {
		return fmt.Errorf("journal seen %d, clock %d", state.Seen[state.ID], state.Clock)
	}
	var applied int
	raw, err := os.ReadFile(filepath.Join(root, "replica-applied.json"))
	if err != nil || json.Unmarshal(raw, &applied) != nil || applied != len(state.Events) {
		return fmt.Errorf("applied %d of %d journal events", applied, len(state.Events))
	}
	r, err := (board.Store{Home: home, Role: "cloud"}).Request(info.Project, info.Number)
	if err != nil {
		return err
	}
	return verify(r)
}

func summarize(samples []sample, commands []command, builds []build) []summary {
	var out []summary
	for _, c := range commands {
		for _, b := range builds {
			s := summary{Command: c.Name, Build: b.Name}
			var ms []float64
			for _, x := range samples {
				if x.Command != c.Name || x.Build != b.Name {
					continue
				}
				s.N++
				if x.Error != "" {
					s.Errors++
					continue
				}
				ms = append(ms, x.Ms)
			}
			if len(ms) > 0 {
				sort.Float64s(ms)
				s.Min, s.Max, s.Median = ms[0], ms[len(ms)-1], median(ms)
			}
			out = append(out, s)
		}
	}
	return out
}

func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

func printTable(w io.Writer, rep report) {
	fmt.Fprintf(w, "fixture: %d threads, %d events, %.1f MB journal; %d rounds; digest dropped: %t; load %s -> %s\n\n",
		rep.Fixture.Threads, rep.Fixture.Events, float64(rep.Fixture.JournalBytes)/1e6, rep.Rounds, rep.DropDigest, rep.Environment.LoadBefore, rep.Environment.LoadAfter)
	fmt.Fprintf(w, "| %-28s | %-8s | %3s | %4s | %10s | %21s |", "command", "build", "n", "errs", "median ms", "range ms")
	if len(rep.Builds) == 2 {
		fmt.Fprintf(w, " %8s |", "speedup")
	}
	fmt.Fprintln(w)
	byKey := map[string]summary{}
	for _, s := range rep.Summaries {
		byKey[s.Command+"\x00"+s.Build] = s
	}
	for _, s := range rep.Summaries {
		fmt.Fprintf(w, "| %-28s | %-8s | %3d | %4d | %10.1f | %9.1f - %9.1f |", s.Command, s.Build, s.N, s.Errors, s.Median, s.Min, s.Max)
		if len(rep.Builds) == 2 {
			if s.Build == rep.Builds[1].Name {
				base := byKey[s.Command+"\x00"+rep.Builds[0].Name]
				fmt.Fprintf(w, " %7.1fx |", base.Median/s.Median)
			} else {
				fmt.Fprintf(w, " %8s |", "")
			}
		}
		fmt.Fprintln(w)
	}
}

// linkTree recreates src's directories under dst and hard-links its files,
// so each sample starts from the same files with the same identities (size,
// modification time, inode), as a board does between two agent commands.
// The board replaces files by rename, so a build never writes through a
// link into the fixture; fixtureManifest checks that after the run.
func linkTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return os.Link(path, target)
	})
}

// fixtureManifest names every fixture file's content and identity.
func fixtureManifest(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out[rel] = fmt.Sprintf("%d %d %s", info.Size(), info.ModTime().UnixNano(), sum)
		return nil
	})
	return out, err
}

// buildRef builds cmd/fennec-terminal at ref in a temporary worktree of the
// current repository.
func buildRef(dir, name, ref string) (string, string, error) {
	out, err := exec.Command("git", "rev-parse", "--verify", ref+"^{commit}").Output()
	if err != nil {
		return "", "", fmt.Errorf("git rev-parse: %w", err)
	}
	sha := strings.TrimSpace(string(out))
	tree := filepath.Join(dir, "src-"+name)
	if out, err := exec.Command("git", "worktree", "add", "--detach", tree, sha).CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("git worktree add: %v %s", err, out)
	}
	defer exec.Command("git", "worktree", "remove", "--force", tree).Run()
	binary := filepath.Join(dir, name, "fennec-terminal")
	build := exec.Command("go", "build", "-o", binary, "./cmd/fennec-terminal")
	build.Dir = tree
	if out, err := build.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("go build: %v %s", err, out)
	}
	return binary, sha, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readTrim(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func cpuModel() string {
	data, _ := os.ReadFile("/proc/cpuinfo")
	for _, line := range strings.Split(string(data), "\n") {
		if name, ok := strings.CutPrefix(line, "model name"); ok {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), ":"))
		}
	}
	return runtime.GOARCH
}
