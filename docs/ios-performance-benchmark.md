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
  - `ios.cold_start_ms`: terminated app launch to interactive home screen (`search-requests` ready).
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
