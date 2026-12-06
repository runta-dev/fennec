# Mac relay reconnection measurement (FEN-824)

## Unattended cloud collection (FEN-834)

Run `bash scripts/mac-relay-daily.sh` from the cloud checkout. Dependencies are
Bash, GNU date/coreutils (including timeout), gzip, jq, configured noninteractive SSH,
and the existing installed `fennec-terminal mac-relay-report`. No build is needed.
The default SSH alias is the authorized real MacBook `Shiqis-MacBook-Pro.local`;
the device ID is checked remotely before collecting daily daemon logs. The script
reads three calendar days (including pre-window context), exports all retained
Sleep/Wake/DarkWake events from read-only `pmset -g log` (including pre-window
state), and snapshots the matching local cloud relay log. Both remote streams are
compressed with `gzip -c` on the Mac before transfer (avoiding slow uncompressed
transfers over the relay when SSH transport compression is unavailable), verified
locally with `gzip -t`, and decompressed atomically before invoking the reporter
(FEN-1050).
It does not restart processes, probe network health, change networks, or use UI.

Stdout is exactly one JSON object. `status` is `unknown` and `reconnections` is
null when coverage is incomplete; otherwise `reconnections` counts all observed
recovered episodes, including offline episodes. Use `online_reconnections` for
the separately classified online count. `outages` and `outage_reason_counts`
retain the underlying report detail. Collection failures (including SSH errors
`mac_collection_failed` / `power_collection_failed` and truncated or corrupt gzip
streams `mac_collection_corrupt` / `power_collection_corrupt`) also emit unknown,
write a diagnostic line to stderr, and exit nonzero; incomplete but successfully
collected reports exit zero. Empty failure arrays mean unavailable evidence, not
an absence of outages.

Private evidence directories default to
`~/.local/state/fennec/mac-relay-reports/sample-*`. The output's `evidence` field
identifies retained raw logs and JSON. Configure `FENNEC_RELAY_EVIDENCE` for a
managed archive; the monitor owner manages retention. Optional environment
variables are `FENNEC_RELAY_HOST`, `FENNEC_RELAY_DEVICE`,
`FENNEC_RELAY_CLOUD_LOG`, `FENNEC_RELAY_REPORTER`, and `FENNEC_RELAY_END`.
Use the machine's Asia/Singapore daemon-log calendar for the default deployment.
Cloud log rotation or unavailable old Mac logs can invalidate coverage; retain
the evidence and do not substitute a partial count for the KR.

The first fixed window is **2026-12-04 02:57:58 through
2026-12-05 02:57:58 (UTC+8)**. After its end, run:

```sh
FENNEC_RELAY_END=2026-12-05T02:57:58+08:00 \
  bash scripts/mac-relay-daily.sh
```

A future end is rejected with `status: unknown` and `window_not_finished`.
The rolling daily command does not replace or reset this first fixed window.
This script does not install a schedule; the owner agent installs daily monitoring.

To compute the companion Mac board-sync stability reading (`mac.offline_*`) on
an archived `mac.log` for a fixed window, run:

```sh
go run ./scripts/perf-guard stability \
  -log-file /path/to/mac.log \
  -end 2026-12-06T02:57:58+08:00 -window 24h -out mac-offline.json
```

Because board-sync failure state is process-local (an exiting daemon cannot emit
`recovered`, and a healthy successor does not emit `recovered`), the stability
analyzer splits open episodes at each `fennec daemon starting:` boundary instead
of stitching intervals across processes (FEN-1050). A shutdown-side failure
closed by `fennec daemon starting:` within 10 s, or a startup
`channel ready=false` failure starting within 10 s after `fennec daemon starting:`
(without `api.runta.com` or `network is offline` errors), is attributed to a
planned restart rather than an unexpected offline episode.

The development installer now compares the complete artifact with the actual
installed bundle under its installation lock before trusting ancestry markers.
Identical content skips replacement and restart even when installation markers
are missing/stale, and repairs those markers. Both bundle signature checks still
apply. Backend, UI, resource, or optional-component differences require a real
installation; `--force` continues to force one. This prevents redundant restarts,
but does not preserve active SSH streams across an actual daemon replacement or
replay commands after they have started. Regression coverage runs in nightly;
installed-bundle identity acceptance belongs to the shared batch lane.

## Definition and command

An observed reconnection is one episode of failed end-to-end Mac SSH health
probes followed by a successful probe. Count it in the window containing the
successful recovery. Repeated failed probes and simultaneous retries of the
eight parked bridges do not multiply an episode. An unfinished episode remains
open. The report separately exposes command-path failures, because probes can
miss short interruptions between samples.

The installed Mac `fen` and cloud `fennec-terminal` expose a read-only command:

```sh
fennec-terminal mac-relay-report \
  --device 5d4282fd9e41e0dc1f42f5ee126e6eb7 \
  --mac-log '/path/to/mac-logs/fennec-*.log' \
  --cloud-log "$HOME/.local/fennec/relay-5d4282fd9e41e0dc1f42f5ee126e6eb7/log" \
  --power-log /path/to/mac-power.log
```

The standalone equivalent is `mac-relay-report` (`cmd/mac-relay-report`, built
by the batch/nightly workflow, not in development threads). Default window is
24 hours; `--window 2h` supports post-deployment observation and `--end
2026-12-04T01:35:00+08:00` makes an archived baseline reproducible. Legacy Mac
timestamps default to Asia/Singapore; set `--mac-zone` for a different machine.
JSON health samples carry their own timezone. Supply files from exactly one Mac
and its device-specific cloud log; legacy text does not carry a device ID.

For the real MacBook, collect only its daily daemon logs using the authorized
`Shiqis-MacBook-Pro.local` SSH alias, plus a read-only `pmset -g log` export.
Keep the last Sleep/Wake event preceding the window. Do not substitute the old
`grok-bot-vm-401711937` device. Reading archived copies requires no network,
authentication, daemon calls, active probes, or changes to machine settings.
The command scans each input once, deduplicates copied lines, caps individual
files at 256 MiB, and emits one JSON line. Missing files and malformed structured
samples fail instead of silently lowering the count. Select recent daily logs
for cheap recurring runs.

New daemon builds write a structured sample after each existing health probe;
no additional health probe is introduced. The steady interval is ten seconds.
`online_reconnections` is null when observation is incomplete or unclassified;
`observed_online_reconnections`, `observed_offline_reconnections` and
`observed_unknown_reconnections` retain the known partial counts. The report
never substitutes a retry-line count for a reconnection count.

Durations measure failed-probe completion to successful-probe completion.
They are sampled recovery intervals, not exact physical outage durations.
A gap exceeding one minute censors an episode and leaves its duration null.
Coverage permits at most one sample interval allowance at each window boundary
(conservatively bounded by one minute); internal gaps invalidate coverage.
An unmeasured daemon/relay restart, link end, empty-pool failure, handshake retry/exhaustion, or
missing cloud command log also prevents a definitive zero. Intentional installs
remain online interruptions; they are not exempted from the KR. Outages and
command-path failures overlapping a daemon restart window (`fennec daemon
stopping:` / `fennec daemon starting:`) are attributed to `upgrade_restart` in
`outage_reason_counts` and summarized in `upgrade_restart_records` so daily
reports separate planned upgrade restarts from unexplained online disconnects
(FEN-855). During planned shutdown, the Mac daemon drains in-flight relay
commands and transfers for up to 45 seconds (via `daemon.drain` before
`launchctl bootout`) before closing the link; `mac-relay-report`
parses `device relay drain finished:` logs into `upgrade_restart_commands`
(`drains`, `preserved`, `interrupted`, `timeouts`) and `upgrade_restart_records`
(`commands_preserved`, `commands_interrupted`, `drain_timeouts`) to distinguish
in-flight commands preserved across an upgrade from those interrupted at the
drain cap (FEN-863).

A same-build daemon is no longer replaced when its LaunchAgent differs only in
`ExitTimeOut`/`ThrottleInterval` (FEN-953). In the first fixed window, live
`fen attach` shims from builds before FEN-939 rewrote the plist without
`ExitTimeOut` while new processes rewrote it with the key; each side booted the
daemon out, giving 154 + 192 signal restarts between 2026-12-05 00:53 and 01:34
(UTC+8) and about 44 minutes without health samples (the report's
`unobserved_seconds`). Count `fennec daemon starting:` lines per build: dozens
of starts for one build in minutes is this loop, not an upgrade.

Classification uses the Mac's network-path flag and power events overlapping
the failed probe. A known sleep or offline network path is `offline`; an awake
Mac with an available network path is `online`; missing/conflicting evidence
is `unknown`. Network-path availability does not establish Internet reachability.
Power logs can be incomplete: retain the source files and investigate unknowns.

## Attributing a single-bridge EOF (FEN-1049)

A `device relay retry: phase=bridge_wait error=EOF` while the cloud's
`terminal-serve` process stays up (no `terminal-serve ended` for that device)
is one parked bridge closing, not the shared connection. Each bridge is one
resident socket stream inside the shared SSH channel, so the gateway cannot
close it alone: the possible closers are the Mac daemon, the cloud
`terminal-serve`, and the cloud `relay-serve`. Three logs now name it:

| Where | File | Line |
| --- | --- | --- |
| Mac daemon | `~/.config/fennec/logs/` daily log | `device relay bridge closed: phase=… bridge=…` (just before the retry line) |
| Cloud terminal serve | `~/.local/fennec/diagnostics/terminal-serve.log` | `device-relay bridge closed: pid=… device=… bridge=…` |
| Cloud relay-serve | `~/.local/fennec/relay-<device>/log` | `parked bridge closed: reason=overflow relay_port=…`, `parked bridges dropped: … relay_ports=…`, `ignored stale bridge … relay_port=…` |

`bridge=` is the first 12 hex digits of the stream ID; both ends log the same
value. `opened=` and the last-activity fields are UTC with milliseconds
(convert to UTC+8 when reporting). Only timings, byte counts and error
classes are logged, never payload or user identifiers.

Mac fields: `closer` is what the Mac observed first. `cloud`/`exit` means the
cloud ended the stream (look up the cloud line for the reason);
`transport`/`transport_eof|…` means the shared resident transport failed under
it; `mac`/`local_close` means the Mac closed it itself (`phase=bridge_idle` is
the 60 s watchdog). `last_recv`/`last_recv_frame` are the last frame from the
cloud for this stream, `last_send`/`last_send_result` the last frame the Mac
sent and whether the write succeeded.

Cloud fields: `closer=relay_service` (relay-serve closed its loopback socket:
`reason=eof`, or a reset/timeout), `mac` (`reason=close_frame`, the Mac
closed it), `server_write` (sending to the Mac failed), `server` (flow-control
violation or the stream was cancelled), `serve` (the whole serve ended). The
serve also reports `marker` (first byte relay-serve sent: `none`, `H`, `F`,
`R`), `relay_port` (its end of the loopback socket, the port relay-serve
logs), `last_mac_frame`, `last_relay_read`/`relay_read_result`,
`last_mac_send`/`mac_send_result` and `last_relay_write`/`relay_write_result`.
Routine closes are not logged: `R` retirements, claimed streams that end
cleanly, and streams closed by the serve ending (one `terminal-serve ended`
line covers those). A bridge's open time is the `opened=` field of its close
line: with eight parked bridges recycled every ~30 s, a line per open would
rotate the 4 MiB serve log within hours.

Reading one EOF:

1. Take the Mac `device relay bridge closed: phase=bridge_wait` line and its
   `bridge=`. No such line (only the retry line) means an older Mac build.
2. `closer=transport`: the shared connection failed; look for
   `terminal-serve ended` and network evidence as before.
3. `closer=cloud reason=exit`: grep the cloud serve log for the same
   `bridge=`. `closer=relay_service reason=eof marker=none` means relay-serve
   closed a parked bridge; find its `relay_port` in the relay-serve log
   (`reason=overflow` = more than 16 parked, for example two daemons during a
   replacement; `relay_ports=` on a drop line means the serve side had already
   closed; a `relay-serve … stopped` line means a repair or restart).
   `closer=server_write` blames this serve's write to the Mac; `closer=server`
   a protocol/flow-control fault.
4. `closer=mac`: the Mac closed it (watchdog, drain, or shutdown); the cloud
   line then shows `closer=mac reason=close_frame`.
5. No cloud line for the `bridge=`: check that the serve build has FEN-1049,
   that `terminal-serve.log` was not rotated (`.1`), and whether the serve
   ended at that time. Otherwise record it as unexplained, with the Mac line,
   rather than guessing.

### Board sync timeout phases

When a board sync exchange fails with `context deadline exceeded`, the Mac
logs `board sync timing: outcome=deadline_exceeded held_ms=… step=…
total=… stalled_in=… channel_wait=… transport=… socket_open=… write=…
first_byte=… read=… write_result=…` next to `board sync failing`. Each value
is that phase's own duration; `-` is a phase never reached and the stalled
phase ends with `+` (it ran until the deadline). `transport` is getting the
shared resident connection: near zero means the live one was reused, seconds
mean it was being re-established. Board requests open one socket per request
(no HTTP keep-alive), so `socket_open` is that stream's open on the reused
transport. `held_ms` is the long-poll hold the Mac asked for (an idle
exchange may wait up to 4 s for a board change before answering), so
`first_byte` up to that is expected; beyond it, a stall in `first_byte` points
at the cloud board or the path, in `write` at the Mac's send path or
transport flow control. These lines do not change sync timeouts or retries.

## Historical baseline and attribution

Window: **2026-12-03 01:35 to 2026-12-04 01:35 (UTC+8)**.
Device: real MacBook `5d4282fd9e41e0dc1f42f5ee126e6eb7`.
Cloud session evidence: `/root/.fen/50f0cbd7876b75aea2cf9003dacf7d80/`, files
`mac-daemon.log`, `cloud-relay.log`, `mac-power.log`.

| Historical record | Count |
| --- | ---: |
| Mac daemon starts | 49 |
| Mac bridge failure records | 235 |
| Mac health probe failures | 116 |
| Cloud empty-pool failures | 73 |
| Cloud handshake retry records | 13 |
| Cloud exhausted dial records | 3 |
| Cloud relay process starts | 10 |

Bridge failure signatures: EOF 102; context deadline exceeded 88; HTTP/2
connection lost 16; context canceled 8; local address unavailable 8; unexpected
SSH channel-open response 8; resident channel disconnected 5. These categories
sum to 235 records, not 235 reconnects. Cloud retries: EOF 12, reset 1.

All three exhausted dials fall immediately after real daemon restarts:
20:40:40 on December 3 (22 seconds after restart), and two at 23:06:43
(10 seconds after restart). Shutdown logs show existing executions losing their
client, followed by a new daemon build/start. Repeated installations are a
confirmed source of disruptions, not Mac sleep. The retained power history's
last full wake is December 1 at 19:01:47 (UTC+8); no Sleep event appears in this
baseline window. Network failures must still be distinguished from sleep:
HTTP/2 loss and a local address becoming unavailable are recorded, but do not
identify a specific Wi-Fi switch, access provider, or upstream deployment.

The old logs do not record every successful probe/recovery. Consequently the
exact 24-hour reconnect count and individual outage durations are **unknown**.
The baseline must retain null values, not pretend the 73 failed commands or
13 retry messages are unique incidents. Historical client locations/providers,
cloud provider/region, and clock skew were not independently verified. Times
are log wall clocks; the restart correlation is not a network latency measure.

## Protocol repair

The previous resident bridge had a 60-second Mac-side idle timer. The cloud
tested only its local socket for EOF, wrote `F`, then immediately forwarded the
agent's SSH bytes. A timer could close the Mac endpoint while the cloud claimed
that socket; a locally writable socket did not prove the Mac had accepted it.
This is a code-level race, not proof that it caused every historical EOF.

Revision `go-relay-v2` retires unused cloud bridges one at a time after thirty
seconds, under the same mutex used for claims, preserving the final reserve.
It sends `R` for planned retirement. The Mac replenishes that slot without
reporting a transport failure. The 60-second Mac watchdog remains as protection
against resident streams whose close/claim frames stop arriving.

A v2 claim sends `H` and requires the Mac's `A` acknowledgement after the Mac
has stopped its idle timer. Until then **no agent bytes are forwarded**. A dead
candidate is discarded within the existing five-second claim budget. The
cloud may claim a replacement without replaying a command because it has not
sent any SSH bytes yet. Once forwarding starts, neither commands nor active
connections are replayed. Both resident and standalone Mac relay paths support
the acknowledgement; new Mac binaries still accept legacy `F` from a v1 cloud.
Mac bootstrap explicitly advertises v2 support. Requests from older Macs omit
this capability and retain the v1 service and `F` handoff, even after the shared
cloud binary upgrades. Both service revisions remain readable by the new cloud
client. The SSH bootstrap fallback advertises via an environment variable, which
old cloud binaries ignore. Thus upgrading another device cannot force the real
Mac onto a protocol it does not yet support.

Cold connection setup adds one bridge handshake round trip; warm existing
connections are unchanged.

The protocol revision triggers replacement of an old cloud service during
setup. This initial v1-to-v2 migration is an interruption, not a seamless
handover, and must precede the post-deployment observation window. The shared
batch installation policy reduces redundant application restarts; this patch
does not keep an active connection alive across stopping its owning Mac daemon.

Regression cases cover safe cloud retirement, preserving claimed/final-reserve
bridges, withholding agent bytes until acknowledgement, rejecting an expired
candidate, legacy/v2 interoperability, and report handling of gaps, sleep,
unknown evidence, and cross-window recovery. Tests belong to nightly; do not
claim they ran in the development thread.

The requested several-hour observation runs on the real MacBook.
Record the actual installed source/build ID and observation window before
claiming deployment or a before/after improvement.
