# Performance guard (FEN-600)

Two guards keep Fennec's everyday operations fast.

**On every push (CI, Linux):** `make test-board-performance` times the cloud
board operations behind sending, opening and scrolling a channel and listing
projects and threads. It runs on a board the size of a real account: 30
projects, a full 500-message channel with ~1.7 KB messages, and 300 threads.
A median or worst time over its budget fails the build.

**Every night (cloud computer, `perf-guard.timer`, 04:10 UTC+8):**
`scripts/perf-guard/nightly.sh` measures `origin/main` end to end and keeps
a history. It needs no account and wakes no owner agent.

1. **Board**, on a copy of the real board. The copy receives the posts; the
   live board is never written.
2. **Desktop**, on Jarvis. A build of the commit runs as a separate
   background Desktop process: it never takes focus or touches anyone's
   window, drafts or selection. It reads a preview fixture made from the
   same board copy, so it has the account's real projects, channel lengths
   and threads, with no network. The board's answer to a send is held for
   3 s, so the bubble must appear without waiting for it.
3. **The Mac's send path**, when the Mac is online. `fen board-call` on the
   Mac sends a POST to a project that does not exist (404: nothing is stored
   and no agent wakes) and reads the channel head, through the daemon and
   the resident stream.

| Check (metric) | Budget (worst) |
| --- | ---: |
| Send: Enter to the message on screen (`desktop.send_to_bubble_ms`) | 200 ms |
| Open a cached channel (`desktop.open_channel_ms`) | 200 ms |
| Switch project (`desktop.switch_project_ms`) | 200 ms |
| Open a thread (`desktop.open_thread_ms`) | 300 ms |
| Open Sessions / Roadmap / Routines (`desktop.tab_*_ms`) | 250 ms |
| Scroll a long channel: worst / p95 frame (`desktop.scroll_*_frame_ms`) | 50 / 16.7 ms |
| Cold start to the first channel (`desktop.cold_start_ms`) | 3000 ms |
| Idle: animation frames per second (`desktop.idle_animation_frames_per_s`) | 0.5 |
| Idle: main-thread CPU (`desktop.idle_main_cpu_pct`) | 3 % |
| Board: store a sent message (`board.post_message_ms`) | 300 ms |
| Board: wake the channel's long poll (`board.wait_wakes_ms`) | 50 ms |
| Board: channel page / older page (`board.*_page_ms`) | 80 ms |
| Board: project list / thread list (`board.project_list_ms`, `board.thread_list_ms`) | 100 / 150 ms |
| Mac → cloud send round trip / channel read (`mac.*_ms`) | 1000 ms |

A run fails when a metric's worst sample is over budget, when its median is
more than 30% (and more than a small slack) above the median of the last
five good runs, or when an expected metric has no samples.

## Where the results are and how to read them

Results are in `~/.fen/perf-guard/` on the cloud computer:

- `latest.md`: the verdict, `PASS` or `FAIL`, in its first line. Each
  failure line gives the check, its value in ms, the budget or previous
  median, and the commit range where it slowed down: `slow since
  <last good>..<this run>`. A table of every check follows.
- `latest.json`: the same data, machine-readable (`run.passed`,
  `run.failed[]` with `metric`, `kind` (budget, regression or missing),
  `value_ms`, `limit_ms`, `baseline_ms`, `since`, `until`).
- `history.jsonl`: one line per run (commit, medians, worst values,
  failures). `runs/<time>.json` keeps every run, and `raw-*.json` keeps the
  last raw reports.
- The timer's journal: `journalctl -u perf-guard`.

To find the exact commit inside a `since..until` range, run the guard on
each commit: `scripts/perf-guard/nightly.sh <sha>`.

## Running parts by hand

```sh
go build -o /tmp/perf-guard ./scripts/perf-guard
/tmp/perf-guard fixture -home <copy> -out fixture.json   # preview fixture
/tmp/perf-guard board -home <copy> -out board.json       # board times
/tmp/perf-guard desktop -binary .../fennec-desktop -fixture fixture.json -dir /tmp/pg -out desktop.json  # macOS
/tmp/perf-guard judge -results /tmp/pg-results -source <sha> board.json desktop.json
```

The Desktop boundaries match docs/desktop-interaction-benchmark.md: from the
programmatic UI action to the CPU paint end of the frame that shows the
result. Thread and tab samples end when the real content, not its skeleton,
is drawn. The scroll sample is main-thread time per frame while the channel
moves 120 px a frame towards older messages, loading pages as it goes. The
cold start runs from process start to the first channel row drawn. The idle
sample comes 12 s after the last action and counts the animation frames the
window asks for itself. A count above zero means something animates forever:
FEN-600 found the Sessions list's fade doing this at the display rate.
