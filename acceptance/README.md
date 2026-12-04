# Installed batch acceptance (optional)

Since FEN-847 this is an optional manual tool, not part of delivery. A thread
is delivered when the batch package containing its commit is installed on the
user's MacBook (`scripts/deliver-macos-batch.sh`; wait with
`scripts/wait-delivered.sh <sha>`), and the user accepts on that installed app.
Nothing waits for these scripts, a test VM, screenshots or nightly, and a
thread does not need a manifest to be delivered. Full tests run nightly.

## Manifest contract

When a scripted check is useful, add `acceptance/FEN-N.json`. Use this contract:

```json
{
  "schema": 1,
  "thread": "FEN-123",
  "session": "the-original-development-session",
  "ui": true,
  "human_review": false,
  "steps": ["Open Settings", "Click Notifications", "Capture the selected sound"],
  "command": ["bash", "acceptance/scripts/FEN-123.sh"],
  "screenshots": ["notifications.png"],
  "timeout_seconds": 120
}
```

`session` fences results against later work on the same request. Update it with
each new development run. Non-UI changes use `ui:false`, an empty screenshot
list, and a command that checks their actual installed behavior. Missing manifests
remain blocked and unclassified; they never disappear from the coverage count.
`human_review:true` captures evidence but leaves the request for visual judgment.

Scripts receive `FENNEC_ACCEPTANCE_APP`, `FENNEC_ACCEPTANCE_SHA`,
`FENNEC_ACCEPTANCE_THEME` and `FENNEC_ACCEPTANCE_OUTPUT`. UI scripts run once in
light and once in dark mode. Each invocation must navigate to the named page,
perform the listed interactions, assert the intended behavior, and write every
declared PNG under the output directory. Use application-local appearance on a
background window or a dedicated VM; never change the host's system theme,
activate the user's windows, use their keyboard/mouse, or use production accounts.
Screenshots must capture the actual installed app, not a recreated HTML mockup.
At most eight screenshots per theme are supported. Exit 0 means assertions passed;
exit 75 means environment unavailable; other nonzero exits mean this scenario
failed. Timeouts and missing screenshots are blocked, not evidence of a regression.

## FEN-789 handoff

The producer remains `cmd/dev-build-record`; do not implement another builder.
Register each merged thread using its existing `--event request --thread FEN-N
--sha FULL_SHA --state STATE --repo REPO` interface. Registration does not compile
or wait for a build. Use a previously built recorder, not `go run` in a thread.
The pending identity is its merged SHA until the producer assigns a `build_id`.
The build's `source_sha` is the exact artifact commit; `covered_threads` comes
from producer ancestry checks. Never manufacture a batch number or use a failed
or preempted build as an installable batch.

After a successful **installation**, the batch owner invokes the prebuilt
`batch-acceptance` binary, built alongside the batch tools. Input `build.json` is
one unmodified schema-1 successful `finish`/`reuse` line from `builds.jsonl`.
The installer supplies `installed.json`:

```json
{
  "build_id": "the-producer-build-id",
  "source_sha": "the-full-installed-artifact-sha",
  "machine": "jarvis-test-vm",
  "isolation": "test-vm",
  "installed_at": "2026-12-04T01:00:00+08:00",
  "app": "/Applications/Fennec.app",
  "probe": ["/path/to/installed-source-probe"]
}
```

`probe` must read the installed artifact's verified provenance and print its full
SHA, failing on mismatched signatures/backend. It must not echo the requested SHA
or read the checkout's HEAD. The installer owns signature/startup validation.
For the existing FEN-789 artifact layout, use
`["sh", "acceptance/scripts/installed-source.sh", "/path/to/artifact-directory"]`:
it verifies both bundle signatures, compares signed code-directory hashes and
control build IDs, then reads the immutable artifact's `commit` sidecar.
The receipt is a trusted installer assertion, not a sandbox: only supply commands
and manifests from reviewed main. `background-window` is also accepted on an
independent QA machine. Use the existing test-slot lease; release it on exit.

```sh
FENNEC_TEST_MODE=1 batch-acceptance --build build.json --installed installed.json \
  --repo /path/to/clean-exact-source --output /path/to/new-evidence-directory
```

This runs only registered acceptance scripts. It neither builds nor runs the
nightly suite. Each thread gets a separate result and per-theme log. Results are
checkpointed; incomplete reports cannot be published. Retry a blocked run in a new
output directory. Successful scenarios continue even when another scenario fails.

Copy the complete evidence directory back into a cloud session workspace. Then:

```sh
batch-acceptance --mode publish --output "$HOME/.fen/SESSION/batch-evidence" \
  --project fennec-c98514 --preview-session SESSION --close-passed
```

The cloud publisher registers immutable screenshot previews, attaches them to
their originating requests, and records `build_id` and `source_sha`. Repeated
publication has an idempotent board receipt. Newer development sessions and active
threads are protected from stale publication. Only failed scenarios start a repair
run; blocked and human-review cases remain in review. `--close-passed` is for the
owner's authorized batch process. A development agent uses the default review
behavior and must not close its own owner-posted request. Publication failures
return nonzero and retain evidence for retry; check the exit status before treating
the batch as delivered. External feedback obligations still apply.

## KR output

Run and publish each print exactly one JSON metrics line on stdout (diagnostics go
to stderr). Store one successful publication per `build_id/source_sha`, replacing
previous attempts rather than double-counting them. `ui_auto_screenshot_ratio` is
the number of UI threads that passed scripting and produced all light/dark PNGs
divided by all classified UI threads. Human-review screenshots count as automated
capture, never as human approval. The ratio is null when there are no UI threads
or any unclassified thread. Include `unclassified_threads` and `blocked` in reports
so missing scripts cannot improve the KR. Installation/completion timestamps permit
installation-to-acceptance latency measurement; they do not measure build time.

Integration ownership: FEN-789 calls this consumer after installation and copies
evidence to the cloud publisher. Until that hook and its first real run complete,
report the consumer as implemented, not deployed or proven on a real batch.
The FEN-816 bootstrap manifest intentionally remains human review: provide
`FENNEC_BATCH_ACCEPTANCE_BIN` and `FENNEC_PRIOR_BATCH_EVIDENCE` from a completed real
run; its audit checks stored report identities and PNG integrity, then emits the
metrics line. The owner reviews actual per-thread delivery/selective retry once.
Absent bootstrap evidence exits 75 instead of claiming that the integration works.
