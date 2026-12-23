package chatlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"

	_ "modernc.org/sqlite"
)

func agentIndex(path string) (*sql.DB, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid agent index")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(300)"}
	return sql.Open("sqlite", u.String())
}

// CodexThread is an interactive conversation in one Codex store. A task
// created with codex_tui.create_thread is a peer of the original conversation.
// Codex records the delegation in its history, outside thread_spawn_edges.
type CodexThread struct {
	ID, Name, Preview, Rollout, State string
	Created, Updated                  int64
	Delegated                         bool
}

// A shared server records the first client's originator for subsequent
// threads too. A Sessions refresh can connect before the first TUI does.
const codexInteractive = `source IN ('cli','vscode') AND thread_source='user'
AND originator IN ('codex-tui','fennec')`

// CodexThreads reads only the specified directory. A directory selects
// candidates, never a conversation to attach to. Only a completed, successful
// call can identify a new task. A pasted prompt, send_message_to_thread or
// copied history in a fork cannot nominate a different destination.
func CodexThreads(ctx context.Context, base, cwd string) ([]CodexThread, error) {
	db, err := agentIndex(filepath.Join(base, "state_5.sqlite"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
SELECT id, coalesce(name,''), preview, rollout_path, created_at, updated_at, archived
FROM threads WHERE cwd=? AND `+codexInteractive, cwd)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var threads []CodexThread
	var sources []string
	for rows.Next() {
		var t CodexThread
		var archived bool
		if err := rows.Scan(&t.ID, &t.Name, &t.Preview, &t.Rollout, &t.Created, &t.Updated, &archived); err != nil {
			return nil, err
		}
		// Archiving a creator must not hide a still-active independent task.
		sources = append(sources, t.ID)
		if !archived {
			threads = append(threads, t)
		}
	}
	if err := rows.Err(); err != nil || len(sources) < 2 || len(threads) == 0 {
		return threads, err
	}
	path := filepath.Join(base, "thread_history_1.sqlite")
	history, err := agentIndex(path)
	if err != nil {
		return nil, err
	}
	defer history.Close()
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	created := map[string]bool{}
	for _, source := range sources {
		ids, err := codexCreatedTasks(ctx, history, info, source)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			created[id] = true
		}
	}
	for i, t := range threads {
		if !created[t.ID] {
			continue
		}
		threads[i].Delegated = true
		// Status is optional in older versions of the history projection.
		_ = history.QueryRowContext(ctx, `SELECT status FROM thread_turns WHERE thread_id=? ORDER BY rollout_ordinal DESC LIMIT 1`, t.ID).Scan(&threads[i].State)
	}
	return threads, nil
}

// Codex indexes updated_at_ordinal per thread, including updates that finish
// an existing call. Polling Sessions only needs items since the last read.
type codexTaskCursor struct {
	file    os.FileInfo
	ordinal int64
	ids     []string
}

var (
	taskCursorMu sync.Mutex
	taskCursors  = map[string]codexTaskCursor{}
)

func codexCreatedTasks(ctx context.Context, history *sql.DB, info os.FileInfo, source string) ([]string, error) {
	var last int64
	if err := history.QueryRowContext(ctx, `SELECT coalesce(max(updated_at_ordinal),-1) FROM thread_items WHERE thread_id=?`, source).Scan(&last); err != nil {
		return nil, err
	}
	taskCursorMu.Lock()
	cursor := taskCursors[source]
	taskCursorMu.Unlock()
	if cursor.file == nil || !os.SameFile(info, cursor.file) || last < cursor.ordinal {
		cursor = codexTaskCursor{file: info, ordinal: -1}
	}
	if last == cursor.ordinal {
		return cursor.ids, nil
	}
	// Scope the indexed lookup to one conversation. Don't decode or return
	// arbitrary tool arguments, messages, model output or command results.
	rows, err := history.QueryContext(ctx, `
SELECT json_extract(item_json,'$.result.content[0].text')
FROM thread_items WHERE thread_id=? AND updated_at_ordinal>? AND updated_at_ordinal<=?
AND item_type='mcpToolCall' AND instr(item_json,'create_thread')>0 AND json_valid(item_json)
AND json_extract(item_json,'$.server')='codex_tui'
AND json_extract(item_json,'$.tool')='create_thread'
AND json_extract(item_json,'$.status')='completed'
AND json_extract(item_json,'$.error') IS NULL
AND NOT coalesce(json_extract(item_json,'$.result.isError'),0)
AND json_extract(item_json,'$.result.content[0].type')='text'`, source, cursor.ordinal, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cursor.ids = slices.Clip(cursor.ids)
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var result struct {
			ThreadID string `json:"threadId"`
		}
		if json.Unmarshal([]byte(raw.String), &result) == nil && result.ThreadID != "" && result.ThreadID != source && !slices.Contains(cursor.ids, result.ThreadID) {
			cursor.ids = append(cursor.ids, result.ThreadID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cursor.ordinal = last
	taskCursorMu.Lock()
	if len(taskCursors) >= 4096 {
		clear(taskCursors)
	}
	taskCursors[source] = cursor
	taskCursorMu.Unlock()
	return cursor.ids, nil
}

// codexRoot resolves a terminal using its private Fennec working directory
// when a shared app server owns the log descriptors. Never guess among peers.
func codexRoot(ctx context.Context, base, cwd string) (CodexThread, bool) {
	threads, err := CodexThreads(ctx, base, cwd)
	if err != nil {
		return CodexThread{}, false
	}
	var root CodexThread
	for _, t := range threads {
		if t.Delegated {
			continue
		}
		if root.ID != "" {
			return CodexThread{}, false
		}
		root = t
	}
	return root, root.ID != ""
}

// CodexTaskDirs narrows a background refresh to workspaces with multiple
// interactive threads. The caller checks the owning Fennec launch record.
func CodexTaskDirs(ctx context.Context, base, root string) []string {
	db, err := agentIndex(filepath.Join(base, "state_5.sqlite"))
	if err != nil {
		return nil
	}
	defer db.Close()
	// '0' immediately follows '/' in SQLite's binary collation. Use an
	// indexed prefix range even if the home name contains LIKE wildcards.
	rows, err := db.QueryContext(ctx, `
SELECT cwd FROM threads WHERE cwd>=? AND cwd<? AND `+codexInteractive+`
GROUP BY cwd HAVING count(*)>1 AND min(archived)=0`, root+"/", root+"0")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var dirs []string
	for rows.Next() {
		var dir string
		if rows.Scan(&dir) == nil && filepath.Dir(dir) == root {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}
