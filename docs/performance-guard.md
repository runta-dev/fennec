# Performance guard (FEN-600, FEN-648)

Two automated guards keep Fennec Desktop, Menubar, cloud board, and Mac→cloud
network operations fast.

**On every push (CI, Linux):** `make test-board-performance` times the cloud
board operations behind project listing, channel paging, thread list & detail,
sending + long-poll wake, Mark done status changes, Routines, and Roadmap on a
synthetic board sized like a real account (30 projects, 500-message channel with
~1.7 KB messages, 300 threads). Any median or worst time over budget fails CI.

**Every night (cloud computer, `perf-guard.timer`, 04:10 UTC+8):**
`scripts/perf-guard/nightly.sh` measures `origin/main` end to end and appends to
history. It needs no interactive account and wakes no owner agent.

1. **Cloud-local board (`board.*`)**, on a copy of the live board. Posts and
   status toggles run only against the copy; the live board is never written.
2. **Desktop UI (`desktop.*`)**, on Jarvis in a separate background Desktop
   process using an isolated channel cache and a preview fixture generated from
   the board copy (real project count, channel lengths, threads, and a synthetic
   pending form message, with no network). Sends hold the board reply for 3 s so
   optimistic bubbles must appear without waiting.
3. **Menubar UI (`menubar.*`)**, on Jarvis in an isolated background
   non-activating `NSPanel` + `WKWebView` (`FENNEC_MENUBAR_BENCH`), measuring
   cold load and repeated popup open-to-interactive without stealing focus or
   touching the running daemon.
4. **Mac local & Mac → cloud network (`mac.*`)**, when the Mac is online.
   Separates local daemon replica reads (`mac.local_daemon_ms`) from Mac→cloud
   TTFB (`mac.ttfb_ms`), network RTT (`mac.network_rtt_ms`), and per-operation
   round trips over the resident stream (`project_list`, `channel_head`,
   `channel_page`, `older_page`, `thread_list`, `thread_detail`, `routines`,
   `roadmap`, and safe 404 write probes for `send` and `mark_done`).
   Each read is the one the Desktop makes over the cloud link: `thread_list`
   is the Queue's first `/requests/index` page (FEN-665; the whole
   `/requests` list, ~1 MB on a busy project, is read from the Mac's replica,
   and over the link took ~5.5 s), `channel_page` the bare `last/30` page.
   Cloud egress is paced (bulk ~96 KB/s), so a Mac→cloud read costs about
   one round trip plus its gzipped size at that rate: keep payloads small.

## Pass / fail rules

- **Threshold (p95):** any metric whose `p95` exceeds its budget fails
  immediately (`kind: "budget"`).
- **Regression (median, 2 consecutive runs):** if a metric's median is more than
  **20%** (+ noise slack) slower than the median of the last five clean runs:
  - 1st consecutive slow run: recorded in `warnings` (`regression_pending`).
  - 2nd consecutive slow run: fails the run (`kind: "regression"`) and names the
    commit range `since..until`.
- **Missing required metric:** any missing `desktop.*`, `menubar.*`, or
  `board.*` metric fails (`kind: "missing"`). `mac.*` metrics are skipped when
  the Mac is offline.

## Results location and format (for Routines)

Results are stored on the cloud computer in `~/.fen/perf-guard/`:

- `latest.md`:
  - **Line 1** is a single-line status summary for automated monitoring:
    - `STATUS: PASS | commit=<sha8> | 0 failed | <N> checks`
    - `STATUS: FAIL | commit=<sha8> | <K> failed: <metric1>, <metric2>`
  - Followed by failure/warning bullets (metric, ms, budget/baseline,
    `slow since <good>..<bad>`) and a full Markdown table (`Check | Category |
    Median | p95 | Worst | Budget | Status`).
- `latest.json`: machine-readable JSON with top-level `"status_line"`, `"run"`
  (`passed`, `status_line`, `medians`, `p95`, `worst`, `counts`, `failed[]`,
  `warnings[]`, `skipped[]`), `"provenance"`, and `"notes"`.
- `history.jsonl`: append-only JSONL, one `Run` object per execution.
- `runs/<timestamp>.json`: immutable per-run JSON snapshots.
- `raw-board.json`, `raw-desktop.json`, `raw-menubar.json`, `raw-mac.json`:
  latest raw component reports with full sample arrays and provenance.
- Systemd journal: `journalctl -u perf-guard`.

## Running manually

```sh
go build -o /tmp/perf-guard ./scripts/perf-guard
/tmp/perf-guard fixture -home <copy> -out fixture.json
/tmp/perf-guard board -home <copy> -out board.json -source <sha>
/tmp/perf-guard desktop -binary .../fennec-desktop -fixture fixture.json -dir /tmp/pg -out desktop.json -source <sha>
FENNEC_MENUBAR_BENCH=/tmp/menubar.json FENNEC_MENUBAR_BENCH_SOURCE=<sha> .../Fennec.app/Contents/MacOS/Fennec
/tmp/perf-guard mac -ssh Shiqis-MacBook-Pro.local -project <id> -out mac.json
/tmp/perf-guard judge -results ~/.fen/perf-guard -source <sha> board.json desktop.json menubar.json mac.json
```
