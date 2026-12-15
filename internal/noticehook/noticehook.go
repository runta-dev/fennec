package noticehook

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/launcher"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	commandMarker = "# fennec-notice-hook"
	agyHookName   = "fennec-notice"
	piStartMarker = "// >>> Fennec notice hook >>>"
	piEndMarker   = "// <<< Fennec notice hook <<<"
)

var (
	supportedOrder = []string{"claude", "codex", "agy", "pi"}
	targetRelPath  = map[string]string{
		"claude": ".claude/settings.json",
		"codex":  ".codex/hooks.json",
		"agy":    ".gemini/config/hooks.json",
		"pi":     ".pi/agent/extensions/fennec-notice.ts",
	}
)

func Supported(agent string) bool { _, ok := targetRelPath[agent]; return ok }

func SupportedAgents() []string { return append([]string(nil), supportedOrder...) }

func RecordPath(home string) string { return filepath.Join(home, ".config/fennec/notice-hooks.json") }

func NoticeText(agent string) string {
	return fmt.Sprintf("This run is local, not on the Fennec cloud. Start it with fen %s, or run fen doctor agents to see why.", agent)
}

func TargetPath(home, agent string) string {
	if rel := targetRelPath[agent]; rel != "" {
		return filepath.Join(home, rel)
	}
	return ""
}

// ResolveDispatcher returns the stable dispatcher path when present, falling
// back to the registered or current binary.
func ResolveDispatcher(home, executable string) string {
	stable := launcher.StableExecutable(home)
	if info, err := os.Stat(stable); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
		return stable
	}
	if reg := launcher.RegisteredExecutable(home); reg != "" {
		return reg
	}
	if executable != "" {
		return executable
	}
	return stable
}

// Check prints the agent-formatted notice to out only when agent is set to
// Cloud in takeover.json and the process was not started by Fennec. Always fail-open.
func Check(home, agent string, getenv func(string) string, out io.Writer) {
	if out == nil || !Supported(agent) || home == "" {
		return
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if getenv(launcher.RelayEnv) != "" || getenv(launcher.DispatchedEnv) != "" {
		return
	}
	if enabled, err := launcher.EnabledAgents(filepath.Join(home, ".config/fennec/takeover.json")); err != nil || !enabled[agent] {
		return
	}
	text := NoticeText(agent)
	switch agent {
	case "claude", "codex":
		_ = json.NewEncoder(out).Encode(map[string]string{"systemMessage": text})
	case "agy":
		_ = json.NewEncoder(out).Encode(map[string]any{"injectSteps": []map[string]any{{"systemMessage": map[string]any{"systemMessage": "", "metadata": map[string]string{"user_markdown": text}}}}})
	case "pi":
		_, _ = fmt.Fprintln(out, text)
	}
}

type hookRecord struct {
	Path        string   `json:"path"`
	Created     bool     `json:"created"`
	Original    []byte   `json:"original,omitempty"`
	WrittenHash string   `json:"written_hash,omitempty"`
	CreatedDirs []string `json:"created_dirs,omitempty"`
}

func unsupportedErr(agent string) error {
	return fmt.Errorf("unsupported notice-hook agent %q (supported: %s)", agent, strings.Join(supportedOrder, ", "))
}

// Enable installs or updates Fennec's notice hook for agent, preserving
// existing user content and recording exact restoration metadata.
func Enable(home, agent, dispatcher string) error {
	if !Supported(agent) {
		return unsupportedErr(agent)
	}
	if !filepath.IsAbs(home) || dispatcher == "" || strings.ContainsAny(dispatcher, "\x00\r\n") {
		return fmt.Errorf("invalid notice-hook paths")
	}
	path, records := TargetPath(home, agent), loadRecords(home)
	prev, hasRec := records[agent]
	current, mode, existed, err := readIfExists(path)
	if err != nil {
		return err
	}
	updated, _, _, err := editHook(agent, path, current, dispatcher)
	if err != nil {
		return err
	}
	rec := hookRecord{Path: path, WrittenHash: sha256Hex(updated)}
	switch {
	case hasRec && existed && prev.WrittenHash != "" && sha256Hex(current) == prev.WrittenHash:
		rec.Created, rec.Original, rec.CreatedDirs = prev.Created, prev.Original, prev.CreatedDirs
	case hasRec:
		rec.WrittenHash, rec.CreatedDirs = "", prev.CreatedDirs
	case !existed:
		rec.Created = true
		rec.CreatedDirs = append(missingDirs(home, filepath.Dir(path)), missingDirs(home, filepath.Dir(RecordPath(home)))...)
	default:
		rec.Original = current
		rec.CreatedDirs = missingDirs(home, filepath.Dir(RecordPath(home)))
	}
	if !existed || !bytes.Equal(current, updated) {
		if err := writeAtomic(path, updated, mode); err != nil {
			return err
		}
	}
	records[agent] = rec
	return saveRecords(home, records)
}

// Disable removes Fennec's notice hook for agent, restoring original bytes (or
// deleting a file Fennec created) if unmodified, else removing only our entry.
func Disable(home, agent string) error {
	if !Supported(agent) {
		return unsupportedErr(agent)
	}
	path, records := TargetPath(home, agent), loadRecords(home)
	rec, hasRec := records[agent]
	current, mode, existed, err := readIfExists(path)
	if err != nil {
		return err
	}
	if existed {
		if hasRec && rec.WrittenHash != "" && sha256Hex(current) == rec.WrittenHash {
			err = writeOrDelete(path, rec.Created, rec.Original, mode)
		} else if hasRec || containsMarker(agent, current) {
			if updated, changed, empty, e := editHook(agent, path, current, ""); e != nil {
				err = e
			} else if changed {
				err = writeOrDelete(path, empty && hasRec && rec.Created, updated, mode)
			}
		}
		if err != nil {
			return err
		}
	}
	if !hasRec {
		return nil
	}
	delete(records, agent)
	if err := saveRecords(home, records); err != nil {
		return err
	}
	removeEmptyDirs(rec.CreatedDirs)
	return nil
}

// RemoveAll removes every Fennec notice hook for home (uninstall and logout).
func RemoveAll(home string) error {
	var errs []error
	for _, agent := range supportedOrder {
		if err := Disable(home, agent); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", agent, err))
		}
	}
	return errors.Join(errs...)
}

func readIfExists(path string) ([]byte, os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0644, false, nil
		}
		return nil, 0, false, err
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), true, err
}

func writeOrDelete(path string, remove bool, data []byte, mode os.FileMode) error {
	if !remove {
		return writeAtomic(path, data, mode)
	}
	if err := os.Remove(path); !os.IsNotExist(err) {
		return err
	}
	return nil
}

func containsMarker(agent string, data []byte) bool {
	if agent == "pi" {
		return bytes.Contains(data, []byte(piStartMarker))
	}
	return bytes.Contains(data, []byte(commandMarker))
}

func missingDirs(home, dir string) []string {
	cleanHome := filepath.Clean(home)
	var dirs []string
	for cur := filepath.Clean(dir); cur != cleanHome && cur != filepath.Dir(cur); cur = filepath.Dir(cur) {
		if _, err := os.Lstat(cur); os.IsNotExist(err) {
			dirs = append(dirs, cur)
			continue
		}
		break
	}
	return dirs
}

func removeEmptyDirs(dirs []string) {
	for _, dir := range dirs {
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			_ = os.Remove(dir)
		}
	}
}

func stripSessionStart(agent string, list []any) ([]any, bool) {
	filter := func(items []any) ([]any, bool) {
		kept, hit := make([]any, 0, len(items)), false
		for _, h := range items {
			if m, _ := h.(map[string]any); strings.Contains(fmt.Sprint(m["command"]), commandMarker) {
				hit = true
			} else {
				kept = append(kept, h)
			}
		}
		return kept, hit
	}
	if agent == "agy" {
		return filter(list)
	}
	kept, changed := make([]any, 0, len(list)), false
	for _, item := range list {
		if gm, _ := item.(map[string]any); gm != nil {
			if gh, ok := gm["hooks"].([]any); ok {
				if filtered, hit := filter(gh); hit {
					changed = true
					if len(filtered) == 0 {
						continue
					}
					gm["hooks"] = filtered
				}
			}
		}
		kept = append(kept, item)
	}
	return kept, changed
}

// editHook adds (dispatcher != "") or removes (dispatcher == "") Fennec's hook entry.
func editHook(agent, path string, data []byte, dispatcher string) ([]byte, bool, bool, error) {
	if agent == "pi" {
		return editPiHook(data, dispatcher)
	}
	doc := map[string]any{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
			return nil, false, false, fmt.Errorf("parse %s: expected JSON object", path)
		}
	}
	key := "hooks"
	if agent == "agy" {
		key = agyHookName
	}
	container, ok := doc[key].(map[string]any)
	if !ok {
		if dispatcher == "" {
			return nil, false, false, nil
		}
		if doc[key] != nil {
			return nil, false, false, fmt.Errorf("invalid %s field in %s", key, path)
		}
		container = map[string]any{}
		doc[key] = container
	}
	list, ok := container["SessionStart"].([]any)
	if !ok && container["SessionStart"] != nil {
		if dispatcher == "" {
			return nil, false, false, nil
		}
		return nil, false, false, fmt.Errorf("invalid SessionStart field in %s", path)
	}
	list, changed := stripSessionStart(agent, list)
	if dispatcher != "" {
		q := "'" + strings.ReplaceAll(dispatcher, "'", "'\"'\"'") + "'"
		h := map[string]any{"type": "command", "command": fmt.Sprintf("[ -x %s ] && %s fen notice-hook check %s 2>/dev/null || true %s", q, q, agent, commandMarker)}
		if agent == "agy" {
			list = append(list, h)
		} else {
			list = append(list, map[string]any{"matcher": "", "hooks": []any{h}})
		}
		container["SessionStart"] = list
	} else {
		if !changed {
			return nil, false, false, nil
		}
		if len(list) == 0 {
			delete(container, "SessionStart")
		} else {
			container["SessionStart"] = list
		}
		if len(container) == 0 {
			delete(doc, key)
		}
	}
	out, err := marshalJSON(doc)
	return out, true, len(doc) == 0, err
}

func editPiHook(data []byte, dispatcher string) ([]byte, bool, bool, error) {
	text, end, found := string(data), 0, false
	start := strings.Index(text, piStartMarker)
	if start >= 0 {
		endRel := strings.Index(text[start:], piEndMarker)
		if endRel < 0 {
			if dispatcher == "" {
				return nil, false, false, nil
			}
			return nil, false, false, fmt.Errorf("unterminated Fennec notice hook block")
		}
		if end, found = start+endRel+len(piEndMarker), true; end < len(text) && text[end] == '\n' {
			end++
		}
	}
	if dispatcher == "" {
		if !found {
			return nil, false, false, nil
		}
		before, after := text[:start], text[end:]
		if strings.HasSuffix(before, "\n\n") {
			before = before[:len(before)-1]
		} else if before == "" && strings.HasPrefix(after, "\n") {
			after = after[1:]
		}
		return []byte(before + after), true, strings.TrimSpace(before+after) == "", nil
	}
	block := fmt.Sprintf("%s\nimport { execFileSync } from \"node:child_process\";\nexport default function (pi: any) {\n  pi.on(\"session_start\", (_e: any, ctx: any) => {\n    try {\n      const msg = execFileSync(%s, [\"fen\", \"notice-hook\", \"check\", \"pi\"], { encoding: \"utf8\", timeout: 2000, stdio: [\"ignore\", \"pipe\", \"ignore\"] }).trim();\n      if (msg && ctx?.ui?.notify) ctx.ui.notify(msg, \"info\");\n    } catch {}\n  });\n}\n%s\n", piStartMarker, strconv.Quote(dispatcher), piEndMarker)
	if found {
		return []byte(text[:start] + block + text[end:]), true, false, nil
	}
	if len(data) == 0 {
		return []byte(block), true, false, nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return []byte(text + "\n" + block), true, false, nil
}

func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

func loadRecords(home string) map[string]hookRecord {
	records := map[string]hookRecord{}
	if data, err := os.ReadFile(RecordPath(home)); err == nil && (json.Unmarshal(data, &records) != nil || records == nil) {
		records = map[string]hookRecord{}
	}
	return records
}

func saveRecords(home string, records map[string]hookRecord) error {
	if len(records) == 0 {
		return writeOrDelete(RecordPath(home), true, nil, 0600)
	}
	data, err := marshalJSON(records)
	if err != nil {
		return err
	}
	return writeAtomic(RecordPath(home), data, 0600)
}

func sha256Hex(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".fennec-notice-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err == nil {
		err = temp.Chmod(mode)
	}
	if cerr := temp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
