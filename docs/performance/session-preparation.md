# Session service readiness (FEN-560)

## Boundary and provenance

The target is an existing cloud computer: from preparation becoming visible to
a confirmed session list being usable within five seconds. Opening Sessions
again must reuse the resident channel and the already loaded list. Provisioning
a new computer, downloading its first image, and installing agent dependencies
are separate operations; this report does not claim they finish within five
seconds.

Measurements use the owner's Apple Silicon MacBook and its production Runta
cloud computer. Client physical location, ISP, cloud infrastructure provider,
region, and zone were not independently verified. The cloud guest reports
Ubuntu 24.04 LTS and Linux 6.12.8. These are Mac-to-cloud measurements, not
cloud-local measurements. Existing work remained active (29 sessions in the
baseline); neither cold runs nor warm runs launched test agents.

Times below are on 2026-12-02, at offset +08:00. Raw profiler records contain
`started_unix_ms` and `elapsed_ms`; the measurement harness also emits an
RFC3339 timestamp with its offset. Baseline source was installed commit
`0f5e8472f230d547118cedc1b78b057a7249aba8`, application
`0.3.12021348-dev`, daemon build `8162641be63a`. Historical upgrade samples
have their own application/build versions, rather than being treated as
repeated runs of the same artifact.

## What the progress bar was waiting for

`prepareRuntime` runs capacity checking, the agent manifest, Herdr reconciliation,
and the terminal binary installer concurrently. The terminal installer dominated
the reported stall. Every source commit changed Go's VCS build metadata, even
when the remote program's dependencies had not changed. A hash mismatch gated
early resident startup; an upgrade could upload an entire 11.4 MB compressed
binary before opening the resident channel. A changed remote binary or local
dictionary mismatch could prevent a small delta upload.

The menu also derived readiness from the complete preparation stage rather than
the already usable broker. Model account or gateway work could therefore leave
the preparation banner visible after the session service was usable.

Historical installed-app logs:

| Start (+08:00) | Application | Entire preparation | Terminal upload/check | Bytes |
| --- | --- | ---: | ---: | ---: |
| 13:13:05 | 0.3.12021254-dev | 12.214 s | 6.761 s, whole | 11,605,089 |
| 13:37:18 | 0.3.12021332-dev | 16.846 s | 4.542 s, whole | 11,417,123 |
| 13:48:26 | 0.3.12021336-dev | 50.395 s | 44.781 s, whole | 11,417,118 |
| 13:53:07 | 0.3.12021348-dev | 15.624 s | 10.636 s, patch | 1,513,637 |

For the 13:48 incident, daemon start to preparation start was 0.251 s;
preparation start to `installing_session_service` was 2.689 s;
binary upload took 44.781 s; after the upload, completing preparation took
2.923 s. The visible session-service stage lasted 47.706 s. Historical logs do
not separately time the three parallel setup branches, so no times are invented
for those branches.

At 14:06, three same-version daemon restarts with the retained SSH carrier took
3.319, 3.382, and 2.531 s from invoking daemon start to receiving
`sessions.list` with `loaded=true`. The UI remained running; it can participate
in daemon startup. These are daemon restarts, not machine reboots or fresh SSH
handshakes. Five warm reads at 14:07 took 4.670, 2.648, 1.821, 1.821, and
1.540 ms. Those warm reads intentionally measure the loaded-list path, not a
new remote refresh or rendered pixels.

In the first baseline restart, local credential restoration took 56 ms;
runtime resolution and connection took 1,691 ms (identity, host-key and key
authorization calls overlap); local credential gathering took 228 ms in
parallel; resident startup and configuration health took 407 ms. Preparation
finished in 2,155 ms. Daemon launch, first list, and polling account for the
remaining time to the confirmed-list boundary. No image was pulled and no
dependency was installed in those cache-hit runs.

## Implementation

- Build remote artifacts without unrelated VCS metadata. Their executable
  content, protocol, and actual dependencies still determine their hashes.
- Prewarm the candidate's content-addressed terminal program over the current
  authenticated resident channel while the old app remains usable. Prewarming
  verifies the candidate's SHA-256 and does not switch the active symlink or
  restart Herdr, agents, or the running terminal channel. Both development
  installs and the verified update preparation path use this step.
- Select a verified remote copy matching the local patch dictionary even when
  the stable service symlink still points to an older program. Prewarming does
  not activate that link, so using only the link as the dictionary candidate
  incorrectly forced full uploads after successful staged updates. The first
  live installation attempt at 14:41 exposed this: an 11,494,130-byte upload
  over the resident stream timed out at 90 seconds before app replacement.
  Commit `af87ee8e` fixes dictionary selection and tests a stale active link.
- After connection, validate the exact bundled executable already on the guest
  and Herdr health in one SSH command. Publish resident readiness before
  gathering model credentials or reconciling model configuration. Ownership,
  host-key, protocol and executable integrity checks remain in place.
- A missing or invalid prewarmed program falls back to normal installation.
  Its failed probe must not register a dead resident command binding. A resident
  that was successfully established still fences later failures; uncertain
  commands are never replayed over a new exec channel.
- Show Sessions once its broker is ready, independently of model setup. Lost
  connections restore the preparation state. Existing session launch rules,
  attach/view forwarding, list-wait behavior, and keepalive frequency are unchanged.

## Regression measurement

The daemon's normal diagnostic log now records each preparation stage, each
parallel install branch, resident readiness, and the first list response.
Detailed opt-in profiler stages include `prepare.sessions_ready` and
`prepare.first_list`. These are startup events, not new polling timers.

On an explicitly authorized test Mac:

```sh
go run ./cmd/bench-session-ready --restart --samples 5 --limit 5s
go run ./cmd/bench-session-ready --samples 5 --limit 500ms
```

The first command restarts the local daemon only; it does not open or activate
windows. Both commands require a successful, loaded session list and fail on
timeouts, errors, or any over-budget sample. Keep profiler artifacts, client and
server provenance, source/application versions, and the exact cold/warm boundary
with the results. Do not describe a retained-carrier daemon restart as a cold SSH
handshake or use these reads as proof of physical display latency.

Automated coverage includes verified prewarming without activation, exact
executable selection and corrupted/missing executable rejection, fallback after
a failed SSH probe, continued fencing after a once-live resident closes, and
the menu's independent session readiness/reconnection behavior.

## Installed result

At 14:48 (+08:00), installed signed development version `0.3.12021447-dev`,
source `af87ee8e59f9ed561fed785daee858374d12ae84`, daemon build `ad90a767de61`.
The build ran on the designated Jarvis worker. The Mac installer verified the
existing signing identity, prewarmed while the old app remained available,
replaced the complete bundle, and opened the native menu app with `--background`.
It did not activate a window or terminate any Desktop process. No Desktop
process was running when this installation began. Authorization, resident
readiness, and the Mac relay were verified after installation and measurement.
The opt-in profiler enabled for this task was removed afterward.

The successful prewarm uploaded a 1,292,824-byte patch in **22.800 s**, before
stopping the native app. This is real update work, not a five-second download
claim. It is excluded from the unavailable-service interval because the old
resident remains usable throughout it.

Upgrade first launch (14:48:18.887–14:48:22.915, +08:00):

| Phase | Duration | Relationship to list availability |
| --- | ---: | --- |
| Daemon start to preparation start | 0.385 s | Includes 0.339 s restoring account credentials |
| Resolve/connect/authentication | 2.361 s | Identity 1.497 s, host key 1.724 s, runtime key 2.358 s overlap |
| Exact binary verification and resident startup | 0.409 s | Resident ready 2.843 s after preparation started |
| First session list | 0.798 s | Starts immediately after resident readiness |
| Preparation start to first usable list | **3.643 s** | Measured from diagnostic timestamps |
| Daemon start to first usable list | **4.028 s** | Includes account restoration |
| Parallel capacity / Herdr / manifest checks | 0.516 / 0.517 / 0.517 s | Continue independently; no image download |
| Terminal install verification | 1.079 s, zero bytes | Binary already staged; finishes after the list is available |
| Complete model/agent preparation | 5.702 s total | No longer blocks the session list |

Credential gathering took 0.206 s in parallel. No agent dependency installation
or image pull occurred. The remaining setup checks continued in the background;
their overlapping durations must not be added to the critical path.

Five subsequent daemon restarts and five warm reads:

| Sample | Restart start (+08:00) | Restart to loaded list | Warm loaded-list read |
| --- | --- | ---: | ---: |
| 1 | 14:48:34.281 | 3.423 s | 0.951 ms |
| 2 | 14:48:37.817 | 3.309 s | 0.599 ms |
| 3 | 14:48:41.237 | 3.413 s | 0.594 ms |
| 4 | 14:48:44.758 | 2.369 s | 0.533 ms |
| 5 | 14:48:47.237 | 3.104 s | 0.605 ms |

All five restarts met the five-second budget. Warm reads ran at 14:48:50.354–
14:48:50.357 (+08:00). Each response had `loaded=true` and 19 sessions. Other
work changed the session count from the baseline's 29; these are production
observations, not an identical-load A/B experiment. The improvement being
demonstrated is removing upgrade upload/model work from list readiness;
cache-hit baseline restarts were already 2.531–3.382 s. These runs retain the
SSH carrier, do not measure a fresh network handshake or new VM, and measure
API usability rather than the physical first rendered frame. Five successful
samples do not establish an all-network latency guarantee. Idle CPU was not
rebenchmarked; the change introduces no recurring timers or altered keepalive
frequency.

Raw artifacts are retained in task workspace
`/root/.fen/283fb1b2e01c4efcaaf9249d6c0bdfce`: `baseline-stages.txt`,
`baseline-ready.txt`, `after-install.log`, `after-stages.txt`,
`after-cold.jsonl`, `after-warm.jsonl`, and `after-profile.jsonl`.
`measurement-sha256.txt` identifies their contents. Epoch timestamps preserve
absolute measurement time. Client location/ISP and cloud provider/region/zone
remain unverified as stated above.

Validation: targeted race tests pass for prewarm, stale-link patch selection,
and exact binary readiness. Full setup, commandstream, installation and
terminalstream suites pass; `make check` and `make check-ui` pass. The earlier
cloud-local BYOC run failed npm certificate trust after successful bootstrap;
the matching GitHub BYOC and Check runs for `0ff7b61f` passed. No TLS checks
were weakened. Final installed source `af87ee8e` also passed GitHub Check
`46827284445` (including macOS package/platform jobs) and BYOC `46827284600`.
