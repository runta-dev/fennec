# Get started model configuration (FEN-1268)

**Current user-visible measurements:** [five-sample WebView follow-up](webview/README.md).
The one-sample AX and scheduler results below are historical and do not
establish the requested user-visible 100x improvement.

## Boundaries and reproduction

Two separate measurements are intentional. A local prerequisite result is not
successful agent enablement. No inference calls or account deletion are needed.

```sh
fennec-server run --platform linux -- go test ./internal/cli -run '^$' -bench '^BenchmarkConfiguringModels$' -benchtime=10x -count=3
```

This exercises the actual preparation scheduler with eight known local model
selection problems and a controlled 0 or 25 ms installer. It measures from
scheduler entry to all results published, first result, number of installations,
and summed installer time (overlapping durations, not wall time). To reproduce
the old code, copy `configuring_models_benchmark_test.go` into an isolated
checkout of `8dbccce4` and run the identical command. Never revert a shared tree.

For a real macOS UI measurement, first open Menubar > Agents > Get started >
Codex CLI, leaving its consent dialog open. The following command presses
**Confirm**, so it has the same credential import effects as that click:

```sh
go run ./cmd/benchmark-configuring-models -click-confirm -label VERSION-COMMIT
```

It ends at observed `2 / 3` in the actual accessibility tree, not an RPC receipt.
AX traversal adds observation overhead (roughly seconds here). Run only with
exclusive use of the test account; do not overlap provider import/removal or
installation. To repeat, disable Run in cloud with **Remove credentials
unchecked** and reopen the Get started chip. Do not use a production account.
The tool emits a nonzero exit on timeout; retain failed runs too.

To extract phase timings without clicking or changing anything:

```sh
go run ./cmd/benchmark-configuring-models -log PATH-TO-DAEMON-LOG -label VERSION-COMMIT
```

The JSONL output contains only timing fields, not raw log lines, credentials,
model account identifiers, runtime IDs, or client addresses. Record location,
network, destination and region separately; the tool marks unknown values.

## What was blocking

The Mac first gathers local preferences and consent. Cloud session service,
gateway installation/start, then account synchronization precede
`configuring_routes`. A deferred cloud model catalog read runs concurrently.
The Mac queues up to four agent jobs; each job installs its CLI and only then
checks/applies its route. This meant even a *locally known* missing model or
consent waited behind unrelated downloads. The stage also includes other
agents, retries and final catalog refresh; it is not solely Codex configuration.

Now current local model preferences and consent are checked before queueing.
Known problems publish their real actionable status without installation or a
remote call. Valid routes still install and verify configuration, and Confirm
still performs consent-scoped synchronization. FEN-1267's early Node/Codex
installation and `enable_agent` are unchanged. New `queue`, `configure`, and
`route_prerequisites` timing records separate queue wait from work.

## Controlled comparison

Client: cloud Linux amd64, AMD EPYC-v4, Go benchmark with 8 CPUs. Destination:
in-process scheduler, no network/provider/region applicable. 2026-12-09
19:49–19:52 (UTC+8); exact original invocation timestamps not retained. Source:
baseline `8dbccce4` (preparation identical to `dae50d4d`) plus benchmark;
optimized working tree of this change. Three repetitions, ten iterations each.
Raw baseline values below are copied from captured tool output; optimized
stdout/stderr is in `optimized.txt` (includes instrumentation overhead).

| 25 ms controlled installer | Baseline | Optimized |
| --- | ---: | ---: |
| All results, median | 50.389502 ms | 0.010747 ms |
| First result, median | 25.173757 ms | 0.010287 ms |
| Installer calls per pass | 8 | 0 |

All-results improvement: **4,689x**, exclusively for already-known local
configuration problems. This is not a 4,689x successful cloud launch claim.
Warm zero-delay baseline median was 0.009743 ms; optimized 0.011510 ms with
added phase logging, so no warm-path acceleration is claimed.

Baseline all-results ns/op: 50960718, 50383878, 50389502.
Baseline first-result ns/op: 25173757, 25173192, 25199485.
Baseline summed installer ns/op: 202004102, 201392685, 201392900.

## Live observations

Jarvis macOS arm64, integration, 2026-12-09. Physical location, carrier and
cloud region are unknown for these measurements. Evidence: installed bundle,
AX tree and daemon timing logs. No network geography inferred from latency.

- At 19:42–19:45 (UTC+8), existing cold preparation spent 130.331 s in
  `configuring_routes` before cancellation. Zcode installation was canceled at
  126.374 s; Codex had already configured. This is an interrupted observation,
  not a completed baseline or a speedup denominator.
- Controlled warm real click baseline at 19:51:34 (UTC+8), installed
  `0.3.12091947-dev`, `8dbccce4`, one sample: Confirm to observed `2 / 3`
  **2762 ms**. Backend import-and-configure **745 ms**, model wait **167 ms**,
  resident configuration **145 ms**. Credential transport: write 70.752 ms,
  response wait 339.432 ms (contains remote operation 10.175 ms; do not add
  remote duration a second time). The initial tool label mistakenly said
  19:42; installed bundle/commit inspection corrected it here.

Successful Confirm still depends on credential synchronization, the cloud
provider catalog and applied configuration. The 100x target is achieved for
local prerequisite resolution, not established for successful end-to-end
configuration. Cold model availability is a separate remaining dependency;
FEN-1267 observed 3.65 s there with runtime installation already overlapped.

### Installed build and interrupted UI retest

`85042b2e` installed on Jarvis as **0.3.12091954-dev**, 2026-12-09
19:55:19 (UTC+8). Installer verified matching daemon build ID, authorization
and connected relay. Integration and appearance were preserved. This warm
startup's complete `configuring_routes` stage was 862 ms; configured Codex's
cloud route operation took 284 ms. It is not comparable to the canceled cold
130 s observation above.

The same UI benchmark at 19:55:49 (UTC+8) failed before pressing Confirm:
`Open the Get started agent confirmation dialog first`. Subsequent read-only
inspection established `CGSSessionScreenIsLocked=Yes`. No optimized real-click
result is claimed from this failed attempt. Jarvis subsequently became accessible; the completed retest below supersedes
this temporary blocker. A second attempt at 19:59:02 also failed before Confirm
because Get started had been hidden. That preference was temporarily cleared
through settings.set and the UI relaunched in the background for the test;
Hide was restored afterward. Credentials, environment and theme were preserved.

Build admission note: run the build-only phase via `fennec-server run`, then reuse the
signed artifact for installation outside that build lease, retaining the
installer's install lock and build-idle gate. Running an installing script
inside `fennec-server run` can wait on its own shared build lease. This run terminated
only its own waiting installer after BUILD_OK, released its build lease, then
reused the signed artifact; it did not terminate another build.

### Completed real-click comparison

At **20:00:51 (UTC+8)**, same Jarvis app/source, same tool and warm Codex
Confirm workload, one completed sample:

| Boundary | Baseline | Optimized |
| --- | ---: | ---: |
| Confirm AXPress to observed Get started `2 / 3` | 2762 ms | 2683 ms |
| Backend import and configuration | 745 ms | 541 ms |
| Model wait | 167 ms | 147 ms |
| Resident configuration | 145 ms | 148 ms |

Credential transport: request write 69.253 ms; response wait 158.317 ms,
including remote work 7.193 ms. The UI ratio is **1.03x**, backend **1.38x**;
one warm sample each cannot establish statistical improvement. Two cloud
request/response operations, credential synchronization and AX observation
remain. **The successful end-to-end path did not achieve 100x.** Only the
controlled local-prerequisite path established a >100x improvement. Do not
combine these boundaries or attribute FEN-1267's runtime preinstallation gains
to this change. The installed code remains 85042b2e; later commits update only
this report.
