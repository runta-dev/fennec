# Owner message telemetry

New requests persist a `trace` and return it from `POST /requests`, using the
same random project identity as channel messages. Subsequent thread events
carry that trace into the owner's existing wake/run/reply instrumentation.
A new request starts its worker directly: its owner wake occurs when a thread
event reaches the owner, not necessarily when the request is created.
Existing untraced requests are not backfilled. An agent's reply in a traced
request's thread stores the request's trace with a run ID hashed from the
agent session (FEN-1028), so a request reaches "reply received" through the
same client events as a channel message; no message text or account is added. These lifecycle events are
enabled in stable and development builds alike, subject to the shared
telemetry preference; there is no release-build exclusion. A missing trace
previously suppressed the events even when an owner execution occurred.

FEN-846 adds application lifecycle events to the existing schema-2 Worker and
Analytics Engine path. `instrumentation=1` distinguishes these senders from
older schema-2 builds. Deploying the receiver does not install a sender in
existing guests. Do not restart or modify another person's guest to validate
this feature.

## Signals and correlation

The board assigns a random project UUID under its channel lock, and a random
message UUID when accepting each channel message. Neither is derived from a
name, account, slug, body, or sequential board message number. The returned
message includes its `trace`; the stored message is the authoritative mapping
from its board ID to that trace. Each owner execution creates a fresh random
run UUID. A retry keeps the project/message IDs and creates a new run ID.
Every original message included in a batched or interrupted run gets its own
event carrying the shared run ID. Replies persist these traces, including
in-place reply edits, so clients can report the original message rather than
mistaking a reply's board ID for the input message.

| Event | Producer and measurement boundary |
| --- | --- |
| `operation_finished`, `op=message_send` | Mac daemon or iOS, request start to accepted response; `message_kind=channel/request/followup` |
| `queue_service`, `step=starting/health/stopped` | Installed guest thread-service (the event keeps its original name), service uptime; heartbeat every minute, stop only on graceful exit |
| `owner_consumer`, `step=ready/read/stopped` | Owner polling loop, readiness heartbeat every minute, read errors and exit; includes current `in_flight` and optional `last_completion_ms` |
| `owner_wake` | A message admitted to a run; elapsed time since board acceptance |
| `owner_wake_deferred` | Pending message waits for `busy`, `retry_wait`, or `settling`; emitted once per message/reason, not every poll |
| `owner_wake_failed` | Gateway verification failed before consuming a run's messages |
| `owner_run_started/owner_run_finished` | Owner execution, including failure, timeout and cancellation; elapsed from scheduler wake |
| `owner_model_started/owner_model_finished` | Logical model call, including gateway checks and HTTP retries; completed counts include errors/cancellation, not just successful answers |
| `owner_model_retry/owner_model_fallback` | Retryable HTTP response or model fallback; normalized error only, no model/provider/account names |
| `owner_reply_persisted` | Reply persistence attempt, elapsed around the board write; only `outcome=ok` confirms persistence. `first=1` marks the trace's first saved reply and `calls_started/calls_completed` are the model calls since that message joined the run (FEN-1040, FEN-1100), so wake to first reply is `occurred_at_ms` minus the `owner_wake` of the same message, in model rounds `calls_completed` |
| `owner_retry_scheduled/owner_retry_exhausted` | Runner retry decision; attempts and delay on scheduled retries; unavailable gateways and `error=no_model` retain the unbounded backoff policy |
| `owner_notice` | `step=no_model`: Magpie answers but lists none of the owner's models (no agent account or API key on the cloud computer); the owner posted the sign-in notice, once until its next reply (FEN-902) |
| `owner_usage_finished` | Completion metadata for the local usage write: calls with usage, missing usage, and whether the file was written; the file itself is never sent |
| `client_reply_received` | Desktop or iOS successfully decodes a traced reply (a channel reply, or an agent's reply in a traced request's thread); elapsed since original board acceptance |
| `client_reply_displayed` | Desktop paint intersects the visible viewport, or iOS message view appears (channel, and on iOS also thread replies); elapsed since original board acceptance |

`outcome` is `ok`, `failed`, `timeout`, or `canceled`. Errors use only schema
enums, including `auth`, `quota`, `rate_limited`, `provider`, and `no_model`
(Magpie lists none of the owner's models: nothing to answer with, as opposed
to `network`, Magpie not answering at all). Model call
start/completion counters are cumulative within a run. A present completed
run with zero calls is different from a missing completion event. Missing
usage is also different from zero usage. A process crash cannot emit its own
completion; do not replace a missing event with an invented zero.

The Menubar source label on board operations identifies the shared daemon,
not the initiating window. Menubar has no separate channel renderer. Its
Desktop window produces `client=desktop` receipt/display events, joined via
message ID to the daemon's `client=menubar` send. iOS emits its own three
client stages. Do not invent a Menubar display event.

An empty list, unchanged refresh, or successful transport alone emits no
reply receipt. Clients deduplicate by event/message/run. `step=live` means the
original message was sent by that client session; `history` means the client
first observed another traced message, including an initial/history load.
Historical observations are not evidence of a new reply to that client's send.
Old traces over 24 hours are omitted from client receipt/display reporting.
Receipt does not imply display; hidden or scrolled-out replies can lack a
display event. These best-effort events do not acknowledge the delivery of a
message to a person.

## Destination and read path

Every event class above goes to `POST https://runfennec.com/api/telemetry`, then
the Worker's `TELEMETRY` binding, dataset `fennec_telemetry`. Isolated tests use
`https://fennec-website-test.runta-inc.workers.dev/api/telemetry` and
`fennec_telemetry_test`. Go uses `FENNEC_TELEMETRY_URL` to select the test Worker;
the iOS Debug acceptance run uses `FENNEC_TELEMETRY_TEST=1`.

Read through Cloudflare's Analytics Engine SQL API with the account's existing
analytics-read authorization. Do not print bearer tokens or put them in query
artifacts. Record the query, dataset, deployment version, source commit,
correlation IDs, result, and time of observation. Receiver deployment alone
does not prove that the guest initialized its sender or that the support
identity can query the resulting data.

Columns are appended, not reused. `blob16=user_id`, `blob17=project_id`,
`blob18=message_id`, `blob19=run_id`, `blob20=message_kind`.
`double8=occurred_at_ms`, `double9=calls_started`, `double10=calls_completed`,
`double11=calls_with_usage`, `double12=missing_usage`,
`double13=usage_written`, `double14=retry_delay_ms`, `double15=in_flight`,
`double16=last_completion_ms`, `double17=instrumentation`,
`double18=accounts`, `double19=magpie` (Mac `credential_import`, FEN-902).
Existing columns include `blob1=event`, `blob2=client`, `blob3=version`,
`blob7=install_id`, `blob8=session_id`, `blob9=op`, `blob10=outcome`,
`blob11=error`, `blob12=step`, `double2=duration_ms`, and `double5=attempts`.
Absent doubles are `-1`; absent blobs are empty strings.

For one original message, substitute its opaque ID and use the alias in
filters/order clauses where a selected column is aliased:

```sql
SELECT timestamp AS received_at, double8 AS occurred_at_ms,
       blob1 AS event, blob2 AS client, blob3 AS version,
       blob7 AS install_id, blob8 AS session_id, blob16 AS user_id,
       blob17 AS project_id, blob18 AS message_id, blob19 AS run_id,
       blob20 AS message_kind, blob10 AS outcome, blob11 AS error,
       blob12 AS step, double2 AS duration_ms,
       double9 AS calls_started, double10 AS calls_completed,
       double12 AS missing_usage, double5 AS attempts,
       double14 AS retry_delay_ms, _sample_interval
FROM fennec_telemetry_test
WHERE message_id = '<random-message-uuid>'
ORDER BY occurred_at_ms
LIMIT 1000 FORMAT JSON
```

Health and capability for an account, including the cloud process identity:

```sql
SELECT timestamp, blob1 AS event, blob2 AS client, blob3 AS version,
       blob8 AS session_id, blob12 AS step, blob16 AS user_id,
       double8 AS occurred_at_ms, double15 AS in_flight,
       double16 AS last_completion_ms, double17 AS instrumentation
FROM fennec_telemetry_test
WHERE user_id = '<account-uuid>'
  AND event IN ('queue_service', 'owner_consumer')
ORDER BY occurred_at_ms DESC LIMIT 100 FORMAT JSON
```

Use `SUM(_sample_interval)` for counts and group by event/client/run when
checking completeness. `timestamp` is Worker receipt time, while
`occurred_at_ms` is the sender's clock; batching and indexing can reorder
arrival. Cross-device duration uses wall clocks and is not a calibrated
network benchmark. Do not infer a stall from one delayed batch.

## Opt-out and missing signals

The installed thread-service configures `Client=cloud`, with cloud consent
required. The existing authenticated board transport carries the analysis
switch and validated internal account UUID, never an email. Preference
metadata also travels with a Mac channel send and is applied before board
acceptance, so the first message need not wait for the background sync tick.
Preference sources are independent random IDs stored privately; any explicit opt-out
vetoes another installation's opt-in. The sender checks current preferences
before recording and flushing, and clears queued events when their generation
changes. Environment opt-outs remain authoritative. No raw service.log,
owner-usage.jsonl, Magpie request body, session transcript or provider
diagnostic is uploaded. The receiver validates UUIDs, timestamps, enums and
numeric fields and discards everything else.

On an authorized test/support guest, the existing authenticated board route
has a read-only diagnostic:

```sh
fennec-terminal board-call GET /v1/telemetry/status
```

This reports instrumentation support, whether preferences arrived, effective
consent, thread-service and consumer snapshots, process session/version,
in-flight count, optional last completion, and stale flags after 120 seconds.
The snapshots are private local files and continue updating while uploads are
off. No additional support access is provisioned by this feature. The local
daemon's existing `telemetry.status` also reports instrumentation support.

Interpretation requires both transport status and instrumentation status:

- No status route or no capability marker: old/uninstrumented deployment is
  possible. Schema 2 alone cannot establish owner support.
- Preferences not received: cloud reporting remains disabled; a client event
  alone does not establish a working cloud sender.
- Effective consent false: silence is expected. No opt-out event bypasses the
  opt-out. An offline client updates its guest only after reconnection.
- Service heartbeat without a ready consumer: service liveness does not
  establish owner readiness.
- Fresh local service/consumer snapshots with consent enabled but no AE
  heartbeat after its indexing delay: investigate the telemetry delivery
  path; this alone does not establish a stalled owner.
- Fresh consumer heartbeat with persistent in-flight work and no new
  completion: inspect the latest correlated model/persistence events. This
  indicates unfinished observed work, not its root cause.
- No recent collector event and an unreachable status route: offline,
  telemetry delivery failure and process failure remain possibilities;
  absence alone does not distinguish them.

Infrastructure API success and trace-linked Cloud Logging records do not
prove owner execution or reply delivery. Google Cloud Trace span access is
separate from Logging read access; a denied span query cannot establish that
no owner spans exist. This implementation adds no APM product/exporter and
does not enable Magpie body/session exports or centralize local guest logs.

## Installed-path acceptance

Run `scripts/owner-telemetry-qa.sh` through `fennec-terminal build-exec` on
Linux. It builds the real terminal binary and runs its `thread-service run`
and `board-call` entrypoints inside a disposable Docker network/home. Only a
loopback bridge is published. The model gateway is a deterministic test
replacement, so this validates instrumentation/control flow, not a provider's
production behavior. No credentials or customer board data enter it.

The Debug-only iOS bridge accepts only `127.0.0.1:18746` with the explicit test
Worker flag. On the dedicated worker simulator, run
`scripts/check-owner-telemetry-ios.sh` through `build-exec --platform macos`.
The installed app sends from its real composer, polls the installed guest,
and displays its reply. The UI test records a screenshot and opaque
correlation evidence. The test is skipped if that fixture is absent; a skip
is not acceptance. Query the actual test dataset after the app has flushed
and require the same original message ID from send to visible reply.

For Desktop, run `scripts/check-owner-telemetry-desktop.sh` through the same
macOS build executor. It starts an isolated control socket and the real
Desktop binary, uses its existing composer automation entry point, and waits
for a live reply paint. Debug builds explicitly opt into telemetry in this
background QA window with `FENNEC_TELEMETRY_TEST=1`; other background captures
remain silent. The control adapter replaces account authentication and
cloud transport with the loopback bridge; it calls the production daemon's
board-operation and telemetry handlers. Thus its `menubar` send label tests
the shared daemon reporting path, not a separate Menubar renderer. The
production Go sender posts its events to the test Worker. Neither acceptance
fixture verifies an upstream model provider or the normal authenticated
cloud relay. Both use a synthetic account UUID, never a person's account.

Also verify opt-out drops queued events, identity never accepts an email,
another device cannot undo an opt-out, stopped/uninstrumented collectors are
distinguishable via the diagnostic, canceled/failed calls retain completion
metadata, and history/empty refreshes are not counted as a live reply.
