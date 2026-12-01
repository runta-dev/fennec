package diagnose

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/wrapped"
)

// Every fixture below is synthetic.
var loc = time.FixedZone("fixture", -8*3600)

func ms(text string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04", text, loc)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

// hash is a fake 64-hex folder hash starting with prefix.
func hash(prefix string) string { return prefix + strings.Repeat("0", 64-len(prefix)) }

// span is a session active every 5 minutes from start for minutes.
func span(agent, project, start string, minutes int) wrapped.SessionMeta {
	m := wrapped.SessionMeta{Agent: agent, Project: project, UserWords: []int{8, 5}}
	for i := 0; i <= minutes; i += 5 {
		m.Times = append(m.Times, ms(start)+int64(i)*time.Minute.Milliseconds())
	}
	return m
}

// stalledFixture: one folder coming back over many days, one session at a
// time, with few quick returns and short openings.
func stalledFixture() []wrapped.SessionMeta {
	var out []wrapped.SessionMeta
	p := hash("3f2a9c1e")
	for d := 0; d < 12; d++ {
		day := time.Date(2026, 3, 1+d*5, 10, 0, 0, 0, loc).Format("2006-01-02 15:04")
		s := span("codex", p, day, 60)
		s.Turns, s.QuickReturns = 10, 1
		s.FolderName = "clientproj"
		out = append(out, s)
	}
	out = append(out, span("claude", hash("aa11"), "2026-03-03 12:00", 30))
	return out
}

func TestStalledWinsWithEvidence(t *testing.T) {
	r := Diagnose(stalledFixture(), Options{Location: loc})
	if r.Top == nil || r.Top.ID != PainStalled {
		t.Fatalf("top = %+v", r.Top)
	}
	want := "Project 3f2a9c1e spanned 56 days across 12 sessions on 12 active days, restarted 11 times."
	if r.Top.Evidence != want {
		t.Fatalf("evidence = %q, want %q", r.Top.Evidence, want)
	}
	// sqrt(56/30 * 12/6) = 1.93
	if r.Top.Score != 1.93 {
		t.Fatalf("score = %v", r.Top.Score)
	}
	rec := r.Recommendation
	if rec == nil || rec.Project != "3f2a9c1e" || rec.Agent != "codex" || rec.Agents != MinAgents || rec.ProjectName != "" {
		t.Fatalf("recommendation = %+v", rec)
	}
	if !strings.Contains(strings.Join(rec.Steps, "\n"), "fen launch codex") {
		t.Fatalf("steps = %v", rec.Steps)
	}
}

func TestBabysittingOutranksWhenQuickReturnsDominate(t *testing.T) {
	var in []wrapped.SessionMeta
	for d := 0; d < 3; d++ {
		s := span("claude", hash("bb22"), fmt.Sprintf("2026-04-0%d 10:00", d+1), 600)
		s.Turns, s.QuickReturns = 40, 38
		in = append(in, s)
	}
	r := Diagnose(in, Options{Location: loc})
	if r.Top == nil || r.Top.ID != PainBabysitting {
		t.Fatalf("top = %+v, pains = %+v", r.Top, r.Pains)
	}
	// 114/120 = 0.95, over 0.50 = 1.90.
	if r.Top.Score != 1.9 || !strings.Contains(r.Top.Evidence, "114 of 120 measured turns (95%); project bb220000 had the most, 114.") {
		t.Fatalf("babysitting = %+v", *r.Top)
	}
}

func TestIneligiblePainsRankLastAndNoTopWithoutData(t *testing.T) {
	r := Diagnose(nil, Options{Location: loc})
	if r.Top != nil || r.Recommendation != nil || len(r.Pains) != len(painOrder) {
		t.Fatalf("empty = %+v", r)
	}
	for i, p := range r.Pains {
		if p.Eligible || p.Score != 0 || p.ID != painOrder[i] {
			t.Fatalf("pain %d = %+v", i, p)
		}
	}
	if !strings.Contains(Text(r), "Not enough local history") {
		t.Fatal(Text(r))
	}
}

func TestRankingIsDeterministic(t *testing.T) {
	in := stalledFixture()
	first, _ := json.Marshal(Diagnose(in, Options{Location: loc}))
	for i := 0; i < 5; i++ {
		rev := make([]wrapped.SessionMeta, len(in))
		for j := range in {
			rev[(j*7+i)%len(in)] = in[j]
		}
		again, _ := json.Marshal(Diagnose(rev, Options{Location: loc}))
		if string(again) != string(first) {
			t.Fatalf("order changed the result:\n%s\n%s", first, again)
		}
	}
}

func TestNamesOnlyWithOptIn(t *testing.T) {
	in := stalledFixture()
	hidden := Diagnose(in, Options{Location: loc})
	data, _ := json.Marshal(hidden)
	if strings.Contains(string(data)+Text(hidden), "clientproj") {
		t.Fatal("folder name shown without --show-names")
	}
	shown := Diagnose(in, Options{Location: loc, ShowNames: true})
	if shown.Recommendation.ProjectName != "clientproj" || !strings.Contains(shown.Top.Evidence, "Project clientproj (3f2a9c1e) spanned") {
		t.Fatalf("names = %+v / %q", shown.Recommendation, shown.Top.Evidence)
	}
	if !strings.Contains(Text(shown), "project clientproj (3f2a9c1e)") {
		t.Fatal(Text(shown))
	}
}

func claudeRecord(uuid, kind, when, cwd, text string) string {
	b, _ := json.Marshal(map[string]any{"type": kind, "uuid": uuid, "timestamp": time.UnixMilli(ms(when)).UTC().Format(time.RFC3339), "cwd": cwd,
		"message": map[string]any{"role": kind, "id": "m" + uuid, "model": "claude-fixture", "content": text}})
	return string(b)
}

// TestNoPathInOutput reads real-format logs whose folder sits under a home
// path, and checks neither output mode prints any part of the path except
// the base name, and that only with the opt-in.
func TestNoPathInOutput(t *testing.T) {
	home := t.TempDir()
	cwd := "/Users/fixture-person/secret-area/clientproj"
	for d := 1; d <= 9; d++ {
		day := fmt.Sprintf("2026-02-%02d", d*3)
		lines := []string{
			claudeRecord(fmt.Sprintf("u%d", d), "user", day+" 09:00", cwd, "alpha bravo charlie"),
			claudeRecord(fmt.Sprintf("a%d", d), "assistant", day+" 09:01", cwd, "zebra reply"),
			claudeRecord(fmt.Sprintf("v%d", d), "user", day+" 09:02", cwd, "delta echo"),
			claudeRecord(fmt.Sprintf("b%d", d), "assistant", day+" 09:40", cwd, "zebra reply"),
		}
		file := filepath.Join(home, ".claude/projects/p1", fmt.Sprintf("sess-%d.jsonl", d))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, names := range []bool{false, true} {
		sessions := wrapped.CollectSessions(home, wrapped.SessionOptions{Year: 2026, Location: loc, FolderNames: names})
		if len(sessions) != 9 || sessions[0].Project == "" {
			t.Fatalf("sessions = %+v", sessions)
		}
		r := Diagnose(sessions, Options{Location: loc, ShowNames: names})
		if r.Top == nil || r.Top.ID != PainStalled {
			t.Fatalf("top = %+v", r.Top)
		}
		data, _ := json.Marshal(r)
		out := string(data) + Text(r)
		for _, bad := range []string{"/Users/", "fixture-person", "secret-area", cwd, home, "alpha", "zebra", "delta"} {
			if strings.Contains(out, bad) {
				t.Fatalf("names=%v: output contains %q:\n%s", names, bad, out)
			}
		}
		if strings.Contains(out, "clientproj") != names {
			t.Fatalf("names=%v: base name shown = %v", names, !names)
		}
	}
}

func TestOfflineCountsOnlyMidTurnStops(t *testing.T) {
	var in []wrapped.SessionMeta
	p := hash("cc33")
	for d := 1; d <= 6; d++ {
		s := span("pi", p, fmt.Sprintf("2026-05-%02d 22:00", d), 30)
		s.Unfinished = d%2 == 0 // three of six were cut off
		in = append(in, s)
	}
	r := Diagnose(in, Options{Location: loc})
	var off Pain
	for _, x := range r.Pains {
		if x.ID == PainOffline {
			off = x
		}
	}
	// The newest session has nothing after it: 5 stops, 2 cut mid-turn
	// (the sixth was cut but is the newest), below the minimum of 3.
	if off.Eligible || off.Counts["stops_before_offline"] != 5 || off.Counts["cut_mid_turn"] != 2 {
		t.Fatalf("offline = %+v", off)
	}
	in = append(in, span("pi", p, "2026-05-08 22:00", 30))
	r = Diagnose(in, Options{Location: loc})
	if r.Top == nil || r.Top.ID != PainOffline || r.Top.Score != 2.5 {
		t.Fatalf("top = %+v", r.Top)
	}
	if !strings.Contains(r.Top.Evidence, "3 of 6 sessions that ended before 6+ hours with no agent activity stopped mid-turn (50%") {
		t.Fatal(r.Top.Evidence)
	}
}

func TestSerialShareAndAgentCount(t *testing.T) {
	p := hash("dd44")
	in := []wrapped.SessionMeta{
		span("codex", p, "2026-06-01 09:00", 300),
		span("codex", p, "2026-06-01 09:00", 300), // two at once: peak 2
		span("codex", p, "2026-06-02 09:00", 600),
	}
	r := Diagnose(in, Options{Location: loc})
	var serial Pain
	for _, x := range r.Pains {
		if x.ID == PainSerial {
			serial = x
		}
	}
	// Active 900 minutes, 600 of them solo: 67% / 80% = 0.83.
	if !serial.Eligible || serial.Counts["active_minutes"] != 900 || serial.Counts["solo_minutes"] != 600 || serial.Score != 0.83 {
		t.Fatalf("serial = %+v", serial)
	}
	if r.Recommendation == nil || r.Recommendation.Agents != 3 {
		t.Fatalf("recommendation = %+v", r.Recommendation)
	}
}
