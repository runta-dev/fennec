package wrapped

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fennec/internal/runtime"
)

// grokHomeDir is $GROK_HOME, which overrides ~/.grok when set.
var grokHomeDir = func() string { return os.Getenv("GROK_HOME") }

// grokBotBusyTimeoutMS is the read-only SQLite busy timeout for Grok Bot
// session databases; tests may lower it to verify locked-database skipping.
var grokBotBusyTimeoutMS = 2000

// grokBotHomes returns the Grok homes that may contain agent-host-daemon
// sessions: Fennec's known Grok homes plus $GROK_HOME when set.
func grokBotHomes(home string) []string {
	homes := runtime.AgentHomes(home, "grok")
	if dir := strings.TrimSpace(grokHomeDir()); dir != "" {
		clean := filepath.Clean(dir)
		if !slices.Contains(homes, clean) {
			if info, err := os.Stat(clean); err == nil && info.IsDir() {
				homes = append(homes, clean)
			}
		}
	}
	return homes
}

// collectGrokBot reads the Grok Bot desktop app's sessions under
// <grok-home>/agent-host-daemon/sessions/<uuid>/ (meta.json + session.sqlite).
// Sessions marked isArchived are skipped. Local records carry no token counts
// and no per-message timestamps, so tokens are unavailable and active days
// come from createdAtMs and updatedAtMs.
func collectGrokBot(home string, inYear func(int64) bool) agentData {
	data := agentData{unavailable: []string{"tokens"}}
	seenSession := map[string]bool{}
	for _, dir := range grokBotHomes(home) {
		sessionsDir := filepath.Join(dir, "agent-host-daemon", "sessions")
		entries, err := os.ReadDir(sessionsDir)
		if err != nil {
			noteUnreadable(err)
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			sessionDir := filepath.Join(sessionsDir, entry.Name())
			rawMeta, err := os.ReadFile(filepath.Join(sessionDir, "meta.json"))
			if err != nil {
				noteUnreadable(err)
				continue
			}
			var meta struct {
				SessionID      string   `json:"sessionId"`
				CreatedAtMs    int64    `json:"createdAtMs"`
				UpdatedAtMs    int64    `json:"updatedAtMs"`
				IsArchived     bool     `json:"isArchived"`
				WorkspacePaths []string `json:"workspacePaths"`
			}
			if json.Unmarshal(rawMeta, &meta) != nil || meta.IsArchived {
				continue
			}
			isAskWorkspace := false
			for _, p := range meta.WorkspacePaths {
				if isAskPath(p) {
					isAskWorkspace = true
					break
				}
			}
			if isAskWorkspace {
				continue
			}
			id := meta.SessionID
			if id == "" {
				id = entry.Name()
			}
			if seenSession[id] {
				continue
			}
			var times []int64
			if inYear(meta.CreatedAtMs) {
				times = append(times, meta.CreatedAtMs)
			}
			if meta.UpdatedAtMs > 0 && meta.UpdatedAtMs != meta.CreatedAtMs && inYear(meta.UpdatedAtMs) {
				times = append(times, meta.UpdatedAtMs)
			}
			if len(times) == 0 {
				continue
			}
			slices.Sort(times)

			dbPath := filepath.Join(sessionDir, "session.sqlite")
			info, err := os.Stat(dbPath)
			if err != nil {
				noteUnreadable(err)
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			s, ok := readGrokBotSession(dbPath, times, meta.WorkspacePaths)
			if !ok {
				continue
			}
			seenSession[id] = true
			data.sessions = append(data.sessions, s)
		}
	}
	return data
}

func sqliteHeaderIsWAL(dbPath string) bool {
	f, err := os.Open(dbPath)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [20]byte
	if _, err := f.Read(hdr[:]); err != nil {
		return false
	}
	return bytes.Equal(hdr[:16], []byte("SQLite format 3\x00")) && (hdr[18] == 2 || hdr[19] == 2)
}

func openGrokBotDB(dbPath string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	// When a cleanly closed WAL-mode database has no -wal or -shm sidecars on
	// disk, open with immutable=1 so SQLite does not create -shm next to it.
	_, walErr := os.Stat(dbPath + "-wal")
	_, shmErr := os.Stat(dbPath + "-shm")
	if os.IsNotExist(walErr) && os.IsNotExist(shmErr) && sqliteHeaderIsWAL(dbPath) {
		q.Set("immutable", "1")
	} else {
		q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", grokBotBusyTimeoutMS))
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func readGrokBotSession(dbPath string, times []int64, workspacePaths []string) (session, bool) {
	db, err := openGrokBotDB(dbPath)
	if err != nil {
		return session{}, false
	}
	defer db.Close()

	// Discover which KV tables exist; this also rejects corrupt or locked DBs.
	tableRows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('cursorDiskKV', 'ItemTable') ORDER BY name")
	if err != nil {
		return session{}, false
	}
	var tables []string
	for tableRows.Next() {
		var name string
		if err := tableRows.Scan(&name); err != nil {
			tableRows.Close()
			return session{}, false
		}
		tables = append(tables, name)
	}
	if err := tableRows.Err(); err != nil {
		tableRows.Close()
		return session{}, false
	}
	tableRows.Close()

	s := session{times: times}
	for _, p := range workspacePaths {
		if strings.TrimSpace(p) != "" {
			s.project = projectKey("folder", p)
			break
		}
	}

	seenKey := map[string]bool{}
	seenMsgID := map[string]bool{}
	seenModel := map[string]bool{}
	sawUser := false
	for _, table := range tables {
		query := "SELECT key, value FROM " + table + " WHERE key LIKE 'agentKv%' ORDER BY key"
		rows, err := db.Query(query)
		if err != nil {
			return session{}, false
		}
		for rows.Next() {
			var key string
			var raw []byte
			if err := rows.Scan(&key, &raw); err != nil {
				continue
			}
			if seenKey[key] {
				continue
			}
			seenKey[key] = true

			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) == 0 || trimmed[0] != '{' {
				continue
			}
			var msg struct {
				ID              string          `json:"id"`
				Role            string          `json:"role"`
				Content         json.RawMessage `json:"content"`
				ProviderOptions json.RawMessage `json:"providerOptions"`
			}
			if json.Unmarshal(trimmed, &msg) != nil {
				continue
			}
			if model := extractGrokBotModel(msg.ProviderOptions); model != "" && !seenModel[model] {
				seenModel[model] = true
				s.models = append(s.models, modelUse{times[0], model})
			}
			if msg.ID != "" {
				if seenMsgID[msg.ID] {
					continue
				}
				seenMsgID[msg.ID] = true
			}
			switch msg.Role {
			case "user":
				text := contentText(msg.Content)
				if !sawUser {
					sawUser = true
					if isAskPrompt(text) {
						rows.Close()
						return session{}, false
					}
				}
				w := words(text)
				s.user++
				s.words += w
				s.userWords = append(s.userWords, w)
				s.userUnits = append(s.userUnits, Units(text))
				s.addTypedText(text)
			case "assistant":
				s.replies++
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return session{}, false
		}
		rows.Close()
	}
	return s, true
}

// extractGrokBotModel reads providerOptions.cursor.systemPromptFingerprint.model
// when reliably present; otherwise it returns "".
func extractGrokBotModel(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var opts struct {
		Cursor *struct {
			SystemPromptFingerprint *struct {
				Model string `json:"model"`
			} `json:"systemPromptFingerprint"`
		} `json:"cursor"`
	}
	if json.Unmarshal(trimmed, &opts) != nil || opts.Cursor == nil || opts.Cursor.SystemPromptFingerprint == nil {
		return ""
	}
	return strings.TrimSpace(opts.Cursor.SystemPromptFingerprint.Model)
}
