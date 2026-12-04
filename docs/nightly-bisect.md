# Nightly failure bisection (FEN-817)

Tests run only in the nightly CI (FEN-789). When a nightly run fails,
`scripts/nightly-bisect` finds the commit behind each failure and sends the
failure back to that commit's thread, so one failure does not become several
threads that each investigate it.

## What a pass does

`nightly-bisect.timer` on the cloud computer starts `nightly-bisect.sh` every
10 minutes. The script builds the tool from `origin/main` and runs
`nightly-bisect run`:

1. **Pick the run.** It takes the newest finished run on `main` of each
   workflow whose name matches `-workflows` (default `(?i)nightly`, except
   `-exclude`, which defaults to `^macOS nightly$`, the release report). If
   that run failed and has not been handled, it is handled once. The good end
   of the range is the head of the workflow's previous green run; the bad end
   is the head of the failed run.
2. **Split it into failures.** `gh run view --log-failed` gives the failing Go
   tests, grouped per package, and the failing cargo tests, grouped per job.
   A failed job whose log names no test is rerun as a whole job, using the
   command for that job in `checks.json`.
3. **Bisect each failure.** Every probe runs the failure's narrow repro
   command at one commit through
   `fennec-terminal build-exec --platform linux|macos`. Linux probes stay on
   the cloud computer or a Linux worker. macOS and Desktop probes go to Jarvis,
   with `--submodules` for Desktop. Each probe has its own detached worktree,
   and `perl alarm` limits it to `-probe-timeout` (20 min). `-parallel` (2)
   sets how many probes run at once per platform. Each round probes
   `parallel` commits, which splits the range into `parallel+1` parts. The
   first round also reruns the bad head. A whole pass has to finish within
   `-deadline` (50 min).
4. **Verify the result.** The first bad commit is probed once more and must
   fail again, and its parent is probed once more and must pass again. Then
   the failure counts as **located**.
5. **Detect flaky failures.** The failure is **flaky** when any of these
   happens:
   - the bad head passes on both reruns;
   - one commit both passes and fails;
   - a commit above the first failure passes;
   - the verification probes disagree.

   No commit thread hears about a flaky failure. Instead, flaky failures are
   listed in one thread, the flaky summary thread (`flakyTitle`). A narrow repro might pass
   because the test depends on the job's environment. For jobs marked
   `retry_wide`, the whole job is bisected before the failure is called flaky.
6. **Send it back.**
   - For a located failure, the tool reads the thread key from the commit
     message (`FEN-n`, subject first, then the body). For a merge commit, it
     also reads the messages of the commits the merge brought in. If no key is
     found, it uses the thread that first reported pushing the hash in the
     project's thread mirror, because agents report every push. A mention counts
     only when its line reads like a push report (push, merged, the Chinese words for push,
     landed…) and was written within 12 hours after the commit. This way,
     threads that later diagnose the commit ("root cause: bb5f128c") do not
     get it. Linked-request quotes, its own messages and FEN-817 do not count. The message is a follow-up from
     `nightly-bisect`, which starts a new run on a done thread or is typed into
     a working one. It contains:
     - the failing tests;
     - links to the nightly run and the job;
     - the log lines;
     - the bisection (commits, probes, time, probe logs on the cloud computer);
     - a repro command.
   - A new thread is opened only when no thread can be found, or when the
     failure could not be located (no green baseline, no repro command, probes
     could not run, or the deadline passed). New threads are filed as the
     person.
   - Each failure has one thread. `state.json` maps every failing test to its
     thread. If the test fails again, the failure goes back to that same thread
     instead of a new one. The same finding (failure and first bad commit) is
     never sent twice.

## One thread per run for what cannot be bisected

- **Environment failures:** a job whose log names no test is treated as an
  environment failure when its log shows permission, disk, network or
  runner errors (`envWords`, for example "Operation not permitted" on the
  runner's cache). All such failures in a run go into one environment thread
  and are not bisected. The same happens when the workflow has no green run
  yet: there is nothing to bisect from, so the whole run becomes one
  environment thread instead of one thread per job.
- **Same-run dedup:** before filing anything for a run, the tool looks for a
  thread whose opening message links the run. That can be the CI failure
  monitor's thread, or one filed earlier; the lowest number wins. If it
  finds one, it sends its findings there instead of filing a new thread.
  `state.json` (`run_threads`) remembers the thread it filed for each run.

## The record

Each handled run prints one JSON line and appends it to
`~/.fen/nightly-bisect/history.jsonl`:

```json
{"kind":"nightly_bisect","at":"…","run":47146234440,"workflow":"Nightly","url":"…","good":"…","bad":"…",
 "commits":19,"failures":2,"located":2,"flaky":0,"unlocated":0,"auto_rate":1,
 "failed_at":"…","fail_to_route_s":1830,"ok":true,
 "units":[{"sig":"check / fennec/internal/board: TestMainSendLatency","status":"located","first_bad":"…",
           "thread":761,"sent":true,"probes":9,"bisect_s":1500,"routed_at":"…"}]}
```

- `auto_rate` = (located + flaky) / failures: the share of failures handled
  without a person. It is KR4's located rate, and the target is 1.
- `fail_to_route_s` is the time from the nightly run finishing to the last
  thread being told. The target is ≤ 3600.
- `ok` is true when every failure was handled within the hour.

`nightly-bisect status [-days 7]` prints one line over a window for a monitor:
`failed_runs`, `failures`, `located`, `flaky`, `unlocated`, `auto_rate`,
`fail_to_route_p95_s` and `fail_to_route_max_s`.

## Running it by hand

```sh
go build -o /tmp/nightly-bisect ./scripts/nightly-bisect
/tmp/nightly-bisect check                                    # GitHub, board, thread mirror
/tmp/nightly-bisect once -run <id> [-good <sha>] -dry-run   # print, send nothing
/tmp/nightly-bisect once -run <id> -only 'internal/board'    # one failure only
/tmp/nightly-bisect status
```

`once` handles any failed run, including a `Check` run. Probe logs are kept
in `~/.fen/nightly-bisect/logs/<run>/<failure>/<sha>-<n>.log`.

## Install (cloud computer)

```sh
cp scripts/nightly-bisect/systemd/nightly-bisect.{service,timer} /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now nightly-bisect.timer
```

## Working with the nightly workflow (FEN-789)

- Name the nightly test workflow so that it matches `(?i)nightly`, for example
  `Nightly`, or pass `-workflows`.
- Its job names are looked up in `checks.json`, which gives each job's
  platform, whole-job command, Go flags and environment. A job with no entry
  runs on macOS if its name mentions macOS, iOS or Desktop, and on Linux
  otherwise. It can still be bisected per test, but without a whole-job
  command.
- The `ci-main-standing-fix` monitor fires on failures of every workflow on
  `main`. It has to skip the nightly workflows. On 2026-12-04 01:01 (UTC+8)
  it opened FEN-819 for `Nightly tests` run 47155043756, and this tool opened
  FEN-820 and FEN-821 for the same run 15 seconds later. The change for its
  `ci_main.py`, in the loop over `latest`, is:

  ```python
  NIGHTLY = re.compile(r"(?i)nightly")  # scripts/nightly-bisect owns these (FEN-817)
  ...
  for wf, r in latest.items():
      if NIGHTLY.search(wf) and wf != "macOS nightly":
          print(f"{wf}: handled by nightly-bisect ({r['headSha'][:8]})")
          continue
  ```

  Until the monitor changes, same-run dedup keeps this tool from filing a
  second thread when the monitor got there first. It cannot stop the
  monitor from filing after this tool does.
