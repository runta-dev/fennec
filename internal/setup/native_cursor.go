package setup

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	agents "fennec/internal/agentcmd"
)

// cursorModelFile is Fennec's own record of the model Cursor agents start on.
// It sits in the account's Cursor config directory but is not Cursor's file:
// Cursor's cli-config.json is synced from the Mac and owned by Cursor, so the
// choice is kept apart and passed to cursor-agent as --model at launch.
const cursorModelFile = "cursor/fennec-model.json"

var (
	cursorModelID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	// CSI and OSC escape sequences, and lone two-byte escapes.
	cursorEscapes = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)
	cursorMarker  = regexp.MustCompile(`\s*\((?:default|current)\)\s*$`)
)

const (
	cursorListTimeout = 15 * time.Second
	cursorListTTL     = 2 * time.Minute
	cursorListMax     = 512
)

// cursorListRunner prints `cursor-agent --list-models`; tests replace it.
var cursorListRunner = runCursorList

var cursorCache = struct {
	sync.Mutex
	entries map[string]cursorCacheEntry
}{entries: map[string]cursorCacheEntry{}}

type cursorCacheEntry struct {
	at     time.Time
	models []NativeModelChoice
}

func cursorModelFamily(model string) bool {
	return len(model) <= 128 && cursorModelID.MatchString(model)
}

// parseCursorModels reads the lines `<id> - <display name>` of
// `cursor-agent --list-models`, ignoring the header, escape sequences and any
// line whose id is not a plain model id. Cursor's output is not a stable
// interface, so nothing else in it is trusted.
func parseCursorModels(output string) []NativeModelChoice {
	output = cursorEscapes.ReplaceAllString(output, "")
	models := []NativeModelChoice{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, line))
		id, name, ok := strings.Cut(line, " - ")
		id = strings.TrimSpace(id)
		if !ok || !cursorModelFamily(id) || seen[id] || len(models) >= cursorListMax {
			continue
		}
		seen[id] = true
		name = strings.TrimSpace(cursorMarker.ReplaceAllString(strings.TrimSpace(name), ""))
		if name == "" || len(name) > 256 {
			name = id
		}
		models = append(models, NativeModelChoice{ID: id, Name: name, Provider: "cursor"})
	}
	return models
}

func runCursorList(ctx context.Context, home string) (string, error) {
	// The same lookup the Cursor session launch uses.
	binary, err := exec.LookPath(agents.BinaryName("cursor"))
	if err != nil {
		return "", fmt.Errorf("the Cursor CLI is not installed on this computer")
	}
	env, err := nativeAgentEnvironment(home, "cursor")
	if err != nil {
		return "", err
	}
	step, cancel := context.WithTimeout(ctx, cursorListTimeout)
	defer cancel()
	command := exec.CommandContext(step, binary, "--list-models")
	command.Dir = home
	command.Env = append(env, "NO_COLOR=1", "TERM=dumb")
	output := &modelOutput{}
	command.Stdout = output
	command.WaitDelay = time.Second
	if err = command.Run(); err != nil {
		return "", fmt.Errorf("cursor-agent --list-models failed")
	}
	return output.String(), nil
}

// cursorListedModels is Cursor's own model list, kept for a short while so
// opening a picker does not run the CLI each time; refresh asks again.
func cursorListedModels(ctx context.Context, home string, refresh bool) ([]NativeModelChoice, error) {
	cursorCache.Lock()
	entry, cached := cursorCache.entries[home]
	cursorCache.Unlock()
	if cached && !refresh && time.Since(entry.at) < cursorListTTL {
		return entry.models, nil
	}
	output, err := cursorListRunner(ctx, home)
	if err != nil {
		return nil, fmt.Errorf("can't list Cursor's models: %w", err)
	}
	models := parseCursorModels(output)
	if len(models) == 0 {
		return nil, fmt.Errorf("can't list Cursor's models: cursor-agent printed none")
	}
	cursorCache.Lock()
	cursorCache.entries[home] = cursorCacheEntry{at: time.Now(), models: models}
	cursorCache.Unlock()
	return models, nil
}

// CursorLaunchModel is the model Cursor agents start on without a choice of
// their own, "" for Cursor's default. It reads only Fennec's file, so a launch
// never waits for the CLI.
func CursorLaunchModel(home string) string {
	root, _, err := NativeAccountRoot(home, "cursor")
	if err != nil {
		return ""
	}
	cfg, _, err := nativeSettings(root, "cursor")
	if err != nil {
		return ""
	}
	if model := stringValue(cfg["model"]); cursorModelFamily(model) {
		return model
	}
	return ""
}
