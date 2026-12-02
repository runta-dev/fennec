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

## 目标

- 把工作异步交给 agent：每个项目一个频道，owner agent 接需求、派线程、跟进、请人验收。
- Desktop 快而克制：空闲不占 CPU，操作不等待。

## 最近完成

- [x] 频道里线程的状态和按钮准确、统一
  - [x] 线程事件行的状态跟着线程实时更新 (FEN-480)
  - [x] 消息里的按钮统一成 Mark done 的样式 (FEN-477)
- [x] main 上的 CI 恢复通过
  - [x] make check 修好 (FEN-479)

## 现在

- [ ] Mac daemon 空闲 CPU 从约 5% 降到接近 0
  - [ ] 找出空闲时占 CPU 的来源并降下来 (FEN-468)
- [ ] 构建保持绿色，小问题及时修掉
  - [ ] overhead 测试在机器忙时偶发超时

## 接下来

- [ ] 定下衡量项目的指标，写进对应里程碑

## 以后

- 给 owner agent 换模型，先不动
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
	if got := strings.Join(AgendaTitles("zh"), " / "); got != "目标 / 当前优先级 / 进行中 / 后续里程碑 / 暂缓 / 已交付" {
		t.Fatal(got)
	}
	if got := strings.Join(AgendaTitles("en"), " / "); got != "Goals / Priorities / Working / Upcoming milestones / Backlog / Shipped" {
		t.Fatal(got)
	}
	if got := strings.Join(AgendaTitles("fr"), " / "); got != "Goals / Priorities / Working / Upcoming milestones / Backlog / Shipped" {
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
		if role, legacy := AgendaRole(head); role != want || legacy {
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
		t.Fatalf("an agenda in the format: %s", why)
	}
	if why := AgendaOldFormat("# Agenda\n\n## Goal\n\n## Recently done\n\n## Now\n\n## Next\n\n## Later\n"); why != "" {
		t.Fatalf("the empty template: %s", why)
	}
	why := AgendaOldFormat(agendaBefore)
	for _, want := range []string{"older section titles (Direction, Focus, Dirty work, Not now)", "lines with #N", "long sentences", "aren't \"- [ ]\" tasks"} {
		if !strings.Contains(why, want) {
			t.Errorf("old agenda: %q lacks %q", why, want)
		}
	}
	for name, c := range map[string]struct{ body, want string }{
		"ticks in Goal":         {"## 目标\n\n- [ ] 方向一\n", "checkboxes in Goal"},
		"a key on top":          {"## 现在\n\n- [ ] 议程视图 (FEN-482)\n", "thread key outside"},
		"a key in Next":         {"## 接下来\n\n- [ ] 指标\n  - [ ] 定下来 (FEN-9)\n", "thread key outside"},
		"a message number":      {"## 现在\n\n- [ ] 议程\n  - [ ] 改模板 #772\n", "lines with #N"},
		"a bare label":          {"## 现在\n\n- [ ] 维护\n  - [ ] flaky test (FEN-1)\n", "bare labels"},
		"Later before Now":      {"## 暂缓\n\n- a\n\n## 当前优先级\n\n- [ ] b\n", "out of order"},
		"Working before Now":    {"## 进行中\n\n- [ ] a\n\n## 当前优先级\n\n- [ ] b\n", "out of order"},
		"plain line in Working": {"## 进行中\n\n- 没有勾选框\n", "aren't \"- [ ]\" tasks"},
		"key on top in Working": {"## Working\n\n- [ ] Active work (FEN-1)\n", "thread key outside"},
		"Done in the middle":    {"## 当前优先级\n\n- [ ] a\n\n## 已交付\n\n- [x] b\n\n## 后续里程碑\n\n- [ ] c\n", "out of order"},
	} {
		if why := AgendaOldFormat(c.body); !strings.Contains(why, c.want) {
			t.Errorf("%s: %q lacks %q", name, why, c.want)
		}
	}
	// Existing 5-section agendas (FEN-484/FEN-557) and new 6-section agendas (FEN-628) all pass without rewrite.
	if why := AgendaOldFormat("# Agenda\n\n## 目标\n\n- 方向\n\n## 当前优先级\n\n- [ ] 事项\n\n## 后续里程碑\n\n- [ ] 下一步\n\n## 暂缓\n\n- 以后再看\n\n## 已交付\n\n- [x] 已完成\n"); why != "" {
		t.Fatalf("existing 5-section roadmap format rejected: %s", why)
	}
	if why := AgendaOldFormat("# Agenda\n\n## 目标\n\n- 方向\n\n## 当前优先级\n\n- [ ] 用户指定优先项\n  - [ ] 端到端验证 (FEN-1)\n\n## 进行中\n\n- [ ] Agent 推进成果\n  - [x] 子项一 (FEN-2)\n\n## 后续里程碑\n\n- [ ] 下一步\n\n## 暂缓\n\n- 以后再看\n\n## 已交付\n\n- [x] 已完成\n"); why != "" {
		t.Fatalf("new 6-section zh roadmap format rejected: %s", why)
	}
	if why := AgendaOldFormat("# Agenda\n\n## Goals\n\n- Direction\n\n## Priorities\n\n- [ ] User priority\n  - [ ] Verify end to end (FEN-1)\n\n## Working\n\n- [ ] Agent-driven outcome\n  - [x] Subtask (FEN-2)\n\n## Upcoming milestones\n\n- [ ] Milestone\n\n## Backlog\n\n- Later idea\n\n## Shipped\n\n- [x] Done\n"); why != "" {
		t.Fatalf("new 6-section en roadmap format rejected: %s", why)
	}
	if why := AgendaOldFormat("# Agenda\n\n## Goals\n\n- Direction\n\n## Priorities\n\n- [ ] Priority\n\n## Upcoming milestones\n\n- [ ] Milestone\n\n## Deferred\n\n- Later idea\n\n## Shipped\n\n- [x] Done\n"); why != "" {
		t.Fatalf("existing Deferred heading rejected: %s", why)
	}
}

// The rules every owner agent gets: the order, nesting, checkboxes, short
// lines, meaningful top-level items and where thread keys go.
func TestAgendaFormatRules(t *testing.T) {
	f := AgendaFormat()
	for _, want := range []string{
		"Goals / Priorities / Working / Upcoming milestones / Backlog / Shipped", "目标 / 当前优先级 / 进行中 / 后续里程碑 / 暂缓 / 已交付", "nested list",
		`"- [ ] " with its metric`, `indented two spaces`, "One thing per line", "reads on its own", `never a bare area`,
		"each second-level item ends with the thread", "Top-level items carry none", "no section carries message numbers (#N)",
		"two or three plain", "clear this section", "7 days", "move it whole into Shipped", "every language",
		"only outcomes the person explicitly named as priorities", "active outcomes the owner agent drives on its own",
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
	if c, err := s.Agenda(en.ID); err != nil || !strings.Contains(c.Body, "## Goals\n\n## Priorities\n\n## Working\n\n## Upcoming milestones\n\n## Backlog\n\n## Shipped\n") {
		t.Fatalf("%q %v", c.Body, err)
	}
	zh, _ := s.CreateProject(Project{Name: "Kiln"})
	os.Remove(filepath.Join(s.KnowledgePath(zh.ID), AgendaDoc+".md"))
	if _, err := s.PostMain(zh.ID, "shiqimei", "议程格式太乱了，改成嵌套的 TODO 列表树", false); err != nil {
		t.Fatal(err)
	}
	c, err := s.Agenda(zh.ID)
	if err != nil || !strings.Contains(c.Body, "## 目标\n\n## 当前优先级\n\n## 进行中\n\n## 后续里程碑\n\n## 暂缓\n\n## 已交付\n") {
		t.Fatalf("%q %v", c.Body, err)
	}
	if AgendaOldFormat(c.Body) != "" {
		t.Fatal("the template is not in the format")
	}
	if AgendaLang("Make the agenda a nested todo tree") != "en" || AgendaLang("议程改成 nested TODO tree") != "zh" || AgendaLang() != "en" {
		t.Fatal("language")
	}
}
