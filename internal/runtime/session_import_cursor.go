package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// CursorStoreMeta is the decoded JSON stored under key '0' in a Cursor CLI
// store.db meta table.
type CursorStoreMeta struct {
	AgentID          string          `json:"agentId"`
	LatestRootBlobID string          `json:"latestRootBlobId"`
	CreatedAt        json.RawMessage `json:"createdAt"`
	Name             string          `json:"name"`
	Mode             string          `json:"mode"`
	LastUsedModel    string          `json:"lastUsedModel"`
	SubagentInfo     json.RawMessage `json:"subagentInfo"`
	Usage            json.RawMessage `json:"usage"`
}

// IsSubagent reports whether the conversation belongs to a subagent.
func (m CursorStoreMeta) IsSubagent() bool {
	return len(m.SubagentInfo) > 0 && string(m.SubagentInfo) != "null"
}

// CreatedAtMS parses CreatedAt as Unix milliseconds, accepting either a
// numeric millisecond timestamp or an RFC3339 string.
func (m CursorStoreMeta) CreatedAtMS() int64 {
	return ParseCursorTimestampMS(m.CreatedAt)
}

// ParseCursorTimestampMS parses a Cursor JSON timestamp field (numeric Unix
// milliseconds or an RFC3339 string) into Unix milliseconds.
func ParseCursorTimestampMS(raw json.RawMessage) int64 {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0
	}
	var ms int64
	if json.Unmarshal(raw, &ms) == nil && ms > 0 {
		return ms
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && f > 0 {
		return int64(f)
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// CursorSidecarMeta is the optional meta.json written beside a Cursor CLI
// store.db.
type CursorSidecarMeta struct {
	Subagent        bool  `json:"isSubagent"`
	HasConversation *bool `json:"hasConversation"`
	UpdatedAtMs     int64 `json:"updatedAtMs"`
}

// ReadCursorSidecarMeta reads the optional meta.json beside store.db in dir.
func ReadCursorSidecarMeta(dir string) (CursorSidecarMeta, bool) {
	data, err := readSessionFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return CursorSidecarMeta{}, false
	}
	var meta CursorSidecarMeta
	if json.Unmarshal(data, &meta) != nil {
		return CursorSidecarMeta{}, false
	}
	return meta, true
}

// CursorBlob is one reachable blob from a Cursor CLI store.db.
type CursorBlob struct {
	ID   [32]byte
	Data []byte
}

// CursorStore holds the metadata and reachable blobs of a Cursor CLI store.db.
type CursorStore struct {
	Meta  CursorStoreMeta
	Blobs []CursorBlob
}

// OpenCursorDB opens a Cursor SQLite database with a busy timeout and optional
// read-only mode.
func OpenCursorDB(file string, readonly bool) (*sql.DB, error) {
	return openCursorDBWithTimeout(file, readonly, 5000)
}

func openCursorDBWithTimeout(file string, readonly bool, busyTimeoutMS int) (*sql.DB, error) {
	if busyTimeoutMS < 1 {
		busyTimeoutMS = 1
	}
	u := url.URL{Scheme: "file", Path: file}
	q := u.Query()
	q.Set("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	if readonly {
		q.Set("mode", "ro")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

func openCursorDB(file string, readonly bool) (*sql.DB, error) {
	return OpenCursorDB(file, readonly)
}

// ReadCursorMetadata reads and validates key '0' from a Cursor CLI store.db
// meta table. When expectedID is non-empty, agentId must match it.
func ReadCursorMetadata(ctx context.Context, db *sql.DB, expectedID string) ([]byte, CursorStoreMeta, error) {
	var raw string
	if err := db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = '0'").Scan(&raw); err != nil {
		return nil, CursorStoreMeta{}, fmt.Errorf("cannot read Cursor conversation metadata: %w", err)
	}
	data, err := hex.DecodeString(raw)
	if err != nil {
		return nil, CursorStoreMeta{}, fmt.Errorf("invalid Cursor conversation metadata")
	}
	var meta CursorStoreMeta
	if json.Unmarshal(data, &meta) != nil || meta.AgentID == "" || (expectedID != "" && meta.AgentID != expectedID) {
		return nil, CursorStoreMeta{}, fmt.Errorf("Cursor conversation ID does not match its database")
	}
	return data, meta, nil
}

func cursorMetadata(ctx context.Context, db *sql.DB, id string) ([]byte, error) {
	data, _, err := ReadCursorMetadata(ctx, db, id)
	return data, err
}

// ReadCursorStore opens a Cursor CLI store.db read-only and returns its
// metadata together with the blobs reachable from latestRootBlobId in
// deterministic traversal order.
func ReadCursorStore(ctx context.Context, file, expectedID string) (*CursorStore, error) {
	busyMS := 5000
	if deadline, ok := ctx.Deadline(); ok {
		remaining := int(time.Until(deadline).Milliseconds())
		if remaining < busyMS {
			busyMS = max(1, remaining)
		}
	}
	db, err := openCursorDBWithTimeout(file, true, busyMS)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, "PRAGMA query_only = 1"); err != nil {
		return nil, err
	}
	_, meta, err := ReadCursorMetadata(ctx, db, expectedID)
	if err != nil {
		return nil, err
	}
	store := &CursorStore{Meta: meta}
	if meta.IsSubagent() || len(meta.LatestRootBlobID) != 64 {
		return store, nil
	}
	rootBytes, err := hex.DecodeString(meta.LatestRootBlobID)
	if err != nil || len(rootBytes) != 32 {
		return store, nil
	}
	known := map[[32]byte]bool{}
	rows, err := db.QueryContext(ctx, "SELECT id FROM blobs")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			break
		}
		if len(key) == 64 {
			if raw, e := hex.DecodeString(key); e == nil && len(raw) == 32 {
				known[[32]byte(raw)] = true
			}
		}
	}
	scanErr := rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if scanErr != nil {
		return nil, scanErr
	}
	rootKey := [32]byte(rootBytes)
	if !known[rootKey] {
		return store, nil
	}
	seen := map[[32]byte]bool{}
	var walk func(key [32]byte) error
	walk = func(key [32]byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !known[key] || seen[key] {
			return nil
		}
		seen[key] = true
		var data []byte
		if err := db.QueryRowContext(ctx, "SELECT data FROM blobs WHERE id = ?", hex.EncodeToString(key[:])).Scan(&data); err != nil {
			return err
		}
		store.Blobs = append(store.Blobs, CursorBlob{ID: key, Data: data})
		var refs [][32]byte
		refSeen := map[[32]byte]bool{}
		addRef := func(ref [32]byte) {
			if known[ref] && !seen[ref] && !refSeen[ref] {
				refSeen[ref] = true
				refs = append(refs, ref)
			}
		}
		trimmed := bytes.TrimSpace(data)
		if (bytes.HasPrefix(trimmed, []byte("{")) || bytes.HasPrefix(trimmed, []byte("["))) && json.Valid(trimmed) {
			scanCursorTextBlobRefs(data, addRef)
		} else if !scanCursorProtobufRefs(data, addRef, 0) && len(data) <= 64*1024 {
			scanCursorRawBlobRefs(data, addRef)
			scanCursorTextBlobRefs(data, addRef)
		}
		for _, ref := range refs {
			if err := walk(ref); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(rootKey); err != nil {
		return nil, err
	}
	return store, nil
}

func scanCursorRawBlobRefs(data []byte, add func([32]byte)) {
	for i := 0; i+32 <= len(data); i++ {
		add([32]byte(data[i : i+32]))
	}
}

func scanCursorTextBlobRefs(data []byte, add func([32]byte)) {
	// Text references occur in JSON, so scan string tokens as well as binary
	// IDs. Non-JSON protobuf strings still expose embedded quoted tokens.
	for _, token := range strings.Split(string(data), "\"") {
		if len(token) == 64 {
			if raw, e := hex.DecodeString(token); e == nil && len(raw) == 32 {
				add([32]byte(raw))
			}
		}
		if len(token) == 44 {
			if raw, e := base64.StdEncoding.DecodeString(token); e == nil && len(raw) == 32 {
				add([32]byte(raw))
			}
		}
	}
}

// scanCursorProtobufRefs walks length-delimited fields in a protobuf wire
// payload, passing every 32-byte field to add and recursing into nested
// submessages. Returns false when data is not valid protobuf wire format.
func scanCursorProtobufRefs(data []byte, add func([32]byte), depth int) bool {
	if len(data) == 0 || depth > 8 {
		return false
	}
	i := 0
	for i < len(data) {
		tag, n := binary.Uvarint(data[i:])
		if n <= 0 {
			return false
		}
		i += n
		fieldNum := tag >> 3
		wireType := tag & 0x7
		if fieldNum == 0 {
			return false
		}
		switch wireType {
		case 0:
			_, n := binary.Uvarint(data[i:])
			if n <= 0 {
				return false
			}
			i += n
		case 1:
			if i+8 > len(data) {
				return false
			}
			i += 8
		case 2:
			length, n := binary.Uvarint(data[i:])
			if n <= 0 || length > uint64(len(data)-i-n) {
				return false
			}
			i += n
			val := data[i : i+int(length)]
			i += int(length)
			if len(val) == 32 {
				add([32]byte(val))
			} else if len(val) > 32 {
				scanCursorProtobufRefs(val, add, depth+1)
			}
		case 5:
			if i+4 > len(data) {
				return false
			}
			i += 4
		default:
			return false
		}
	}
	return true
}

// VACUUM INTO reads a consistent SQLite snapshot, including committed WAL
// pages, without modifying the user's database. Never copy a live DB and its
// WAL independently: their page generations can disagree.
func snapshotCursorSession(file, id string) ([]byte, error) {
	for _, name := range []string{file, file + "-wal"} {
		info, err := os.Lstat(name)
		if os.IsNotExist(err) && name != file {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > sessionImportLimit {
			return nil, fmt.Errorf("invalid or oversized Cursor conversation database")
		}
	}
	db, err := openCursorDB(file, true)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "fennec-cursor-session-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	snapshot := filepath.Join(dir, "store.db")
	if _, err = db.ExecContext(ctx, "VACUUM INTO ?", snapshot); err != nil {
		return nil, fmt.Errorf("cannot snapshot Cursor conversation: %w", err)
	}
	if err = os.Chmod(snapshot, 0600); err != nil {
		return nil, err
	}
	if err = validateCursorSnapshot(snapshot, id); err != nil {
		return nil, err
	}
	compact, err := openCursorDB(snapshot, false)
	if err != nil {
		return nil, err
	}
	err = pruneCursorBlobs(ctx, compact, id)
	compact.Close()
	if err != nil {
		return nil, err
	}
	return readSessionFile(snapshot)
}

func validateCursorSnapshot(file, id string) error {
	db, err := openCursorDB(file, true)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err = cursorMetadata(ctx, db, id); err != nil {
		return err
	}
	var check string
	if err = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		return fmt.Errorf("invalid Cursor conversation database")
	}
	return nil
}

// Cursor's v1 SQLite store holds immutable SHA-256-addressed protobuf/string
// blobs. The latest root and all metadata are graph roots. Search every byte
// for native 32-byte references (including nested protobufs), and every JSON
// string for hex/base64 references. False positives retain extra data. This
// keeps summary archives, retained turns, images, tools and subagent state;
// only unreachable old checkpoints are removed. Unknown schemas or mutable
// IDs travel whole. The source database is never garbage-collected.
func pruneCursorBlobs(ctx context.Context, db *sql.DB, id string) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 1 {
		return nil
	}
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return err
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		tables[name] = true
	}
	rows.Close()
	if err != nil {
		return err
	}
	if len(tables) != 2 || !tables["meta"] || !tables["blobs"] {
		return nil
	}
	_, meta, err := ReadCursorMetadata(ctx, db, id)
	if err != nil {
		return err
	}
	if len(meta.LatestRootBlobID) != 64 {
		return nil
	}
	root, err := hex.DecodeString(meta.LatestRootBlobID)
	if err != nil {
		return nil
	}
	blobs := map[[32]byte][]byte{}
	rows, err = db.QueryContext(ctx, "SELECT id,data FROM blobs")
	if err != nil {
		return err
	}
	total := 0
	known := true
	for rows.Next() {
		var key string
		var data []byte
		if err = rows.Scan(&key, &data); err != nil {
			break
		}
		total += len(data)
		if total > sessionImportLimit {
			err = fmt.Errorf("Cursor conversation is too large to move to the cloud computer")
			break
		}
		raw, e := hex.DecodeString(key)
		sum := sha256.Sum256(data)
		if e != nil || len(raw) != 32 || key != hex.EncodeToString(sum[:]) {
			known = false
			break
		}
		blobs[[32]byte(raw)] = data
	}
	scanErr := rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if scanErr != nil {
		return scanErr
	}
	if !known {
		return nil
	}
	rootKey := [32]byte(root)
	if _, ok := blobs[rootKey]; !ok {
		return nil
	}
	seen := map[[32]byte]bool{}
	queue := [][32]byte{}
	add := func(key [32]byte) {
		if _, ok := blobs[key]; ok && !seen[key] {
			seen[key] = true
			queue = append(queue, key)
		}
	}
	visit := func(data []byte) {
		scanCursorRawBlobRefs(data, add)
		scanCursorTextBlobRefs(data, add)
	}
	add(rootKey)
	rows, err = db.QueryContext(ctx, "SELECT value FROM meta")
	if err != nil {
		return err
	}
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			break
		}
		visit([]byte(value))
		if raw, e := hex.DecodeString(value); e == nil {
			visit(raw)
		}
	}
	scanErr = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if scanErr != nil {
		return scanErr
	}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		visit(blobs[key])
		if err = ctx.Err(); err != nil {
			return err
		}
	}
	if len(seen) == len(blobs) {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key := range blobs {
		if !seen[key] {
			if _, err = tx.ExecContext(ctx, "DELETE FROM blobs WHERE id = ?", hex.EncodeToString(key[:])); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM")
	return err
}
