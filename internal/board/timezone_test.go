package board

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestZoneOffsetAndLocalTime(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 34, 0, 0, time.UTC)
	for _, c := range []struct{ zone, want string }{
		{"Asia/Singapore", "2026-12-01 20:34 (UTC+8)"},
		{"Asia/Kolkata", "2026-12-01 18:04 (UTC+5:30)"},
		{"America/Sao_Paulo", "2026-12-01 09:34 (UTC-3)"},
		{"", "2026-12-01 12:34 (UTC)"},
		{"Not/AZone", "2026-12-01 12:34 (UTC)"},
	} {
		if got := LocalTime(at, Zone(c.zone), "2006-01-02 15:04"); got != c.want {
			t.Errorf("%q: %q, want %q", c.zone, got, c.want)
		}
	}
	for name, ok := range map[string]bool{"Asia/Singapore": true, "UTC": true, "": false, "Local": false, "Not/AZone": false, "../etc/passwd": false} {
		if ValidTimeZone(name) != ok {
			t.Errorf("ValidTimeZone(%q) = %t", name, !ok)
		}
	}
}

func TestSetTimeZoneReachesEveryProjectAndTheCloud(t *testing.T) {
	mac := Store{Home: t.TempDir(), Role: "local"}
	a, _ := mac.CreateProject(Project{Name: "A"})
	b, _ := mac.CreateProject(Project{Name: "B"})
	if a.TimeZone != "" {
		t.Fatalf("a new board has a zone: %q", a.TimeZone)
	}
	if n, err := mac.SetTimeZone("Not/AZone"); err != ErrInvalid || n != 0 {
		t.Fatalf("bad zone: %d, %v", n, err)
	}
	if n, err := mac.SetTimeZone("Asia/Singapore"); err != nil || n != 2 {
		t.Fatalf("set = %d, %v", n, err)
	}
	if n, _ := mac.SetTimeZone("Asia/Singapore"); n != 0 {
		t.Fatalf("set again changed %d", n)
	}
	for _, id := range []string{a.ID, b.ID} {
		if p, _ := mac.Project(id); p.TimeZone != "Asia/Singapore" || p.Location().String() != "Asia/Singapore" {
			t.Fatalf("%s zone = %q", id, p.TimeZone)
		}
	}
	// A project made later takes the board's zone.
	if c, _ := mac.CreateProject(Project{Name: "C"}); c.TimeZone != "Asia/Singapore" {
		t.Fatalf("new project zone = %q", c.TimeZone)
	}
	// Changing another field keeps it, and a bad one is refused.
	if p, err := mac.UpdateProject(a.ID, []byte(`{"name":"A2"}`)); err != nil || p.TimeZone != "Asia/Singapore" {
		t.Fatalf("update = %+v, %v", p, err)
	}
	if _, err := mac.UpdateProject(a.ID, []byte(`{"time_zone":"Mars/Olympus"}`)); err != ErrInvalid {
		t.Fatalf("bad zone accepted: %v", err)
	}

	// It replicates with project.json, so the cloud's owner agent has it.
	cloud := Store{Home: t.TempDir(), Role: "cloud"}
	out, err := mac.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.Sync(out); err != nil {
		t.Fatal(err)
	}
	if p, err := cloud.Project(b.ID); err != nil || p.TimeZone != "Asia/Singapore" {
		t.Fatalf("cloud zone = %q, %v", p.TimeZone, err)
	}
}

func TestTimeZoneAPI(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := s.CreateProject(Project{Name: "A"})
	h := s.Handler()
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "http://board.fennec/v1/time_zone", strings.NewReader(body)))
		return w
	}
	if w := put(`{"time_zone":"Europe/Berlin"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":1`) {
		t.Fatalf("put = %d %s", w.Code, w.Body)
	}
	if got, _ := s.Project(p.ID); got.TimeZone != "Europe/Berlin" {
		t.Fatalf("zone = %q", got.TimeZone)
	}
	if w := put(`{"time_zone":"nowhere"}`); w.Code == 200 {
		t.Fatalf("bad zone: %d", w.Code)
	}
}

// The owner agent's history files show local times, and a new zone renders
// every day again.
func TestHistoryFollowsTheTimeZone(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 32, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Role: "cloud", Now: func() time.Time { now = now.Add(time.Minute); return now }}
	p, _ := s.CreateProject(Project{Name: "A"})
	s.PostMain(p.ID, "shiqimei", "hello", false)
	dir := s.MainWorkDir(p.ID)
	file := filepath.Join(dir, "2026-12-01")
	if _, err := s.ProvisionMainHistory(p.ID, dir); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, file); got != "[2026-12-01 12:34 (UTC)] shiqimei:\nhello\n\n" {
		t.Fatalf("utc = %q", got)
	}
	s.SetTimeZone("Asia/Singapore")
	if pr, err := s.ProvisionMainHistory(p.ID, dir); err != nil || pr.Written != 1 {
		t.Fatalf("provision = %+v, %v", pr, err)
	}
	if got := readText(t, file); got != "[2026-12-01 20:34 (UTC+8)] shiqimei:\nhello\n\n" {
		t.Fatalf("local = %q", got)
	}
	if pr, _ := s.ProvisionMainHistory(p.ID, dir); pr.Written != 0 {
		t.Fatalf("unchanged rendered again: %+v", pr)
	}
}
