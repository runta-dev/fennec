# Mac board transfer investigation (FEN-501)

## Boundary and provenance

Measurements were made on 2026-12-02, starting at 02:28 (UTC+8).
The client is the owner's arm64 MacBook, reached as
`Shiqis-MacBook-Pro.local`. Its physical location, network type and ISP were
not independently verified. The server is the account's Runta Linux cloud
computer; its underlying provider, region and zone are unknown.
Other agents were active and installed development builds during the run.
These are loaded-path measurements, not idle-network capacity guarantees.

The Mac probe times writing a `board.call` or `board.local.call` control-socket
request through receiving and decoding the complete JSON response. It does
not time a rendered frame. The workload is
`GET /v1/projects/fennec-c98514/requests`, including the entire current list.
The live board changes while requests are processed; report response sizes
alongside durations rather than treating successive snapshots as identical.

Raw reports and Go probe sources are retained in the FEN-501 session workspace
`/root/.fen/cf31ad48da0b0978139066e477697033/probe/`. Raw records carry RFC3339
measurement timestamps. Client timestamps include `+08:00`; cloud process
timestamps use `Z`.

## Current baseline, not the FEN-483 historical sample

- One remote response at 02:28 took 11.422 s for 734,703 control-response bytes.
  Subsequent installation interrupted that probe; it is not a stable batch.
- A detached batch at 02:30:56, 02:31:26 and 02:31:56 hit the existing 30 s
  deadline in all three remote reads. The Mac's observed installed source was
  `60d4e087473918f4b9fd987bdbb7c1d13417d8e8`. This followed installation and
  preparation; it must not be described as a quiet-link capacity test.
- The same probe then read the local list in 22.315, 29.398 and 16.027 ms,
  each returning 698,567 control-response bytes. This is the route the native
  Mac desktop actually uses (`board.local.call`), including JSON decoding.
- The cloud handler generated a 711,182-byte, 303-row response in 50.651 ms
  on its first read and 4.676/5.200 ms with the store cache warm. A best-speed
  gzip encoding was 290,473 bytes. This measures generation in a local probe,
  not the deployed resident's complete response latency.
- Three separate direct OpenSSH executions, bypassing the resident packet
  scheduler, read 703,475 bytes in 10.255, 11.283 and 16.733 s. This includes
  SSH connection setup and the complete reply; an installation overlapped.
  It demonstrates that the wider path also needs investigation, not that a
  particular external network component has been isolated.

The historical "request list takes 19 seconds" was a remote `board.call`
measurement. It is not evidence that current Mac list rendering takes 19 s.
Neither these API measurements nor the previous report establish render time.

## Findings and changes

The capacity monitor uploads three random 128 KiB bodies to an HTTPS endpoint.
A fresh pre-fix batch took 14.096 s and returned 25,301 bytes/s. That value
would produce a 22,771-byte/s root budget and 17,079-byte/s bulk budget.
It is a fresh detector measurement, not a readout of an existing broker's
historical live configuration.

The TLS trace identified the issuer as
`runta-egress-gateway-intermediate:<worker>` and its parent as `Runta Egress CA`.
Thus the probe was measuring an intercepted HTTPS upload through the egress
proxy, not the SSH connection's egress path. One trace spent 0.715 s through
TLS, completed the request write at 2.577 s, and received the complete HTTP
200 acknowledgement at 3.693 s. Subtracting only TCP/TLS setup would not remove
the unrelated upstream-path cost.

Commit `65aa3365` rejects capacity results with that known proxy chain. It
preserves the previous valid budget, or the existing conservative 128 KiB/s
startup fallback with 96 KiB/s for bulk traffic. Direct slow-link measurements
still lower budgets; no new rate floor or priority bypass was added.
`traffic-v6` prevents newly started residents from reusing a v5 broker with a
proxy-derived budget. Old brokers drain with their sessions; no live session
is killed to apply a rate change.

The same change negotiates gzip for large board JSON responses. Older clients
continue receiving identity responses. Go's HTTP transport already negotiates
and decodes gzip, so the application receives the same JSON. Small responses,
binary attachments, explicit error responses and HEAD remain uncompressed.
Local board reads disable compression to avoid extra CPU work for in-memory
traffic. Compression adds no polling or full-response buffering beyond the
JSON encoder's existing buffer, and the resident's packet priority, bounded
windows and independent socket streams are retained.

## Validation

- Full board package tests passed.
- Compression tests passed with race detection, including gzip trailers,
  unchanged decoded bytes, standard HTTP automatic decompression, negotiation,
  small/binary/error/bodyless responses and legacy identity behavior.
- CLI board tests passed.
- Traffic, shared broker and terminal-stream packages passed with race
  detection, including slow-link budgets and bulk-transfer/ping fairness.
- A new regression rejects proxy-derived measurements without publishing a
  changed budget or overwriting a previously accepted measurement.
- Source-language and terminal-localization checks passed.

## Deployment measurements

The signed worker build uses merged source
`54328b8094fd2f97472818a12de4f877cd80a318`, including `65aa3365`.
The development version is `0.3.12020256-dev`. It was installed at
2026-12-02 03:01:08 (UTC+8), with matching daemon/app build IDs and a connected
Mac relay. The signed build ran on the Jarvis worker; installation used the
existing Mac signing identity and opened the app in the background.

| Start (UTC+8, 2026-12-02) | Remote full-response seconds, three samples | Local full-response milliseconds, three samples | Decoded control-response bytes |
| --- | --- | --- | --- |
| 03:02:50 | 14.730, 15.077, 8.575 | 33.646, 28.082, 24.953 | 678,481 |
| 03:05:06 | 26.446, 19.029, 27.639 | 31.954, 27.922, 31.683 | 678,481 |
| 03:12:01 | 8.404, 8.966, 12.847 | 15.469, 20.881, 12.033 | 666,898 |

The last batch followed another agent's installation: the subsequently checked
app version was `0.3.12020310-dev`, and the active cloud resident's embedded
source revision was `455a16be1a74cd006806ac46a773aaf97e1e66d2`, a descendant of
the fix. The first two batches used our installed build. Do not treat the last
batch as a controlled comparison of identical binaries. Raw Mac records are
in `mac-results.txt`, `mac-final.txt` and `mac-current-source.txt` in the session
artifact directory. Times in this table correspond to 2026-12-01
19:02:50Z, 19:05:06Z and 19:12:01Z respectively.

All nine post-install remote reads succeeded, compared with three baseline
timeouts; however, the changing payloads and concurrent activity prevent an
isolated speedup claim. **The remote full-list target of two seconds is not
met.** Local list API reads were already below two seconds before this change;
neither set of measurements establishes time to the first rendered frame or
freshness of the synchronized local snapshot.

## Remaining SSH transport evidence

Two read-only `ss -tinp` observation windows sampled the active resident's
SSH connection once per second. `SSH_CONNECTION` and the resident's sshd
parent both identified `10.0.2.13:22` to `10.0.2.1:53560`. This is the cloud
guest's TCP peer; it does not identify the Mac's ISP or separate gateway and
last-mile behavior. The same sshd carrier survived resident replacement.

| UTC observation interval on 2026-12-01 | Samples | Newly acknowledged bytes | Newly retransmitted bytes | Mean acknowledged bytes/s | Observed send queue bytes |
| --- | --- | --- | --- | --- | --- |
| 19:11:33Z–19:12:17Z | 45 | 947,800 | 65,424 | 21,541 | 0–112,076 |
| 19:12:32Z–19:13:17Z | 45 | 1,033,180 | 83,092 | 22,960 | 220–96,996 |

These correspond to 03:11:33–03:12:17 and 03:12:32–03:13:17 (UTC+8) on
December 2. The first interval overlaps the first two reads of the last batch;
the second follows that batch and includes other ongoing traffic. Counters
cover all traffic on this shared carrier, not just board responses. They are
interval deltas, not historical lifetime totals or an idle capacity test.
Raw snapshots are `tcp-interval.txt` and `tcp-interval-repeat.txt`; the artifact
`summarize-tcp.go` computes the differences.

For example, at 19:12:14Z the connection had 92,628 bytes queued, 85,388 not
yet sent, a congestion window of five 1,448-byte segments and approximately
150 ms smoothed RTT. Application data had reached the kernel and was waiting
for the TCP carrier. Ongoing retransmission and this backlog demonstrate a
remaining bottleneck below board JSON generation. Retransmissions do not by
themselves identify physical packet loss, its location, or an external party.

The response is still large after compression: the representative 711 KB
snapshot encoded to 290 KB. The existing 96 KiB/s bulk fallback alone needs
about three seconds for that compressed body, before JSON/base64 transport
framing and other users of the shared budget. The observed shared TCP delivery
is substantially slower. Raising application limits cannot establish a
two-second full-snapshot target on this path and could increase backlog.

## Actionable follow-through and acceptance limits

- Investigate the Runta SSH gateway/carrier with these exact UTC windows and
  connection tuple. Collect gateway-side retransmission, queue and forwarding
  timings alongside guest counters to distinguish gateway shaping, forwarding
  delays and the Mac access path. No gateway telemetry was available in this
  investigation; attribution to the user's network would be premature.
- Reduce remote list transfer with a summary-only paged first response and
  incremental synchronization; fetch thread bodies on selection. Keep the
  existing local desktop read path and explicitly test snapshot freshness.
  At the observed shared throughput, a small first page is more realistic than
  returning hundreds of kilobytes within two seconds.
- Repeat API and actual first-frame measurements on a stable installed build,
  recording concurrent traffic. Keep the remote-transfer goal open until the
  measured boundary meets it. No foreground UI probe, synthetic bandwidth
  flood, network disconnect, or unrelated process termination was performed.

FEN-498 connection-state changes and FEN-468 CPU work were retained. This
change adds no polling to the Mac's local board reads. The remaining limitation
is recorded in the project knowledge and agenda rather than declared fixed.

## Continuation: fresh desktop first-screen loading

The owner kept FEN-501 open and requested summary pages, incremental refresh,
gateway telemetry and actual MacBook paint measurements. The new desktop path
does not wait for the legacy full-list response:

- `GET /requests/index` returns at most 20 lightweight summaries, ordered like
  the visible list. Thread bodies, images, original messages and full run
  metadata stay in the existing detail endpoint. Compact session references
  remain in summaries so existing session navigation still works.
- `/requests/index/{offset}/{revision}` loads subsequent pages in the
  background. The revision rejects mixed snapshots when rows change or move
  during pagination. The client restarts a changed snapshot with a bounded
  retry, preserves the first page on later-page failure and exposes Retry.
- `/requests/changes/{at}` returns changed summaries and the current IDs so
  deleted rows disappear. A large delta resets to a bounded first page. The
  checkpoint is committed only after all pages arrive; file modification
  times, with one second of overlap, cover updates during a read.
- These routes go to the cloud even through `board.local.call`. Opening the
  Sessions tab confirms current summaries immediately, without waiting for
  an older background pagination task. Cached rows remain available during
  refresh. Existing local board changes drive subsequent refreshes; no new
  periodic polling was introduced. Board-scope and generation checks discard
  stale results; switching projects stops further hidden-page reads.

At 2026-12-01T20:20:50Z, a 308-request project returned 25,596 bytes for its
first 20 summaries, 11,110 bytes with best-speed gzip, including compact
session references. The following unchanged delta returned 1,279 bytes for
zero changed rows and the current IDs. The cloud-local `board-call` process
took 57.4/58.3 ms respectively, including
process startup. These sizes replace approximately 290 KB of compressed full
list data on the first-screen critical path; they do not imply that the SSH
carrier's physical throughput improved.

### Measurement method

The probe runs the real installed native desktop, daemon, cloud API and paint
path in a separate background window on the owner's MacBook. It never
activates the user's window. The screenshot hook invokes the same Sessions
opening handler as the tab. Its timer starts when the app handles that action
and stops at the end of the native paint containing the expected leading rows.
This excludes screenshot-command polling, process startup, GPU presentation
and physical display scanout. It is not an HTTP-only or preview-fixture test.

Before each sample, a cloud read records the leading three visible rows'
number, title, status and update time. A paint cannot finish the measurement
until those match. In `fresh` and `cold` modes it must also follow a successful
cloud request **started after the opening action**. Thus an already matching
local cache cannot satisfy the cloud-confirmed measurement. Cold mode clears
only that test window's list and summary checkpoint; the app and daemon are
already running, matching a first visit to the request list rather than cold
machine startup. First-page responses provide all 20 current summaries, not
just the three independently checked rows.

The client location, ISP and access network remain independently unverified;
the server is the same Runta Linux guest with unknown underlying region and
zone. Other development work was active. These measurements use a background
window and include its frame scheduling; they are not unloaded foreground
display guarantees. Screenshot `baseline-ui.png` confirms the real request
cards, project, channel and Sessions tab were displayed.

### Preliminary paint results

| Scenario | Five action-to-paint samples (seconds) | Boundary |
| --- | --- | --- |
| Before summary paging, already matching local rows | 0.220, 0.225, 0.223, 0.222, 0.221 | Expected rows painted; no post-open cloud confirmation |
| After summary paging, already matching cached rows | 0.227, 0.228, 0.211, 0.222, 0.205 | Same cached-row paint boundary |
| After summary paging, empty window list | 1.437, 0.945, 0.805, 0.754, 0.822 | Post-open cloud first page and expected rows painted |
| After summary paging, incremental refresh | 0.413, 0.826, 0.612, 0.424, 0.428 | Post-open cloud delta and expected rows painted |

All ten cloud-confirmed samples were below two seconds. The old desktop did
not guarantee a cloud check on opening, so the first row is not a valid
before/after comparison for freshness confirmation. Its existing local paint
was already fast. The previous 8–28 s numbers describe the legacy remote
full-response boundary, not native list opening; no 19 s-to-0.8 s rendering
speedup is claimed.

Raw sample windows on 2026-12-01 (UTC) are 19:35:48–19:36:05 for the baseline,
20:00:21–20:00:35 for cold pages, 20:01:23–20:01:38 for incremental confirmation
and 20:03:36–20:03:51 for cached paint. Add eight hours for the owner's local
time on December 2. Files are `baseline-ui.jsonl`, `after-ui-cold.jsonl`,
`after-ui-fresh.jsonl` and `after-ui-warm.jsonl` in the original artifact
directory. `expect/main.go` and `measure-ui/main.go` contain the Go harness;
`page-stats/main.go` records payload sizes.

The baseline installation was reported as `bd7d6dff` before the run and
contained instrumentation `dab70e40`; an independent executable hash at each
baseline action was not captured. The post-change measured installation was
verified as `970fbadb7ee9668145452dc29e9f8ea0f99b6411`, version
`0.3.12020356-dev`, containing the summary implementation and post-open
confirmation guard. It includes concurrent FEN-468 changes, so these results
do not isolate the contribution of a single patch.

### Final visible-frame acceptance

The final observer additionally requires the project and tab transition,
leading cards and skeleton-to-content reveal to reach at least 99% opacity.
It then stops at the end of that paint. This prevents a transparent first
paint from satisfying the visible-screen criterion. The earlier table is
retained as preliminary paint data, not substituted for this stricter check.

The installed source was
`f6c898bae8223a9714dd31e35e3b6edbadc79c87`, version `0.3.12020418-dev`, a
descendant of our tested worker build `94010cd7` and visibility instrumentation
`a98a75f7`. The regular installer verified ancestry and kept the newer build
installed by FEN-468. The shared installation lock was held during these
samples and released afterward; source checks before and after match exactly.

| Scenario | Five post-open cloud-confirmed, visible-paint samples (seconds) | Median | Maximum |
| --- | --- | --- | --- |
| Empty window list | 1.038, 1.005, 0.978, 1.072, 1.125 | 1.038 | 1.125 |
| Incremental refresh | 0.509, 0.792, 1.058, 0.430, 0.431 | 0.509 | 1.058 |

**All ten final samples were below two seconds.** UTC measurement windows on
2026-12-01 are 20:19:48–20:20:03 and 20:21:09–20:21:25, respectively; locally
these are December 2, 04:19:48–04:20:03 and 04:21:09–04:21:25 (UTC+8).
Artifacts are `visible-ui-cold.jsonl`, `visible-ui-fresh.jsonl`,
`visible-source.txt`, `visible-ui.png` and `final-page-stats.jsonl`.
These verify first-screen freshness and visibility on the tested MacBook and
link, not a bound for every future outage or network condition.

### Validation and remaining telemetry access

The full board package passed race detection. New request-index tests passed
three repeated race runs, covering bounded payloads with large message/image
fixtures, complete pagination, changed/deleted rows, revision conflicts,
large-delta reset, old detail behavior and HTTP validation. CLI routing tests
passed. The signed Jarvis build at `efc7efb7` passed eight desktop tests:
request-list merge/failure/retry, board scope and request-list motion. English-source
and localization checks also passed during implementation. The later signed
build at `94010cd7` passed the same eight desktop tests; the final compact
session-reference payload also passed targeted board race tests.

Historical gateway log queries were attempted for
2026-12-01T19:11:33Z–19:13:17Z, filtering the runtime UUID and observed port.
Jarvis's existing `gcloud` identity returned `Reauthentication failed`; its
application-default credentials are absent. The Mac's existing gcloud login
returned the same reauthentication error. No gateway log or trace rows were
retrieved, and no credentials were copied between machines. An official
browser login was started on Jarvis and awaits the owner's one-time code.

The Runta integration source inspected at
`a19191d83c4c6ec6872bcf355dd5e8fd54005767` exposes gateway active-connection,
connection-outcome and route-attempt counters plus connection/authorization
spans. It does not expose per-connection TCP retransmission or send-queue
history in `crates/runta-ssh-gateway/src/telemetry.rs`. That is source evidence,
not confirmation of the deployed build or available platform-level telemetry.
After authentication, query historical gateway/worker logs and traces first;
if per-flow counters were not collected, a synchronized live gateway/worker
and guest capture is needed to attribute the remaining carrier retransmissions.
The UI payload fix is verified, but that attribution is still open on FEN-501.

## Attribution of the carrier retransmissions (FEN-1308)

Production telemetry for the two `ss` windows above was read on 2026-12-11
(UTC+8) from `runta-prod` Cloud Logging, read-only. The cause was the Runta
worker's per-runtime egress shaper, not the SSH gateway and not the Mac's
access network.

- The guest's TCP peer `10.0.2.1` is the worker tunnel on the same host, so
  the retransmissions and the 150–214 ms RTT (median 191 ms; windowed minimum
  65–95 ms) belong to the guest-to-host hop. The same hop now measures
  0.013 ms minimum RTT. The peer's receive window stayed at 281–289 KB in all
  90 samples: the tunnel, gateway and Mac were not pushing back.
- Worker `7406da24-6787-499a-8a40-fbcf46ba7899` (pool `ovh`) had applied
  `limit_bps=4000000` to runtime `01a215a7-9396-70a3-ba79-b249287951d2` on
  2026-12-01 00:32:02 (UTC+8). The limit became 8,000,000 on 2026-12-03
  15:24:47 (UTC+8).
- The egress gateway's one-minute summaries for that runtime report
  23.8–27.2 MB of guest TCP upload in every minute from 03:04 to 03:15 (UTC+8)
  on December 2: 397–453 KB/s of payload against a 500 KB/s cap that also
  carries headers, ACKs for 5–22 MB/min of downloads, UDP and the SSH carrier.
  The shaper was full for the whole observation. The SSH carrier received
  21.5–23.0 KB/s of it, with 6.9% and 8.0% of acknowledged bytes retransmitted
  in the two windows.
- The shaper at that time was a TBF with its default FIFO (100 ms): one queue
  shared by every flow, tail-dropping the carrier's segments together with the
  bulk uploads. This is the mechanism FEN-607 measured later the same day.
- SSH gateway logs in the window contain only rejected scanner connections.
  Neither the gateway, the worker tunnel nor the worker exports per-connection
  retransmission, queue or qdisc counters, so there is no direct host-side
  drop count; the attribution rests on the guest counters plus the logged rate
  limit and egress volume.

Runta PR 2186 (`fq_codel` under the TBF, `TCP_NODELAY` on the tunnel socket)
merged on 2026-12-07. The worker restarted with changed binaries on
2026-12-08 23:29 (UTC+8) and the runtime cold-started on 2026-12-10 19:16
(UTC+8). A light live sample on 2026-12-11 01:32:53–01:33:38 (UTC+8), while the
guest was uploading 3–7 MB/min through the egress gateway:

| Carrier measurement | 2026-12-02 windows | 2026-12-11 sample |
| --- | --- | --- |
| Smoothed RTT to the host, median | 191 ms | 4.9 ms |
| Retransmitted bytes per acknowledged bytes | 6.9% / 8.0% | 20 bytes in 1,354,208 |
| Largest send queue | 112,076 bytes | 17,476 bytes |
| Peak acknowledged bytes in one second | about 30 KB | 359 KB |

512 KiB and 1 MiB of random data sent to the Mac over the relay took 2.66 s
and 4.77 s including about 0.3 s of SSH setup, roughly 220–235 KB/s end to
end, ten times the December 2 rate. The live sample ran at lower background
upload than December 2 and used no saturating load, so it does not prove the
behaviour of the new queue under a full shaper; FEN-1293 measured that
separately. The host's `tc` state could not be read: the worker is an OVH
host outside the Google Cloud project, and no qdisc metric is exported.
