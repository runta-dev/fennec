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
is recorded in the queue knowledge and agenda rather than declared fixed.
