package board

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ageDir(b *testing.B, dir string) {
	b.Helper()
	past := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(dir, past, past); err != nil {
		b.Fatal(err)
	}
}

func populateChannelFixture(b *testing.B, s Store, project string, count, bodySize int) {
	b.Helper()
	body := strings.Repeat("x", bodySize)
	now := time.Now().Add(-time.Hour)
	_, err := s.changeMain(project, func(c *MainChannel) error {
		for i := 0; i < count; i++ {
			id := c.Next
			c.Next++
			c.Messages = append(c.Messages, MainMessage{
				ID:     id,
				Author: "owner",
				Agent:  i%2 == 1,
				Notify: i%5 == 0,
				Body:   fmt.Sprintf("msg-%d %s", id, body),
				At:     now.Add(time.Duration(i) * time.Second),
			})
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}

func BenchmarkMainReadCached(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "MainBench", Key: "MB"})
	if err != nil {
		b.Fatal(err)
	}
	populateChannelFixture(b, s, p.ID, MainKeep, 1500)
	if _, err := s.Main(p.ID); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Main(p.ID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWaitMainHeadsUnchanged30Projects(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	for i := 0; i < 30; i++ {
		p, err := s.CreateProject(Project{Name: fmt.Sprintf("Project %d", i), Key: fmt.Sprintf("P%d", i)})
		if err != nil {
			b.Fatal(err)
		}
		populateChannelFixture(b, s, p.ID, 300, 800)
	}
	ctx := context.Background()
	if _, err := s.WaitMainHeads(ctx, "", 0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.WaitMainHeads(ctx, "", 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWaitMainHeadsOneChanged30Projects(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	var first string
	for i := 0; i < 30; i++ {
		p, err := s.CreateProject(Project{Name: fmt.Sprintf("Project %d", i), Key: fmt.Sprintf("Q%d", i)})
		if err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			first = p.ID
		}
		populateChannelFixture(b, s, p.ID, 300, 800)
	}
	ctx := context.Background()
	if _, err := s.WaitMainHeads(ctx, "", 0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if _, err := s.PostMain(first, "you", fmt.Sprintf("update %d", i), false); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if _, err := s.WaitMainHeads(ctx, "", 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVisibleMain(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "VisibleBench", Key: "VB"})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		if _, err := s.CreateRequest(p.ID, "you", fmt.Sprintf("Thread %d", i), "details"); err != nil {
			b.Fatal(err)
		}
	}
	_, err = s.changeMain(p.ID, func(c *MainChannel) error {
		now := time.Now().Add(-time.Hour)
		for i := 1; i <= 60; i++ {
			id := c.Next
			c.Next++
			c.Messages = append(c.Messages, MainMessage{
				ID:     id,
				Author: MainEventAuthor,
				System: true,
				Event:  &MainEvent{Ref: fmt.Sprintf("VB-%d", i), Number: i, Status: Review, Title: fmt.Sprintf("Thread %d", i)},
				Body:   fmt.Sprintf("VB-%d -> review", i),
				At:     now.Add(time.Duration(i) * time.Second),
			})
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	c, err := s.Main(p.ID)
	if err != nil {
		b.Fatal(err)
	}
	// Warm caches once.
	_ = s.VisibleMain(p.ID, c)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.VisibleMain(p.ID, c)
	}
}

func BenchmarkNoteMainEventsUnchanged(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "EventsBench", Key: "EB"})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 150; i++ {
		if _, err := s.CreateRequest(p.ID, "you", fmt.Sprintf("Thread %d", i), "details"); err != nil {
			b.Fatal(err)
		}
	}
	populateChannelFixture(b, s, p.ID, MainKeep, 1000)
	ageDir(b, filepath.Join(s.projectDir(p.ID), "requests"))
	// First call seeds c.Ends and warms caches.
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.NoteMainEvents(p.ID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWatcherScanUnchanged200Requests(b *testing.B) {
	home := b.TempDir()
	s := Store{Home: home, Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "WatchBench", Key: "WB"})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		req, err := s.CreateRequest(p.ID, "you", fmt.Sprintf("Thread %d", i), "body text for benchmark")
		if err != nil {
			b.Fatal(err)
		}
		if _, err := s.Reply(p.ID, req.Number, "agent", "", "agent reply text"); err != nil {
			b.Fatal(err)
		}
	}
	ageDir(b, filepath.Join(s.projectDir(p.ID), "requests"))
	w := &watcher{store: s, out: io.Discard, rows: map[int]string{}}
	w.subscribe(watchSub{Project: p.ID})
	if _, err := w.scan(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := w.scan(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWatcherScanOneChanged200Requests(b *testing.B) {
	home := b.TempDir()
	s := Store{Home: home, Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "WatchBenchOne", Key: "WO"})
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := s.CreateRequest(p.ID, "you", fmt.Sprintf("Thread %d", i), "body text for benchmark"); err != nil {
			b.Fatal(err)
		}
	}
	w := &watcher{store: s, out: io.Discard, rows: map[int]string{}}
	w.subscribe(watchSub{Project: p.ID})
	if _, err := w.scan(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if _, err := s.Reply(p.ID, 1, "you", "", fmt.Sprintf("msg %d", i)); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if _, err := w.scan(); err != nil {
			b.Fatal(err)
		}
	}
}
