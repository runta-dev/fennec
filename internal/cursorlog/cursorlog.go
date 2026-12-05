// Package cursorlog gives Cursor CLI sessions a log the phone can read.
//
// The other agents append their conversation to a JSON-lines file that
// package chatlog reads from a byte offset. Cursor CLI keeps each chat in a
// SQLite database instead: <config>/chats/<md5 of the folder>/<chat id>/store.db,
// whose messages are JSON blobs reachable, in order, from the root blob that
// meta names (internal/runtime ReadCursorStore). config is
// $CURSOR_CONFIG_DIR, or ~/.cursor.
//
// So this package exports a chat's user and assistant messages to
// ~/.local/fennec/cursor-transcripts/<chat id>.<generation>.jsonl, one
// {"type":"cursor.message","blob":…,"message":{…}} line each, and keeps it
// up to date by appending what the chat added since. A chat whose messages no
// longer begin with what was exported (Cursor rewrote one) is exported again
// to the next generation's file, and the old one is removed: readers then
// find the new file and start over, as they do when an agent moves to a new
// log.
package cursorlog

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fennec/internal/runtime"
)

var (
	chatID     = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	exportName = regexp.MustCompile(`^([A-Za-z0-9-]{8,64})\.([0-9]{1,9})\.jsonl$`)
)

// storeTimeout bounds one read of a chat's database (Cursor may hold a lock).
const storeTimeout = 5 * time.Second

// Dir is where exports are kept under home.
func Dir(home string) string { return filepath.Join(home, ".local", "fennec", "cursor-transcripts") }

// IsExport reports whether path names an export of this package (any home).
func IsExport(path string) bool {
	dir, name := filepath.Split(path)
	return filepath.IsAbs(path) && !strings.Contains(path, "..") &&
		strings.HasSuffix(dir, "/.local/fennec/cursor-transcripts/") && exportName.MatchString(name)
}

// Transcript exports the newest chat Cursor CLI keeps for cwd under
// configDir and returns the export's path, or "" while it has none.
func Transcript(home, configDir, cwd string) (string, error) {
	store := Newest(configDir, cwd)
	if store == "" {
		return "", nil
	}
	return export(home, store)
}

// Refresh brings the export at path up to date with its chat. When the chat
// was exported again to a new file, path no longer exists afterwards.
func Refresh(home, path string) error {
	if filepath.Dir(path) != Dir(home) {
		return errors.New("not a Cursor transcript")
	}
	match := exportName.FindStringSubmatch(filepath.Base(path))
	if match == nil {
		return errors.New("not a Cursor transcript")
	}
	st, ok := loadState(home, match[1])
	if !ok {
		return nil
	}
	_, err := export(home, st.Store)
	return err
}

// Newest is the store.db of the most recently written chat Cursor CLI
// started in cwd, leaving out subagents' chats; "" when there is none.
func Newest(configDir, cwd string) string {
	if !filepath.IsAbs(configDir) || !filepath.IsAbs(cwd) {
		return ""
	}
	sum := md5.Sum([]byte(filepath.Clean(cwd)))
	bucket := filepath.Join(configDir, "chats", hex.EncodeToString(sum[:]))
	chats, err := os.ReadDir(bucket)
	if err != nil {
		return ""
	}
	best, bestTime := "", time.Time{}
	for _, chat := range chats {
		if !chat.IsDir() || !chatID.MatchString(chat.Name()) {
			continue
		}
		dir := filepath.Join(bucket, chat.Name())
		if meta, ok := runtime.ReadCursorSidecarMeta(dir); ok && meta.Subagent {
			continue
		}
		store := filepath.Join(dir, "store.db")
		info, err := os.Lstat(store)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		written := info.ModTime()
		if wal, err := os.Lstat(store + "-wal"); err == nil && wal.ModTime().After(written) {
			written = wal.ModTime()
		}
		if best == "" || written.After(bestTime) {
			best, bestTime = store, written
		}
	}
	return best
}

// state is what was exported from one chat.
type state struct {
	Store string `json:"store"`
	Gen   int    `json:"gen"`
	// Blobs are the exported messages' blob IDs, in order.
	Blobs []string `json:"blobs"`
	// Seen is the database's size and time when it was last read: unchanged,
	// there is nothing to read again.
	Seen string `json:"seen"`
}

func statePath(home, id string) string { return filepath.Join(Dir(home), id+".json") }

func exportPath(home, id string, gen int) string {
	return filepath.Join(Dir(home), id+"."+strconv.Itoa(gen)+".jsonl")
}

func loadState(home, id string) (state, bool) {
	var st state
	data, err := os.ReadFile(statePath(home, id))
	if err != nil || json.Unmarshal(data, &st) != nil || st.Store == "" {
		return state{}, false
	}
	return st, true
}

// seen fingerprints the database and its write-ahead log.
func seen(store string) string {
	var parts []string
	for _, file := range []string{store, store + "-wal"} {
		if info, err := os.Stat(file); err == nil {
			parts = append(parts, strconv.FormatInt(info.Size(), 10)+"@"+strconv.FormatInt(info.ModTime().UnixNano(), 10))
		}
	}
	return strings.Join(parts, " ")
}

// line is one exported message.
type line struct {
	blob  string
	data  []byte
	timed bool // the message says when it was written
}

// messages reads the chat's user and assistant messages in order.
func messages(store string) ([]line, error) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	chat, err := runtime.ReadCursorStore(ctx, store, filepath.Base(filepath.Dir(store)))
	if err != nil {
		return nil, err
	}
	if chat.Meta.IsSubagent() {
		return nil, nil
	}
	var out []line
	ids := map[string]bool{}
	for _, blob := range chat.Blobs {
		trimmed := bytes.TrimSpace(blob.Data)
		if !bytes.HasPrefix(trimmed, []byte("{")) {
			continue
		}
		var msg struct {
			ID        string          `json:"id"`
			Role      string          `json:"role"`
			Timestamp json.RawMessage `json:"timestamp"`
			CreatedAt json.RawMessage `json:"createdAt"`
		}
		if json.Unmarshal(trimmed, &msg) != nil || (msg.Role != "user" && msg.Role != "assistant") {
			continue // system prompts, tool results and the root's own records
		}
		if msg.ID != "" {
			if ids[msg.ID] {
				continue
			}
			ids[msg.ID] = true
		}
		record := map[string]any{"type": "cursor.message", "blob": hex.EncodeToString(blob.ID[:]), "message": json.RawMessage(trimmed)}
		when := runtime.ParseCursorTimestampMS(msg.Timestamp)
		if when == 0 {
			when = runtime.ParseCursorTimestampMS(msg.CreatedAt)
		}
		if when > 0 {
			record["timestamp"] = time.UnixMilli(when).UTC().Format(time.RFC3339Nano)
		}
		data, err := json.Marshal(record)
		if err != nil {
			continue
		}
		out = append(out, line{hex.EncodeToString(blob.ID[:]), data, when > 0})
	}
	return out, nil
}

// export updates the export of the chat at store and returns its path.
func export(home, store string) (string, error) {
	id := filepath.Base(filepath.Dir(store))
	if !chatID.MatchString(id) || filepath.Base(store) != "store.db" {
		return "", errors.New("not a Cursor chat")
	}
	if err := os.MkdirAll(Dir(home), 0o700); err != nil {
		return "", err
	}
	// The phone's reads and the board's patrol may export the same chat at once.
	lock, err := os.OpenFile(filepath.Join(Dir(home), id+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	old, had := loadState(home, id)
	if had && old.Store != store {
		had = false
	}
	current := exportPath(home, id, old.Gen)
	fingerprint := seen(store)
	if had && fingerprint != "" && fingerprint == old.Seen {
		if _, err := os.Stat(current); err == nil {
			return current, nil
		}
	}
	lines, err := messages(store)
	if err != nil {
		if had {
			return current, nil // keep what was exported; Cursor may be writing
		}
		return "", err
	}
	next := state{Store: store, Gen: old.Gen, Seen: fingerprint}
	for _, l := range lines {
		next.Blobs = append(next.Blobs, l.blob)
	}
	_, statErr := os.Stat(current)
	if had && statErr == nil && prefix(old.Blobs, next.Blobs) {
		// Only new messages: append them. Ones without a time of their own
		// are stamped now, when they were first seen.
		var add bytes.Buffer
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, l := range lines[len(old.Blobs):] {
			data := l.data
			if !l.timed {
				data = append([]byte(`{"timestamp":"`+now+`",`), data[1:]...)
			}
			add.Write(data)
			add.WriteByte('\n')
		}
		if add.Len() > 0 {
			f, err := os.OpenFile(current, os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				return "", err
			}
			_, err = f.Write(add.Bytes())
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return "", err
			}
		}
	} else {
		if had {
			next.Gen = old.Gen + 1
		}
		var all bytes.Buffer
		for _, l := range lines {
			all.Write(l.data)
			all.WriteByte('\n')
		}
		if err := writeAtomic(exportPath(home, id, next.Gen), all.Bytes()); err != nil {
			return "", err
		}
		if had && next.Gen != old.Gen {
			os.Remove(current)
		}
	}
	data, err := json.Marshal(next)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(statePath(home, id), data); err != nil {
		return "", err
	}
	return exportPath(home, id, next.Gen), nil
}

func prefix(old, next []string) bool {
	if len(old) > len(next) {
		return false
	}
	for i := range old {
		if old[i] != next[i] {
			return false
		}
	}
	return true
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}
