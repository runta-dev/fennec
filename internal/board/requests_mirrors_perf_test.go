package board

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRequestsCacheReturnsDefensiveCopy(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := s.CreateRequest(p.ID, "me", "First", "body one")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.CreateRequest(p.ID, "me", "Second", "body two")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetLink(p.ID, r2.Number, r1.Number, LinkRelated, "me", "", ""); err != nil {
		t.Fatal(err)
	}
	// Settle requests/ dir so requestLists caches the sorted slice.
	reqDir := filepath.Join(s.projectDir(p.ID), "requests")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(reqDir, old, old); err != nil {
		t.Fatal(err)
	}

	first, err := s.Requests(p.ID)
	if err != nil || len(first) != 2 {
		t.Fatalf("Requests: len=%d err=%v", len(first), err)
	}
	// Mutate every mutable part of the returned slice and its elements.
	first[0].Title = "CORRUPTED"
	first[0].Links = append(first[0].Links, Link{Number: 999, Kind: LinkDuplicate})
	if len(first[0].Runs) > 0 {
		first[0].Runs[0].Session = "corrupted-session"
	}
	if first[0].Latest != nil {
		first[0].Latest.Body = "CORRUPTED BODY"
	}
	first[0], first[1] = first[1], first[0]

	second, err := s.Requests(p.ID)
	if err != nil || len(second) != 2 {
		t.Fatalf("second Requests: len=%d err=%v", len(second), err)
	}
	if second[0].Title == "CORRUPTED" || second[1].Title == "CORRUPTED" {
		t.Fatalf("cached title corrupted: %+v", second)
	}
	for _, sum := range second {
		for _, l := range sum.Links {
			if l.Number == 999 {
				t.Fatalf("cached links corrupted: %+v", sum.Links)
			}
		}
		for _, run := range sum.Runs {
			if run.Session == "corrupted-session" {
				t.Fatalf("cached runs corrupted: %+v", sum.Runs)
			}
		}
		if sum.Latest != nil && sum.Latest.Body == "CORRUPTED BODY" {
			t.Fatalf("cached latest message corrupted: %+v", sum.Latest)
		}
	}
}

func TestRequestIndexCacheAndDefensiveCopy(t *testing.T) {
	store := requestIndexStore(t, 25)
	// Unsettled (<1s) burst across pages and changes must stay consistent.
	p0, err := store.RequestIndex("fennec", 0, "", 0)
	if err != nil || len(p0.Items) != RequestPageSize {
		t.Fatalf("page 0: %+v %v", p0, err)
	}
	// Mutate returned page items and IDs.
	p0.Items[0].Title = "MUTATED"
	if p0.Items[0].Latest != nil {
		p0.Items[0].Latest.Body = "MUTATED"
	}
	if len(p0.Items[0].Runs) > 0 {
		p0.Items[0].Runs[0].Session = "mutated"
	}

	// Settle requests/ dir and verify settled cache hit returns clean copies.
	reqDir := filepath.Join(store.projectDir("fennec"), "requests")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(reqDir, old, old); err != nil {
		t.Fatal(err)
	}
	p0Again, err := store.RequestIndex("fennec", 0, p0.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p0Again.Items[0].Title == "MUTATED" || (p0Again.Items[0].Latest != nil && p0Again.Items[0].Latest.Body == "MUTATED") {
		t.Fatalf("cached index item corrupted: %+v", p0Again.Items[0])
	}
	if len(p0Again.Items[0].Runs) > 0 && p0Again.Items[0].Runs[0].Session == "mutated" {
		t.Fatalf("cached index runs corrupted: %+v", p0Again.Items[0].Runs)
	}
	p1, err := store.RequestIndex("fennec", p0Again.Next, p0Again.Revision, 0)
	if err != nil || len(p1.Items) != 5 {
		t.Fatalf("page 1: len=%d err=%v", len(p1.Items), err)
	}
	changes, err := store.RequestIndex("fennec", 0, "", p0Again.At)
	if err != nil || len(changes.Items) != 0 || len(changes.IDs) != 25 {
		t.Fatalf("changes: items=%d ids=%d err=%v", len(changes.Items), len(changes.IDs), err)
	}
	changes.IDs[0] = -1
	changes2, err := store.RequestIndex("fennec", 0, "", p0Again.At)
	if err != nil || changes2.IDs[0] == -1 {
		t.Fatalf("cached IDs corrupted: %v %v", changes2.IDs, err)
	}
}

func TestMaxRequestNumberFilenameOnly(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.maxRequestNumber(p.ID); err != nil || got != 0 {
		t.Fatalf("empty project maxRequestNumber = %d, %v", got, err)
	}
	reqDir := filepath.Join(s.projectDir(p.ID), "requests")
	if err := os.MkdirAll(reqDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Write corrupt JSON under 42.json plus non-request files to prove
	// maxRequestNumber never reads or decodes file contents.
	if err := os.WriteFile(filepath.Join(reqDir, "42.json"), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reqDir, "notes.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reqDir, "99.txt"), []byte("ignore"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.maxRequestNumber(p.ID); err != nil || got != 42 {
		t.Fatalf("maxRequestNumber = %d, %v (want 42)", got, err)
	}
	// CreateRequest uses maxRequestNumber and assigns 43 without failing on 42.json.
	r, err := s.CreateRequest(p.ID, "me", "After gap", "body")
	if err != nil {
		t.Fatal(err)
	}
	if r.Number != 43 {
		t.Fatalf("CreateRequest number = %d, want 43", r.Number)
	}
}

func TestRelatedForIndexedMatchesEdgesAndIsolatesMentions(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	requests := map[int]Request{
		1: {Number: 1, Title: "One", Status: Working},
		2: {Number: 2, Title: "Two", Status: Review},
		3: {Number: 3, Title: "Three", Status: Resolved},
		4: {Number: 4, Title: "Four", Status: NeedsYou},
	}
	all := []edge{
		{From: 1, To: 2, Kind: LinkRelated},
		{From: 2, To: 1, Kind: "mention", Sources: []Mention{{Message: 1, Author: "a", At: now, Excerpt: "see FEN-1"}}},
		{From: 3, To: 1, Kind: LinkDuplicate},
		{From: 3, To: 1, Kind: "mention", Sources: []Mention{{Message: 2, Author: "b", At: now, Excerpt: "dup FEN-1"}}},
		{From: 1, To: 3, Kind: "mention", Sources: []Mention{{Message: 1, Author: "a", At: now, Excerpt: "mentions FEN-3"}}},
	}
	idx := indexEdges(all)
	got1 := relatedForIndexed(1, requests, idx)
	if len(got1) != 2 {
		t.Fatalf("related(1) = %+v, want 2 rows", got1)
	}
	if got1[0].Number != 2 || got1[0].Kind != LinkRelated || got1[0].Incoming || len(got1[0].Mentions) != 1 {
		t.Fatalf("row 0 = %+v", got1[0])
	}
	if got1[1].Number != 3 || got1[1].Kind != LinkDuplicate || !got1[1].Incoming || len(got1[1].Mentions) != 1 {
		t.Fatalf("row 1 = %+v", got1[1])
	}
	// Mutating returned Mentions must not mutate cached index.
	got1[0].Mentions[0].Excerpt = "CORRUPTED"
	got1Again := relatedForIndexed(1, requests, idx)
	if got1Again[0].Mentions[0].Excerpt != "see FEN-1" {
		t.Fatalf("cached mentions corrupted: %+v", got1Again[0].Mentions)
	}
	// Node with no edges returns empty non-nil slice.
	got4 := relatedForIndexed(4, requests, idx)
	if got4 == nil || len(got4) != 0 {
		t.Fatalf("related(4) = %#v, want empty non-nil slice", got4)
	}
}

func TestProjectSignatureTwoStatFastPath(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateRequest(p.ID, "me", "Alpha", "body")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateRequest(p.ID, "me", "Beta", "refers to "+p.Key+"-1")
	if err != nil {
		t.Fatal(err)
	}
	// Fresh requests/ dir (<1s) uses per-file signature ("f:...").
	sigUnsettled, err := s.projectSignature(p.ID)
	if err != nil || !strings.HasPrefix(sigUnsettled, "f:") {
		t.Fatalf("unsettled signature = %q, %v", sigUnsettled, err)
	}
	// Settled requests/ dir (>1s) uses 2-stat fast-path signature ("d:...").
	reqDir := filepath.Join(s.projectDir(p.ID), "requests")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(reqDir, old, old); err != nil {
		t.Fatal(err)
	}
	sigSettled, err := s.projectSignature(p.ID)
	if err != nil || !strings.HasPrefix(sigSettled, "d:") {
		t.Fatalf("settled signature = %q, %v", sigSettled, err)
	}
	rel, err := s.Related(p.ID, a.Number)
	if err != nil || len(rel) != 1 || rel[0].Number != b.Number {
		t.Fatalf("Related = %+v, %v", rel, err)
	}
	// Writing a new mention bumps requests/ mtime and invalidates immediately.
	c, err := s.CreateRequest(p.ID, "me", "Gamma", "also "+p.Key+"-1")
	if err != nil {
		t.Fatal(err)
	}
	rel, err = s.Related(p.ID, a.Number)
	if err != nil || len(rel) != 2 {
		t.Fatalf("Related after new request = %+v, %v (expected %d and %d)", rel, err, b.Number, c.Number)
	}
}

func TestIncrementalMirrorUpdatesTouchedAndLinkTargets(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Delivery", Key: "DEL"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateRequest(p.ID, "me", "First", "body")
	b, _ := s.CreateRequest(p.ID, "me", "Second", "body")
	c, _ := s.CreateRequest(p.ID, "me", "Unrelated", "body")

	dir := s.ThreadsPath(p.ID)
	threadPath := func(n int) string { return filepath.Join(dir, fmt.Sprintf("%s-%d.md", p.Key, n)) }
	readThread := func(n int) string {
		data, _ := os.ReadFile(threadPath(n))
		return string(data)
	}
	unrelatedIno := inode(t, threadPath(c.Number))

	// 1. Reply on b mentioning a updates b and a, leaves unrelated c untouched.
	if _, err := s.Reply(p.ID, b.Number, "me", "", "See "+p.Key+"-1 for context"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readThread(b.Number), "See DEL-1 for context") {
		t.Fatalf("DEL-2.md missing reply:\n%s", readThread(b.Number))
	}
	if !strings.Contains(readThread(a.Number), "DEL-2 (mention)") {
		t.Fatalf("DEL-1.md missing backlink from DEL-2:\n%s", readThread(a.Number))
	}
	if inode(t, threadPath(c.Number)) != unrelatedIno {
		t.Fatal("unrelated thread file was rewritten on single-request reply")
	}

	// 2. SetLink adds and removes explicit link, updating both endpoints.
	if _, err := s.SetLink(p.ID, b.Number, a.Number, LinkRelated, "me", "", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readThread(a.Number), "DEL-2 (related)") || !strings.Contains(readThread(b.Number), "DEL-1 (related)") {
		t.Fatalf("explicit link missing:\nA:\n%s\nB:\n%s", readThread(a.Number), readThread(b.Number))
	}
	if _, err := s.SetLink(p.ID, b.Number, a.Number, "", "me", "", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readThread(b.Number), "links:") {
		t.Fatalf("removed link retained on source:\n%s", readThread(b.Number))
	}

	// 3. Removing INDEX.md falls back to full MirrorThreads on the next write.
	if err := os.Remove(filepath.Join(dir, "INDEX.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(threadPath(c.Number)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(p.ID, b.Number, "me", "", "trigger rebuild"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "INDEX.md")); err != nil {
		t.Fatalf("INDEX.md not recreated: %v", err)
	}
	if _, err := os.Stat(threadPath(c.Number)); err != nil {
		t.Fatalf("missing unrelated thread not recreated when INDEX.md was missing: %v", err)
	}

	// 4. Deleting a request removes its mirror file and clears incoming backlinks.
	if _, err := s.SetLink(p.ID, c.Number, b.Number, LinkRelated, "me", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRequest(p.ID, b.Number); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(threadPath(b.Number)); !os.IsNotExist(err) {
		t.Fatalf("deleted request mirror kept: %v", err)
	}
	if strings.Contains(readThread(a.Number), "DEL-2") {
		t.Fatalf("deleted request still shown as backlink on DEL-1:\n%s", readThread(a.Number))
	}
	if strings.Contains(readThread(c.Number), "DEL-2") {
		t.Fatalf("deleted request still shown as link on DEL-3:\n%s", readThread(c.Number))
	}
	indexData, err := os.ReadFile(filepath.Join(dir, "INDEX.md"))
	if err != nil || strings.Contains(string(indexData), "DEL-2 ") {
		t.Fatalf("deleted request still in INDEX.md:\n%s", indexData)
	}
}

func TestThreadVersionFormatCompatibility(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC)
	p := Project{Name: "Fennec", Key: "FEN", TimeZone: "America/Los_Angeles"}
	key := fileKey{size: 4096, mtime: now.UnixNano(), inode: 987654321}
	related := []Related{
		{
			Number:   7,
			Title:    `Quote "test" title`,
			Status:   Review,
			Kind:     "mention",
			Incoming: true,
			Mentions: []Mention{{
				Message: 2,
				Author:  "alice",
				Agent:   "claude",
				At:      now,
				Excerpt: `see "FEN-1"`,
			}},
		},
	}
	var want strings.Builder
	fmt.Fprintf(&want, "%s|%s|%s|%d.%d.%d", p.Name, p.Key, p.TimeZone, key.size, key.mtime, key.inode)
	for _, r := range related {
		fmt.Fprintf(&want, "|%d %q %s %s %t", r.Number, r.Title, r.Status, r.Kind, r.Incoming)
		for _, m := range r.Mentions {
			fmt.Fprintf(&want, " %d %s %s %d %q", m.Message, m.Author, m.Agent, m.At.UnixNano(), m.Excerpt)
		}
	}
	if got := threadVersion(p, key, related); got != want.String() {
		t.Fatalf("threadVersion mismatch:\n got: %s\nwant: %s", got, want.String())
	}
}

func TestMentionPatternCachedAndRegexValidation(t *testing.T) {
	p1 := mentionPattern("FEN")
	p2 := mentionPattern("FEN")
	if p1.head != p2.head {
		t.Fatal("mentionPattern compiled a new regexp instead of reusing cached instance")
	}
	if p3 := mentionPattern("OTHER"); p3.head == p1.head {
		t.Fatal("distinct keys shared a compiled regexp")
	}
	if !reflect.DeepEqual(mentions(p1, "See FEN-1 and FEN-2"), [][2]int{{1, 8}, {2, 8}}) {
		t.Fatalf("unexpected mentions: %v", mentions(p1, "See FEN-1 and FEN-2"))
	}
	if !computerIDPattern.MatchString("0123456789abcdef0123456789abcdef") || computerIDPattern.MatchString("bad") {
		t.Fatal("computerIDPattern mismatch")
	}
	if !formNumber.MatchString("-42.5") || !formNumber.MatchString("0") || formNumber.MatchString("12.3.4") || formNumber.MatchString("abc") {
		t.Fatal("formNumber mismatch")
	}
}
