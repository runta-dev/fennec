package board

import (
	"testing"
	"time"
)

// TestCloudNumbersAreContiguous: the cloud computer gives out every request
// number, so N requests filed there get N consecutive numbers (FEN-438; from
// FEN-292 it skipped every odd one), whichever path files them, and it counts
// on from the highest existing number without renumbering anything.
func TestCloudNumbersAreContiguous(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Role: "cloud", Now: func() time.Time { now = now.Add(time.Second); return now }}
	p, err := s.CreateProject(Project{Name: "Fennec", Org: "runta"})
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for i := range 6 {
		var r Request
		switch i % 3 {
		case 0:
			r, err = s.CreateRequest(p.ID, "jordan", "Plain", "")
		case 1:
			r, err = s.CreateRequestFrom(p.ID, "jordan", "From the channel", "", nil, Choice{}, &Origin{Author: "jordan", Body: "file it", Channel: "main"})
		case 2:
			r, err = s.FileRequest(p.ID, got[0], first(t, s, p.ID, got[0]).Session, "claude", "Filed by an agent\nbody")
		}
		if err != nil {
			t.Fatal(i, err)
		}
		got = append(got, r.Number)
	}
	for i, n := range got {
		if n != i+1 {
			t.Fatalf("numbers %v, want 1..%d", got, len(got))
		}
	}
	// Existing numbers stay; the next one follows the highest.
	if q, _ := s.Project(p.ID); q.Next != 7 {
		t.Fatal(q.Next)
	}
	if r, err := s.CreateRequest(p.ID, "jordan", "Next", ""); err != nil || r.Number != 7 {
		t.Fatal(r.Number, err)
	}
}

// TestLocalNumbersStayOdd: a local replica that still files a request (an
// older Mac build offline) keeps to odd numbers, so the even number the cloud
// is likely to give out next is never taken twice.
func TestLocalNumbersStayOdd(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "local", Namespace: "computer-a"}
	p, err := s.CreateProject(Project{Name: "Fennec", Org: "runta"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 3, 5} {
		if r, err := s.CreateRequest(p.ID, "jordan", "Local", ""); err != nil || r.Number != want {
			t.Fatal(r.Number, want, err)
		}
	}
}

func first(t *testing.T, s Store, project string, n int) Request {
	t.Helper()
	r, err := s.Request(project, n)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
