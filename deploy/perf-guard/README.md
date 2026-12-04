# Performance guards (on demand)

FEN-936 disables both cloud timers. These unit definitions record the previous
installation for reproducibility; do not enable the timers by default. Install
only the service for an explicitly requested complete measurement, then run
`systemctl start perf-guard.service` or `systemctl start ios-perf-guard.service`.
The existing scripts and historical reports remain available. Full measurements
use shared workers and may take two hours; they are not push gates.

To retire an existing scheduled installation:

```sh
systemctl disable --now perf-guard.timer ios-perf-guard.timer
```

## Why the last report failed

The report at 2026-12-04 04:26 (UTC+8), commit b32362fb, contains seven
failed budgets. It is one persisted failed run, not evidence that current main
has been measured repeatedly since then:

- Thread detail and Mark done exposed repeated request scans and whole-journal
  JSON encoding. FEN-836 already fixed these with mention/replica caches.
- Three offline metrics included historical disconnects in a 24-hour window;
  FEN-836 fixed parsing of the Mac's local log timezone, and FEN-824 fixed the
  relay disconnect. Old episodes remain until the measurement window expires.
- Thread list and Routines each had five WAN samples, so p95 was the maximum;
  FEN-836's reruns identified link jitter, with one rerun passing and another
  exceeding the Routines budget. This is not grounds to relax the budget.

See project knowledge `performance-guard.md` and FEN-836 for retained evidence.
The FEN-935 audit recommends on-demand guards: changing live fixtures, shared
worker load and sparse WAN samples need a same-fixture comparison before a
performance conclusion. Stopping unattended schedules fixes the obsolete
continuous-guard deployment; it does not turn the old FAIL into PASS. Keep the
report unchanged and identify its commit/date when using it. A current passing
performance result requires an explicitly requested new measurement.
