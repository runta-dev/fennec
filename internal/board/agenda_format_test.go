package board

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project's agenda as the person shaped it (FEN-484, #772–#790): Goal
// on top, then Recently done, Now, Next, Later; nested tasks; thread keys
// only at the end of Recently done's and Now's second-level items.
const agendaInFormat = `# Agenda

## OKR
- [ ] O1 可靠交付
  - [ ] KR1 人工恢复次数：3 → 1 (baseline: 5)
  - [ ] KR2 离线恢复通过实测
## 进行中
- [ ] [O1·KR1] 自动恢复中断任务
  - [ ] 重试中断任务 (FEN-468)
## 接下来
- [ ] [O1·KR2] 验证手机离线恢复
## 暂缓
## 已交付
- [x] [O1·KR1] 人工恢复从 5 次降到 3 次
  - [x] 重连恢复 (FEN-480)
`

// An agenda written before FEN-484: older titles, flat long sentences,
// references in the text.
const agendaBefore = `# Agenda

## Direction

- Tiles for the delivery app: serve map tiles to the delivery app's riders and dispatchers, fast and cheap, from our own servers instead of the vendor's paid API (#12, TIL-3)
- Keep the bill under $200 a month (#40)

## Focus

- p95 tile latency under 50 ms (TIL-8)

## Dirty work

- [ ] Cache headers missing on 404s (TIL-9)

## Not now

- Vector tiles (#55)
`

func TestAgendaSections(t *testing.T) {
	if got := strings.Join(AgendaTitles("zh"), " / "); got != "OKR / 进行中 / 接下来 / 暂缓 / 已交付" {
		t.Fatal(got)
	}
	if got := strings.Join(AgendaTitles("en"), " / "); got != "OKR / Working / Next / Backlog / Shipped" {
		t.Fatal(got)
	}
	if got := strings.Join(AgendaTitles("fr"), " / "); got != "OKR / Working / Next / Backlog / Shipped" {
		t.Fatal("an unknown language is English:", got)
	}
	for head, want := range map[string]string{
		"目标": AgendaGoal, "Goals": AgendaGoal, "Goal": AgendaGoal,
		"当前优先级": AgendaNow, "Priorities": AgendaNow, "现在": AgendaNow, "Now": AgendaNow,
		"进行中": AgendaWorking, "Working": AgendaWorking,
		"后续里程碑": AgendaNext, "Upcoming milestones": AgendaNext, "接下来": AgendaNext, "Next": AgendaNext,
		"暂缓": AgendaLater, "Backlog": AgendaLater, "Deferred": AgendaLater, "以后": AgendaLater, "Later": AgendaLater,
		"已交付": AgendaDone, "Shipped": AgendaDone, "最近完成": AgendaDone, "recently done": AgendaDone,
	} {
		if role, legacy := AgendaRole(head); role != want || legacy != (want == AgendaGoal || want == AgendaNow) {
			t.Errorf("%s: %q %v", head, role, legacy)
		}
	}
	// The older pre-FEN-484 titles are still read, for the migration.
	for head, want := range map[string]string{"Direction": AgendaGoal, "方向": AgendaGoal, "Focus": AgendaNow, "Current priorities": AgendaNow,
		"Dirty work": AgendaWorking, "Routines": AgendaWorking, "Not now": AgendaLater, "Parking lot": AgendaLater} {
		if role, legacy := AgendaRole(head); role != want || !legacy {
			t.Errorf("%s: %q %v", head, role, legacy)
		}
	}
	if role, legacy := AgendaRole("OKR (2026-12-04 → 2026-12-17)"); role != AgendaNow || !legacy {
		t.Fatalf("dated OKR heading must migrate: %q %v", role, legacy)
	}
	if role, legacy := AgendaRole("OKR"); role != AgendaNow || legacy {
		t.Fatalf("plain OKR heading is current: %q %v", role, legacy)
	}
	if role, _ := AgendaRole("Users"); role != "" {
		t.Fatal(role)
	}
}

func TestAgendaItemAndThreads(t *testing.T) {
	text, task, done, ok := AgendaItem("  - [x] 改成增量加载，列表一秒内出来 (FEN-483)")
	if text != "改成增量加载，列表一秒内出来" || !task || !done || !ok {
		t.Fatal(text, task, done, ok)
	}
	if text, task, _, ok := AgendaItem("- 给 owner agent 换模型"); text != "给 owner agent 换模型" || task || !ok {
		t.Fatal(text, task, ok)
	}
	if got := AgendaThreads("  - [ ] 两件事 (FEN-1, FEN-22)"); strings.Join(got, ",") != "FEN-1,FEN-22" {
		t.Fatal(got)
	}
	if got := AgendaThreads("- [ ] 没有线程"); got != nil {
		t.Fatal(got)
	}
}

// What makes an agenda one to rewrite, and that the person's own agenda
// is not.
func TestAgendaOldFormat(t *testing.T) {
	if why := AgendaOldFormat(agendaInFormat); why != "" {
		t.Fatalf("current format: %s", why)
	}
	for _, body := range []string{agendaBefore, "## Goals\n- Long term direction\n## Priorities\n- [ ] Ship\n", "## Direction\n- Direction\n"} {
		if why := AgendaOldFormat(body); !strings.Contains(why, "older section titles") {
			t.Fatalf("legacy must migrate: %s", why)
		}
	}
	for _, body := range []string{"## Working\n- [ ] Unlinked initiative\n", "## OKR\n- [ ] O1 Ship\n  - [ ] KR1 One result\n", "## Next\n- [ ] [O1·KR1] Thread list (FEN-1)\n", "## Shipped\n- [x] Result\n## Working\n- [ ] Work\n"} {
		if why := AgendaOldFormat(body); why == "" {
			t.Fatalf("invalid format accepted: %s", body)
		}
	}
}

// The rules every owner agent gets: the order, nesting, checkboxes, short
// lines, meaningful top-level items and where thread keys go.
func TestAgendaFormatRules(t *testing.T) {
	f := AgendaFormat()
	for _, want := range []string{
		"OKR / Working / Next / Backlog / Shipped", "OKR / 进行中 / 接下来 / 暂缓 / 已交付",
		"Only human confirmation", "two or three children", "[O1·KR1]", "no separate maintenance bucket",
		"seven days", "retain every goal", "never drop", "baseline", "two spaces per level",
	} {
		if !strings.Contains(f, want) {
			t.Errorf("format lacks %q", want)
		}
	}
	if strings.Contains(f, "{") || strings.Contains(f, "Focus") || strings.Contains(f, "Dirty work") {
		t.Fatalf("placeholders or older sections left:\n%s", f)
	}
	// The example in the rules is in the format itself.
	ex := f[strings.Index(f, "Example:"):]
	if why := AgendaOldFormat(ex); why != "" {
		t.Fatalf("the example breaks the rules: %s", why)
	}
}

// A new project's agenda is the template in the person's language.
func TestAgendaTemplateLanguage(t *testing.T) {
	s := testStore(t)
	en, _ := s.CreateProject(Project{Name: "Tiles"})
	if c, err := s.Agenda(en.ID); err != nil || !strings.Contains(c.Body, "## OKR\n\n## Working\n\n## Next\n\n## Backlog\n\n## Shipped\n") {
		t.Fatalf("%q %v", c.Body, err)
	}
	zh, _ := s.CreateProject(Project{Name: "Kiln"})
	os.Remove(filepath.Join(s.KnowledgePath(zh.ID), AgendaDoc+".md"))
	if _, err := s.PostMain(zh.ID, "shiqimei", "议程格式太乱了，改成嵌套的 TODO 列表树", false); err != nil {
		t.Fatal(err)
	}
	c, err := s.Agenda(zh.ID)
	if err != nil || !strings.Contains(c.Body, "## OKR\n\n## 进行中\n\n## 接下来\n\n## 暂缓\n\n## 已交付\n") {
		t.Fatalf("%q %v", c.Body, err)
	}
	if AgendaOldFormat(c.Body) != "" {
		t.Fatal("the template is not in the format")
	}
	if AgendaLang("Make the agenda a nested todo tree") != "en" || AgendaLang("议程改成 nested TODO tree") != "zh" || AgendaLang() != "en" {
		t.Fatal("language")
	}
}
