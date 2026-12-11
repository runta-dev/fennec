// Package audit persists a 7-day rolling, redacted local command and connector
// security audit log under ~/.local/share/fennec/audit/YYYY-MM-DD.jsonl.
package audit

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	RetentionDays      = 7
	MaxDailyBytes      = 32 << 20 // 32 MiB per daily shard cap
	DefaultPageSize    = 100
	MaxPageSize        = 500
	MaxGroupTimestamps = 50
)

// Entry represents one audited edge action executed or blocked on this Mac.
type Entry struct {
	ID             string `json:"id"`
	TimestampMS    int64  `json:"timestamp_ms"`
	Kind           string `json:"kind"`    // "exec" | "sftp" | "tcp_forward" | "hook"
	Command        string `json:"command"` // redacted command or target summary
	Workdir        string `json:"workdir,omitempty"`
	SandboxMode    string `json:"sandbox_mode"` // "read-only" | "workspace" | "full"
	NetworkAllowed bool   `json:"network_allowed"`
	Decision       string `json:"decision"` // "auto_sandbox" | "user_approved" | "user_denied" | "sandbox_blocked"
	Blocked        bool   `json:"blocked"`
	ExitCode       int    `json:"exit_code"`
	DurationMS     int64  `json:"duration_ms"`
	Detail         string `json:"detail,omitempty"` // sanitized stderr snippet or block reason
	// Reason is the agent's justification for an escalation request.
	Reason string `json:"reason,omitempty"`
	// Grant is an opaque device+command key the user can allow after an
	// auto-review refusal; GrantKeys carries the exact key plus normalized
	// action-segment keys so equivalent retries are also allowed. Allowed is
	// filled in on queries once the user has allowed it.
	Grant     string   `json:"grant,omitempty"`
	GrantKeys []string `json:"grant_keys,omitempty"`
	Allowed   bool     `json:"allowed,omitempty"`
	// Count is set on query results when adjacent repeats were grouped into this row.
	Count int `json:"count,omitempty"`
	// FirstTimestampMS is the earliest timestamp in a grouped row (Count > 1).
	FirstTimestampMS int64 `json:"first_timestamp_ms,omitempty"`
	// TimestampsMS holds individual occurrence timestamps (newest first, capped at
	// MaxGroupTimestamps) for a grouped row so the UI can expand and list them.
	TimestampsMS []int64 `json:"timestamps_ms,omitempty"`
}

// connectivityProbe reports a successful no-op command such as `true`,
// which clients run only to check that the Mac is reachable. It changes
// nothing, so it is not activity; blocked or failed runs are still kept.
func connectivityProbe(e Entry) bool {
	if e.Kind != "exec" || e.Blocked || e.ExitCode != 0 {
		return false
	}
	switch strings.TrimSpace(e.Command) {
	case "true", ":", "/usr/bin/true", "/bin/true", "exit 0", "exit":
		return true
	}
	return false
}

// sameActivity reports whether two adjacent audit entries represent the same
// action, target, permission mode, and outcome so Query can fold consecutive
// repeats into one display row without altering the underlying JSONL log.
func sameActivity(a, b Entry) bool {
	return a.Kind == b.Kind && a.Command == b.Command && a.Workdir == b.Workdir && a.SandboxMode == b.SandboxMode && a.Decision == b.Decision && a.Blocked == b.Blocked && a.Reason == b.Reason && a.Grant == b.Grant
}

// Find returns the retained entry with this ID.
func (s *Store) Find(id string) (Entry, bool) {
	if s == nil || s.Directory == "" || id == "" {
		return Entry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := os.ReadDir(s.Directory)
	if err != nil {
		return Entry{}, false
	}
	minDate := cutoffDate(s.now().UTC())
	for _, item := range items {
		m := dateShardPattern.FindStringSubmatch(item.Name())
		if item.IsDir() || m == nil || m[1] < minDate {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(s.Directory, item.Name()))
		if readErr != nil || !bytes.Contains(raw, []byte(`"id":"`+id+`"`)) {
			continue
		}
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 4096), 256<<10)
		for scanner.Scan() {
			var e Entry
			if json.Unmarshal(scanner.Bytes(), &e) == nil && e.ID == id {
				return e, true
			}
		}
	}
	return Entry{}, false
}

// Summary provides top-level counts for the Settings badge and audit header.
type Summary struct {
	Total7d       int `json:"total_7d"`
	TodayCount    int `json:"today_count"`
	Blocked7d     int `json:"blocked_7d"`
	RetentionDays int `json:"retention_days"`
	// LatestMS is the newest entry's time, so the notification bell can tell
	// whether anything happened since the user last looked.
	LatestMS int64 `json:"latest_ms"`
}

// QueryOptions filters audited events returned to UI or CLI callers.
type QueryOptions struct {
	Filter string `json:"filter"` // "" | "all" | "blocked" | "approved"
	Limit  int    `json:"limit"`
	// SummaryOnly returns the counts and no entries (Settings, on every
	// menu-bar state poll): a day file that only grew is then read from
	// where the last query stopped (FEN-468).
	SummaryOnly bool `json:"-"`
}

// QueryResult bundles recent entries (newest first) with 7-day summary counters.
type QueryResult struct {
	Summary Summary `json:"summary"`
	Entries []Entry `json:"entries"`
}

type Store struct {
	Directory string
	Now       func() time.Time
	mu        sync.Mutex
	lastPrune time.Time
	// shards caches each day file's counts, keyed by its size and mtime, so
	// a query reads only the files whose entries it returns (FEN-275: the
	// menu bar's state poll re-parsed the whole week twice a second).
	shards map[string]shardStats
}

type shardStats struct {
	size, mtime    int64
	total, blocked int
	latestMS       int64
	// file and read: which file was counted, and how many of its bytes (up
	// to the last whole line). Day files are only appended to, so a file
	// that grew is counted from read on.
	file os.FileInfo
	read int64
}

// count folds whole lines of data into stats and returns how many bytes
// they took; a line still being written is left for the next read.
func (stats *shardStats) count(data []byte, entries *[]Entry) int64 {
	end := bytes.LastIndexByte(data, '\n') + 1
	scanner := bufio.NewScanner(bytes.NewReader(data[:end]))
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		var e Entry
		if json.Unmarshal(scanner.Bytes(), &e) != nil || connectivityProbe(e) {
			continue
		}
		stats.total++
		if e.Blocked {
			stats.blocked++
		}
		if e.TimestampMS > stats.latestMS {
			stats.latestMS = e.TimestampMS
		}
		if entries != nil {
			*entries = append(*entries, e)
		}
	}
	return int64(end)
}

// readFrom returns the file's bytes from offset on.
func readFrom(path string, offset int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

func NewStore(home string) *Store {
	return &Store{
		Directory: filepath.Join(home, ".local/share/fennec/audit"),
		Now:       time.Now,
	}
}

var (
	dateShardPattern = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.jsonl$`)
	bearerSecretRe   = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	skTokenRe        = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{12,}|gh[pousr]_[A-Za-z0-9_]{12,}|AIza[0-9A-Za-z_-]{20,})\b`)
	envSecretRe      = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|API_KEY|PRIVATE_KEY)=)([^\s'"]+|'[^']*'|"[^"]*")`)
)

// Redact scrubs common credential patterns and bounds length before persistence.
func Redact(raw string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = 1024
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = bearerSecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = skTokenRe.ReplaceAllString(s, "[REDACTED]")
	s = envSecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	if len(s) > maxChars {
		s = s[:maxChars] + "…"
	}
	return s
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Record appends a sanitized Entry to today's shard and prunes expired shards (>7d).
func (s *Store) Record(e Entry) error {
	if s == nil || s.Directory == "" || connectivityProbe(e) {
		return nil
	}
	now := s.now().UTC()
	if e.ID == "" {
		var rnd [8]byte
		_, _ = rand.Read(rnd[:])
		e.ID = hex.EncodeToString(rnd[:])
	}
	if e.TimestampMS == 0 {
		e.TimestampMS = now.UnixMilli()
	}
	e.Command = Redact(e.Command, 1024)
	e.Detail = Redact(e.Detail, 384)
	e.Reason = Redact(e.Reason, 384)
	e.Allowed = false
	e.Count = 0
	e.FirstTimestampMS = 0
	e.TimestampsMS = nil
	if e.Decision == "user_denied" || e.Decision == "sandbox_blocked" {
		e.Blocked = true
	}

	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		return err
	}
	_ = os.Chmod(s.Directory, 0700)
	if s.lastPrune.IsZero() || now.Sub(s.lastPrune) >= time.Hour {
		s.pruneLocked(now)
		s.lastPrune = now
	}

	shard := filepath.Join(s.Directory, time.UnixMilli(e.TimestampMS).UTC().Format("2006-01-02")+".jsonl")
	if info, statErr := os.Stat(shard); statErr == nil && info.Size()+int64(len(line)) > MaxDailyBytes {
		return nil
	}
	f, err := os.OpenFile(shard, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(line)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// Prune removes daily audit shards older than 7 calendar days (UTC).
func (s *Store) Prune() {
	if s == nil || s.Directory == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now().UTC())
}

func cutoffDate(now time.Time) string {
	// Keep today plus the preceding 6 days = 7 days rolling window.
	return now.UTC().AddDate(0, 0, -(RetentionDays - 1)).Format("2006-01-02")
}

func (s *Store) pruneLocked(now time.Time) {
	entries, err := os.ReadDir(s.Directory)
	if err != nil {
		return
	}
	minDate := cutoffDate(now)
	for _, item := range entries {
		if item.IsDir() {
			continue
		}
		m := dateShardPattern.FindStringSubmatch(item.Name())
		if m == nil {
			continue
		}
		if m[1] < minDate {
			_ = os.Remove(filepath.Join(s.Directory, item.Name()))
		}
	}
}

// Query reads non-expired shards (pruning >7d first) and returns newest entries first.
func (s *Store) Query(opts QueryOptions) (QueryResult, error) {
	res := QueryResult{
		Summary: Summary{RetentionDays: RetentionDays},
		Entries: []Entry{},
	}
	if s == nil || s.Directory == "" {
		return res, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	filter := strings.ToLower(strings.TrimSpace(opts.Filter))

	now := s.now().UTC()
	todayStr := now.Format("2006-01-02")
	minDate := cutoffDate(now)

	s.mu.Lock()
	s.pruneLocked(now)
	dirEntries, err := os.ReadDir(s.Directory)
	if os.IsNotExist(err) {
		s.mu.Unlock()
		return res, nil
	}
	if err != nil {
		s.mu.Unlock()
		return res, err
	}
	var shards []string
	for _, item := range dirEntries {
		if item.IsDir() {
			continue
		}
		m := dateShardPattern.FindStringSubmatch(item.Name())
		if m != nil && m[1] >= minDate {
			shards = append(shards, item.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(shards)))
	// closedLast becomes true once limit rows are filled and a non-matching
	// entry follows the last row, so older shards cannot fold into it.
	closedLast := false

	if s.shards == nil {
		s.shards = map[string]shardStats{}
	}
	live := map[string]bool{}
	for _, name := range shards {
		live[name] = true
		shardDate := strings.TrimSuffix(name, ".jsonl")
		path := filepath.Join(s.Directory, name)
		info, statErr := os.Stat(path)
		if statErr != nil {
			continue
		}
		stats, cached := s.shards[name]
		cached = cached && stats.size == info.Size() && stats.mtime == info.ModTime().UnixNano()
		// Entries are needed while rows are missing, or while an older shard
		// could still fold consecutive repeats into the last row.
		needEntries := !opts.SummaryOnly && (len(res.Entries) < limit || (len(res.Entries) > 0 && !closedLast))
		var dayEntries []Entry
		grown := !cached && !needEntries && stats.file != nil && os.SameFile(stats.file, info) && info.Size() > stats.read
		if grown {
			tail, readErr := readFrom(path, stats.read)
			if readErr != nil {
				continue
			}
			stats.read += stats.count(tail, nil)
			stats.size, stats.mtime, stats.file = info.Size(), info.ModTime().UnixNano(), info
			s.shards[name] = stats
		} else if !cached || needEntries {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				continue
			}
			stats = shardStats{size: info.Size(), mtime: info.ModTime().UnixNano(), file: info}
			into := &dayEntries
			if opts.SummaryOnly {
				into = nil
			}
			stats.read = stats.count(raw, into)
			s.shards[name] = stats
		}
		res.Summary.Total7d += stats.total
		if shardDate == todayStr {
			res.Summary.TodayCount += stats.total
		}
		res.Summary.Blocked7d += stats.blocked
		if stats.latestMS > res.Summary.LatestMS {
			res.Summary.LatestMS = stats.latestMS
		}
		for i := len(dayEntries) - 1; i >= 0; i-- {
			e := dayEntries[i]
			if !matchFilter(e, filter) {
				continue
			}
			// Newest first: fold an adjacent older repeat into the row above it.
			if n := len(res.Entries); n > 0 && sameActivity(res.Entries[n-1], e) {
				top := &res.Entries[n-1]
				if top.Count == 1 {
					top.FirstTimestampMS = top.TimestampMS
					top.TimestampsMS = []int64{top.TimestampMS}
				}
				top.Count++
				if e.TimestampMS > 0 && (top.FirstTimestampMS == 0 || e.TimestampMS < top.FirstTimestampMS) {
					top.FirstTimestampMS = e.TimestampMS
				}
				if e.TimestampMS > top.TimestampMS {
					top.TimestampMS = e.TimestampMS
				}
				if len(top.TimestampsMS) < MaxGroupTimestamps {
					top.TimestampsMS = append(top.TimestampsMS, e.TimestampMS)
				}
				continue
			}
			if len(res.Entries) >= limit {
				closedLast = true
				break
			}
			e.Count = 1
			e.FirstTimestampMS = 0
			e.TimestampsMS = nil
			res.Entries = append(res.Entries, e)
		}
	}
	for name := range s.shards {
		if !live[name] {
			delete(s.shards, name)
		}
	}
	s.mu.Unlock()
	return res, nil
}

func matchFilter(e Entry, filter string) bool {
	switch filter {
	case "blocked":
		return e.Blocked
	case "approved":
		return !e.Blocked
	default:
		return true
	}
}

// Clear deletes all local audit log shards.
func (s *Store) Clear() error {
	if s == nil || s.Directory == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.Directory)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, item := range entries {
		if !item.IsDir() && strings.HasSuffix(item.Name(), ".jsonl") {
			_ = os.Remove(filepath.Join(s.Directory, item.Name()))
		}
	}
	return nil
}
