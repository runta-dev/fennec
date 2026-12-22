# On-demand performance checks

Keep `perf-guard.timer` disabled. For an explicitly requested complete
measurement, install the service on the cloud computer and run
`systemctl start perf-guard.service`. The guard uses shared workers and
can take up to two hours.

See the [performance guide](../../docs/performance-guard.md) for the measured
operations and report format. Keep historical results with their source
commit and date.
