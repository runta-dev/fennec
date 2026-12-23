//go:build linux

package chatlog

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Use the native parent edges. UNION also terminates on a damaged cycle.
// Only the descendants of this conversation cross the SQL boundary.
const agyChildren = `
WITH RECURSIVE tree(id) AS (
  VALUES (?)
  UNION SELECT conversation_id FROM conversation_summaries JOIN tree ON parent_conversation_id = tree.id
)
SELECT conversation_id, parent_conversation_id, title, '', '', ''
FROM conversation_summaries WHERE conversation_id IN tree AND parent_conversation_id <> ''`

const openCodeChildren = `
WITH RECURSIVE tree(id) AS (
  VALUES (?)
  UNION SELECT s.id FROM session s JOIN tree ON s.parent_id = tree.id
)
SELECT id, parent_id, title, '', '', '' FROM session WHERE id IN tree AND parent_id IS NOT NULL`

// ZCode also has workflow and fork sessions. Only follow agent tasks.
const zcodeChildren = `
WITH RECURSIVE tree(id) AS (
  VALUES (?)
  UNION SELECT s.id FROM session s JOIN tree ON s.parent_id = tree.id
    WHERE s.task_type = 'subagent_child' AND s.time_deleted IS NULL
)
SELECT id, parent_id, title, '', '', '' FROM session WHERE id IN tree AND parent_id IS NOT NULL`

const codexTree = `
WITH RECURSIVE tree(id) AS (
  VALUES (?)
  UNION SELECT child_thread_id FROM thread_spawn_edges JOIN tree ON parent_thread_id = tree.id
)`

const codexChildren = codexTree + `
SELECT e.child_thread_id, e.parent_thread_id, coalesce(nullif(trim(t.agent_path), ''), t.agent_nickname),
       t.agent_role, e.status, t.rollout_path
FROM thread_spawn_edges e LEFT JOIN threads t ON t.id = e.child_thread_id
WHERE e.parent_thread_id IN tree`

func indexedSubagents(ctx context.Context, path, root, query string, live []Subagent) (SubagentList, error) {
	db, err := agentIndex(path)
	if err != nil {
		return SubagentList{}, err
	}
	defer db.Close()
	return readChildren(ctx, db, root, query, live)
}

func readChildren(ctx context.Context, db *sql.DB, root, query string, live []Subagent) (SubagentList, error) {
	rows, err := db.QueryContext(ctx, query, root)
	// Older Codex schemas have the spawn edges but no display metadata.
	if query == codexChildren && err != nil && (strings.Contains(err.Error(), "no such column") || strings.Contains(err.Error(), "no such table: threads")) {
		rows, err = db.QueryContext(ctx, codexTree+`
SELECT child_thread_id, parent_thread_id, '', '', status, ''
FROM thread_spawn_edges WHERE parent_thread_id IN tree`, root)
	}
	if err != nil && (strings.Contains(err.Error(), "no such column") || strings.Contains(err.Error(), "no such table")) {
		if len(live) > 0 {
			return SubagentTree(root, live), nil
		}
		return SubagentList{}, nil
	}
	if err != nil {
		return SubagentList{}, err
	}
	defer rows.Close()
	var all []Subagent
	for rows.Next() {
		var a Subagent
		var name, role, status, log sql.NullString
		if err := rows.Scan(&a.ID, &a.Parent, &name, &role, &status, &log); err != nil {
			return SubagentList{}, err
		}
		a.Name, a.Role = name.String, role.String
		if query == codexChildren {
			a.Name = CodexAgentName(name.String, "")
			if strings.HasSuffix(log.String, "-"+a.ID+".jsonl") {
				a.source = log.String
			}
		}
		if status.String == "closed" {
			a.State = "closed"
		} else if a.source != "" {
			a.State = lastAgentState(a.source)
		}
		all = append(all, a)
	}
	if err := rows.Err(); err != nil {
		return SubagentList{}, err
	}
	// A newly opened rollout can precede its DB insert. Prefer indexed
	// metadata on duplicate IDs, but check reachability after merging.
	if query == codexChildren && len(live) != 0 {
		open := make(map[string]Subagent, len(live))
		for _, a := range live {
			open[a.ID] = a
		}
		for i, a := range all {
			if current, ok := open[a.ID]; ok && current.Parent == a.Parent {
				if a.source == "" {
					all[i].source = current.source
				}
				if a.Name == "" {
					all[i].Name = current.Name
				}
			}
		}
	}
	return SubagentTree(root, append(all, live...)), nil
}

// A shared server owns all rollout descriptors. Look up the root in the
// launching TUI's store only, never by scanning the server process.
func codexTerminalRoot(ctx context.Context, procRoot, home, cwd string, pids []int) (CodexThread, string, bool) {
	if !filepath.IsAbs(cwd) {
		return CodexThread{}, "", false
	}
	for _, pid := range pids {
		args, _ := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
		exe, _, _ := bytes.Cut(args, []byte{0})
		if filepath.Base(string(exe)) != "codex" {
			continue
		}
		// Only consider the first Codex process. It may itself launch
		// another TUI in a tool call.
		if !bytes.Contains(args, []byte("\x00--remote\x00unix://\x00")) {
			break
		}
		base := procEnv(procRoot, pid, "CODEX_HOME")
		if base == "" {
			base = filepath.Join(home, ".codex")
		}
		store := procEnv(procRoot, pid, "CODEX_SQLITE_HOME")
		if store == "" {
			store = base
		}
		thread, ok := codexRoot(ctx, store, cwd)
		if !ok || !strings.HasPrefix(filepath.Clean(thread.Rollout), filepath.Join(base, "sessions")+"/") ||
			!strings.HasSuffix(thread.Rollout, "-"+thread.ID+".jsonl") {
			return CodexThread{}, "", true
		}
		meta, ok := codexAgentMeta(thread.Rollout)
		if !ok || meta.ID != thread.ID || meta.Parent != "" {
			return CodexThread{}, "", true
		}
		return thread, filepath.Join(store, "state_5.sqlite"), true
	}
	return CodexThread{}, "", false
}

// Codex keeps multiple rollouts open on one PID. An arbitrary first fd may
// be a worker or its internal reviewer. Use session_meta to find the root,
// then the spawn index to include even children that have already closed.
func codexSubagents(ctx context.Context, home, cwd string, pids []int) (SubagentList, error) {
	if thread, db, shared := codexTerminalRoot(ctx, localProcRoot, home, cwd, pids); shared {
		if thread.ID == "" {
			return SubagentList{}, nil
		}
		return indexedSubagents(ctx, db, thread.ID, codexChildren, nil)
	}
	for _, pid := range pids {
		dir := filepath.Join(localProcRoot, strconv.Itoa(pid), "fd")
		files, _ := os.ReadDir(dir)
		var root, dbPath string
		var live []Subagent
		for _, file := range files {
			path, err := os.Readlink(filepath.Join(dir, file.Name()))
			if err != nil {
				continue
			}
			base := filepath.Base(path)
			if strings.HasPrefix(base, "state_") && strings.HasSuffix(base, ".sqlite") {
				dbPath = path
			}
			if !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") {
				continue
			}
			meta, ok := codexAgentMeta(path)
			if !ok {
				continue
			}
			if meta.Parent == "" {
				if root != "" && root != meta.ID {
					return SubagentList{}, nil
				}
				root = meta.ID
			} else {
				live = append(live, meta)
			}
		}
		if root == "" {
			continue
		}
		if dbPath == "" {
			base := procEnv(localProcRoot, pid, "CODEX_SQLITE_HOME")
			if base == "" {
				base = procEnv(localProcRoot, pid, "CODEX_HOME")
			}
			if base == "" {
				base = filepath.Join(home, ".codex")
			}
			dbPath = filepath.Join(base, "state_5.sqlite")
		}
		list, err := indexedSubagents(ctx, dbPath, root, codexChildren, live)
		if errors.Is(err, os.ErrNotExist) {
			return SubagentTree(root, live), nil
		}
		return list, err
	}
	return SubagentList{Supported: true}, nil
}

func codexAgentMeta(path string) (Subagent, bool) {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return Subagent{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return Subagent{}, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 1<<20)
	var record struct {
		Type    string
		Payload struct {
			ID       string
			Source   json.RawMessage
			Nickname string `json:"agent_nickname"`
			Role     string `json:"agent_role"`
			Path     string `json:"agent_path"`
		}
	}
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &record) != nil || record.Type != "session_meta" || !agentID.MatchString(record.Payload.ID) {
		return Subagent{}, false
	}
	p := record.Payload
	a := Subagent{ID: p.ID, Role: p.Role, source: path}
	var source struct {
		Subagent *struct {
			Spawn struct {
				Parent   string `json:"parent_thread_id"`
				Path     string `json:"agent_path"`
				Nickname string `json:"agent_nickname"`
				Role     string `json:"agent_role"`
			} `json:"thread_spawn"`
		}
	}
	if json.Unmarshal(p.Source, &source) == nil && source.Subagent != nil {
		spawn := source.Subagent.Spawn
		if spawn.Parent == "" {
			return Subagent{}, false
		}
		a.Parent = spawn.Parent
		if p.Path == "" {
			p.Path = spawn.Path
		}
		if p.Nickname == "" {
			p.Nickname = spawn.Nickname
		}
		if a.Role == "" {
			a.Role = spawn.Role
		}
	} else if len(p.Source) > 0 && p.Source[0] == '{' {
		return Subagent{}, false
	}
	a.Name = CodexAgentName(p.Path, p.Nickname)
	return a, true
}

// OpenCode and ZCode both persist session.parent_id. A project can have
// several independent conversations, so a path alone may be ambiguous.
func sessionDBSubagents(ctx context.Context, home, agent, cwd string, pids []int) (SubagentList, error) {
	var path, requested, query string
	switch agent {
	case "opencode":
		base := processDir(pids, "XDG_DATA_HOME", filepath.Join(home, ".local/share"))
		path = filepath.Join(base, "opencode", "opencode.db")
		requested = sessionArgument(pids, agent, "--session", "-s")
		query = openCodeChildren
	case "zcode":
		base := processDir(pids, "ZCODE_DATA_BASE_DIR", home)
		path = filepath.Join(base, ".zcode/cli/db/db.sqlite")
		requested = sessionArgument(pids, agent, "--session", "--resume")
		query = zcodeChildren
	}
	db, err := agentIndex(path)
	if errors.Is(err, os.ErrNotExist) {
		return SubagentList{}, nil
	}
	if err != nil {
		return SubagentList{}, err
	}
	defer db.Close()
	var root string
	var count int
	err = db.QueryRowContext(ctx, `SELECT coalesce(min(id),''), count(*) FROM session
WHERE directory=? AND parent_id IS NULL AND (?='' OR id=?)`, cwd, requested, requested).Scan(&root, &count)
	if err != nil || count > 1 {
		return SubagentList{}, err
	}
	if root == "" {
		return SubagentList{Supported: requested == ""}, nil
	}
	list, err := readChildren(ctx, db, root, query, nil)
	for i := range list.Agents {
		list.Agents[i].source = path
	}
	return list, err
}
