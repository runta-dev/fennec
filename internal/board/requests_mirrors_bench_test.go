package board

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func benchBoard633(b *testing.B) (Store, Project, int64) {
	b.Helper()
	const totalThreads = 633
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := Store{
		Home: b.TempDir(),
		Role: "cloud",
		Now:  func() time.Time { now = now.Add(time.Second); return now },
	}
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		b.Fatal(err)
	}
	reqDir := filepath.Join(s.projectDir(p.ID), "requests")
	if err := os.MkdirAll(reqDir, 0700); err != nil {
		b.Fatal(err)
	}
	// Populate 633 threads with realistic messages, explicit links, and cross-references
	// (~1,500 edges total) matching the FEN-836 reference account scale.
	statuses := []string{Resolved, Resolved, Resolved, Working, Review, NeedsYou, Failed}
	for n := 1; n <= totalThreads; n++ {
		ts := now.Add(time.Duration(n) * time.Minute)
		status := statuses[n%len(statuses)]
		body := fmt.Sprintf("Work item %d covering board performance and thread caching.", n)
		if n > 3 {
			body += fmt.Sprintf(" Follows %s-%d and %s-%d.", p.Key, n-1, p.Key, n-3)
		}
		var links []Link
		if n > 5 && n%2 == 0 {
			links = append(links, Link{Number: n - 2, Kind: LinkRelated, Author: "me", At: ts})
		}
		r := Request{
			Number:  n,
			Title:   fmt.Sprintf("Thread %d: optimize board request handling", n),
			Status:  status,
			Author:  "me",
			Agent:   "claude",
			Session: fmt.Sprintf("sess-%04d", n),
			Created: ts,
			Updated: ts,
			Links:   links,
			Runs: []Run{{
				ID:       fmt.Sprintf("run-%04d", n),
				Agent:    "claude",
				Session:  fmt.Sprintf("sess-%04d", n),
				Location: "cloud",
				State:    "live",
				Started:  ts,
			}},
			Messages: []Message{
				{UID: fmt.Sprintf("m-%d-1", n), ID: 1, Author: "me", Body: body, At: ts},
				{UID: fmt.Sprintf("m-%d-2", n), ID: 2, Author: "claude", Agent: "claude", Body: fmt.Sprintf("Progress update for %s-%d.", p.Key, max(1, n-1)), At: ts.Add(30 * time.Second)},
			},
		}
		if err := writeJSON(s.requestPath(p.ID, n), r); err != nil {
			b.Fatal(err)
		}
		old := time.Now().Add(-10 * time.Minute)
		if err := os.Chtimes(s.requestPath(p.ID, n), old, old); err != nil {
			b.Fatal(err)
		}
	}
	p.Next = totalThreads + 1
	if err := writeJSON(filepath.Join(s.projectDir(p.ID), "project.json"), p); err != nil {
		b.Fatal(err)
	}
	// Seed journal and initial thread mirror + digest.
	if err := s.Recover(); err != nil {
		b.Fatal(err)
	}
	digestWrites.Store(true)
	b.Cleanup(func() { digestWrites.Store(false) })
	if err := s.MirrorThreads(p.ID); err != nil {
		b.Fatal(err)
	}
	// Age requests/ dir >1s so directory-mtime caches are settled, matching steady state.
	settled := time.Now().Add(-time.Hour)
	if err := os.Chtimes(reqDir, settled, settled); err != nil {
		b.Fatal(err)
	}
	since := time.Now().Add(-time.Minute).UnixNano()
	return s, p, since
}

func clearCachesForBench() {
	for _, m := range []interface{ Clear() }{
		&replicas, &summaries, &requestLists, &requestIndexes, &counts, &attachmentsPresent,
		&graphs, &fullRequests, &seededDirs, &projectFiles, &threadDocs,
		&mirrored, &mentionLists, &digests, &noMissingAttachments,
	} {
		m.Clear()
	}
	mirrorMu.Lock()
	pendingMirrors = map[string]pendingMirror{}
	mirrorMu.Unlock()
}

func BenchmarkRequests633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	if _, err := s.Requests(p.ID); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		list, err := s.Requests(p.ID)
		if err != nil || len(list) != 633 {
			b.Fatalf("Requests: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkRequestIndexAllPages633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	if _, err := s.RequestIndex(p.ID, 0, "", 0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page, err := s.RequestIndex(p.ID, 0, "", 0)
		if err != nil {
			b.Fatal(err)
		}
		rev := page.Revision
		count := len(page.Items)
		for page.Next > 0 {
			page, err = s.RequestIndex(p.ID, page.Next, rev, 0)
			if err != nil {
				b.Fatal(err)
			}
			count += len(page.Items)
		}
		if count != 633 {
			b.Fatalf("paged count=%d, want 633", count)
		}
	}
}

func BenchmarkRequestIndexChanges633(b *testing.B) {
	s, p, since := benchBoard633(b)
	if _, err := s.RequestIndex(p.ID, 0, "", since); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page, err := s.RequestIndex(p.ID, 0, "", since)
		if err != nil || len(page.IDs) != 633 || len(page.Items) != 0 {
			b.Fatalf("changes: ids=%d items=%d err=%v", len(page.IDs), len(page.Items), err)
		}
	}
}

func BenchmarkRelated633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	if _, err := s.Related(p.ID, 100); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rel, err := s.Related(p.ID, 100)
		if err != nil || len(rel) == 0 {
			b.Fatalf("Related: len=%d err=%v", len(rel), err)
		}
	}
}

func BenchmarkMirrorThreadsFull633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := s.MirrorThreads(p.ID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSingleRequestReplyWarm633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	digestWrites.Store(false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := s.Reply(p.ID, 100, "me", "", fmt.Sprintf("reply %d", i)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSingleRequestReplyFreshProcess633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	digestWrites.Store(true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		b.StopTimer()
		clearCachesForBench()
		b.StartTimer()
		if _, err := s.Reply(p.ID, 100, "me", "", fmt.Sprintf("fresh reply %d", i)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCreateRequest633(b *testing.B) {
	s, p, _ := benchBoard633(b)
	digestWrites.Store(false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := s.CreateRequest(p.ID, "me", fmt.Sprintf("New thread %d", i), "body"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMentionPattern(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = mentionPattern("FEN")
	}
}
