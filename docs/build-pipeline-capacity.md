# Development build capacity (FEN-789)

Status: operational rollout and partial measurements, recorded on
2026-12-04 at 00:37 (UTC+8). Full-main validation and the full Desktop cache
comparison remain incomplete. Do not use the small Rust fixture to predict
full application build speed.

## Implemented capacity

Jarvis has two persistent build slots with separate kernel locks. Development
worktrees retain stable paths; CI uses persistent, runner-specific target
directories. Installation retains its own lock. Both dedicated macOS runners
have been observed compiling concurrently. Two is a temporary conservative
configuration, not a measured optimum. The required two/three/four/five-slot
throughput comparison is still outstanding.

The later user policy (#3299) removes per-push tests and compilation entirely.
Feature threads push code directly; compilation belongs to shared main batches.
The `Nightly tests` workflow runs full checks on existing Linux and Jarvis
runners. See `docs/nightly-tests.md`. The Linux runner retains its 4 GiB
memory limit and four-CPU quota. Shared build admission still applies.

Do not count a MacBook online notification as a usable slot. The latest real
SSH probe failed. Do not add work to it until connectivity and its permitted
background capacity are verified. Do not alter user windows or network settings.

## Observed queue changes

| Measurement | Before | Observed after | Limitation |
| --- | --- | --- | --- |
| Local macOS build concurrency | One shared development lock | Two active isolated compiler workloads | No controlled two-versus-three-slot throughput benchmark |
| GitHub macOS job created-to-started | Median 123 s, P95 1,359 s, maximum 3,428 s | First two self-hosted assignments took 3 s each | Assignment is not build start; tools, pool admission and compilation add time |
| Development lock wait | Surviving successful logs: median 0 s, P95 30 s, maximum 50 s | FEN-794 acquired slot 2 after 1,085 s and completed successfully; held it for 612 s | Historical sample omits many long waits and failures; not a comparable speedup sample |
| Main `ffde0166` platform check | No matched baseline | Slot 1 wait 1 s; request-to-finish 861 s, successful | Package and Desktop checks still running at observation |
| Main `ffde0166` Desktop check | No matched baseline | Slot 2 acquired after 486 s, following disk reclamation | No successful final build result yet |

The GitHub baseline covers 443 Check runs and 1,250 macOS jobs in the 24 hours
starting 2026-12-02 20:45 (UTC+8). Of those jobs, 1,096 had a start timestamp
and 154 had none. The local historical lock sample contains only 36 surviving
successful log entries. Neither dataset establishes a controlled before/after
build-time improvement.

At 23:33 (UTC+8), Jarvis had 28 GiB free and load 35.30. Two live simulators
belonged to active FEN-797 and FEN-761 work; they were preserved. FEN-798 has
not been allocated an additional simulator slot. Its regular dispatcher rejects
this load even when instantaneous CPU is below 70%. Placement also checks
memory and disk; pool admission adds workload-specific disk reserves.

## Cache and filesystem experiments

| Option | Measured time | Space | Concurrency and maintenance | Decision |
| --- | --- | --- | --- | --- |
| Fixed paths, persistent target per slot | Small taffy fixture: cold 1.95 s, same-target warm 0.16 s | Fixture target about 17.5 MiB; full Desktop total not yet measured | Separate target for each active compiler; stable directories and lock-aware cleanup | Deployed for immediate isolation and cache reuse |
| Local sccache 0.20.1 | Fixture cold 1.99 s; different-worktree warm 0.39 s; recorded 5/5 cacheable hits and four non-cacheable calls | Fixture cache about 4.6 MiB, in addition to targets | Tested with incremental compilation disabled, base directories and path remapping; full workspace correctness and linking still need validation | Do not enable globally from this fixture alone |
| Shared sccache backend | Not measured | Not measured | Requires a correctly isolated backend and cache lifecycle; no new service purchased | Deferred; no measured advantage over existing local persistence |
| APFS clone to a fixed slot | Clone seeding implemented, complete timing not measured | Physical growth under concurrent writes not measured | Seed only while holding the source target's lock; cleanup must respect slot locks | Keep optional seeding; no claim of a full-build cache hit |
| Linux reflink | Unsupported on the tested cloud ext4 filesystem | No clone created | Cannot use this mechanism on the current filesystem | Not selected |
| Linux OverlayFS | Mount rounded to 0.00 s; loaded-cloud fixture build wall 12.07 s, Cargo 11.42 s | Upper directory grew from 4 to 36 KiB | Experiment used a private mount namespace; mount and cleanup lifecycle add complexity | No demonstrated build speedup; not deployed |
| LayerFS v2.0.0-rc.2 | Import of 112 MB took 100.56 s; build did not start | Imported store about 47 MiB | Root host mount was rejected; ordinary-user experiment deferred under cloud pressure | Incomplete evaluation; not selected |
| GitHub Actions cache | No controlled restore/build comparison | Not measured | Hosted jobs retain existing cache actions; self-hosted jobs reuse local caches | No new cache service or paid resources |

The sccache numbers measure the vendored taffy fixture, not Swift, Zig, Go,
linking, packaging, or a full Desktop workspace. The source was `fc421658`.
The cache run ended at 21:27:24 (UTC+8); the final OverlayFS run ended at
21:49:52 (UTC+8), as recorded by the output file modification timestamps.
Those timestamps are retrospective end-time evidence, not instrumented start
times. Each displayed scenario has one sample; load was uncontrolled.

Experiments ran locally on the shared Linux cloud computer, with ext4 and
16 GiB RAM. Provider, region, zone and client network were not captured in
these artifacts. These are cloud-local command wall times, not network latency
or Singapore-to-server measurements. Jarvis is the existing 14-core, 64 GiB
macOS worker; measurements there are worker-local. Raw logs are retained in
the FEN-789 session's `evidence/` directory and project knowledge.

## External storage and acceptance records

The restored `/Volumes/JarvisData` is APFS, not case-sensitive, with 931 GiB
reported capacity. Fixed build slots and the CI target cache were copied and
verified under `/Volumes/JarvisData/FennecBuilds-FEN789`; their original paths
are symlinks. Internal available space grew from about 16 to 65 GiB during
migration, with concurrent usage. The external disk had 402 GiB free before
migration and about 330 GiB at 00:34 (UTC+8). DerivedData and live simulator
data have not yet moved. No existing external files were deleted or formatted.

FEN-772/650/645/643 source worktrees were archived, their HEADs pushed to
verified backup branches, and source/patch snapshots compared before removal.
That removal reclaimed about 0.66 GiB net at 00:34 (UTC+8), leaving about
66.36 GiB internally. Their large targets had already been reclaimed earlier.

Ancestry-based signed artifact reuse and machine-readable build records are
on main. See `docs/build-records.md` for the stable internal JSONL path and
schema. Verified push timestamps are required for push-to-ready measurements.
There is no valid before/after p95 or waiting-peak comparison yet.

## Remaining validation

- Keep source fixed for an entire validation run. An interrupted earlier Linux
  run found known routing, Discord fixture and inherited OOM-score failures;
  it is not evidence of a green main. FEN-801 owns the routing/Discord fixes.
- FEN-790 and FEN-767 were included in `ffde0166`, whose platform and package
  checks passed but Desktop timed out. FEN-792 passed its targeted setup check on the cloud; full acceptance
  remains with its owner. FEN-798 continues through normal placement admission.
- Both Jarvis LaunchDaemons were safely reloaded at normal priority before
  full CI was paused. No full-build speedup is established yet.
- Repeat full Desktop cold/warm builds and measure throughput, peak memory,
  and physical disk growth at two, three, four and five slots. Protect active
  targets. Archive and verify completed-thread source before removing it.
