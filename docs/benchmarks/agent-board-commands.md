# Board commands agents run as fresh processes

Measured 2026-12-05 from 20:48 UTC. Builds: before `13dd1bba` (main), after
`1f12b5a2` (this change on that main). Raw reports:
[steady](2026-12-05-agent-board-commands-steady.json),
[no digest](2026-12-05-agent-board-commands-no-digest.json),
[after upgrade](2026-12-05-agent-board-commands-after-upgrade.json);
provenance in [metadata.json](metadata.json).

## Verdict

On a board the size of the largest account the performance guard records
(FEN-836: 633 threads, a 26 MB / 61,000-event `replica.json`), the board
commands cloud agents run are 11.7x to 39.6x faster end to end, and the list
command is 6x faster. This is not 100x. The rest is the cost of starting a Go
process (~11 ms) and, for writes, rewriting and fsyncing the 26 MB journal.

| Command (fresh process) | Before median (range), ms | After median (range), ms | Speedup |
| --- | ---: | ---: | ---: |
| `thread progress` (write) | 1,065.9 (1,030.9–1,092.6) | 91.1 (75.8–104.1) | 11.7x |
| `thread reply … you` (write) | 1,055.4 (1,027.3–1,121.4) | 80.2 (73.0–90.5) | 13.2x |
| `board-call GET /v1/projects` | 378.7 (354.6–408.9) | 18.6 (17.6–22.0) | 20.3x |
| `board-call GET …/requests/2` (thread detail) | 841.4 (815.0–886.5) | 21.2 (19.7–24.2) | 39.6x |
| `thread list` | 164.2 (156.6–195.9) | 26.7 (25.0–29.8) | 6.1x |
| `thread read` (control: no board scan) | 10.8 (10.0–11.4) | 10.4 (9.9–12.4) | 1.0x |
| `thread help` (process floor) | 10.8 (10.5–12.2) | 10.4 (9.6–11.7) | 1.0x |

Seven rounds; each round runs every command once per build, alternating which
build goes first. All 98 samples succeeded.

## Why this path

Measured on this VM before choosing:

- **CLI startup:** `fen --version` takes 11.3 ms, against 0.8 ms for an
  empty Go binary. Package `init` accounts for ~9 ms of that (GODEBUG=inittrace).
  Daemon-backed commands such as `fen status` and `fen projects --local` take
  11–17 ms, so process startup dominates them. Even removing startup
  entirely would not approach 100x, and the gain would be spread across
  187 packages.
- **Warm board operations** (`make test-board-performance`, in-process,
  caches warm) take 0.05–30 ms. From the Mac, cloud board reads are bound by
  the network (FEN-501), which this VM cannot reproduce.
- **Agent board commands:** every `fennec-terminal thread …`, `board-call`,
  `reply` or `request` is its own process, so it starts with empty caches.
  Each one decoded the whole journal to read its header, re-encoded all of it
  to append, and parsed every request file (~30 MB) for lists, links and the
  thread mirror: 0.36–1.04 s per command on a real-sized board. Agents wait
  for these on every progress update and reply. The Desktop running on the
  cloud computer spawns `board-call` for each board read and polls the project
  list every 2 s. A write also holds the board lock for nearly its whole run;
  inferred from command time minus the process floor, that was ~1.0 s before
  and ~0.07 s after. Mac and Desktop writes through the resident wait for
  this lock.

The claim recorded before optimizing: `thread progress` on that board drops
from ~1.1 s to under 100 ms, and board-call reads from 0.4–0.9 s to ~20 ms.

## What changed

1. **Journal header first** (`internal/board/journal.go`). `replica.json` is
   written as `{id, clock, seen, count, events}`. A lock reads only the
   header. A write splits the events with a byte scanner instead of decoding
   them: 16 ms where `json.Unmarshal` took 350 ms. It decodes only the
   written object's events and appends to the bytes it read, which are read
   with spare capacity so nothing is copied or re-encoded. Journals in the
   old layout are decoded whole, as before, and the first write converts
   them. Older builds read the new layout and ignore `count`.
2. **Per-project digest** (`internal/board/digest.go`). Under
   `.fen/board/cache` it keeps, per request-file version (size, mtime, inode,
   the same key the in-memory caches use):
   - the summary, in a length-prefixed sidecar;
   - a small head (number, title, status, times, links);
   - the request's references to other threads;
   - which version each thread mirror file holds.

   Entries are used only while their file is unchanged. Only the one-shot
   command entry points write the digest; long-lived processes read it but
   don't rewrite it, so warm Mark done is unchanged (see Verification).

## Other scenarios (fallback paths, not hidden)

| Scenario | Command | Before ms | After ms |
| --- | --- | ---: | ---: |
| Digest deleted (`-drop-digest`) | `thread progress` | 1,045.5 | 772.7 |
| | `thread reply` | 1,010.2 | 766.8 |
| | `board-call` projects | 380.4 | 159.4 |
| | thread detail | 825.6 | 671.1 |
| | `thread list` | 160.5 | 164.9 |
| First command after upgrade (old journal layout, no digest) | `thread progress` | 1,051.8 | 925.0 |
| | `thread reply` | 1,007.2 | 919.4 |
| | `board-call` projects | 372.6 | 376.0 |

Five rounds each, medians; ranges are in the raw reports. The fallbacks are
no slower than before, within the run-to-run range. That first command after
an upgrade leaves the journal in the new layout and writes the digest.

## Method and boundary

- **Harness:** `cmd/bench-board-cli`.
  - `fixture` builds the board through the store API: 30 projects, 633 working
    threads in one project, and 200 channel messages.
  - It then appends synthetic agent progress messages in the exact event shape
    `thread progress` commits, up to 61,000 events and 25.7 MB, materializes
    them once, and runs `thread threads` on every project, as earlier commands
    would.
  - `run` hard-links a fresh copy for each sample, so each sample sees the same
    file identities, and times fork/exec of the build until it exits.
  - It checks every effect on disk outside the timed window: a write must be
    journaled, applied (`replica-applied.json` equals the event count) and
    materialized, and reads must return the expected rows.
  - It fails if a build changed the fixture in place.
- **Reproduce:**

  ```sh
  go run ./cmd/bench-board-cli fixture -home /tmp/fixture
  go run ./cmd/bench-board-cli run -fixture /tmp/fixture \
      -build before=<base> -build after=HEAD -rounds 7 -out results.json
  ```

  Add `-drop-digest` for the no-digest case, and generate a fixture with
  `-old-layout` for the first command after an upgrade.
- **Environment:** client and server are the same Linux VM, a hosted
  development VM; provider, region and zone are unknown, and its hostname is
  not recorded. It has 4 vCPU (Intel
  Xeon), 16 GB RAM and ext4 on a virtio disk, runs kernel 6.18.66+, and the
  builds use Go 1.26.0. Fixture files were in the page cache. There is no
  network in the path.
- **Load:** 1-minute load average 0.10 before and 0.46 after the steady run,
  0.23→0.63 and 0.23→0.49 for the other two. Nothing else ran; the harness and
  its verification are the load.
- **Not measured:** a real account's board (the fixture is synthetic;
  real message sizes and mention density differ), macOS, and the Mac-to-cloud
  network path, which these changes do not touch.

## Verification

- `go test -race` passes for `internal/board` and every package that imports
  it (`internal/cli`, `threadrunner`, `agents/owner`, `cloudarchive`,
  `mobile`, `cmd/fennec-terminal` and the rest). `internal/builddispatch`
  fails on this VM with and without the change, because the VM cannot
  resolve the SSH host `box` its tests use.
- New tests:
  - a write in a new process produces byte-identical journal and request
    files to the same write with the journal fully decoded, and decodes no
    more than one object's events;
  - an old-layout journal is converted on the first write;
  - the scanner handles escaped quotes, brackets in strings and nested
    `"object"` keys, and rejects other shapes;
  - a new process serves lists, counts and links with request files
    unreadable;
  - stale or damaged digests are ignored, and hand-edited or deleted mirror
    files are written again.
- `make test-board-performance` (warm, in-process) is unchanged against main
  in alternating runs: Mark done median 6.4 and 7.9 ms after, 7.4 and 6.0 ms
  before.

## What limits further gains

In-process phases of one `thread progress` after the change:

| Phase | Time |
| --- | --- |
| Lock | 0.07 ms |
| Journal read + scan | ~22 ms |
| Append + write + fsync | 17–37 ms (26 MB) |
| Materialize | ~3 ms |
| Thread mirror + digest | ~18 ms |

On top of that, process start is ~11 ms. Of the process floor, Go package
`init` is ~8.6 ms across 187 packages; `internal/board` alone is 3.4 ms,
mostly 49 package-level regular expressions.

What would be needed for more:

- **An append-only journal**, so a write costs O(new events) rather than O(26
  MB). This changes the on-disk format that Sync, archives and older binaries
  read, so it needs a migration that is coordinated across versions.
- **Lazy package initialization** in the CLI binaries, which would cut ~5–8 ms
  from every command.
- **Agent commands executed by the long-lived resident**, with no process per
  command. This needs the caller's environment, working directory and stdin
  forwarded faithfully.

With all three, a write could approach ~10–20 ms, which is ~50–100x below
the original.
