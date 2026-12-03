# Cloud memory headroom

Run `sudo bash deploy/cloud-memory/install-swap.sh` on a systemd Linux cloud
computer with no active swap and at least 8 GiB free disk. It reserves a
permission-restricted 4 GiB swap file and enables its systemd swap unit across
reboots. Existing swap configuration is left alone. It does not change
swappiness, restart agents, close browser tabs, or remove profiles.

Swap absorbs temporary compilation peaks and allows cold anonymous pages to
leave RAM; it is not additional physical memory or a cure for sustained
overcommit. Monitor `MemAvailable`, swap usage and `/proc/pressure/memory`.
RSS summed across processes double-counts shared pages; also record PSS from
`/proc/PID/smaps_rollup` and include child processes when attributing services.

The queue scheduler releases Claude/Codex terminals after a delivered request
has remained in review for 30 minutes and the labelled terminal has reported
done for at least 30 minutes. Working, blocked, background-active, needs-user,
manual and uncertain terminals are preserved. Request status, history and
agent conversation files remain; a follow-up uses the existing resume path.
This applies on each scheduler's own computer, without closing the request.

To remove the swap buffer, first ensure enough available RAM to read its used
pages back, then stop and disable `var-lib-fennec-swapfile.swap`, remove its
unit and `/var/lib/fennec/swapfile`, and run `systemctl daemon-reload`.
Never run swapoff while memory is under pressure.
