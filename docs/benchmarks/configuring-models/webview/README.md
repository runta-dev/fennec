# User-visible model configuration, FEN-1268 follow-up

This supersedes the earlier one-sample AX comparison and local scheduler
microbenchmark as evidence for user-visible latency. The 4,689x local result
is **not** an onboarding speedup claim.

## Measurement and reproduction

Both versions run the actual installed Menubar WebView and daemon on Jarvis
(macOS arm64), integration. Physical location, carrier and destination cloud
region are unknown. No latency-based geographic inference is made. Credentials
and agent binaries are warm; this is not a first-sign-in/new-cloud benchmark.
Version/commit and exact sample time are in each raw JSONL file (local wall
clock UTC+8 plus epoch milliseconds).

Opt in on the QA Mac by creating `~/.config/fennec/benchmark-onboarding` before
launching its instrumented UI, show Get started (not marked complete), and keep
the desktop unlocked. Use the exact same command on both installed versions:

```sh
go run ./cmd/benchmark-configuring-models -repeat 5 -label VERSION-COMMIT > samples.jsonl
go run ./cmd/benchmark-configuring-models -summarize samples.jsonl
```

`-repeat` performs real AX button actions: Agents > disable Codex **without
removing credentials** > Get started Codex > Confirm. It leaves Codex enabled.
Do not run concurrently with credential or installation tests. The fixed
one-second observation interval before clicking is part of test setup, not
latency. Restore the original hidden-card preference and remove the marker
when done, then relaunch only the UI in the background to stop instrumentation.

The WebView records:

- Configuring-message DOM/frame appearance and disappearance, including before
  Confirm. A message never shown contributes **0**, not a timeout or a made-up
  duration. Pre-confirm observations are reported separately.
- The actual Confirm handler, native bridge receipt, control reply, state-poll
  start/reply, step-three DOM, then frame timestamps bracketing a rendering
  opportunity. The upper frame timestamp is conservative (not a photon probe).

`-summarize` reports both the visible-message interval and Confirm-to-step-three
frame upper bound. DOM and paint-bound timings remain separate. Precision is
approximately 1 ms; one display frame can contribute roughly 16 ms. The native
sink writes asynchronously and only when opted in, with phase enums/timestamps
and no credential data. Median bridge delivery for timestamp records was about
1 ms; that delivery latency is not added to the originating WebView interval.

AX enumerates controls only for driving clicks. The timed start is **inside**
the actual Confirm handler, so AX lookup/observation delay is excluded. Baseline
file-observation lag after the final frame was 5.31–21.69 ms; the first optimized
series 4.66–21.67 ms; neither is included in user-visible latency. The previous
2683 ms AX-only sample lacks these timestamps: it cannot honestly be decomposed
retroactively into exact UI and observation durations.

## Baseline (behavior unchanged, instrumentation only)

`e8fd3536`, **0.3.12092006-dev**, 2026-12-09 20:09–20:10 (UTC+8).
Five completed samples, in acquisition order:

| Sample | Configuring message visible | Confirm to step 3 paint upper |
| --- | ---: | ---: |
| 1 | 1220 ms | 2057 ms |
| 2 | 1084 ms | 1246 ms |
| 3 | 751 ms | 895 ms |
| 4 | 536 ms | 678 ms |
| 5 | 885 ms | 1512 ms |
| Median | **885 ms** | **1246 ms** |

All five **pre-confirm** intervals were 0 ms. The screenshot's restored
selected-but-not-ready state was not reproduced in these warm cycles; no
pre-click speedup ratio is inferred. Source diagnosis and regression coverage
showed that the old UI treated a saved selected agent as a pending operation
without a click. Now only a current explicit enable request shows configuration
progress. The agent-choice UI remains actionable during background restoration.
The telemetry wrapper also preserves `{confirm:true}` through to the action.

For the baseline sample at the median total (sample 2), the whole 1246 ms is:

| Nonoverlapping segment | Time |
| --- | ---: |
| JS Confirm to native bridge | 1.857 ms |
| Credential request write + response wait | 229.490 ms |
| Cloud model query round trip/wait | 688 ms |
| Cloud enable/configure round trip | 148 ms |
| Other backend work within import/configure | 15.510 ms |
| Remaining control/dispatch work before success callback | 6.004 ms |
| Success callback to step 3 DOM (includes extra state query) | 146.139 ms |
| DOM to next frame upper bound | 11 ms |

These are from the **same sample**, not differences between independent
percentiles. Its extra state request was about 129.665 ms. Other samples hit
an in-flight stale state request and the 500 ms polling cadence; callback-to-DOM
was 120–835 ms. The daemon's reported 14.394 ms remote credential work lies
*inside* the credential response wait, not an extra additive interval.

## Implementation

1. `enable_agent_sync` is a capability-negotiated resident operation. After
   explicit consent, the Mac sends only scoped provider files and the desired
   default model once. The cloud synchronizes them, shows explicitly imported
   providers, reuses FEN-1267's installed binary, validates current gateway
   model availability, writes and reads back configuration. Migration receipt,
   exact agent/model, status and runtime/account identity must match.
2. A catalog-not-ready response falls back to the existing bounded catalog
   wait without reimporting credentials. Transport errors with uncertain
   mutation outcome are never replayed. Older cloud versions retain the
   original path. No credentials are sent before Confirm and no inference
   requests are used as readiness probes.
3. The successful `takeover.set` reply already contains the verified active
   agent list. Native applies it directly to the WebView and invalidates any
   older in-flight state snapshot. It no longer waits for another `state.get`
   to complete the step. It does **not** mark an unconfigured agent ready.

## First optimized series

`1ce83fb8`, **0.3.12092014-dev**, 20:15–20:16 (UTC+8), five samples:
message visible 270, 267, 548, 250, 237 ms (median **267 ms**);
Confirm to step three 301, 294, 578, 281, 268 ms (median **294 ms**, **4.24x**).
All five pre-confirm intervals were 0 ms. Reply-to-step-three frame median was
**23.575 ms**, versus baseline **157.139 ms**. The slow 578 ms sample is retained.

The optimized median sample (sample 2) decomposes to 1.283 ms bridge,
231.328 ms combined request (71.360 write + 159.968 response wait),
26.672 ms other backend work, 3.759 ms remaining control/dispatch,
5.958 ms reply-to-DOM, and 25 ms DOM-to-frame upper bound. Remote credential
sync 9.051 ms and configuration 4.196 ms are *inside* that request's wait.

## Remaining floor and the 100x target

The successful, verified path has **not** reached 100x or 30 ms. The combined
operation alone took 226–537 ms in this series; remote work was 10–15 ms.
Request delivery and response wait dominate. Their gap includes transport and
scheduling, so it is not falsely labeled pure geographic RTT.

At least one acknowledged cloud mutation remains after consent for a new
credential import. Prefetching a model list cannot prove that newly authorized
credentials and configuration have been applied. Applying them before Confirm
would violate the established consent boundary. Moving to step three before
acknowledgment could make navigation immediate, but the terminal would still
have to wait or fail; that would not establish usable readiness in 30 ms.
The pre-click phantom busy message is removed; genuine post-click work remains
visible until success, rather than being hidden to claim the target.

No CI polling was used. Go tests cover wire validation and response binding;
WebView regressions cover saved selections and explicit Confirm; existing
onboarding property tests and mandatory push checks pass. The native package
was built with resource admission and installed under the shared install lock.

## Final installed version (primary comparison)

`9da1d427`, **0.3.12092019-dev**, installed under lock at 20:20:38 (UTC+8),
then another five real-click samples at 20:21–20:22 (UTC+8):

| Sample | Configuring visible | Confirm to step 3 paint upper |
| --- | ---: | ---: |
| 1 | 433 ms | 465 ms |
| 2 | 400 ms | 432 ms |
| 3 | 349 ms | 380 ms |
| 4 | 367 ms | 410 ms |
| 5 | 623 ms | 649 ms |
| Median | **400 ms** | **432 ms** |

This final series is the primary result: **885 → 400 ms (2.21x)** for message
visibility, **1246 → 432 ms (2.88x)** for Confirm-to-step-three. The preceding
294 ms series is retained, not substituted for this slower final series.
All five final pre-confirm intervals were 0 ms. Comparing noninterleaved
before/after samples cannot eliminate network/load drift; all raw values are
retained and no significance claim is made from these small samples.

The final median sample decomposes to:

| Nonoverlapping segment | Time |
| --- | ---: |
| Confirm to bridge | 2.243 ms |
| Combined cloud request write | 70.703 ms |
| Combined response wait | 314.135 ms |
| Other backend work | 14.162 ms |
| Remaining control/dispatch | 3.744 ms |
| Reply to step-three DOM | 6.013 ms |
| DOM to frame upper bound | 21 ms |
| Total | **432 ms** |

The cloud's 9.797 ms credential synchronization and 6.402 ms model verification/
configuration are nested within response wait. Cloud model querying is now
inside that same operation, not another Mac/cloud round trip. There is no
post-success state-poll interval on the critical path. Reply-to-frame median
was 28.288 ms in the final series (DOM update itself 6–11 ms).

`request_write` includes Fennec's bounded packet scheduling and SSH writes;
`response_wait` includes transport, scheduling, remote execution and delivery.
In particular, application bulk scheduling has a bandwidth budget; not all
70 ms of write time is asserted to be an external network limit. No global
bandwidth budgets or connection safety were bypassed for this benchmark.
The established lower-bound constraint is **one acknowledged cloud operation**
after consent; 226 ms was the minimum observed complete operation across the
two optimized series, not a universal physical lower bound for every network.
Further transport work would need independent queue/RTT measurements rather
than relabeling all remaining time as external latency.

Final package checks confirmed matching daemon build ID, authorized account,
connected relay, and INT UI. The first optimized install's prewarm upload had
an EOF with uncertain outcome; normal startup prepared the service, and all
subsequent samples demonstrably used the negotiated `enable_agent_sync` path.
No cold-start success time is claimed. The marker, original hidden-card
preference and temporary caffeinate process are cleaned up after measurement.
