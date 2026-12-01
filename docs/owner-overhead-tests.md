# Owner request overhead checks

`make test-owner-performance` enforces the original FEN-314 latency budgets:
the median wake-to-request time must be below 10 ms, and the median
post-to-request time must be below 100 ms. It runs three independent fixtures,
with nine external posts per fixture. Every fixture must pass both budgets.

Run this target on an otherwise quiet machine, after other tests and builds
have finished. CI runs it as a separate sequential step after `make test`.
It uses `FENNEC_OWNER_PERF=1`, disables test-result caching with `-count=3`,
and does not use race instrumentation. Explicitly requesting the performance
check with `-race` fails rather than silently omitting the assertions.

The ordinary suite runs `TestRunnerRespondsToExternalPosts`, using the same
fixture and real runner, filesystem, subprocess posts, and HTTP client. It
checks that each post finishes, produces exactly one request, and reaches the
gateway with its content. It logs latency for diagnosis but does not treat
shared-host scheduling latency as a product performance regression. Both
paths wait for the runner to stop before destroying the fixture. Linux watcher
tests separately require filesystem writes to produce notification events.

The fixture contains 180 threads, 60 follow-ups, and 500 channel messages.
The HTTP server is a local fake Magpie; no model inference or external network
is measured. The wake boundary is the runner's scan after notification; the
send boundary is the HTTP client's request-written timestamp. Post-to-request
starts at the persisted message timestamp. These are elapsed-time measurements:
descheduling, filesystem waits, and HTTP scheduling remain included. They are
not CPU time, and subtracting unrelated process CPU usage would not recover
the latency of this asynchronous path.

## FEN-500 reproduction

The unchanged pre-fix test binary passed three normal runs (wake medians
3.106, 3.363, 2.738 ms). Pinning that same binary and eight CPU-bound shell
processes to CPU 0 made all three runs fail (13.162, 14.756, 16.536 ms).
The 10 ms assertion is therefore sensitive to scheduler contention even
without a source change. This demonstrates environmental sensitivity, not a
claim that real performance can never regress.

Previously, normal non-race package-parallel tests enforced those wall-clock
budgets under uncontrolled contention, while CI's `make test` used `-race`
and returned before either assertion. The separate mandatory CI step both
removes that contention from the intended measurement and closes the missing
CI performance coverage. There is no threshold increase, retry-until-pass,
or subtraction of slow samples. The dedicated check still fails on an
overloaded measurement host; investigate the host and measurements in that
case instead of treating a functional suite pass as latency evidence.

Measurement provenance: cloud-local Linux amd64 host `runta`, kernel 6.12.8,
eight available CPUs, Go 1.27.1; client and fake server in the same process
over loopback, with the posting helper in a subprocess. Cloud provider,
region, zone, and external network provider are unknown and irrelevant to
this loopback boundary. Baseline owner sources are from `45b60664`; the fix
changes test orchestration only. Measurements began at
2026-12-02 02:24 (UTC+8), equivalent to 2026-12-01T18:24Z. Raw logs are retained
in the FEN-500 session workspace under `evidence/`. Normal and contended
results are separate workloads and must not be compared as equivalent hosts.

After the change, three contended functional runs passed (wake medians
14.508, 12.417, 20.479 ms). The explicitly enabled performance check still
failed under contention at 32.400 ms, confirming that its budget is active.
After ending the artificial load and completing the full race suite,
`make test-owner-performance` passed all three fixtures: wake medians
3.006, 2.882, 2.748 ms; post medians 6.528, 5.075, 4.904 ms. The related owner
and board suite, full `make test` race suite, and `make check` passed.
