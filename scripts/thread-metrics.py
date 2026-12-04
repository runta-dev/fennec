#!/usr/bin/env python3
"""Thread efficiency metrics for one project (FEN-815).

Read-only: it only reads the board's request files and never changes a
thread. It prints one line of JSON with stable field names, for the owner
agent's daily monitor:

    python3 scripts/thread-metrics.py [--project FEN] [--days 7]
        [--board ~/.fen/board] [--now 2026-12-04T00:00:00Z]

The board keeps no status history, so each thread's timeline is rebuilt from
what the request records: Created, its runs (started, finished, end state),
the agent's `thread progress` messages, the person's messages and Done at.
Times are seconds unless a field name says hours.

Definitions:

- Window: the last --days days ending at --now. A thread is "closed in the
  window" when its Done at (else an agent Closure's At) falls in it.
- Shelved threads are excluded from every closed-thread metric: done while
  the agent never handed it over (no run ended resolved and no agent
  Closure), e.g. Stop then done, or marked done straight from needs-you or
  failed. Their count is reported.
- lead time: Created -> Done at.
- Waiting, inside a thread's life [Created, Done at]:
  * needs_you: from the end of a run that ended you, asking, stalled,
    failed, stopped, unknown, input_unknown or not_started, to the next
    run's start (or Done at).
  * ci / build / verify / other: from an agent progress message (an agent
    message of a run, posted before that run reported) to the next message
    of the thread or the run's end. The bucket comes from the message text:
    CI first, then build/install, then verification resources; anything
    else is "other". Progress messages exist since FEN-802 (2026-12-03), so
    older waits inside a run are not seen.
  * wait = needs_you + ci + build + verify (the KR's buckets). review (a run
    ended resolved, until Done at or the next run) and dispatch (Created to
    the first run's start) are reported apart and not counted as waiting.
  wait_share is pooled (total waiting / total lifetime); wait_share_median
  is the median of per-thread shares.
- review -> done: the last run that ended resolved before Done at, from its
  end to Done at. Threads the agent closed itself (no review) are left out.
- Rescues by the person (events in the window). The owner agent and the
  board patrol post thread follow-ups under the person's name, so a thread
  message's author does not say who wrote it. What is certainly the person:
  * channel_rescues: the person's own messages in the project channel that
    chase stuck or slow threads (stuck / still not done / no progress /
    retry / wrongly failed ...; see RESCUE_TALK), and
  * session_nudges: what the person typed straight into a running thread's
    session (in_session) that reads like a nudge (NUDGE_RE).
  rescues = channel_rescues + session_nudges.
- auto_rescues: thread follow-ups (under the person's name, not form
  responses) posted after the latest run ended stuck (failed, stalled,
  stopped, unknown, input_unknown, not_started): nearly all are the owner
  agent or the board patrol picking the thread up again.
- restarts_without_message: runs started with no message in the 30 s before
  them, after a run that did not end in review (Retry, StopRetry,
  preparation auto-retry). The board does not record who retried.
- A reopen (done -> needs you) leaves no record and is not counted.
- done_time_unknown: resolved threads updated in the window with no Done at
  (done before FEN-632 recorded it, 2026-12-03 00:30 (UTC+8)); left out.
"""

import argparse
import datetime as dt
import glob
import json
import os
import re
import statistics
import sys

AGENTS = {"claude", "codex", "pi", "opencode", "kimi", "zcode", "cursor", "grok", "agy", "inkwell"}
NON_PEOPLE = {"system", "owner", "fennec"}
NEEDS_YOU_ENDS = {"you", "asking", "stalled", "failed", "stopped", "unknown", "input_unknown", "not_started"}
STUCK_ENDS = NEEDS_YOU_ENDS - {"you", "asking"}

CI_RE = re.compile(r"\bCI\b|GitHub Actions|workflow run|\bgh run\b|Check run|Check job|run \d{8,}", re.I)
BUILD_RE = re.compile(r"build|构建|编译|装包|安装|install|打包|package|cargo|xcodebuild|go test|测试运行|compile", re.I)
VERIFY_RE = re.compile(r"worker|jarvis|capacity|容量|simulator|模拟器|\bMac\b|MacBook|relay|验证|验收|设备|slot|排队|offline|离线|资源|admission", re.I)
NUDGE_RE = re.compile(r"卡|还没|怎么样|进度|好了吗|完成了吗|继续|重试|再试|别停|停了|没反应|这么慢|stuck|retry|still|continue|status\?|any update", re.I)
RESCUE_TALK = re.compile(r"卡住|卡在|卡了|都卡|卡\s*\d|还没(好|做完|完成|动|回|装)|没动静|没反应|没回(报|复)|停住|停了|捞|重试|督促|retry|stuck|啥.{0,4}进度|什么进度|进度(怎么样|如何|了)|(看下|看看).{0,12}进度|怎么还没|误报|又失败|这么慢", re.I)
THREAD_REF = re.compile(r"\bFEN-(\d+)\b")


def parse_time(s):
    if not s:
        return None
    s = s.rstrip("Z")
    frac = ""
    if "." in s:
        s, frac = s.split(".", 1)
    t = dt.datetime.strptime(s, "%Y-%m-%dT%H:%M:%S")
    if frac:
        t += dt.timedelta(microseconds=int((frac + "000000")[:6]))
    return t.replace(tzinfo=dt.timezone.utc)


def is_person(m):
    if m.get("agent") or m.get("external"):
        return False
    author = (m.get("author") or "").strip().lower()
    if not author or author in NON_PEOPLE:
        return False
    head = re.split(r"[\s(（:：]", author, 1)[0]
    return head not in AGENTS


def find_project(board, wanted):
    for path in glob.glob(os.path.join(board, "projects", "*", "project.json")):
        try:
            with open(path) as f:
                p = json.load(f)
        except (OSError, ValueError):
            continue
        if p.get("deleted"):
            continue
        if wanted in (p.get("id"), p.get("key")) or wanted.lower() == (p.get("key") or "").lower():
            return os.path.dirname(path), p
    sys.exit("thread-metrics: no project %r under %s" % (wanted, board))


def load_requests(project_dir):
    out = []
    for path in glob.glob(os.path.join(project_dir, "requests", "*.json")):
        try:
            with open(path) as f:
                r = json.load(f)
        except (OSError, ValueError):
            continue
        if not r.get("deleted"):
            out.append(r)
    return out


def done_time(r):
    if r.get("status") != "resolved":
        return None
    t = parse_time(r.get("done_at"))
    if t is None and r.get("closed"):
        t = parse_time(r["closed"].get("at"))
    return t


def runs_of(r):
    runs = []
    for run in r.get("runs") or []:
        start = parse_time(run.get("started"))
        if start is None:
            continue
        runs.append((start, parse_time(run.get("finished")), run.get("state", ""), run.get("id", "")))
    runs.sort(key=lambda x: x[0])
    return runs


def bucket(body):
    if CI_RE.search(body):
        return "ci"
    if BUILD_RE.search(body):
        return "build"
    if VERIFY_RE.search(body):
        return "verify"
    return "other"


def timeline(r, end):
    """Seconds per bucket over [Created, end]."""
    created = parse_time(r["created"])
    spans = {k: 0.0 for k in ("needs_you", "ci", "build", "verify", "other", "review", "dispatch")}

    def add(key, a, b):
        a, b = max(a, created), min(b, end)
        if b > a:
            spans[key] += (b - a).total_seconds()

    runs = runs_of(r)
    msgs = sorted((parse_time(m.get("at")), m) for m in r.get("messages") or [] if m.get("at"))
    if runs:
        add("dispatch", created, runs[0][0])
    for i, (start, fin, state, rid) in enumerate(runs):
        nxt = runs[i + 1][0] if i + 1 < len(runs) else end
        run_end = fin or nxt
        for j, (at, m) in enumerate(msgs):
            if m.get("run_id") != rid or not m.get("agent") or not (start <= at < run_end - dt.timedelta(seconds=1)):
                continue
            later = [t for t, _ in msgs[j + 1:] if t > at]
            add(bucket(m.get("body", "")), at, min([run_end] + later))
        if fin is None:
            continue
        if state == "resolved":
            add("review", fin, nxt)
        elif state in NEEDS_YOU_ENDS:
            add("needs_you", fin, nxt)
    return spans


def quantile(values, q):
    if not values:
        return None
    v = sorted(values)
    k = (len(v) - 1) * q
    lo = int(k)
    hi = min(lo + 1, len(v) - 1)
    return v[lo] + (v[hi] - v[lo]) * (k - lo)


def hours(x):
    return None if x is None else round(x / 3600, 2)


def thread_rescues(r, since, now):
    """session_nudges, auto_rescues, restarts_without_message of one thread."""
    runs = runs_of(r)
    msgs = r.get("messages") or []
    nudges = auto = 0
    for m in msgs[1:]:
        at = parse_time(m.get("at"))
        if at is None or not (since <= at <= now) or not is_person(m):
            continue
        body = m.get("body") or ""
        if body.startswith("Form response:") or body.startswith("<hc"):
            continue
        if m.get("in_session"):
            if NUDGE_RE.search(body):
                nudges += 1
            continue
        before = [run for run in runs if run[0] <= at]
        if before:
            _, fin, state, _ = before[-1]
            if fin is not None and fin <= at and state in STUCK_ENDS:
                auto += 1
    restarts = 0
    times = [parse_time(m.get("at")) for m in msgs]
    for prev, run in zip(runs, runs[1:]):
        start = run[0]
        if not (since <= start <= now) or prev[2] == "resolved":
            continue
        if not any(t is not None and dt.timedelta(0) <= start - t <= dt.timedelta(seconds=30) for t in times):
            restarts += 1
    return nudges, auto, restarts


def channel_messages(board, project_id):
    """The project channel's messages: the daily history files plus the live
    channel, each message once."""
    base = os.path.join(board, "main", "projects", project_id)
    seen, out = set(), []
    for path in sorted(glob.glob(os.path.join(base, "messages", "*.json"))) + [os.path.join(base, "channel.json")]:
        try:
            with open(path) as f:
                data = json.load(f)
        except (OSError, ValueError):
            continue
        for m in data.get("messages", []) if isinstance(data, dict) else data:
            key = (m.get("id"), m.get("at"))
            if key not in seen:
                seen.add(key)
                out.append(m)
    return out


def channel_rescues(board, project_id, since, now):
    count, refs = 0, set()
    for m in channel_messages(board, project_id):
        at = parse_time(m.get("at"))
        if at is None or not (since <= at <= now) or m.get("system") or m.get("agent"):
            continue
        if (m.get("author") or "").strip().lower() in NON_PEOPLE:
            continue
        body = m.get("body") or ""
        if RESCUE_TALK.search(body):
            count += 1
            refs.update(int(n) for n in THREAD_REF.findall(body))
    return count, refs


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--board", default=os.environ.get("FENNEC_BOARD", os.path.expanduser("~/.fen/board")))
    ap.add_argument("--project", default="FEN", help="project key or id (default FEN)")
    ap.add_argument("--days", type=float, default=7)
    ap.add_argument("--now", help="window end, RFC 3339 (default: now)")
    args = ap.parse_args()

    now = parse_time(args.now) if args.now else dt.datetime.now(dt.timezone.utc)
    since = now - dt.timedelta(days=args.days)
    project_dir, project = find_project(args.board, args.project)
    requests = load_requests(project_dir)

    lead, review_to_done, shares = [], [], []
    totals = {k: 0.0 for k in ("needs_you", "ci", "build", "verify", "other", "review", "dispatch")}
    life_total = 0.0
    closed = shelved = agent_closed = 0
    nudges = auto = restarts = unknown = 0
    lead_person = []
    for r in requests:
        n, a, s = thread_rescues(r, since, now)
        nudges += n
        auto += a
        restarts += s

        done = done_time(r)
        if done is None:
            updated = parse_time(r.get("updated"))
            if r.get("status") == "resolved" and updated is not None and since <= updated <= now:
                unknown += 1
            continue
        if not (since <= done <= now):
            continue
        runs = runs_of(r)
        handed_over = any(state == "resolved" and fin is not None for _, fin, state, _ in runs)
        if not handed_over and not r.get("closed"):
            shelved += 1
            continue
        closed += 1
        created = parse_time(r["created"])
        life = (done - created).total_seconds()
        lead.append(life)
        if not r.get("trigger"):
            lead_person.append(life)
        spans = timeline(r, done)
        for k, v in spans.items():
            totals[k] += v
        life_total += life
        wait = spans["needs_you"] + spans["ci"] + spans["build"] + spans["verify"]
        if life > 0:
            shares.append(wait / life)
        if r.get("closed"):
            agent_closed += 1
        else:
            ends = [fin for _, fin, state, _ in runs if state == "resolved" and fin is not None and fin <= done]
            if ends:
                review_to_done.append((done - max(ends)).total_seconds())

    talk, rescued = channel_rescues(args.board, project["id"], since, now)

    def share(key):
        return round(totals[key] / life_total, 4) if life_total else None

    wait_total = totals["needs_you"] + totals["ci"] + totals["build"] + totals["verify"]
    out = {
        "schema": 1,
        "project": project.get("key") or project.get("id"),
        "window_start": since.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "window_end": now.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "window_days": args.days,
        "closed_threads": closed,
        "shelved_excluded": shelved,
        "lead_time_median_hours": hours(quantile(lead, 0.5)),
        "lead_time_p90_hours": hours(quantile(lead, 0.9)),
        "lead_time_median_hours_person_filed": hours(quantile(lead_person, 0.5)),
        "lead_time_p90_hours_person_filed": hours(quantile(lead_person, 0.9)),
        "done_time_unknown": unknown,
        "wait_share": round(wait_total / life_total, 4) if life_total else None,
        "wait_share_median": round(quantile(shares, 0.5), 4) if shares else None,
        "wait_share_needs_you": share("needs_you"),
        "wait_share_ci": share("ci"),
        "wait_share_build": share("build"),
        "wait_share_verify": share("verify"),
        "wait_share_other_progress": share("other"),
        "review_share": share("review"),
        "dispatch_share": share("dispatch"),
        "review_to_done_median_hours": hours(quantile(review_to_done, 0.5)),
        "review_to_done_p90_hours": hours(quantile(review_to_done, 0.9)),
        "review_to_done_threads": len(review_to_done),
        "agent_closed_threads": agent_closed,
        "rescues": talk + nudges,
        "channel_rescues": talk,
        "session_nudges": nudges,
        "rescued_threads": sorted(rescued),
        "auto_rescues": auto,
        "restarts_without_message": restarts,
    }
    print(json.dumps(out, ensure_ascii=False, separators=(",", ":")))


if __name__ == "__main__":
    main()
