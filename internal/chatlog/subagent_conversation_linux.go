//go:build linux

package chatlog

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"fennec/internal/agylog"
	"fennec/internal/transcript"
)

// Read only a source discovered while enumerating this parent's descendants.
// Never take a path from Desktop, or fall back to the main terminal's log.
func readSubagent(ctx context.Context, home, agent string, child Subagent) *SubagentConversation {
	switch agent {
	case "opencode", "zcode":
		return readIndexedConversation(ctx, child)
	case "agy":
		child.source = filepath.Join(agylog.Dir(home), "brain", child.ID, ".system_generated/logs/transcript_full.jsonl")
	case "codex":
		meta, ok := codexAgentMeta(child.source)
		if !ok || meta.ID != child.ID || meta.Parent != child.Parent {
			return nil
		}
	}
	info, err := os.Lstat(child.source)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(child.source)
	if err != nil {
		return nil
	}
	defer f.Close()
	start := max(0, info.Size()-MaxRead)
	data, err := io.ReadAll(io.NewSectionReader(f, start, MaxRead))
	if err != nil {
		return nil
	}
	if start > 0 {
		_, data, _ = bytes.Cut(data, []byte{'\n'})
	}
	view := &SubagentConversation{ID: child.ID, Truncated: start > 0}
	inherited := false
	seenChild := false
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if ctx.Err() != nil {
			return nil
		}
		if !keepTranscriptLine(line, agent == "agy") {
			continue
		}
		// A fork starts with the child's metadata, followed by copied
		// parent turns. The child's first settings event ends that prefix.
		if agent == "codex" && !seenChild && (bytes.Contains(line, []byte("session_meta")) || bytes.Contains(line, []byte("thread_settings_applied"))) {
			var event struct {
				Type    string
				Payload struct {
					ID, Type string
					Thread   string `json:"thread_id"`
				}
			}
			if json.Unmarshal(line, &event) == nil {
				if event.Type == "session_meta" && event.Payload.ID != child.ID {
					inherited = true
				}
				if event.Type == "event_msg" && event.Payload.Type == "thread_settings_applied" && event.Payload.Thread == child.ID {
					if inherited || start > 0 {
						view = &SubagentConversation{ID: child.ID}
					}
					seenChild, inherited = true, false
				}
			}
		}
		if inherited {
			continue
		}
		items, sender := transcript.ParseSubagent(line, agent, child.ID)
		for _, item := range items {
			if item.Kind == "user" || item.Kind == "agent" {
				view.Add(item.Kind, CodexAgentName(sender, ""), item.Text)
			}
		}
	}
	return view
}

// Both databases link a visible text part to a message and a session. Bind
// both sides so an unrelated message can never supply its text or role.
func readIndexedConversation(ctx context.Context, child Subagent) *SubagentConversation {
	db, err := agentIndex(child.source)
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
SELECT role, body FROM (
 SELECT json_extract(m.data, '$.role') AS role, json_extract(p.data, '$.text') AS body,
        p.time_created AS created, p.id AS id
 FROM part p JOIN message m ON m.id=p.message_id AND m.session_id=p.session_id
 WHERE p.session_id=? AND json_extract(p.data, '$.type')='text'
   AND json_extract(m.data, '$.role') IN ('user','assistant')
   AND coalesce(json_extract(p.data, '$.synthetic'),0)=0
   AND coalesce(json_extract(p.data, '$.ignored'),0)=0
 ORDER BY p.time_created DESC, p.id DESC LIMIT 257
) ORDER BY created, id`, child.ID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	view := &SubagentConversation{ID: child.ID}
	for rows.Next() {
		var role, text string
		if err := rows.Scan(&role, &text); err != nil {
			return nil
		}
		if role == "assistant" {
			role = "agent"
		}
		view.Add(role, "", text)
	}
	if rows.Err() != nil {
		return nil
	}
	return view
}
