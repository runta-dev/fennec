package wrapped

import (
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Every fixture below is synthetic.

func claudeLine(kind, uuid, when, extra string) string {
	return `{"sessionId":"s","type":"` + kind + `","uuid":"` + uuid + `","timestamp":"` + at(when) + `",` + extra + `}`
}

func claudeModelReply(uuid, id, when, model string) string {
	return claudeLine("assistant", uuid, when, `"message":{"id":"`+id+`","model":"`+model+`","content":[{"type":"text","text":"zebra"}]}`)
}

func TestModelUse(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/s.jsonl"),
		withSession(claudeUser("u1", "2026-08-30 10:00", "one"), "s"),
		claudeModelReply("a1", "m1", "2026-08-30 10:01", "claude-fixture-1"),
		claudeModelReply("a2", "m1", "2026-08-30 10:01", "claude-fixture-1"), // another block of m1
		claudeModelReply("a3", "m2", "2026-09-02 10:02", "claude-fixture-2"),
		claudeModelReply("a4", "m3", "2026-09-02 10:03", "claude-fixture-2"),
		claudeModelReply("a5", "m4", "2026-09-02 10:04", "<synthetic>"))
	write(t, filepath.Join(home, ".codex/sessions/2026/09/01/rollout-x.jsonl"),
		codexLine("session_meta", "2026-09-01 09:00", `{"id":"x"}`),
		codexLine("turn_context", "2026-09-01 09:00", `{"model":"gpt-fixture","turn_id":"t1"}`),
		codexLine("turn_context", "2026-09-01 09:00", `{"model":"gpt-fixture","turn_id":"t1"}`), // same turn
		codexUser("2026-09-01 09:00", "go"),
		codexLine("turn_context", "2026-09-01 09:30", `{"model":"gpt-fixture","turn_id":"t2"}`))
	cursorStore(t, home, map[string]string{
		"composerData:c1":    `{"createdAt":1}`,
		"bubbleId:c1:b1":     `{"type":1,"createdAt":"` + at("2026-09-03 11:00") + `","text":"hi","modelInfo":{"modelName":"cursor-fixture"}}`,
		"bubbleId:c1:b2":     `{"type":1,"createdAt":"` + at("2026-09-03 11:10") + `","text":"again"}`,
		"bubbleId:c1:b3":     `{"type":2,"createdAt":"` + at("2026-09-03 11:11") + `","text":"ok"}`,
		"composerData:other": `{"createdAt":1}`,
	})
	write(t, filepath.Join(home, ".kimi-code/sessions/w/session_1/agents/main/wire.jsonl"),
		`{"type":"context.append_message","agentId":"main","message":{"role":"user","content":[{"type":"text","text":"hello"}],"origin":{"kind":"user"}},"time":`+strconv.FormatInt(ms("2026-09-04 10:00"), 10)+`}`)

	r, _ := collect(t, home)
	c := r.Agents["claude"].Models
	if c == nil || c.Uses != 3 || c.CountedPer != "reply" || c.Top != "claude-fixture-2" ||
		!reflect.DeepEqual(c.TopByMonth, map[string]string{"2026-08": "claude-fixture-1", "2026-09": "claude-fixture-2"}) {
		t.Fatalf("claude models %+v", c)
	}
	if x := r.Agents["codex"].Models; x == nil || x.Uses != 2 || x.CountedPer != "turn" || x.ByModel["gpt-fixture"] != 2 {
		t.Fatalf("codex models %+v", x)
	}
	if u := r.Agents["cursor"].Models; u == nil || u.Uses != 1 || u.Top != "cursor-fixture" {
		t.Fatalf("cursor models %+v", u)
	}
	if k, ok := r.Agents["kimi"]; !ok || k.Models != nil || !contains(k.Unavailable, "models") {
		t.Fatalf("kimi %+v", k)
	}
	total := r.Total.Models
	if total.Uses != 6 || total.Top != "claude-fixture-2" && total.Top != "gpt-fixture" ||
		total.TopByMonth["2026-09"] != "claude-fixture-2" || total.TopByMonth["2026-08"] != "claude-fixture-1" {
		t.Fatalf("total %+v", total)
	}
	// A tie goes to the name first in sort order.
	if total.Top != "claude-fixture-2" {
		t.Fatalf("tie %s", total.Top)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestPainSignals(t *testing.T) {
	home := t.TempDir()
	// Claude Code: an interruption, an API error, a failed tool, a 3-hour
	// gap, and a last record that is the person's (unfinished).
	write(t, filepath.Join(home, ".claude/projects/p/s.jsonl"),
		withSession(claudeUser("u1", "2026-10-01 09:00", "start"), "s"),
		claudeLine("assistant", "a1", "2026-10-01 09:01", `"message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"true"}}]}`),
		claudeLine("user", "r1", "2026-10-01 09:02", `"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"x"}]}`),
		claudeLine("user", "i1", "2026-10-01 09:03", `"message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}`),
		claudeLine("assistant", "e1", "2026-10-01 09:04", `"isApiErrorMessage":true,"message":{"id":"m2","model":"<synthetic>","content":[{"type":"text","text":"x"}]}`),
		claudeUser("u2", "2026-10-01 12:30", "back later"))
	// Codex: an aborted turn, an errored turn, a failed command, an MCP
	// error, and a finished last turn.
	write(t, filepath.Join(home, ".codex/sessions/2026/10/02/rollout-y.jsonl"),
		codexLine("session_meta", "2026-10-02 09:00", `{"id":"y"}`),
		codexLine("turn_context", "2026-10-02 09:00", `{"model":"gpt-fixture","turn_id":"t1"}`),
		codexUser("2026-10-02 09:00", "go"),
		codexLine("response_item", "2026-10-02 09:01", `{"type":"function_call","name":"shell","arguments":"{}","call_id":"c1"}`),
		codexLine("event_msg", "2026-10-02 09:01", `{"type":"item_completed","item":{"type":"CommandExecution","status":"failed","exit_code":1}}`),
		codexLine("event_msg", "2026-10-02 09:01", `{"type":"item_completed","item":{"type":"CommandExecution","status":"completed","exit_code":0}}`),
		codexLine("event_msg", "2026-10-02 09:02", `{"type":"item_completed","item":{"type":"McpToolCall","status":"completed","result":{"isError":true}}}`),
		codexLine("event_msg", "2026-10-02 09:03", `{"type":"turn_aborted","reason":"interrupted","turn_id":"t1"}`),
		codexUser("2026-10-02 09:05", "again"),
		codexLine("event_msg", "2026-10-02 09:06", `{"type":"task_complete","turn_id":"t2","error":{"message":"x"}}`),
		codexUser("2026-10-02 09:07", "once more"),
		codexLine("event_msg", "2026-10-02 09:08", `{"type":"task_complete","turn_id":"t3"}`))
	// Cursor: an aborted conversation ending on a tool still loading, and
	// tools that errored and were cancelled.
	cursorStore(t, home, map[string]string{
		"composerData:c1": `{"createdAt":1,"status":"aborted"}`,
		"bubbleId:c1:b1":  `{"type":1,"createdAt":"` + at("2026-10-03 10:00") + `","text":"hi"}`,
		"bubbleId:c1:b2":  `{"type":2,"createdAt":"` + at("2026-10-03 10:01") + `","toolFormerData":{"status":"error"}}`,
		"bubbleId:c1:b3":  `{"type":2,"createdAt":"` + at("2026-10-03 10:02") + `","toolFormerData":{"status":"cancelled"}}`,
		"bubbleId:c1:b4":  `{"type":2,"createdAt":"` + at("2026-10-03 10:03") + `","toolFormerData":{"status":"loading"}}`,
		"composerData:c2": `{"createdAt":1,"status":"completed"}`,
		"bubbleId:c2:b1":  `{"type":1,"createdAt":"` + at("2026-10-04 10:00") + `","text":"hi"}`,
		"bubbleId:c2:b2":  `{"type":2,"createdAt":"` + at("2026-10-04 10:01") + `","text":"done"}`,
	})
	// Pi: a failed tool result, an aborted turn and an errored turn.
	piMsg := func(id, when, message string) string {
		return `{"type":"message","id":"` + id + `","timestamp":"` + at(when) + `","message":` + message + `}`
	}
	write(t, filepath.Join(home, ".pi/agent/sessions/s/p.jsonl"),
		piMsg("e1", "2026-10-05 10:00", `{"role":"user","content":[{"type":"text","text":"hi"}]}`),
		piMsg("e2", "2026-10-05 10:01", `{"role":"assistant","model":"pi-fixture","stopReason":"toolUse","content":[{"type":"toolCall","name":"bash","arguments":{"command":"true"}}]}`),
		piMsg("e3", "2026-10-05 10:02", `{"role":"toolResult","isError":true,"content":[{"type":"text","text":"x"}]}`),
		piMsg("e4", "2026-10-05 10:03", `{"role":"assistant","model":"pi-fixture","stopReason":"aborted","content":[]}`),
		piMsg("e5", "2026-10-05 10:04", `{"role":"user","content":[{"type":"text","text":"again"}]}`),
		piMsg("e6", "2026-10-05 10:05", `{"role":"assistant","model":"pi-fixture","stopReason":"error","errorMessage":"x","content":[]}`))

	r, _ := collect(t, home)
	want := map[string]map[string]int{
		"claude": {SignalInterrupted: 1, SignalErrorTurns: 1, SignalUnfinished: 1, SignalLongGaps: 1, SignalToolCalls: 1, SignalToolErrors: 1},
		"codex":  {SignalInterrupted: 1, SignalErrorTurns: 1, SignalUnfinished: 0, SignalLongGaps: 0, SignalToolCalls: 1, SignalToolErrors: 2},
		"cursor": {SignalInterrupted: 1, SignalUnfinished: 1, SignalLongGaps: 0, SignalToolCalls: 3, SignalToolErrors: 1, SignalCancelled: 1},
		"pi":     {SignalInterrupted: 1, SignalErrorTurns: 1, SignalUnfinished: 0, SignalLongGaps: 0, SignalToolCalls: 1, SignalToolErrors: 1},
	}
	for agent, signals := range want {
		if got := r.Agents[agent].Signals; !reflect.DeepEqual(got, signals) {
			t.Errorf("%s signals %v, want %v", agent, got, signals)
		}
		if !contains(r.Agents[agent].Unavailable, "signals."+SignalTimeouts) {
			t.Errorf("%s timeouts not unavailable", agent)
		}
	}
	if r.Total.Signals[SignalToolErrors] != 5 || r.Total.Signals[SignalInterrupted] != 4 {
		t.Fatalf("total %v", r.Total.Signals)
	}
}

func TestOverlap(t *testing.T) {
	m := func(minute int) int64 { return int64(minute) * time.Minute.Milliseconds() }
	sessions := []taggedSession{
		{"codex", session{times: []int64{m(0), m(20), m(40)}}},             // 0-40
		{"codex", session{times: []int64{m(30), m(50)}}},                   // 30-50, same agent
		{"cursor", session{times: []int64{m(45), m(60), m(200), m(210)}}},  // 45-60 and 200-210
		{"claude", session{times: []int64{m(60), m(70)}}},                  // touches cursor at 60: no overlap
		{"claude", session{times: []int64{m(300)}}},                        // one record: no window
		{"codex", session{times: []int64{m(100), m(105), m(140), m(150)}}}, // 100-105, 140-150 (gap > 30)
	}
	o := computeOverlap(sessions)
	want := &Overlap{ActiveMinutes: 60 + 10 + 5 + 10 + 10, SerialMinutes: 95 - 15, SerialPercent: 84, OverlapMinutes: 10 + 5, ParallelMinutes: 0, CrossAgentMinutes: 5,
		MaxSessions: 2, MaxAgents: 2, Sessions: 5, Overlapping: 3, CrossAgent: 2,
		ByAgent: map[string]OverlapCount{"codex": {3, 2, 1}, "cursor": {1, 1, 1}, "claude": {1, 0, 0}}}
	if !reflect.DeepEqual(o, want) {
		t.Fatalf("overlap %+v\nwant %+v", o, want)
	}
	// Three concurrent sessions: 0-40, 10-30, 15-25 gives 40 active minutes,
	// 20 minutes with 2+ sessions (10-30), and 10 minutes with 3+ sessions (15-25).
	three := computeOverlap([]taggedSession{
		{"claude", session{times: []int64{m(0), m(20), m(40)}}},
		{"cursor", session{times: []int64{m(10), m(30)}}},
		{"codex", session{times: []int64{m(15), m(25)}}},
	})
	if three.ActiveMinutes != 40 || three.SerialMinutes != 20 || three.OverlapMinutes != 20 || three.ParallelMinutes != 10 || three.MaxSessions != 3 {
		t.Fatalf("three-way overlap %+v", three)
	}
	if computeOverlap(nil) != nil {
		t.Fatal("overlap without sessions")
	}
}

func TestTurnTimes(t *testing.T) {
	m := func(minute int) int64 { return int64(minute) * time.Minute.Milliseconds() }
	events := []event{
		{m(0), 'u', false}, {m(1), 't', false}, {m(2), 'u', false}, // sent mid-turn
		{m(4), 'a', false}, {m(5), 'e', false},
		{m(6), 'u', false}, // came back after 1 minute: turn 5, wait 1
		{m(8), 'a', false}, {m(8), 'e', false},
		{m(40), 'u', false}, // 32-minute wait after a 2-minute turn
		{m(41), 'a', false},
	}
	steered, turns, waits := turnTimes(events, "ends")
	if steered != 1 || !reflect.DeepEqual(turns, []int64{m(5), m(2)}) || !reflect.DeepEqual(waits, []int64{m(1), m(32)}) {
		t.Fatalf("ends: %d %v %v", steered, turns, waits)
	}
	// With marked steering, an unmarked message mid-turn starts a new turn.
	events[2].steer = false
	if steered, turns, _ := turnTimes(events, "marked"); steered != 0 || len(turns) != 3 {
		t.Fatalf("marked: %d %v", steered, turns)
	}
	a := summarizeAttention("codex", []session{{events: events}})
	if a.Turns != 2 || *a.Steered != 1 || a.QuickReturns != 1 || a.LongWaits != 1 || a.MedianTurnSec != 120 || a.MedianWaitSec != 60 {
		t.Fatalf("attention %+v", a)
	}
	if a := summarizeAttention("agy", []session{{events: events}}); a.Steered != nil {
		t.Fatal("agy steering")
	}
}

func TestHabits(t *testing.T) {
	at := func(text string) int64 {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", text, loc)
		return tm.UnixMilli()
	}
	words := func(first int) []int { return []int{first, 10, 10} }
	a, b := projectKey("folder", "/fixture/a"), projectKey("folder", "/fixture/b")
	sessions := []taggedSession{
		// Folder a: three sessions over three calendar days; the first
		// stops at night and the folder resumes the next day.
		{"codex", session{times: []int64{at("2026-10-01 22:00"), at("2026-10-01 23:00")}, project: a, userWords: words(10)}},
		{"claude", session{times: []int64{at("2026-10-02 09:00"), at("2026-10-02 10:00")}, project: a, userWords: words(80)}},
		{"codex", session{times: []int64{at("2026-10-03 09:30"), at("2026-10-03 09:40")}, project: a, userWords: words(12)}},
		// Folder b: one session, a long opening; another agent is active
		// one hour after it ends, so it is not an offline stop.
		{"pi", session{times: []int64{at("2026-10-05 08:00"), at("2026-10-05 09:00")}, project: b, userWords: words(60)}},
		// No folder.
		{"cursor", session{times: []int64{at("2026-10-05 10:00")}, userWords: words(5)}},
	}
	h := computeHabits(sessions, loc)
	if p := h.Projects; !reflect.DeepEqual(p, &Projects{Sessions: 4, Folders: 2, Restarted: 1, MultiDay: 1, MultiDaySessions: 3, DaySpans: []int{3}}) {
		t.Fatalf("projects %+v", p)
	}
	// Ends before 6 quiet hours: 10-01 23:00 (next day resumes), 10-02 10:00
	// (next day resumes), 10-03 09:40 (later, folder a has nothing after),
	// and the cursor session at the very end.
	if o := h.Offline; !reflect.DeepEqual(o, &Offline{GapHours: 6, EndsBefore: 4, ResumedNextDay: 2, WithFolder: 3}) {
		t.Fatalf("offline %+v", o)
	}
	// Median of 15 messages is 10: long openings need 50+ words and 30+.
	if r := h.Reexplain; !reflect.DeepEqual(r, &Reexplain{MedianWords: 10, FirstMessages: 5, LongOpenings: 2, Continuations: 2,
		ContinuationLongOpening: 1, Fresh: 2, FreshLongOpening: 1}) {
		t.Fatalf("reexplain %+v", r)
	}
	if projectKey("folder", "") != "" || len(a) != 64 || a == b {
		t.Fatal("project key")
	}
}

// The working folder never reaches the report, only its counts.
func TestFolderNeverWritten(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".codex/sessions/2026/10/02/rollout-z.jsonl"),
		codexLine("session_meta", "2026-10-02 09:00", `{"id":"z","cwd":"/fixture/secret-folder"}`),
		codexUser("2026-10-02 09:00", "go"), codexUser("2026-10-03 09:00", "again"))
	r, data := collect(t, home)
	if strings.Contains(string(data), "secret-folder") || r.Habits == nil || r.Habits.Projects.Folders != 1 {
		t.Fatalf("folder leaked or missing: %s", data)
	}
	if strings.Contains(string(data), projectKey("folder", "/fixture/secret-folder")) {
		t.Fatal("folder hash written")
	}
}
