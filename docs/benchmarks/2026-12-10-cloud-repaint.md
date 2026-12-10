# Cloud browser repaint latency (FEN-1295)

## Measurement boundary

The FEN-708 `scripts/computer-latency` viewer sends RFB input from the user's
MacBook through its authenticated production SSH gateway, resident stream,
traffic broker and a private computer service. A sample ends after decoding
the entire framebuffer update carrying its marker. It does not include
WKWebView canvas presentation or display scan-out. The browser/profile and
service home are private; the shared browser, foreground windows and production
configuration are not changed. Every service receives
`FENNEC_COMPUTER_OTHER_EGRESS=0`, including startup and shutdown.

Client location/carrier and cloud region were not independently verified in
this run. Do not infer them from old reports or RTT. Human-readable times in
this report use UTC+8. Raw JSON preserves the tool's original timestamps.

The controlled comparison uses private brokers on both sides so unrelated
resident file transfers cannot change the comparison's broker share. Both
versions first run the same three-upload capacity warmup for 30 seconds, then
wait 35 seconds after viewer calibration before sampling. This exercises the
real capacity monitor; it does not force a fixed rate or alter the shared
production broker. The idle group has no artificial load during sampling;
the saturated group maintains three HTTPS uploads throughout sampling.
Supplementary file-sharing runs add one discard-only file socket on the same
resident connection and broker as the viewer.

The baseline production sources are `f756de03`; measurement instrumentation
and budget logging are identical in the controlled old/new binaries. Binary
hashes, source snapshots, raw samples, per-update metadata, page/trace/network
logs, failed trials and invocation scripts are retained in the session's
`fen1295-evidence` directory. Propagation-delay simulations and cloud-local
encoding experiments are diagnostic only and never labeled as WAN results.

## What is transmitted

The viewer requests Tight encoding, JPEG quality level 0 and compression level
2 in the baseline and 1 in the final candidate, at 1280 by 720 with the server's existing 20 fps ceiling. Quality 0 maps to
JPEG quality 15 with 4:2:0 subsampling in
[TigerVNC 1.13.1](https://github.com/TigerVNC/tigervnc/blob/v1.13.1/common/rfb/TightJPEGEncoder.cxx).
JPEG quality, resolution and frame-rate ceiling are unchanged by this fix.

There is one non-incremental framebuffer request at connection establishment.
Subsequent updates use the server's continuous, changed-region stream and
fence feedback, rather than repeated full-frame requests. A page repaint is a
large changed region, not necessarily all 1280 by 720 pixels. TigerVNC also
sends high-quality refreshes for lossy regions after they stop changing.
Already-transmitted refresh bytes can still be draining when a new input
arrives. The tool now records each complete update's byte count, rectangle
area, Tight/JPEG bytes, and the sample it satisfied; `update_kb` in the older
sample schema includes intervening bytes and must not be mistaken for the
size of a single update.

RFB/WebSocket data is carried in 1 KiB resident payload chunks with JSON/base64
and transport overhead. The screen and file sockets remain bulk traffic;
input/control packets retain priority and reserved admission/bandwidth.
The scheduler still bounds each atomic write and fairly visits ready flows.
No frame bytes are dropped mid-stream, which would corrupt RFB state.

## Changes

1. Short external upload probes retain a 450,000 B/s ceiling. Only the existing
   ten-second sustained-egress observation can raise the aggregate budget,
   now up to 900,000 B/s. It still leaves 10% measured-capacity headroom and
   reserves up to 32 KiB/s for input/control. Unknown and slow links keep
   their previous fallback/measured limits. The observation compares applied
   rates so a fast but capped short probe cannot suppress sustained evidence.
2. Computer sockets negotiate a bounded 256 KiB receive allowance and a larger
   RTT-sized encoded window. The previous 64 KiB raw / 96 KiB encoded ceilings
   made large updates wait for credits even when the pacer had capacity.
   Both peers must opt in; other sockets and older peers retain their limits.
   This is a window, not a pacing bypass: every packet still uses the broker.
3. noVNC requests compression level 1 instead of 2. In
   [TigerVNC 1.13.1](https://github.com/TigerVNC/tigervnc/blob/v1.13.1/common/rfb/VNCSConnectionST.cxx),
   this disables pixel comparison, giving the encoder larger, less fragmented
   JPEG regions. This fixture's repaint updates shrink from 85.5/93.0 to
   60.7/68.5 KiB (p50/p95); JPEG payload grows from 86.4% to 98.6% of bytes.
   Updated area grows from roughly 470k to 783k pixels, so this is not fewer
   pixels sent or a universal compression win. Local decoded snapshots remain
   readable but show some softer small text/avatars. The minified client was
   rebuilt with noVNC 1.5.0 and esbuild 0.25.12.
4. Broker logs report applied root/bulk rates. The measurement tool records
   exact updates and can add same-connection file traffic. Its optional local
   delay simulator is explicitly labeled and is not acceptance evidence.

The shared broker survives client upgrades while clients remain connected.
The new capacity ceiling takes effect when that broker next starts normally
with the new binary and observes sufficient sustained traffic; this task does
not restart a live production broker. The larger window requires upgraded
client and server. No production rollout or native UI acceptance is implied
by the isolated benchmark.

## Final results

Each row contains 50 keys followed by 50 repaints, with zero timeouts. The
same viewer binary is used against the old/new isolated server binaries;
final runs explicitly request compression 1. All times below are on
2026-12-10 (UTC+8), from first input sent to last update decoded.

| Load/version | Measurement window (UTC+8) | Keys p50/p95 ms | Repaint p50/p95 ms |
|---|---|---:|---:|
| idle baseline | 12:29:21–12:31:32 | 311/382 | 737/892 |
| idle final | 12:52:50–12:54:47 | 309/330 | 466/581 |
| three uploads baseline | 12:35:39–12:38:05 | 316/374 | 913/1198 |
| three uploads final | 12:55:50–12:58:03 | 319/356 | 774/852 |

Idle median improves 37% and p95 35%; saturated median improves 15% and p95
29%. Only idle reaches the 500 ms median goal. Saturated final stage medians:
uplink 162 ms, page 4 ms, encode/scheduling 28 ms, service <0.01 ms, downlink
567 ms, decode 1 ms. Clock-exchange RTT is 269 ms. Stage quantiles are not
additive; encoding includes VNC scheduling, and downlink includes queue/drain.
The remaining delay cannot be attributed to pure encoder CPU. Guest TX stays
near 1,018 KiB/s with three external uploads; the internal scheduler cannot
reserve a larger SSH share of that external competition.

Final saturated alternating input (50 repaints, 50 keys) runs
12:59:11–13:01:18; baseline runs 12:46:02–12:48:19 (UTC+8). Keys change from
387/499 to 353/502 ms: median improves, p95 is essentially unchanged (+3 ms),
not an improvement claim for the tail. Repaints change 911/1115 to 736/855 ms.
No timeouts occur. Ordinary isolated key p50 also changes only +3 ms under
saturation; these data show no material input regression, not proof of zero
regression on every link.

Compression 1 is a latency tradeoff, **not an overall bandwidth reduction**.
Idle viewer payload rises from 45.6 to 151.5 KiB/s and guest TX from 111.8 to
278.6 KiB/s; unmarked updates during sampling grow from 1.7 to 14.3 MiB.
These include refreshes/other updates, not all proven lossless refreshes.
Under upload saturation viewer payload is 36.6 versus 52.2 KiB/s, while total
TX stays about 1 MiB/s. The input check above specifically covers this risk.
The 700 ms sample gap and this page's content matter: other pages can have
different compression and refresh behavior.

## Intermediate comparisons

The controlled compression-2 comparison (50 keys and 50 repaints per row)
shows a clear idle median gain, but does not solve saturated external egress:

| Load | Version | Keys p50/p95 ms | Repaint p50/p95 ms | Guest TX KiB/s |
|---|---|---:|---:|---:|
| idle | baseline | 311/382 | 737/892 | 112 |
| idle | window + capacity | 310/397 | 526/958 | 139 |
| three uploads | baseline | 316/374 | 913/1198 | 1019 |
| three uploads | window + capacity | 309/345 | 898/1017 | 1019 |

Idle repaint p50 improves 29%, while p95 gets 7% worse. The first five
candidate repaints include several slow drains; none were removed. Under
external upload saturation, repaint p50 improves only 2% and p95 15%.
Changing an internal pacer cannot reserve capacity against external uploads.
These sequential A/B observations retain ordinary shared-host/network noise;
they are not a randomized causal experiment or a guarantee for every session.

An additional saturated run alternates 50 repaints and 50 keys, exercising
input while refresh traffic may still be draining. Baseline keys are 387/499
ms and candidate keys 356/485 ms; repaints are 911/1115 and 893/1018 ms.
This shows no measured input regression in that workload.

A supplementary one-file/one-viewer run (15 keys and 15 repaints per version,
not the primary acceptance sample set) changes repaint 960/1141 to 647/942 ms;
keys are 318/340 versus 325/347 ms. The file is discarded at the Mac and uses
the same resident scheduler as the screen. Viewer/file payload throughput is
40.8/187.1 KiB/s before and 40.1/201.0 after, with guest TX 414.4/496.7 KiB/s.
The viewer receives about 18%/17% of these two payload streams; these are
observed shares, not configured reservations. Broker logs show root/bulk
450000/417232 B/s before and 900000/867232 after. Wire budgets include
JSON/base64 overhead, so they must not be equated with RFB/file payload rates.
This file experiment keeps compression 2 to isolate the transport change;
it is not a final compression-1 file-load acceptance run.

Intermediate windows (2026-12-10 UTC+8): window/capacity idle
12:32:35–12:34:37, upload 12:39:09–12:41:27; files before
12:42:34–12:43:16, after 12:44:19–12:44:56; mixed after
12:49:25–12:51:39. Shared-production-broker exploratory baselines, small
window/budget pilots and local simulations are retained separately. They
are not substituted for the controlled baseline. The interrupted first
baseline (Mac relay disconnect around 12:08) and failed output-path pilot
are retained as failed attempts.

JPEG-disabled local diagnostics increased first repaint size to about
215–230 KiB, so that option was rejected. Compression 0 had similar first
frame savings to level 1 but no demonstrated additional WAN benefit.

## Validation and limits

Window/credit bounds, cancellation, legacy socket behavior and capacity
adaptation tests run through `fennec-terminal build-exec --platform linux`.
No Jarvis processes or build locks are touched. The probe ceiling, measured
slow-link limits and input reserve have regression coverage.

The 11 existing web-client behavior tests pass with the new default. Cloud
versions captured live: Linux x86_64, Go 1.27.1, TigerVNC 1.13.1, Google
Chrome 158.0.8127.88. Client hardware is the user's MacBook; its physical
location/provider and cloud region/zone are unknown for this run.

No Runta configuration is changed. Suggested Runta follow-up: inspect the
actual host egress cap and queue discipline, then evaluate fair queuing or a
bounded interactive SSH share under competing uploads. Validate input and
file throughput together; do not blindly raise a guest-side ceiling. Host-side queue discipline or regional RTT
improvements are separate deployment choices; guest throughput alone does not
verify a host qdisc or a package's bandwidth limit.
