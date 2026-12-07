package threadrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/board"
)

// Prompt files (FEN-1162). A run's prompt (the request, follow-ups, project
// notes, reply commands) is often tens of KiB. Pasted or typed into an
// agent's TUI, or shown as the first message of a resumed session, it makes
// the TUI crawl. Anything longer than InlinePromptLimit is written to a file
// on the machine the agent runs on, and the agent gets one short line naming
// that file; image and file attachments keep their own staged paths.
//
// Where the files go, outside every user repository:
//   - typed delivery (Mac and cloud, new runs, resumes and replies while the
//     agent works): herdr-core's terminal.put, beside the terminal in
//     herdr-core's state directory; removed with the terminal's record.
//   - a prompt given on the command line at launch (cloud): the terminal does
//     not exist yet, so ~/.fen/board/prompts/<session>.md; files older than
//     promptFileTTL are pruned whenever another one is written.

// InlinePromptLimit is the longest prompt still typed as it is.
const InlinePromptLimit = 1 << 10

// promptFileTTL is how long a launch prompt file is kept.
var promptFileTTL = 7 * 24 * time.Hour

// promptReference is the short line the agent gets in place of a long prompt.
func promptReference(path string, size int) string {
	return fmt.Sprintf("Your full instructions from Fennec for this turn are in %s (%s). Read the whole file before doing anything else, then follow it.", path, promptHumanSize(size))
}

func promptHumanSize(n int) string {
	if n < 1<<10 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
}

// promptFileName names a staged prompt after its thread.
func promptFileName(request board.Request) string {
	if request.Number > 0 {
		return fmt.Sprintf("fennec-prompt-%d.md", request.Number)
	}
	return "fennec-prompt.md"
}

// stagePrompt returns what to type for prompt: the prompt itself when it is
// short, else a reference to a copy staged beside the terminal. A staging that
// fails falls back to the prompt itself (the delivery before FEN-1162).
func stagePrompt(ctx context.Context, query func(context.Context, string, any) (json.RawMessage, error), terminal, name, prompt string) string {
	if len(prompt) <= InlinePromptLimit {
		return prompt
	}
	raw, err := query(ctx, "terminal.put", map[string]any{"terminal": terminal, "name": name, "data": []byte(prompt)})
	if err != nil {
		note(ctx, "prompt_file", "put_failed")
		return prompt
	}
	var put struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
	}
	if json.Unmarshal(raw, &put) != nil || put.Bytes != int64(len(prompt)) || !filepath.IsAbs(put.Path) || strings.ContainsAny(put.Path, "\x00\x1b\r\n") {
		note(ctx, "prompt_file", "put_unconfirmed")
		return prompt
	}
	note(ctx, "prompt_file", "staged")
	return promptReference(quotePastedPath(put.Path), len(prompt))
}

// launchPromptFile writes a launch prompt longer than InlinePromptLimit to
// ~/.fen/board/prompts/<session>.md and returns the line to give the agent
// instead. Short prompts, and any that cannot be written, come back as they
// are.
func launchPromptFile(home, session, prompt string) string {
	if len(prompt) <= InlinePromptLimit || home == "" || session == "" {
		return prompt
	}
	dir := filepath.Join(home, ".fen/board/prompts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return prompt
	}
	prunePromptFiles(dir, time.Now())
	path := filepath.Join(dir, session+".md")
	if err := os.WriteFile(path, []byte(prompt), 0600); err != nil {
		return prompt
	}
	return promptReference(quotePastedPath(path), len(prompt))
}

// prunePromptFiles removes launch prompt files older than promptFileTTL.
func prunePromptFiles(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > promptFileTTL {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
