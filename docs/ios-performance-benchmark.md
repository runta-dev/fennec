# iOS Performance Benchmark & Nightly Guard (FEN-649)

This document describes Fennec iOS's performance benchmark inventory, full UI and network coverage, thresholds, and nightly regression guard.

## 1. Pre-existing iOS Performance Test Inventory

Before FEN-649, `ios/` had no `XCTest` `measure(...)` / `XCTMetric` benchmarks and no scheduled iOS performance guard:
- `ios/FennecTests/RoutineTests.swift`: one unit assertion checking notification sound trigger-to-play latency (`< 50 ms`).
- `ios/FennecTests/KnowledgeTests.swift`: one unit test simulating a 30 KB/s + 500 ms link for knowledge index first page (`< 2 s`).
- `ios/FennecUITests/`: 17 functional/screenshot UI tests with no latency or frame-rate tracking.

## 2. Benchmark Coverage & Measurement Boundaries

All benchmarks run against a real-account-scale fixture generated from a copy of `~/.fen/board` (or an equivalent synthetic dataset with 20 projects, 300 threads, and 500 channel messages when run standalone). The live board is never modified.

### UI Operations (`ios/FennecUITests/IOSLaunchPerformanceUITests.swift` & `ios/FennecTests/IOSPerformanceBenchmarkTests.swift`)
- **Launch & Sign-In** (out-of-process `XCUIApplication` on iOS Simulator, 5 iterations after 1 warmup):
  - `ios.cold_start_ms`: launch dispatch to the second display-link tick after the loaded home search button appears. The app records the ready timestamp; the runner checks the kernel process-start timestamp to reject stale markers. This includes launch dispatch, process creation, fixture loading, data decoding and initial layout. It excludes XCTest work after the home is already ready.
  - `ios.cold_start_xctest_wall_ms`: retained diagnostic of the original launch-to-accessibility-poll wall time, including automation session setup, XCTest idle waits and polling delays. It has no separate budget.
  - `ios.warm_start_ms`: backgrounded app reactivation (`press(.home)` -> `activate()`) to interactive home screen.
  - `ios.post_login_first_screen_ms`: sign-in completion tap to interactive home screen with real-scale projects loaded.
- **Interactive Views & Scroll** (in-process `UIHostingController` + `CATransaction.flush()` + `CADisplayLink` frame commit inside `Fennec.app` on iOS Simulator, 7 iterations after 1 warmup):
  - `ios.open_channel_cold_ms` / `ios.open_channel_warm_ms`: opening `RoutineChannelView` uncached vs warm cache.
  - `ios.switch_project_ms`: switching between the two largest projects in `QueuesView`.
  - `ios.send_to_screen_ms` / `ios.send_to_server_ack_ms`: sending a message to optimistic on-screen render vs server confirmation reconciled.
  - `ios.open_thread_ms`: opening `RequestThreadView` to full thread messages rendered.
  - `ios.scroll_p95_frame_ms`, `ios.scroll_worst_frame_ms`, `ios.scroll_hitch_ratio_pct`: scrolling a long channel (up to 160 rich markdown messages) while `CADisplayLink` measures every frame interval against the 16.7 ms (60 Hz) budget.
  - `ios.open_roadmap_ms`: opening Roadmap (`AgendaView`).
  - `ios.open_settings_ms`: opening Project Settings (`QueueSettingsView`).
  - `ios.form_submit_ms`: submitting an inline `MessageFormView` to settled confirmation state.
  - `ios.foreground_refresh_ms`: foreground return `QueueStore.refresh()` to updated home list frame commit.

### Network Operations (`ios/FennecTests/IOSPerformanceBenchmarkTests.swift`)
- **Normal profile** (11 iterations after 1 warmup, pure iOS `QueueStore` decode + state merge + transport):
  - `ios.net_project_list_ms`, `ios.net_channel_first_page_ms`, `ios.net_channel_older_page_ms`, `ios.net_thread_list_ms`, `ios.net_thread_detail_ms`, `ios.net_send_message_ms`, `ios.net_status_change_ms`.
- **Weak 3G profile** (5 iterations after 1 warmup, deterministic Network Link Conditioner 3G model: 150 ms RTT, 100 KB/s bandwidth cap, ±15 ms jitter):
  - `ios.net_weak_project_list_ms`, `ios.net_weak_channel_page_ms`, `ios.net_weak_thread_list_ms`, `ios.net_weak_thread_detail_ms`, `ios.net_weak_send_message_ms`, `ios.net_weak_status_change_ms`.

The weak-link model charges response transfer against encoded bytes for GETs and uncompressed bytes for mutations, matching the mobile SSH command policy. It includes local compression-model work and JSON decoding; it is not a live remote-server benchmark. GET commands request the versioned `br1` lossless payload from `board-call`, retaining the existing gzip shell wrapper for compatibility: old servers ignore the environment option and their JSON still gets gzip compression. The client unwraps gzip, then decodes `br1` when present. The benchmark shares the production Brotli encoder; Go's gzip encoder models the outer shell gzip stream. Encoder-specific outer-frame byte differences and SSH framing are not modeled. Raw unit reports retain per-call decoded bytes, modeled wire bytes, request bytes, profile and delay. Thresholds, sample counts, RTT and bandwidth are unchanged.

The modeled delay uses zero timer tolerance, so OS wakeup coalescing cannot add a second, uncontrolled jitter distribution. A separate 12-pair, alternating-order calibration on Jarvis requested 550 ms sleeps: default tolerance measured 581.43 ms median / 586.83 ms maximum, while zero tolerance measured 552.07 ms median / 552.53 ms maximum. This explains why unchanged 40.6 KB responses alternated between 586 ms and 617 ms P95. The explicit 150 ms RTT, 100 KB/s transfer rate and +/-15 ms network jitter remain intact. Calibration source and raw samples are retained with the FEN-655 private artifacts.

Network thread operations select the largest full thread in the snapshot, so a newly opened, tiny request cannot make the detail regression disappear. UI thread-open samples still cycle through all eight snapshot threads. Before/after comparisons must reuse the same immutable fixture; retain its SHA-256 and thread numbers in the result sidecar. The original FEN-649 snapshot was deleted by its runner, so its historical numbers cannot be presented as a perfectly matched workload.

## FEN-655 measurement audit

The original FEN-649 list and project weak-link samples charged uncompressed JSON even though `mobile/board.go` already piped those reads through `gzip` before the SSH link. HTTP gzip alone does not establish the mobile wire format: the mobile client runs `board-call` on the cloud computer. Thread-detail reads previously used the uncompressed resident command path; FEN-655 compresses those reads too while preserving resident-channel reuse and read retry behavior.

The original launch log provides direct evidence of harness overhead: a measured launch begins at 6.82 s, automation setup begins at 7.05 s, idle waiting starts at 9.37 s, and the accessibility check begins at 11.29 s but first polls at 12.30 s. The resulting 5.66 s includes automation and polling work, not just app readiness. The replacement keeps the same start boundary and records readiness in the app after loaded content commits; the old wall-clock observation remains in every launch report for comparison. Changing a threshold or dropping a slow sample is not permitted.

Status changes now request a compact persisted receipt, update the existing row and thread from that receipt and preserve conversation history. They no longer synchronously download the whole request list followed by the whole thread. A refused or malformed response restores the prior status. Older servers that ignore the receipt query still return a decodable full request.

Mobile list and detail reads opt into `?view=mobile`. This preserves every conversation message, attachment, related request and run/session reference while omitting dispatch-only `input_uids` and `input_after` from run records and `uid`/`run_id` from messages. In the fixed FEN-655 snapshot the longest thread carries 28,570 bytes of input UID arrays that the Swift models never decode. General API responses and stored dispatch state retain those fields. The fixture caches each projected byte response, like its existing recorded endpoints, rather than repeatedly parsing and re-encoding mock server JSON on the phone.

Long threads render visible messages with `LazyVStack` and explicit scroll-position tracking. Initial placement and new messages still target the start of the latest reply; the long-history UI regression test verifies that the opening viewport contains that reply and that older messages remain reachable. Concurrent detail reads share an in-flight task; equal snapshots avoid publishing duplicate observation updates. Inline Markdown caches its composed `Text` as well as parsed runs.

## 3. Thresholds & Regression Policy

Evaluated by `scripts/ios-perf-guard/judge.go`:
- **Budget breach (`budget`)**: fails immediately when a metric's `p95` exceeds its threshold.
- **Sustained regression (`regression`)**: fails when a metric's `median` is `> 20%` slower than the rolling baseline (median of the last 5 good runs) **and** exceeds its noise slack for **two consecutive runs**, reporting the commit range `since..until`.
- **Missing metric (`missing`)**: fails if any expected metric has zero samples.

## 4. Nightly Guard & Result Files

Runs nightly on the cloud computer via `ios-perf-guard.timer` (`04:30 UTC+8`), executing on Jarvis's dedicated `FennecPerfGuard` iPhone 18 Pro Simulator clone via `scripts/ios-perf-guard/nightly.sh`.

Results are stored in `~/.fen/ios-perf-guard/` on the cloud computer:
- `status.txt`: single-line summary (`PASS | ...` or `FAIL | ...`) suitable for a Routine monitor.
- `latest.md`: one-line verdict, failure details with commit range, and full median/p95/budget table.
- `latest.json`: machine-readable report (`summary_line`, `run`, `provenance`, `notes`).
- `history.jsonl`: append-only run history for trend & 2-consecutive-run regression detection.
- `runs/<timestamp>.json`: archived full JSON snapshot per run.
- `raw-unit.json` / `raw-launch.json`: latest raw XCTest outputs.
- `fixture.json` / `fixture.sha256`: private retained input for reproducing the latest run. Set `IOS_PERF_GUARD_FIXTURE=/absolute/path/to/fixture.json` to repeat a comparison without reading a changing board. Do not commit real-account fixtures or message contents.
