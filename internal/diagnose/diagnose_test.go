package diagnose

import (
	"encoding/json"
	"errors"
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

var ids int

// span is a folder-backed session active every 5 minutes from start.
func span(agent, project, start string, minutes int) wrapped.SessionMeta {
	ids++
	m := wrapped.SessionMeta{Agent: agent, ID: fmt.Sprintf("sess-%03d", ids), Project: project, FolderBacked: true, UserWords: []int{8, 5}}
	for i := 0; i <= minutes; i += 5 {
		m.Times = append(m.Times, ms(start)+int64(i)*time.Minute.Milliseconds())
	}
	return m
}

func find(r Result, id string) Pain {
	for _, p := range r.Pains {
		if p.ID == id {
			return p
		}
	}
	return Pain{}
}

// stalledFixture: one folder restarted on many days, plus a bare Cursor
// workspace that is interrupted even more but is not a real folder.
func stalledFixture() []wrapped.SessionMeta {
	var out []wrapped.SessionMeta
	p := hash("3f2a9c1e")
	for d := 0; d < 6; d++ {
		for _, h := range []string{"09:00", "14:00"} {
			s := span("codex", p, fmt.Sprintf("2026-03-%02d %s", 1+d*2, h), 20)
			s.Turns, s.QuickReturns, s.FolderName = 10, 1, "clientproj"
			s.Unfinished = h == "14:00" && d < 2
			out = append(out, s)
		}
	}
	for d := 0; d < 4; d++ {
		for _, h := range []string{"08:00", "11:00", "15:00", "19:00"} {
			s := span("cursor", hash("ee99"), fmt.Sprintf("2026-04-%02d %s", 1+d, h), 10)
			s.FolderBacked = false
			out = append(out, s)
		}
	}
	return out
}

func TestStalledCountsInterruptionsAndPrefersFolders(t *testing.T) {
	r := Diagnose(stalledFixture(), Options{Location: loc})
	if r.Top == nil || r.Top.ID != PainStalled {
		t.Fatalf("top = %+v", r.Top)
	}
	// 11 restarts (each after 2h+) and 2 unfinished over 6 days = 2.17 a day.
	want := "Project 3f2a9c1e was interrupted 13 times over 6 active days (2.2 a day): 11 restarts after a 2h+ break, 0 pauses of 2h+ inside a session, 2 sessions left unfinished."
	if r.Top.Evidence != want {
		t.Fatalf("evidence = %q\nwant      %q", r.Top.Evidence, want)
	}
	if r.Top.Value != 2.17 || r.Top.Threshold != StallPerDay || r.Top.Score != 1.08 || r.Top.Rank != 1 {
		t.Fatalf("top = %+v", *r.Top)
	}
}

func TestDefaultOutputIsAdviceAndFennecIsOptIn(t *testing.T) {
	r := Diagnose(stalledFixture(), Options{Location: loc})
	text := Text(r)
	for _, want := range []string{"What it means:", "What you can change:", "Rules-file line", "NOTES.md", "Did the top pain hit? yes / partly / no", "Your real biggest pain, in one line:", fennecLines[PainStalled]} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
	if r.Fennec != nil || strings.Contains(text, "fen launch") || strings.Count(text, "Fennec") != 1 {
		t.Fatalf("default output is selling:\n%s", text)
	}
	f := Diagnose(stalledFixture(), Options{Location: loc, Fennec: true})
	if f.Fennec == nil || f.Fennec.Agent != "codex" || f.Fennec.Project != "3f2a9c1e" || !strings.Contains(Text(f), "fen launch codex") {
		t.Fatalf("fennec = %+v\n%s", f.Fennec, Text(f))
	}
}

func TestWatchingTheAgentAndItsDetector(t *testing.T) {
	var in []wrapped.SessionMeta
	for d := 0; d < 3; d++ {
		s := span("claude", hash("bb22"), fmt.Sprintf("2026-04-0%d 10:00", d+1), 600)
		s.Turns, s.QuickReturns = 40, 38
		base := ms(fmt.Sprintf("2026-04-0%d 10:00", d+1))
		minute := time.Minute.Milliseconds()
		s.Messages = []wrapped.MessageMeta{
			{Index: 0, At: base, AgentDone: base + 5*minute, NextAt: base + 6*minute}, // back in 1 minute
			{Index: 1, At: base + 6*minute, AgentDone: base + 10*minute, NextAt: base + 40*minute},
			{Index: 2, At: base + 40*minute},
		}
		in = append(in, s)
	}
	r := Diagnose(in, Options{Location: loc, Fennec: true})
	if r.Top == nil || r.Top.ID != PainBabysitting || r.Top.Score != 1.9 || r.Top.Value != 0.95 {
		t.Fatalf("top = %+v", r.Top)
	}
	if r.FlaggedTurns[PainBabysitting] != 3 || !strings.Contains(r.Fennec.Why, "does not send a notification") {
		t.Fatalf("flags = %v, fennec = %+v", r.FlaggedTurns, r.Fennec)
	}
	prompt := AgentPrompt(r)
	if !strings.Contains(prompt, "claude sess-") || !strings.Contains(prompt, " turn 0 "+PainBabysitting) || strings.Contains(prompt, " turn 1 ") {
		t.Fatal(prompt)
	}
}

func TestEmptyAndRanks(t *testing.T) {
	r := Diagnose(nil, Options{Location: loc})
	if r.Top != nil || r.Fennec != nil || r.FennecLine != "" || len(r.Pains) != len(painOrder) {
		t.Fatalf("empty = %+v", r)
	}
	for i, p := range r.Pains {
		if p.Eligible || p.Score != 0 || p.Rank != i+1 || p.Threshold == 0 {
			t.Fatalf("pain %d = %+v", i, p)
		}
	}
	data, _ := json.Marshal(r)
	for _, key := range []string{`"value":`, `"threshold":`, `"score":`, `"rank":`, `"accuracy_check":["Did the top pain hit?`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("json lacks %s: %s", key, data)
		}
	}
}

func TestReexplainHasNoFennecLine(t *testing.T) {
	var in []wrapped.SessionMeta
	for d := 1; d <= 6; d++ {
		s := span("pi", hash("cc33"), fmt.Sprintf("2026-05-%02d 10:00", d), 20)
		s.UserWords = []int{80, 4, 4, 4}
		in = append(in, s)
	}
	r := Diagnose(in, Options{Location: loc})
	if r.Top == nil || r.Top.ID != PainReexplain || r.FennecLine != "" || strings.Contains(Text(r), "Fennec") {
		t.Fatalf("top = %+v\n%s", r.Top, Text(r))
	}
	if r.FlaggedTurns[PainReexplain] != 5 {
		t.Fatalf("flags = %v", r.FlaggedTurns)
	}
}

func TestDeterministic(t *testing.T) {
	in := stalledFixture()
	first, _ := json.Marshal(Diagnose(in, Options{Location: loc}))
	for i := 0; i < 5; i++ {
		rev := make([]wrapped.SessionMeta, len(in))
		for j := range in {
			rev[(len(in)-1-j+i)%len(in)] = in[j]
		}
		again, _ := json.Marshal(Diagnose(rev, Options{Location: loc}))
		if string(again) != string(first) {
			t.Fatalf("order changed the result:\n%s\n%s", first, again)
		}
	}
}

func TestNamesOnlyWithOptIn(t *testing.T) {
	hidden := Diagnose(stalledFixture(), Options{Location: loc, Fennec: true})
	data, _ := json.Marshal(hidden)
	if strings.Contains(string(data)+Text(hidden), "clientproj") {
		t.Fatal("folder name shown without --show-names")
	}
	shown := Diagnose(stalledFixture(), Options{Location: loc, ShowNames: true, Fennec: true})
	if shown.Fennec.ProjectName != "clientproj" || !strings.HasPrefix(shown.Top.Evidence, "Project clientproj was interrupted") {
		t.Fatalf("names = %+v / %q", shown.Fennec, shown.Top.Evidence)
	}
}

const goodPaste = `BEGIN FEN-DIAGNOSE v1
category: rerun the tests
count: 12
example: Asks the agent to run the test suite again after every small edit.
rule: After each change, run the tests and fix failures before reporting back.

category: restate project conventions
count: 5
example: Reminds the agent which formatting and naming style the project uses.
rule: Follow the conventions in this file without being reminded.
END FEN-DIAGNOSE`

func TestPasteStrict(t *testing.T) {
	cats, err := ParsePaste("\n" + goodPaste + "\n")
	if err != nil || len(cats) != 2 || cats[0].Count != 12 || cats[1].Name != "restate project conventions" {
		t.Fatalf("cats = %+v, err = %v", cats, err)
	}
	plain := MapPaste(cats, false, "codex")
	if !strings.Contains(plain[0].Advice, "verify this itself") || !strings.Contains(plain[1].Advice, "Write it down once") || strings.Contains(plain[0].Advice+plain[1].Advice, "fen ") {
		t.Fatalf("plain = %+v", plain)
	}
	fennec := MapPaste(cats, true, "codex")
	if !strings.Contains(fennec[0].Advice, "fen launch codex") || !strings.Contains(fennec[1].Advice, "fen attach") {
		t.Fatalf("fennec = %+v", fennec)
	}
	if text := PasteText(plain); !strings.Contains(text, "Did the top pain hit?") {
		t.Fatal(text)
	}
	bad := map[string]string{
		"chatter before":   "Sure! Here it is:\n" + goodPaste,
		"chatter after":    goodPaste + "\nHope this helps",
		"quote":            strings.Replace(goodPaste, "Asks the agent", `Says "run it again"`, 1),
		"path":             strings.Replace(goodPaste, "small edit", "edit in /Users/me/src", 1),
		"relative path":    strings.Replace(goodPaste, "small edit", "edit in src/app/main.go", 1),
		"url":              strings.Replace(goodPaste, "small edit", "edit https://example.com", 1),
		"key":              strings.Replace(goodPaste, "small edit", "edit with sk-abcdef123456", 1),
		"missing field":    strings.Replace(goodPaste, "count: 12\n", "", 1),
		"bad count":        strings.Replace(goodPaste, "count: 12", "count: many", 1),
		"extra field":      strings.Replace(goodPaste, "count: 5\n", "count: 5\nnote: hi\n", 1),
		"capital category": strings.Replace(goodPaste, "rerun the tests", "Rerun Tests", 1),
		"long example":     strings.Replace(goodPaste, "small edit.", "small edit"+strings.Repeat(" word", 20)+".", 1),
		"empty":            "",
	}
	for name, text := range bad {
		if _, err := ParsePaste(text); !errors.Is(err, ErrPaste) {
			t.Errorf("%s: accepted (err %v)", name, err)
		}
	}
}

func claudeRecord(uuid, kind, when, cwd, text string) string {
	b, _ := json.Marshal(map[string]any{"type": kind, "uuid": uuid, "timestamp": time.UnixMilli(ms(when)).UTC().Format(time.RFC3339), "cwd": cwd,
		"message": map[string]any{"role": kind, "id": "m" + uuid, "model": "claude-fixture", "content": text}})
	return string(b)
}

// TestNoPathInOutput reads real-format logs whose folder sits under a home
// path, and checks no output mode prints any part of the path or message
// text, and the base name only with the opt-in.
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
			claudeRecord(fmt.Sprintf("w%d", d), "user", day+" 13:00", cwd, "foxtrot"),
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
		r := Diagnose(sessions, Options{Location: loc, ShowNames: names, Fennec: true})
		if r.Top == nil {
			t.Fatalf("no top: %+v", r.Pains)
		}
		data, _ := json.Marshal(r)
		out := string(data) + Text(r) + AgentPrompt(r)
		for _, bad := range []string{"/Users/", "fixture-person", "secret-area", cwd, home, "alpha", "zebra", "delta", "foxtrot"} {
			if strings.Contains(out, bad) {
				t.Fatalf("names=%v: output contains %q:\n%s", names, bad, out)
			}
		}
		if strings.Contains(out, "clientproj") != names {
			t.Fatalf("names=%v: base name shown = %v", names, !names)
		}
	}
}
