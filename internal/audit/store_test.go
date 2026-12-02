package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStoreRolling7DayRetentionRedactionAndFiltering(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	store := NewStore(home)
	store.Now = func() time.Time { return now }

	// Seed an 8-day-old shard (2026-11-04) that must be pruned, and a 6-day-old shard (2026-11-06) that must survive.
	if err := os.MkdirAll(store.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	expiredShard := filepath.Join(store.Directory, "2026-11-04.jsonl")
	if err := os.WriteFile(expiredShard, []byte(`{"id":"old","timestamp_ms":1793750400000,"kind":"exec","command":"echo stale","sandbox_mode":"workspace","decision":"auto_sandbox"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	sixDaysAgo := now.AddDate(0, 0, -6)
	if err := store.Record(Entry{
		TimestampMS: sixDaysAgo.UnixMilli(),
		Kind:        "exec",
		Command:     "git status",
		SandboxMode: "workspace",
		Decision:    "auto_sandbox",
		ExitCode:    0,
		DurationMS:  14,
	}); err != nil {
		t.Fatal(err)
	}

	// Record today's blocked command containing secret tokens that must be redacted.
	if err := store.Record(Entry{
		TimestampMS: now.UnixMilli(),
		Kind:        "exec",
		Command:     "OPENAI_API_KEY=sk-1234567890abcdef curl -H 'Authorization: Bearer secret-jwt-token-999' https://example.com",
		SandboxMode: "workspace",
		Decision:    "sandbox_blocked",
		ExitCode:    1,
		DurationMS:  9,
		Detail:      "sandbox-exec: network-outbound deny",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(expiredShard); !os.IsNotExist(err) {
		t.Fatal("expected >7 day audit shard 2026-11-04.jsonl to be pruned")
	}

	all, err := store.Query(QueryOptions{Filter: "all", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if all.Summary.Total7d != 2 || all.Summary.TodayCount != 1 || all.Summary.Blocked7d != 1 || len(all.Entries) != 2 {
		t.Fatalf("unexpected audit summary/entries: %+v", all)
	}
	latest := all.Entries[0]
	if strings.Contains(latest.Command, "sk-1234567890abcdef") || strings.Contains(latest.Command, "secret-jwt-token-999") {
		t.Fatalf("secrets were not redacted from audit log: %q", latest.Command)
	}
	if !latest.Blocked {
		t.Fatal("expected sandbox_blocked entry to mark Blocked=true")
	}

	blockedOnly, err := store.Query(QueryOptions{Filter: "blocked", Limit: 20})
	if err != nil || len(blockedOnly.Entries) != 1 || blockedOnly.Entries[0].Decision != "sandbox_blocked" {
		t.Fatalf("blocked filter failed: %+v %v", blockedOnly, err)
	}

	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	afterClear, err := store.Query(QueryOptions{})
	if err != nil || afterClear.Summary.Total7d != 0 || len(afterClear.Entries) != 0 {
		t.Fatalf("expected empty store after Clear, got %+v", afterClear)
	}
}

// ChatGPT starts the same desktop tool for every conversation; back-to-back
// repeats show as one row with a count, while the log keeps every entry.
func TestQueryGroupsRepeatedActivity(t *testing.T) {
	base := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	now := base
	store := NewStore(t.TempDir())
	store.Now = func() time.Time { return now }
	tool := Entry{Kind: "exec", Command: "ChatGPT desktop tool node_repl", SandboxMode: "full", Decision: "chatgpt_cloud"}
	record := func(at time.Duration, e Entry) {
		now = base.Add(at)
		e.TimestampMS = now.UnixMilli()
		if err := store.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	record(0, tool)
	record(time.Minute, tool)
	record(2*time.Minute, tool)
	record(3*time.Minute, Entry{Kind: "sftp", Command: "sftp", SandboxMode: "workspace", Decision: "auto_sandbox"})
	record(4*time.Minute, tool)
	record(30*time.Minute, tool) // beyond the repeat window
	result, err := store.Query(QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var counts []int
	for _, e := range result.Entries {
		counts = append(counts, e.Count)
	}
	if len(counts) != 4 || counts[0] != 1 || counts[1] != 1 || counts[2] != 1 || counts[3] != 3 {
		t.Fatalf("rows %v, want [1 1 1 3]", counts)
	}
	if result.Entries[3].TimestampMS != base.Add(2*time.Minute).UnixMilli() {
		t.Fatal("grouped row must show the latest time")
	}
	if result.Summary.Total7d != 6 {
		t.Fatalf("summary counts every entry, got %d", result.Summary.Total7d)
	}
	if result.Summary.LatestMS != base.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("summary latest_ms %d, want the newest entry", result.Summary.LatestMS)
	}
	page, _ := store.Query(QueryOptions{Limit: 2})
	if len(page.Entries) != 2 {
		t.Fatalf("limit applies to rows, got %d", len(page.Entries))
	}
}

// `true` and similar no-op reachability checks are not activity; a blocked or
// failed one still is.
func TestConnectivityProbesAreNotActivity(t *testing.T) {
	store := NewStore(t.TempDir())
	for _, e := range []Entry{
		{Kind: "exec", Command: "true", SandboxMode: "workspace", Decision: "auto_sandbox"},
		{Kind: "exec", Command: " : ", SandboxMode: "workspace", Decision: "auto_sandbox"},
		{Kind: "exec", Command: "true", SandboxMode: "workspace", Decision: "sandbox_blocked", Blocked: true, ExitCode: 1},
		{Kind: "exec", Command: "true && rm -rf build", SandboxMode: "workspace", Decision: "auto_sandbox"},
	} {
		if err := store.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	result, err := store.Query(QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.Total7d != 2 || len(result.Entries) != 2 {
		t.Fatalf("got %d entries (%d total), want the blocked probe and the real command", len(result.Entries), result.Summary.Total7d)
	}
}

func TestFindAndReasonRedaction(t *testing.T) {
	store := &Store{Directory: t.TempDir(), Now: func() time.Time { return time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC) }}
	if err := store.Record(Entry{ID: "abc", Kind: "exec", Command: "git push", Reason: "push with TOKEN=supersecret", Grant: "g", Allowed: true}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Find("abc")
	if !ok || got.Grant != "g" || got.Allowed || strings.Contains(got.Reason, "supersecret") || !strings.Contains(got.Reason, "push with") {
		t.Fatalf("unexpected entry: %+v %v", got, ok)
	}
	if _, ok := store.Find("missing"); ok {
		t.Fatal("unknown id must not be found")
	}
}

// FEN-275: per-day counts are cached; a query on the warm cache answers the
// same as a fresh store after new entries, folding and deleted days.
func TestQueryCacheMatchesFreshRead(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	warm := NewStore(dir)
	warm.Now = clock
	tool := Entry{Kind: "exec", Command: "tool", SandboxMode: "full", Decision: "auto_sandbox"}
	record := func(at time.Duration, e Entry) {
		now = base.Add(at)
		e.TimestampMS = now.UnixMilli()
		if err := warm.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string) {
		for _, opts := range []QueryOptions{{SummaryOnly: true}, {Limit: 1}, {Limit: 100}, {Filter: "blocked", Limit: 1}, {SummaryOnly: true}} {
			got, err := warm.Query(opts)
			if err != nil {
				t.Fatal(err)
			}
			fresh := NewStore(dir)
			fresh.Now = clock
			want, _ := fresh.Query(opts)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s %+v:\n got %+v\nwant %+v", step, opts, got, want)
			}
		}
	}
	record(0, tool)
	record(time.Hour, Entry{Kind: "exec", Command: "rm", Blocked: true, Decision: "denied"})
	check("one day")
	record(24*time.Hour, tool)
	check("second day")
	record(24*time.Hour+time.Minute, tool) // folds into the row above
	record(48*time.Hour-time.Minute, tool)
	check("folding")
	record(48*time.Hour, tool) // next day, within the repeat window of the last
	check("fold across days")
	// A line still being written isn't counted until it is whole.
	today := filepath.Join(warm.Directory, "2026-11-15.jsonl")
	line, _ := json.Marshal(Entry{ID: "half", Kind: "exec", Command: "late", TimestampMS: now.UnixMilli()})
	appendRaw := func(b []byte) {
		f, err := os.OpenFile(today, os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(b)
		f.Close()
	}
	appendRaw(line[:10])
	check("half a line")
	appendRaw(append(line[10:], '\n'))
	check("the rest of the line")
	if err := os.Remove(filepath.Join(warm.Directory, "2026-11-13.jsonl")); err != nil {
		t.Fatal(err)
	}
	check("deleted day")
}

// FEN-468: the summary Settings asks for on every state poll reads only what
// was appended to a day file since the last query.
func TestSummaryReadsOnlyAppendedLines(t *testing.T) {
	now := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	store := NewStore(t.TempDir())
	store.Now = func() time.Time { return now }
	record := func(command string) {
		now = now.Add(time.Minute)
		if err := store.Record(Entry{Kind: "exec", Command: command, TimestampMS: now.UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	summary := func() Summary {
		res, err := store.Query(QueryOptions{SummaryOnly: true})
		if err != nil || len(res.Entries) != 0 {
			t.Fatalf("summary query: %v, %d entries", err, len(res.Entries))
		}
		return res.Summary
	}
	record("one")
	record("two")
	if got := summary(); got.Total7d != 2 || got.TodayCount != 2 {
		t.Fatalf("two entries: %+v", got)
	}
	// Spoil the lines already counted, in place: a re-read would drop them.
	day := filepath.Join(store.Directory, "2026-11-13.jsonl")
	f, err := os.OpenFile(day, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte("xxxx"), 0)
	f.Close()
	record("three")
	if got := summary(); got.Total7d != 3 || got.LatestMS != now.UnixMilli() {
		t.Fatalf("after an append: %+v", got)
	}
}
