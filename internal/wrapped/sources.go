package wrapped

import (
	"bufio"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"fennec/internal/agylog"
	"fennec/internal/runtime"
	"fennec/internal/transcript"

	_ "modernc.org/sqlite"
)

// eachLine calls fn with every line of a file, however long. Files ending
// in .zst (Codex compresses older rollouts) or .gz are decompressed as they
// stream.
func eachLine(file string, fn func(line []byte, offset int64)) {
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	var input io.Reader = f
	if strings.HasSuffix(file, ".gz") {
		decoder, err := gzip.NewReader(f)
		if err != nil {
			return
		}
		defer decoder.Close()
		input = decoder
	}
	if strings.HasSuffix(file, ".zst") {
		decoder, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return
		}
		defer decoder.Close()
		input = decoder
	}
	r := bufio.NewReaderSize(input, 1<<20)
	var offset int64
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			fn(line, offset)
			offset += int64(len(line))
		}
		if err != nil {
			return
		}
	}
}

// logFiles lists the regular files under root that match, sorted.
func logFiles(root string, match func(name string) bool) []string {
	var files []string
	filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() && match(entry.Name()) {
			files = append(files, file)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// transcriptSession reads one Claude Code or Codex log through
// transcript.Parse. The logs cannot tell pasted text from typed text once
// the terminal's paste markers are gone, so every user message counts.
//
// It also reads the signals transcript.Parse reports as record kinds:
// interrupted and error ends, tool calls, and whether the last item is the
// person's message or a tool call with nothing after it (unfinished).
func transcriptSession(file string, inYear func(int64) bool, skip func(line []byte) bool) session {
	s := session{id: sessionID(file)}
	last := ""
	eachLine(file, func(line []byte, offset int64) {
		if skip != nil && skip(line) {
			return
		}
		for _, item := range transcript.Parse(line, offset) {
			if !inYear(item.Time) {
				continue
			}
			s.times = append(s.times, item.Time)
			last = item.Kind
			switch item.Kind {
			case "user":
				s.user++
				s.words += words(item.Text)
				s.userWords = append(s.userWords, words(item.Text))
				s.userTimes = append(s.userTimes, item.Time)
				s.events = append(s.events, event{item.Time, 'u', item.Steer})
			case "agent":
				s.replies++
				s.events = append(s.events, event{item.Time, 'a', false})
			case "tool":
				s.pain.toolCalls++
				s.events = append(s.events, event{item.Time, 't', false})
			case "end":
				s.events = append(s.events, event{item.Time, 'e', false})
				switch item.Reason {
				case "interrupted":
					s.pain.interrupted++
				case "error":
					s.pain.errorTurns++
				}
			}
		}
	})
	s.pain.unfinished = last == "user" || last == "tool"
	return s
}

func timeMS(text string) int64 {
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// claudeConfigDir is $CLAUDE_CONFIG_DIR, where Claude Code keeps its logs
// instead of ~/.claude when set.
var claudeConfigDir = func() string { return os.Getenv("CLAUDE_CONFIG_DIR") }

// claudeFiles lists the Claude Code logs under every Claude home: the ones
// Fennec knows (~/.claude and its own native homes) and $CLAUDE_CONFIG_DIR,
// projects/ and transcripts/ at any depth, plain, .gz or .zst. A session
// found more than once (a copied or synced home) is read once, by its
// sessionId or else its file name: the copy with the most lines wins, then
// the first path in sorted order.
func claudeFiles(home string) []string {
	homes := runtime.AgentHomes(home, "claude")
	if dir := claudeConfigDir(); dir != "" && !slices.Contains(homes, dir) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			homes = append(homes, dir)
		}
	}
	name := func(n string) bool {
		return strings.HasSuffix(n, ".jsonl") || strings.HasSuffix(n, ".jsonl.gz") || strings.HasSuffix(n, ".jsonl.zst")
	}
	type copyOf struct {
		file  string
		lines int
	}
	best := map[string]copyOf{}
	for _, dir := range homes {
		for _, root := range []string{"projects", "transcripts"} {
			for _, file := range logFiles(filepath.Join(dir, root), name) {
				id, lines := "", 0
				eachLine(file, func(line []byte, _ int64) {
					lines++
					if id == "" {
						var r struct {
							SessionID string `json:"sessionId"`
						}
						if json.Unmarshal(line, &r) == nil {
							id = r.SessionID
						}
					}
				})
				if id == "" {
					id = "file:" + strings.TrimSuffix(strings.TrimSuffix(filepath.Base(file), ".gz"), ".zst")
				}
				if old, ok := best[id]; !ok || lines > old.lines || lines == old.lines && file < old.file {
					best[id] = copyOf{file, lines}
				}
			}
		}
	}
	var files []string
	for _, c := range best {
		files = append(files, c.file)
	}
	sort.Strings(files)
	return files
}

// collectClaude reads the logs claudeFiles finds. A resumed conversation
// repeats earlier records, so records and assistant messages count once by
// ID. transcript.Parse counts only what the person sent: tool results,
// meta, sidechain and compaction records come as type "user" but are not
// messages.
func collectClaude(home string, inYear func(int64) bool) agentData {
	var data agentData
	seenRecord, seenMessage, seenRequest := map[string]bool{}, map[string]bool{}, map[string]bool{}
	seenModel := map[string]bool{}
	for _, file := range claudeFiles(home) {
		var uses []modelUse
		var toks []tokenEvent
		toolErrors, folder := 0, ""
		skip := func(line []byte) bool {
			var r struct {
				Cwd       string `json:"cwd"`
				Type      string `json:"type"`
				UUID      string `json:"uuid"`
				RequestID string `json:"requestId"`
				Timestamp string `json:"timestamp"`
				Sidechain bool   `json:"isSidechain"`
				Message   struct {
					ID      string          `json:"id"`
					Model   string          `json:"model"`
					Content json.RawMessage `json:"content"`
					Usage   *struct {
						Input         int64 `json:"input_tokens"`
						Output        int64 `json:"output_tokens"`
						CacheCreation int64 `json:"cache_creation_input_tokens"`
						CacheRead     int64 `json:"cache_read_input_tokens"`
					} `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &r) != nil {
				return true
			}
			if r.UUID != "" {
				if seenRecord[r.UUID] {
					return true
				}
				seenRecord[r.UUID] = true
			}
			if folder == "" && r.Cwd != "" {
				folder = projectKey("folder", r.Cwd)
			}
			if r.Type == "assistant" && !r.Sidechain && r.Message.Model != "" && r.Message.Model != "<synthetic>" && inYear(timeMS(r.Timestamp)) {
				key := r.Message.ID
				if key == "" {
					key = "request:" + r.RequestID
				}
				if key == "request:" || !seenModel[key] {
					seenModel[key] = true
					uses = append(uses, modelUse{timeMS(r.Timestamp), r.Message.Model})
				}
			}
			if r.Type == "user" && !r.Sidechain && inYear(timeMS(r.Timestamp)) {
				// Only the is_error flag of tool results is read.
				var blocks []struct {
					Type    string `json:"type"`
					IsError bool   `json:"is_error"`
				}
				if json.Unmarshal(r.Message.Content, &blocks) == nil {
					for _, b := range blocks {
						if b.Type == "tool_result" && b.IsError {
							toolErrors++
						}
					}
				}
			}
			// Streaming writes one record per content block, all with the
			// same usage, and a resume repeats them: count each message and
			// each request once.
			u := r.Message.Usage
			if r.Type == "assistant" && !r.Sidechain && u != nil && r.Message.Model != "<synthetic>" && inYear(timeMS(r.Timestamp)) &&
				(r.Message.ID == "" || !seenMessage[r.Message.ID]) && (r.RequestID == "" || !seenRequest[r.RequestID]) {
				seenMessage[r.Message.ID] = r.Message.ID != ""
				seenRequest[r.RequestID] = r.RequestID != ""
				t := Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheCreation,
					Total: u.Input + u.Output + u.CacheRead + u.CacheCreation}
				data.addTokens(r.Message.Model, t)
				if t != (Tokens{}) {
					toks = append(toks, tokenEvent{timeMS(r.Timestamp), t})
				}
			}
			return false
		}
		s := transcriptSession(file, inYear, skip)
		s.models, s.pain.toolErrors, s.project, s.tokens = uses, toolErrors, folder, toks
		data.sessions = append(data.sessions, s)
	}
	return data
}

// collectCodex reads rollouts under sessions/ and archived_sessions/, at
// any depth, plain or .zst. token_count events carry running totals; each
// event adds its increase to the model of the latest turn_context. A
// conversation found twice (live and archived) counts once, by its
// session_meta ID or else its path: the copy with more records wins, then
// the first path in sorted order.
func collectCodex(home string, inYear func(int64) bool) agentData {
	type usage struct {
		Input  int64 `json:"input_tokens"`
		Cached int64 `json:"cached_input_tokens"`
		Output int64 `json:"output_tokens"`
		Total  int64 `json:"total_tokens"`
	}
	type rollout struct {
		s      session
		tokens agentData
	}
	byID := map[string]rollout{}
	var order []string
	rolloutName := func(n string) bool {
		return strings.HasPrefix(n, "rollout-") && (strings.HasSuffix(n, ".jsonl") || strings.HasSuffix(n, ".jsonl.zst"))
	}
	for _, dir := range runtime.AgentHomes(home, "codex") {
		for _, root := range []string{"sessions", "archived_sessions"} {
			for _, file := range logFiles(filepath.Join(dir, root), rolloutName) {
				model, id := "", ""
				var uses []modelUse
				seenTurn := map[string]bool{}
				errorTurns, toolErrors, folder := 0, 0, ""
				var last usage
				var tokens agentData
				var toks []tokenEvent
				skip := func(line []byte) bool {
					var r struct {
						Type      string `json:"type"`
						Timestamp string `json:"timestamp"`
						Payload   struct {
							ID     string          `json:"id"`
							Type   string          `json:"type"`
							Model  string          `json:"model"`
							TurnID string          `json:"turn_id"`
							Cwd    string          `json:"cwd"`
							Error  json.RawMessage `json:"error"`
							Item   *struct {
								Type   string `json:"type"`
								Status string `json:"status"`
								Result *struct {
									IsError bool `json:"isError"`
								} `json:"result"`
							} `json:"item"`
							Info *struct {
								Total usage `json:"total_token_usage"`
							} `json:"info"`
						} `json:"payload"`
					}
					if json.Unmarshal(line, &r) != nil {
						return true
					}
					switch {
					case r.Type == "session_meta" && id == "":
						id = r.Payload.ID
						folder = projectKey("folder", r.Payload.Cwd)
					case r.Type == "turn_context" && r.Payload.Model != "":
						model = r.Payload.Model
						if inYear(timeMS(r.Timestamp)) && (r.Payload.TurnID == "" || !seenTurn[r.Payload.TurnID]) {
							seenTurn[r.Payload.TurnID] = r.Payload.TurnID != ""
							uses = append(uses, modelUse{timeMS(r.Timestamp), model})
						}
					case r.Type == "event_msg" && r.Payload.Type == "task_complete" && len(r.Payload.Error) > 0 && string(r.Payload.Error) != "null":
						if inYear(timeMS(r.Timestamp)) {
							errorTurns++
						}
					case r.Type == "event_msg" && r.Payload.Type == "item_completed" && r.Payload.Item != nil:
						it := r.Payload.Item
						if inYear(timeMS(r.Timestamp)) && (it.Type == "CommandExecution" && it.Status == "failed" || it.Type == "McpToolCall" && it.Result != nil && it.Result.IsError) {
							toolErrors++
						}
					case r.Type == "event_msg" && r.Payload.Type == "token_count" && r.Payload.Info != nil:
						now := r.Payload.Info.Total
						d := usage{now.Input - last.Input, now.Cached - last.Cached, now.Output - last.Output, now.Total - last.Total}
						if d.Input < 0 || d.Cached < 0 || d.Output < 0 || d.Total < 0 {
							d = now // the counter restarted
						}
						last = now
						if inYear(timeMS(r.Timestamp)) {
							// Codex counts cached input inside input_tokens, and its
							// total is input plus output.
							t := Tokens{Input: d.Input - d.Cached, CacheRead: d.Cached, Output: d.Output, Total: d.Total}
							tokens.addTokens(model, t)
							if t != (Tokens{}) {
								toks = append(toks, tokenEvent{timeMS(r.Timestamp), t})
							}
						}
					}
					return false
				}
				s := transcriptSession(file, inYear, skip)
				s.models = uses
				s.pain.errorTurns += errorTurns
				s.pain.toolErrors = toolErrors
				s.project = folder
				s.tokens = toks
				if id != "" {
					s.id = id
				}
				key := id
				if key == "" {
					key = file
				}
				prev, seen := byID[key]
				if !seen {
					order = append(order, key)
				}
				if !seen || len(s.times) > len(prev.s.times) {
					byID[key] = rollout{s, tokens}
				}
			}
		}
	}
	var data agentData
	for _, key := range order {
		r := byID[key]
		data.sessions = append(data.sessions, r.s)
		for model, t := range r.tokens.tokens {
			data.addTokens(model, t)
		}
	}
	return data
}

// collectGrok reads sessions/<bucket>/<id>/summary.json, chat_history.jsonl
// and usage.json. chat_history carries no timestamps: a session belongs to
// the year it was created, and its created and updated times are its
// timestamped activity. Subagent sessions are the agent's own and skipped.
func collectGrok(home string, inYear func(int64) bool) agentData {
	var data agentData
	for _, dir := range runtime.AgentHomes(home, "grok") {
		summaries, _ := filepath.Glob(filepath.Join(dir, "sessions", "*", "*", "summary.json"))
		sort.Strings(summaries)
		for _, file := range summaries {
			raw, err := os.ReadFile(file)
			var meta struct {
				Created string `json:"created_at"`
				Updated string `json:"updated_at"`
				Kind    string `json:"session_kind"`
				Model   string `json:"current_model_id"`
			}
			if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Kind == "subagent" || meta.Kind == "subagent_fork" {
				continue
			}
			created := timeMS(meta.Created)
			if !inYear(created) {
				continue
			}
			s := session{times: []int64{created}, id: sessionID(file)}
			if meta.Model != "" {
				s.models = []modelUse{{created, meta.Model}}
			}
			if updated := timeMS(meta.Updated); updated > created && inYear(updated) {
				s.times = append(s.times, updated)
			}
			eachLine(filepath.Join(filepath.Dir(file), "chat_history.jsonl"), func(line []byte, _ int64) {
				var m struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				}
				if json.Unmarshal(line, &m) != nil {
					return
				}
				switch m.Role {
				case "user":
					s.user++
					s.words += words(contentText(m.Content))
					s.userWords = append(s.userWords, words(contentText(m.Content)))
				case "assistant":
					s.replies++
				}
			})
			data.sessions = append(data.sessions, s)
			if raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "usage.json")); err == nil {
				var usage any
				if json.Unmarshal(raw, &usage) == nil {
					grokUsage(usage, meta.Model, data.addTokens)
				}
			}
		}
	}
	return data
}

// contentText joins a message's text, whether one string or text blocks.
func contentText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// grokUsage reads token counts from usage.json: an object of counts with an
// optional "model", an object of such objects keyed by model, or a list.
// Counts without a model belong to the session's current model.
func grokUsage(v any, model string, add func(string, Tokens)) {
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			grokUsage(item, model, add)
		}
	case map[string]any:
		for _, key := range []string{"model", "model_id"} {
			if m, ok := v[key].(string); ok && m != "" {
				model = m
			}
		}
		num := func(keys ...string) int64 {
			for _, k := range keys {
				if n, ok := v[k].(float64); ok && n > 0 {
					return int64(n)
				}
			}
			return 0
		}
		// OpenAI-style counts include cached input in the input count;
		// Anthropic-style cache_read_input_tokens come on top of it.
		cachedInside := num("cached_input_tokens", "cached_prompt_tokens")
		t := Tokens{Input: num("input_tokens", "prompt_tokens") - cachedInside, CacheRead: cachedInside + num("cache_read_input_tokens"),
			CacheWrite: num("cache_creation_input_tokens"), Output: num("output_tokens", "completion_tokens"), Total: num("total_tokens")}
		if t.Input < 0 {
			t.Input = 0
		}
		if t != (Tokens{}) {
			if t.Total == 0 {
				t.Total = t.Input + t.Output + t.CacheRead + t.CacheWrite
			}
			add(model, t)
			return
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if inner, ok := v[k].(map[string]any); ok {
				next := model
				if modelPattern.MatchString(strings.ToLower(k)) && k != "usage" && k != "total" && k != "totals" {
					next = k
				}
				grokUsage(inner, next, add)
			}
		}
	}
}

// cursorStores are the Cursor app's global state databases (macOS, Linux).
var cursorStores = []string{"Library/Application Support/Cursor/User/globalStorage/state.vscdb", ".config/Cursor/User/globalStorage/state.vscdb"}

// collectCursor reads the Cursor app's composer conversations, read-only.
// Each top-level composer is a session; subagent composers are the agent's
// own. A bubble of type 1 is the person's message, type 2 the agent's.
// Local bubbles carry no token counts, so tokens are reported unavailable.
func collectCursor(home string, inYear func(int64) bool) agentData {
	data := agentData{unavailable: []string{"tokens"}}
	for _, store := range cursorStores {
		file := filepath.Join(home, store)
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		u := url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"}
		db, err := sql.Open("sqlite", u.String())
		if err != nil {
			continue
		}
		data.sessions = append(data.sessions, cursorSessions(db, inYear, cursorFolders(filepath.Join(filepath.Dir(filepath.Dir(file)), "workspaceStorage")))...)
		db.Close()
	}
	return data
}

// cursorFolders maps each Cursor workspace ID to its folder, read only from
// the "folder" field of workspaceStorage/<id>/workspace.json. The folder is
// kept in memory to be hashed like other agents' working folders.
func cursorFolders(dir string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), "workspace.json"))
		if err != nil {
			continue
		}
		var w struct {
			Folder string `json:"folder"`
		}
		if json.Unmarshal(raw, &w) != nil || w.Folder == "" {
			continue
		}
		if u, err := url.Parse(w.Folder); err == nil && u.Scheme == "file" && u.Path != "" {
			out[e.Name()] = u.Path
		}
	}
	return out
}

// sessionID is the agent's session ID from its log file: the file name
// without extensions, or the session folder for agents whose file name is
// fixed (Kimi Code's sessions/<id>/agents/main/wire.jsonl, Antigravity's
// brain/<id>/transcript_full.jsonl).
func sessionID(file string) string {
	name := filepath.Base(file)
	if i := strings.Index(name, "."); i > 0 {
		name = name[:i]
	}
	switch name {
	case "wire":
		return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(file))))
	case "transcript_full", "summary":
		return filepath.Base(filepath.Dir(file))
	}
	return name
}

func cursorSessions(db *sql.DB, inYear func(int64) bool, folders map[string]string) []session {
	created := map[string]int64{}
	subagent, aborted := map[string]bool{}, map[string]bool{}
	space := map[string]string{}
	type cursorEvent struct {
		event
		key   string
		words int
	}
	timeline := map[string][]cursorEvent{}
	// last is each conversation's latest bubble: time, then key, so ties
	// resolve the same way every run.
	type lastBubble struct {
		ms              int64
		key             string
		user, toolStill bool
	}
	last := map[string]lastBubble{}
	rows, err := db.Query("SELECT key, value FROM cursorDiskKV WHERE key LIKE 'composerData:%'")
	if err != nil {
		return nil
	}
	for rows.Next() {
		var key string
		var value []byte
		if rows.Scan(&key, &value) != nil {
			continue
		}
		var c struct {
			Created  int64           `json:"createdAt"`
			Subagent json.RawMessage `json:"subagentInfo"`
			Status   string          `json:"status"`
			Space    *struct {
				ID string `json:"id"`
			} `json:"workspaceIdentifier"`
		}
		id := strings.TrimPrefix(key, "composerData:")
		if json.Unmarshal(value, &c) == nil {
			created[id] = c.Created
			subagent[id] = len(c.Subagent) > 0 && string(c.Subagent) != "null"
			aborted[id] = c.Status == "aborted"
			if c.Space != nil {
				if folder := folders[c.Space.ID]; folder != "" {
					space[id] = projectKey("folder", folder)
				} else {
					space[id] = projectKey("cursor-workspace", c.Space.ID)
				}
			}
		}
	}
	rows.Close()
	byComposer := map[string]*session{}
	rows, err = db.Query("SELECT key, value FROM cursorDiskKV WHERE key LIKE 'bubbleId:%'")
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if rows.Scan(&key, &raw) != nil {
			continue
		}
		parts := strings.Split(key, ":")
		if len(parts) != 3 || subagent[parts[1]] {
			continue
		}
		var b struct {
			Type      int    `json:"type"`
			Created   string `json:"createdAt"`
			Text      string `json:"text"`
			ModelInfo *struct {
				ModelName string `json:"modelName"`
			} `json:"modelInfo"`
			Tool *struct {
				Status string `json:"status"`
			} `json:"toolFormerData"`
			Steer bool `json:"isSteer"`
		}
		if json.Unmarshal(raw, &b) != nil || b.Type != 1 && b.Type != 2 {
			continue
		}
		when := timeMS(b.Created)
		if when == 0 && b.Type == 1 {
			when = created[parts[1]] // older messages lack a time; use the conversation's
		}
		if !inYear(when) {
			continue
		}
		s := byComposer[parts[1]]
		if s == nil {
			s = &session{}
			byComposer[parts[1]] = s
		}
		s.times = append(s.times, when)
		if b.Type == 1 && b.ModelInfo != nil && b.ModelInfo.ModelName != "" {
			s.models = append(s.models, modelUse{when, b.ModelInfo.ModelName})
		}
		if b.Tool != nil {
			s.pain.toolCalls++
			switch b.Tool.Status {
			case "error":
				s.pain.toolErrors++
			case "cancelled":
				s.pain.cancelled++
			}
		}
		e := cursorEvent{event{when, 'a', b.Steer}, key, 0}
		switch {
		case b.Type == 1:
			e.kind, e.words = 'u', words(b.Text)
		case b.Tool != nil:
			e.kind = 't'
		}
		timeline[parts[1]] = append(timeline[parts[1]], e)
		if l, ok := last[parts[1]]; !ok || when > l.ms || when == l.ms && key > l.key {
			last[parts[1]] = lastBubble{when, key, b.Type == 1, b.Tool != nil && b.Tool.Status == "loading"}
		}
		if b.Type == 1 {
			s.user++
			s.words += words(b.Text)
		} else if strings.TrimSpace(b.Text) != "" {
			s.replies++
		}
	}
	ids := make([]string, 0, len(byComposer))
	for id := range byComposer {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	sessions := make([]session, 0, len(ids))
	for _, id := range ids {
		s := *byComposer[id]
		s.id = id
		if aborted[id] {
			s.pain.interrupted = 1
		}
		s.pain.unfinished = last[id].user || last[id].toolStill
		s.project = space[id]
		events := timeline[id]
		sort.Slice(events, func(i, j int) bool {
			if events[i].ms != events[j].ms {
				return events[i].ms < events[j].ms
			}
			return events[i].key < events[j].key
		})
		for _, e := range events {
			s.events = append(s.events, e.event)
			if e.kind == 'u' {
				s.userWords = append(s.userWords, e.words)
				s.userTimes = append(s.userTimes, e.ms)
			}
		}
		sessions = append(sessions, s)
	}
	return sessions
}

// transcriptFiles reads logs that transcript.Parse already understands,
// one session a file. These agents' logs carry no token counts fennec reads.
func transcriptFiles(files []string, inYear func(int64) bool) agentData {
	data := agentData{unavailable: []string{"tokens"}}
	for _, file := range files {
		data.sessions = append(data.sessions, transcriptSession(file, inYear, nil))
	}
	return data
}

// collectPi reads Pi's sessions/--<cwd>--/*.jsonl.
func collectPi(home string, inYear func(int64) bool) agentData {
	var files []string
	for _, dir := range runtime.AgentHomes(home, "pi") {
		files = append(files, logFiles(filepath.Join(dir, "sessions"), func(n string) bool { return strings.HasSuffix(n, ".jsonl") })...)
	}
	// Pi keeps each reply's usage on its assistant message, with fresh
	// input, output, cache reads and cache writes apart. Entries count once
	// by ID, since a branched session repeats them.
	data := agentData{}
	seen := map[string]bool{}
	for _, file := range files {
		var uses []modelUse
		var toks []tokenEvent
		toolErrors, folder := 0, ""
		skip := func(line []byte) bool {
			var r struct {
				Type      string `json:"type"`
				ID        string `json:"id"`
				Cwd       string `json:"cwd"`
				Timestamp string `json:"timestamp"`
				Message   struct {
					Role    string `json:"role"`
					Model   string `json:"model"`
					IsError bool   `json:"isError"`
					Usage   *struct {
						Input      int64 `json:"input"`
						Output     int64 `json:"output"`
						CacheRead  int64 `json:"cacheRead"`
						CacheWrite int64 `json:"cacheWrite"`
					} `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &r) != nil {
				return true
			}
			if r.ID != "" {
				if seen[r.ID] {
					return true
				}
				seen[r.ID] = true
			}
			if r.Type == "session" && folder == "" {
				folder = projectKey("folder", r.Cwd)
			}
			if r.Type == "message" && inYear(timeMS(r.Timestamp)) {
				if r.Message.Role == "assistant" && r.Message.Model != "" {
					uses = append(uses, modelUse{timeMS(r.Timestamp), r.Message.Model})
				}
				if r.Message.Role == "toolResult" && r.Message.IsError {
					toolErrors++
				}
			}
			if u := r.Message.Usage; r.Type == "message" && r.Message.Role == "assistant" && u != nil && inYear(timeMS(r.Timestamp)) {
				t := Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
					Total: u.Input + u.Output + u.CacheRead + u.CacheWrite}
				data.addTokens(r.Message.Model, t)
				if t != (Tokens{}) {
					toks = append(toks, tokenEvent{timeMS(r.Timestamp), t})
				}
			}
			return false
		}
		s := transcriptSession(file, inYear, skip)
		s.models, s.pain.toolErrors, s.project, s.tokens = uses, toolErrors, folder, toks
		data.sessions = append(data.sessions, s)
	}
	return data
}

// collectKimi reads Kimi Code's sessions/*/session_*/agents/main/wire.jsonl;
// subagents' journals sit under other agents/ folders and are skipped.
func collectKimi(home string, inYear func(int64) bool) agentData {
	var files []string
	for _, dir := range runtime.AgentHomes(home, "kimi") {
		for _, file := range logFiles(filepath.Join(dir, "sessions"), func(n string) bool { return n == "wire.jsonl" }) {
			if strings.HasSuffix(filepath.ToSlash(file), "/agents/main/wire.jsonl") {
				files = append(files, file)
			}
		}
	}
	return transcriptFiles(files, inYear)
}

// collectAgy reads Antigravity CLI's
// brain/<id>/.system_generated/logs/transcript_full.jsonl.
func collectAgy(home string, inYear func(int64) bool) agentData {
	files := logFiles(filepath.Join(agylog.Dir(home), "brain"), func(n string) bool { return n == "transcript_full.jsonl" })
	return transcriptFiles(files, inYear)
}
