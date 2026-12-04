package main

// Thread messages, in the person's language (the project's threads are in
// Chinese). Allow-listed in cmd/check-english.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// pushWords: the line reports a push or merge, in English or Chinese
// (ThreadOfMirror).
var pushWords = regexp.MustCompile(`push|推|合入|并入|merged|landed|on main|到 main|commit `)

type finding struct {
	Run     Run
	Good    string
	Commits int
	Unit    Unit
	Res     Result
	Command string // what the bisection ran
	Subject string // the first bad commit's subject
	LogDir  string
	Reason  string // why it could not be located
	Env     bool   // an environment failure, or no green run to start from
}

// envWords: a job failed because of where it ran, not the code under test.
var envWords = regexp.MustCompile(`(?i)operation not permitted|permission denied|no space left|read-only file system|could not resolve host|runner (has|was|is) (lost|offline|shutdown)|the operation was canceled|failed to open: .*lock`)

func reproBlock(f finding, sha string) string {
	if f.Command == "" {
		return "没有复现命令：日志里没有测试名，checks.json 也没有这个任务，按上面的任务日志排查。"
	}
	where := "云电脑或 Linux worker"
	if f.Unit.Platform == "macos" {
		where = "Jarvis（macOS）"
	}
	sub := ""
	if f.Unit.Submodules {
		sub = " --submodules"
	}
	return fmt.Sprintf("复现（%s）：\n```\ngit checkout %s\nfennec-terminal build-exec --platform %s%s -- sh -c '%s'\n```",
		where, short(sha), f.Unit.Platform, sub, strings.ReplaceAll(f.Command, "'", `'\''`))
}

func header(f finding) string {
	b := &strings.Builder{}
	fmt.Fprintf(b, "失败：%s\n", f.Unit.Title())
	fmt.Fprintf(b, "nightly：%s（%s，main %s；上次绿 %s）\n", f.Run.URL, f.Run.Workflow, short(f.Run.SHA), short(f.Good))
	if f.Unit.JobURL != "" {
		fmt.Fprintf(b, "任务日志：%s\n", f.Unit.JobURL)
	}
	if len(f.Unit.Log) > 0 {
		lines := f.Unit.Log
		if len(lines) > 12 {
			lines = lines[len(lines)-12:]
		}
		fmt.Fprintf(b, "日志摘录：\n```\n%s\n```\n", strings.Join(lines, "\n"))
	}
	return b.String()
}

func bisectLine(f finding) string {
	return fmt.Sprintf("二分：%d 个提交，%d 次探测，%s；探测日志在云电脑 %s",
		f.Commits, len(f.Res.Probes), (time.Duration(f.Res.Seconds) * time.Second).Round(time.Second), f.LogDir)
}

// sendBackBody: the failure goes back to the thread whose commit broke it.
func sendBackBody(f finding, thread int, key string) string {
	return fmt.Sprintf("nightly 测试失败，二分定位到本线程的提交 %s（%s）：%s 失败、它的上一个提交 %s 通过，各复核一次。\n\n%s\n%s\n\n%s\n\n请修复后直接推 main。如果判断不是这个提交引起的，在这里写明证据。（%s-%d nightly 自动二分）",
		short(f.Res.FirstBad), f.Subject, short(f.Res.FirstBad), short(f.Res.Parent), header(f), bisectLine(f), reproBlock(f, f.Res.FirstBad), key, 817)
}

// fileBody: a located failure whose commit names no thread, or one that
// could not be located.
func fileTitle(f finding) string {
	return clip("nightly 失败："+f.Unit.Title(), 78)
}

func fileBody(f finding, key string) string {
	b := &strings.Builder{}
	if f.Res.Status == Located {
		fmt.Fprintf(b, "nightly 测试失败，二分定位到提交 %s（%s），提交信息和线程记录里都没有对应线程，所以新开这一单。%s 失败、上一个提交 %s 通过，各复核一次。\n\n",
			short(f.Res.FirstBad), f.Subject, short(f.Res.FirstBad), short(f.Res.Parent))
	} else {
		fmt.Fprintf(b, "nightly 测试失败，没能自动定位到提交（%s）。范围：%s..%s，共 %d 个提交。\n\n", f.Reason, short(f.Good), short(f.Run.SHA), f.Commits)
	}
	b.WriteString(header(f))
	if len(f.Res.Probes) > 0 {
		b.WriteString("\n" + bisectLine(f) + "\n")
	}
	sha := f.Res.FirstBad
	if sha == "" {
		sha = f.Run.SHA
	}
	fmt.Fprintf(b, "\n%s\n\n修好后推 main，下一次 nightly 通过即可。（%s-817 nightly 自动二分）", reproBlock(f, sha), key)
	return b.String()
}

func againBody(f finding, key string) string {
	return "同一失败在新的 nightly 又出现了，交回这一单。\n\n" + fileBody(f, key)
}

// flakyBody lists flaky failures for the one thread that collects them.
func flakyBody(fs []finding, counts map[string]int, key string) string {
	b := &strings.Builder{}
	b.WriteString("nightly 里这些失败二分结果不稳定（同一提交时过时挂，或在失败的提交上重跑通过），判为 flaky，没有退回任何线程。请让它们稳定下来，但不要放宽到测不出真实问题。\n")
	for _, f := range fs {
		fmt.Fprintf(b, "\n- %s（第 %d 次判为 flaky）\n  nightly：%s（main %s）\n  探测：", f.Unit.Title(), counts[f.Unit.Sig()], f.Run.URL, short(f.Run.SHA))
		for i, p := range f.Res.Probes {
			if i > 0 {
				b.WriteString("，")
			}
			fmt.Fprintf(b, "%s %s", short(p.SHA), p.Outcome)
		}
		fmt.Fprintf(b, "\n  复现：`%s`（--platform %s）", f.Command, f.Unit.Platform)
	}
	fmt.Fprintf(b, "\n\n（%s-817 nightly 自动二分）", key)
	return b.String()
}

const (
	reasonNoGreen   = "这个 nightly 之前没有通过的记录，没有二分起点"
	reasonNotAnc    = "上次绿的提交不在这次的历史上"
	reasonNoCommand = "日志里没有测试名，也没有这个任务的复现命令"
	reasonInfra     = "探测没能跑起来（没有空闲机器或源码同步失败）"
	reasonTimeout   = "一小时内没有二分完"
	reasonEnv       = "日志是环境或 runner 问题，不是代码回归"
)

const flakyTitle = "nightly flaky 测试汇总"

func envTitle(r Run) string {
	return clip(fmt.Sprintf("nightly 环境修复：%s（run %d）", r.Workflow, r.ID), 78)
}

// envBody: one message for a run whose failures come from the environment
// or that has no green run to bisect from.
func envBody(r Run, fs []finding, noGreen bool, key string) string {
	b := &strings.Builder{}
	if noGreen {
		fmt.Fprintf(b, "%s 还没有通过过的记录，没有二分起点；下面的失败按环境或 runner 问题处理，合成这一单，不按任务拆开。\n\n", r.Workflow)
	} else {
		b.WriteString("下面的失败日志是环境或 runner 问题（权限、磁盘、网络、runner 掉线），不是代码回归，没有二分，合成这一单。\n\n")
	}
	fmt.Fprintf(b, "nightly：%s（main %s）\n", r.URL, short(r.SHA))
	for _, f := range fs {
		fmt.Fprintf(b, "\n- %s", f.Unit.Title())
		if f.Unit.JobURL != "" {
			fmt.Fprintf(b, "：%s", f.Unit.JobURL)
		}
		lines := f.Unit.Log
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		if len(lines) > 0 {
			fmt.Fprintf(b, "\n```\n%s\n```", strings.Join(lines, "\n"))
		}
	}
	fmt.Fprintf(b, "\n\n修好环境后手动触发一次 %s，通过后二分就有起点了。（%s-817 nightly 自动二分）", r.Workflow, key)
	return b.String()
}

func runAgainBody(r Run) string {
	return fmt.Sprintf("nightly 自动二分：这个 run（%s）已经由本单跟进，二分不再另开单。下面是它的判断：\n\n", r.URL)
}
