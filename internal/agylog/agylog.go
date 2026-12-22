// Package agylog finds Antigravity CLI's (agy's) session log for a folder.
//
// agy keeps each conversation's steps in
// <home>/.gemini/antigravity-cli/brain/<id>/.system_generated/logs/transcript_full.jsonl
// and lists its conversations in conversation_summaries.db beside brain/,
// one row each with workspace_uris (a JSON list of file:// URIs, the folder
// it was started in) and last_modified_time.
// A conversation is listed once its first message is in.
package agylog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var conversationID = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// Dir is agy's data folder under home.
func Dir(home string) string { return filepath.Join(home, ".gemini", "antigravity-cli") }

// Transcript returns the log of the newest conversation agy started in cwd,
// or "" when it has none yet.
func Transcript(home, cwd string) (string, error) {
	best, _, err := Newest(home, cwd)
	if err != nil || best == "" {
		return "", err
	}
	path := filepath.Join(Dir(home), "brain", best, ".system_generated", "logs", "transcript_full.jsonl")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	return path, nil
}

// Title returns the title agy gave the newest conversation it started in
// cwd ("General Greeting"), or "" before it has named one. agy never sets
// a terminal title, so this is the only name its sessions have (FEN-72).
func Title(home, cwd string) (string, error) {
	_, title, err := Newest(home, cwd)
	return title, err
}

// Newest returns the newest top-level conversation ID and title for cwd.
// Only the original session's directory identifies a conversation. Never
// infer it from user messages or resume a child agent's conversation.
func Newest(home, cwd string) (string, string, error) {
	return findConversation(home, cwd, "", false)
}

// ErrAmbiguous means that the directory alone cannot identify a session.
var ErrAmbiguous = errors.New("multiple conversations in this directory")

// Selected resolves an explicit --conversation or the only top-level
// conversation in cwd. A resumed conversation must still belong to cwd.
func Selected(home, cwd, requested string) (string, error) {
	id, _, err := findConversation(home, cwd, requested, true)
	return id, err
}

func findConversation(home, cwd, requested string, unique bool) (string, string, error) {
	if !filepath.IsAbs(cwd) {
		return "", "", nil
	}
	cwd = filepath.Clean(cwd)
	index := filepath.Join(Dir(home), "conversation_summaries.db")
	if _, err := os.Stat(index); err != nil {
		return "", "", nil
	}
	db, err := openIndex(home)
	if err != nil {
		return "", "", err
	}
	defer db.Close()
	rows, hasParent, err := querySummaries(db)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	best, bestTitle, bestTime := "", "", time.Time{}
	for rows.Next() {
		var id string
		var title, uris, parent sql.NullString
		var last any
		var scanErr error
		if hasParent {
			scanErr = rows.Scan(&id, &title, &uris, &last, &parent)
		} else {
			scanErr = rows.Scan(&id, &title, &uris, &last)
		}
		if scanErr != nil || !conversationID.MatchString(id) || (requested != "" && requested != id) {
			continue
		}
		var list []string
		_ = json.Unmarshal([]byte(uris.String), &list)
		matches := false
		for _, raw := range list {
			if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "file" && (parsed.Host == "" || parsed.Host == "localhost") && filepath.Clean(parsed.Path) == cwd {
				matches = true
				break
			}
		}
		if !matches || strings.TrimSpace(parent.String) != "" {
			continue
		}
		if unique && best != "" && best != id {
			return "", "", ErrAmbiguous
		}
		when := modified(last)
		if best == "" || when.After(bestTime) {
			best, bestTitle, bestTime = id, title.String, when
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	return best, strings.TrimSpace(bestTitle), nil
}

func querySummaries(db *sql.DB) (*sql.Rows, bool, error) {
	rows, err := db.Query("SELECT conversation_id, title, workspace_uris, last_modified_time, parent_conversation_id FROM conversation_summaries")
	if err == nil {
		return rows, true, nil
	}
	rows, err = db.Query("SELECT conversation_id, title, workspace_uris, last_modified_time FROM conversation_summaries")
	return rows, false, err
}

func openIndex(home string) (*sql.DB, error) {
	index := url.URL{Scheme: "file", Path: filepath.Join(Dir(home), "conversation_summaries.db")}
	query := index.Query()
	query.Set("mode", "ro")
	query.Set("_pragma", "busy_timeout(2000)")
	index.RawQuery = query.Encode()
	return sql.Open("sqlite", index.String())
}

// modified reads last_modified_time as the driver gives it: a time, or the
// text agy writes ("2026-10-25 09:48:56.074501+00:00").
func modified(v any) time.Time {
	switch v := v.(type) {
	case time.Time:
		return v
	case []byte:
		return modified(string(v))
	case string:
		for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05.999999999"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}
