package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// threadArtifact is one per-thread directory or Shutdown iOS simulator on the
// worker computer that should be removed once its thread has finished (FEN-851).
type threadArtifact struct {
	Kind   string // worktree | cache | tmp | buildexec | sim
	Thread int
	Target string // absolute path on worker, or simulator UDID for Kind=="sim"
	Label  string // human-readable name (simulator name for Kind=="sim")
}

// artifactThreadNumber extracts the FEN thread number from a per-thread path
// or simulator name (e.g. "fennec-fen806", "fen639", "FEN-802-tests-...").
var (
	worktreeThreadRe  = regexp.MustCompile(`^fennec-fen-?([0-9]+)(?:[^0-9]|$)`)
	cacheTempThreadRe = regexp.MustCompile(`^(?:fennec-)?fen-?([0-9]+)(?:[^0-9]|$)`)
	simThreadRe       = regexp.MustCompile(`(?i)^fen-?([0-9]+)(?:[^0-9]|$)`)
)

func artifactThreadNumber(kind, name string) int {
	var re *regexp.Regexp
	switch kind {
	case "worktree", "buildexec":
		re = worktreeThreadRe
	case "cache", "tmp":
		re = cacheTempThreadRe
	case "sim":
		re = simThreadRe
	default:
		return 0
	}
	m := re.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// protectedCacheName reports whether a ~/.cache/fen* entry holds persistent
// non-thread state (such as fennecqa's password in fen581) and must never be
// removed automatically.
func protectedCacheName(base string) bool {
	for _, prefix := range []string{"fen250", "fen575", "fen581"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

// sessionEndedForArtifacts reports whether a thread has no active run and its
// last finished run ended at least grace ago. Unknown/unended threads return
// false so in-flight work is never touched.
func sessionEndedForArtifacts(t Thread, now time.Time, grace time.Duration) (bool, string) {
	ended, reason := sessionEnded(t)
	if !ended {
		return false, ""
	}
	if len(t.Runs) == 0 {
		return false, ""
	}
	var latest time.Time
	for _, r := range t.Runs {
		if r.Finished == nil {
			return false, ""
		}
		if r.Finished.After(latest) {
			latest = *r.Finished
		}
	}
	if latest.IsZero() || now.Sub(latest) < grace {
		return false, ""
	}
	return true, reason
}

const listArtifactsScript = `
/bin/sh -s <<'FENNEC_LIST_EOF'
set -u
for p in "$HOME"/repos/runta-dev/fennec-fen*; do
  [ -d "$p" ] || continue
  printf 'worktree\t%s\n' "$p"
done
for p in "$HOME"/.cache/fen[0-9]*; do
  [ -e "$p" ] || continue
  printf 'cache\t%s\n' "$p"
done
for p in /private/tmp/fen[0-9]* /private/tmp/fennec-fen[0-9]*; do
  [ -e "$p" ] || continue
  printf 'tmp\t%s\n' "$p"
done
for p in "$HOME"/.cache/fennec/build/fennec-fen*; do
  [ -d "$p" ] && [ ! -L "$p" ] || continue
  printf 'buildexec\t%s\n' "$p"
done
printf 'SIM_JSON_BEGIN\n'
xcrun simctl list devices -j 2>/dev/null || printf '{}'
printf '\nSIM_JSON_END\n'
FENNEC_LIST_EOF
`

type simctlList struct {
	Devices map[string][]struct {
		UDID  string `json:"udid"`
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"devices"`
}

func parseListedArtifacts(raw string) []threadArtifact {
	var out []threadArtifact
	inSim := false
	var simJSON strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "SIM_JSON_BEGIN" {
			inSim = true
			continue
		}
		if line == "SIM_JSON_END" {
			inSim = false
			continue
		}
		if inSim {
			simJSON.WriteString(line)
			simJSON.WriteByte('\n')
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 || parts[1] == "" {
			continue
		}
		kind, path := parts[0], parts[1]
		base := path
		if idx := strings.LastIndex(path, "/"); idx >= 0 {
			base = path[idx+1:]
		}
		if kind == "cache" && protectedCacheName(base) {
			continue
		}
		n := artifactThreadNumber(kind, base)
		if n == 0 {
			continue
		}
		out = append(out, threadArtifact{
			Kind:   kind,
			Thread: n,
			Target: path,
			Label:  base,
		})
	}
	if simJSON.Len() > 0 {
		var parsed simctlList
		if err := json.Unmarshal([]byte(simJSON.String()), &parsed); err == nil {
			for _, devices := range parsed.Devices {
				for _, dev := range devices {
					if dev.State != "Shutdown" || dev.UDID == "" {
						continue
					}
					n := artifactThreadNumber("sim", dev.Name)
					if n == 0 {
						continue
					}
					out = append(out, threadArtifact{
						Kind:   "sim",
						Thread: n,
						Target: dev.UDID,
						Label:  dev.Name,
					})
				}
			}
		}
	}
	return out
}

func buildCleanupScript(items []threadArtifact) string {
	var b strings.Builder
	b.WriteString("/bin/sh -s <<'FENNEC_CLEAN_EOF'\nset -u\n")
	b.WriteString("ps_all=$(ps -axo command)\n")
	b.WriteString("pruned_wt=0\n")
	for _, item := range items {
		qTarget := shellQuote(item.Target)
		switch item.Kind {
		case "worktree":
			fmt.Fprintf(&b, `if printf '%%s\n' "$ps_all" | grep -F %s >/dev/null 2>&1; then
  printf 'skip busy worktree %%s\n' %s
else
  if git -C "$HOME/repos/runta-dev/fennec" worktree remove --force %s 2>/dev/null || rm -rf %s; then
    pruned_wt=1
    printf 'removed worktree %%s (FEN-%d)\n' %s
  fi
fi
`, qTarget, qTarget, qTarget, qTarget, item.Thread, qTarget)
		case "cache", "tmp", "buildexec":
			fmt.Fprintf(&b, `if printf '%%s\n' "$ps_all" | grep -F %s >/dev/null 2>&1; then
  printf 'skip busy %s %%s\n' %s
else
  lock_busy=0
  for lk in %s/lock.*; do
    [ -d "$lk" ] || continue
    lpid=$(cat "$lk/pid" 2>/dev/null || true)
    if [ -n "$lpid" ] && kill -0 "$lpid" 2>/dev/null; then lock_busy=1; break; fi
  done
  if [ "$lock_busy" = 1 ]; then
    printf 'skip locked %s %%s\n' %s
  elif rm -rf %s; then
    printf 'removed %s %%s (FEN-%d)\n' %s
  fi
fi
`, qTarget, item.Kind, qTarget, qTarget, item.Kind, qTarget, qTarget, item.Kind, item.Thread, qTarget)
		case "sim":
			fmt.Fprintf(&b, `if xcrun simctl list devices | grep -F %s | grep -q '(Booted)'; then
  printf 'skip booted simulator %%s\n' %s
elif xcrun simctl delete %s 2>/dev/null; then
  printf 'removed simulator %%s (%s, FEN-%d)\n' %s
fi
`, qTarget, qTarget, qTarget, strings.ReplaceAll(item.Label, "'", ""), item.Thread, qTarget)
		}
	}
	b.WriteString("if [ \"$pruned_wt\" = 1 ]; then git -C \"$HOME/repos/runta-dev/fennec\" worktree prune 2>/dev/null || true; fi\n")
	b.WriteString("FENNEC_CLEAN_EOF\n")
	return b.String()
}

func (s sweeper) sweepArtifacts(now time.Time, grace time.Duration) error {
	raw, err := s.remote(listArtifactsScript)
	if err != nil {
		return fmt.Errorf("list thread artifacts: %v: %s", err, raw)
	}
	artifacts := parseListedArtifacts(raw)
	if len(artifacts) == 0 {
		return nil
	}
	byThread := map[int][]threadArtifact{}
	var threadNums []int
	for _, a := range artifacts {
		if _, ok := byThread[a.Thread]; !ok {
			threadNums = append(threadNums, a.Thread)
		}
		byThread[a.Thread] = append(byThread[a.Thread], a)
	}
	sort.Ints(threadNums)

	var toRemove []threadArtifact
	for _, n := range threadNums {
		rawThread, err := s.run(s.terminal, "thread", "read", s.project, strconv.Itoa(n))
		if err != nil {
			// Unknown is not ended: never delete on a failed lookup.
			fmt.Fprintf(os.Stderr, "slotsweep: FEN-%d: cannot read thread: %v\n", n, err)
			continue
		}
		var thread Thread
		if err := json.Unmarshal([]byte(rawThread), &thread); err != nil || thread.Number != n {
			fmt.Fprintf(os.Stderr, "slotsweep: FEN-%d: unreadable thread\n", n)
			continue
		}
		ended, reason := sessionEndedForArtifacts(thread, now, grace)
		if !ended {
			continue
		}
		for _, item := range byThread[n] {
			if s.dryRun {
				fmt.Printf("would remove %s %s (FEN-%d: %s)\n", item.Kind, item.Target, n, reason)
				continue
			}
			toRemove = append(toRemove, item)
		}
	}
	if s.dryRun || len(toRemove) == 0 {
		return nil
	}
	out, err := s.remote(buildCleanupScript(toRemove))
	if strings.TrimSpace(out) != "" {
		fmt.Print(out)
	}
	if err != nil {
		return fmt.Errorf("cleanup thread artifacts: %v", err)
	}
	return nil
}
