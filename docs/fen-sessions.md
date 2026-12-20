# Agent session commands

## Installing `fen`

`curl -fsSL https://runfennec.com/install.sh | sh` installs the latest stable
`fen` for the current OS and CPU into `~/.local/bin` after checking its SHA256;
it needs no sudo and no Go. Direct downloads are
`https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`,
`linux-arm64`, `darwin-amd64`, `darwin-arm64`), with
[`checksums`](https://runfennec.com/download/fen/latest/checksums) alongside.
macOS builds are Developer ID signed and notarized.

## Sessions

`fen session` operates project threads through the same authenticated daemon and
cloud board API as Desktop. A thread is identified by its project ID and positive
`number`; its current run ID (`session`) can change after retry or follow-up.
When a follow-up reuses a terminal, `runs` retains its execution session ID;
the CLI resolves that ID for terminal reads and stops. Discover
active workspaces with `fen workspaces --active --json` (alias `fen projects`).
Omit `--active` to include archived workspaces. List threads with
`fen threads <workspace> --json`. All managed session commands require
`--workspace` or its legacy alias `--project`. For raw terminals, use
`fen launch`, `fen sessions` and the session ID with `fen read|send|stop`.

To wake an agent when a thread needs input, reaches review, is marked done,
fails or stops, [set up a webhook](#wake-an-external-agent-with-a-webhook).
Use `fen webhook add` before creating work for ongoing notifications. For just
the first matching event on one thread, pass `--webhook-url` to `fen session create`.

```sh
printf '%s\n' 'Implement the requested change and report the checks.' |
  fen session create --project my-project --title 'Requested change' --body - --agent codex --json
printf '%s\n' 'Also cover the empty-input case.' |
  fen session steer --project my-project --number 12 --body - --json
fen session status --workspace my-project --number 12 --summary --json
fen session output --project my-project --number 12 --json
```

`--model` (with `--agent`) runs that agent on a model: Claude Code, Codex,
Kimi Code and Cursor take one, e.g. `--agent kimi --model kimi-code/k3`,
`--agent codex --model gpt-6.2-sol` or `--agent cursor --model gemini-4-neon-high`. A model the agent doesn't have on the
computer that runs it is refused (exit 2, code `unsupported_model`) with the
models it does have; the thread is never started on another model. The model a
run started on is in its `runs[].model`.

Use `--effort` with an explicit agent and model, for example
`--agent codex --model gpt-6.3-astra --effort high`. The level must appear in
that model's `efforts` from `fen model <agent>`. An unsupported choice exits 2
before uploading files or creating a thread. It leaves the account default intact.
For a stale native Codex catalog, run `fen model codex --refresh` and retry.
This asks cloud Codex to update its signed-in cache without starting a session.

All successful commands emit JSON, even without `--json`. `status` returns the
complete thread, including `status`, `session`, `runs`, `messages`, and any current
`question`. Agent reports are messages; a missing report does not imply completion.
`output` returns `{request, result}` with the current terminal-read result, or a
null result if no session has been allocated. If the terminal has already been
removed, `ended: true` and `result: null` are preserved. Read `text` for the
latest agent report when available.

`status --summary` returns one snapshot, including any pending question.
It skips message history, related threads and the terminal input check.

```sh
printf '%s\n' 'Use the existing configuration.' |
  fen session answer --project my-project --number 12 --question current-question-id --text - --json
fen session answer --project my-project --number 12 --question current-question-id --picks '[[0],[1,2]]' --json
fen session answer --project my-project --number 12 --question current-question-id --deny --json
```

Use the exact question ID from `status`. The server rejects stale answers.
`--picks` contains zero-based option indices, one array per question item.
`--allow` approves a permission prompt; `--deny` rejects it, optionally with
`--text` describing an alternative. Approve only within the user's authorization.
Answer delivery follows the existing backend's support for agent dialogs
(currently Claude Code question and permission dialogs). The CLI does not bypass
those checks or turn an arbitrary terminal prompt into an answerable question.

```sh
fen session stop --project my-project --number 12 --json
fen session status --project my-project --number 12 --json
fen session retry --project my-project --number 12 --json
fen session done --project my-project --number 12 --json
```

`stop` ends the current cloud session using the existing session control channel.
Its `request` shows the thread before the stop. The `session.stopped` webhook
signals when the board records an explicit stop.
`retry` is valid for failed, unknown or needs-you threads. `done` marks review,
needs-you, failed or unknown threads resolved; it does not silently terminate a
working agent. A follow-up on a non-running thread starts a new run according to
the same backend rules as Desktop.

```sh
fen session download --project my-project --number 12 out/0001.mbox -o /tmp/0001.mbox --json
fen session download --project my-project --number 12 out/review.bundle --max-bytes 134217728
```

`download` copies one file out of the thread's cloud session workspace
(`~/.fen/workspaces/<id>`) to the caller, so artifacts such as a `git format-patch`
mbox or a `git bundle` never travel in reply text and cannot be truncated. The
remote path is relative to the workspace; an absolute path must lie inside it.
The flags may come before or after the path (`--` ends them). Without `-o` the
file is saved under its base name in the current directory; `-o` may name a file
or an existing directory. A thread that ran on the Mac has no cloud workspace
and exits 6. The result is always JSON:

```json
{"project":"my-project","number":12,"session":"…","path":"out/0001.mbox","bytes":48210,
 "sha256":"…","remote_sha256":"…","verified":true,"local_path":"/tmp/0001.mbox"}
```

- **Integrity.** The session hashes exactly the bytes it sends (`remote_sha256`,
  in a trailer after the data); the client hashes the bytes it receives
  (`sha256`). The file is only renamed into place when the byte count and both
  hashes agree, so `verified` is always `true` on success. A mismatch
  (`checksum_mismatch`) or a stream that ends early (`incomplete_transfer`)
  exits 1 and leaves no partial file. A file that changes while it is read
  fails on the session (`file_changed`, exit 1) instead of being vouched for.
- **Size.** `--max-bytes` defaults to 64 MiB and cannot exceed 512 MiB. A larger
  file exits 2 (`too_large`) naming its size, before any data moves; the client
  enforces the limit itself and does not trust the session's header. Data
  streams through small buffers into a temporary file next to the destination
  (`.name.download-*`), never into memory. The resident socket stream is paced,
  so the default `--timeout` is 10 minutes (more for a larger `--max-bytes`);
  downloads only read, so a timeout or exit 5 can simply be retried.
- **Destination.** An existing local file is never replaced (exit 6,
  `conflict`, checked before transfer and again at the final step) unless
  `--force`; the rename is atomic. `-o -` is refused; stdout carries the JSON.
- **Confinement.** `..` anywhere in the path, a path outside the workspace,
  and a symlink that resolves outside it (also through a parent directory) are
  refused with exit 2, using `EvalSymlinks` plus a re-check, and the open itself
  cannot leave the workspace (`os.Root`). Paths outside the workspace are never
  confirmed to exist. Only regular files are sent: directories, pipes, devices
  and sockets exit 2. A missing file or workspace exits 4.

The transport is `fennec-terminal session-download --session <id> --max-bytes N -- <path>`
on the cloud computer, run over the daemon's resident command socket
(`sessions.download.open` hands the CLI a one-shot local stream, the same
mechanism as `transfer.open`). Its stdout is a header line
`{"fennec_download":1,"path":…,"bytes":N}`, exactly `N` raw bytes, then a
trailer line `{"sha256":…,"bytes":N}`; a refusal is one
`{"error":{code,message,exit_code}}` line on stderr and a non-zero status, and
never a trailer. A cloud computer that does not have the subcommand yet answers
as unavailable (exit 5): retry after it updates. The runtime is given no
credentials; the Mac's daemon owns the account.

`--body -` and `--text -` read up to 64 KiB from stdin, preserving newlines.
Use `--timeout 90s` to change the default 60-second operation timeout (`download`
defaults to 10 minutes).
`--author` defaults to `me`; authentication and runtime ownership come from the
daemon, never from this display name.

With `--json`, failures write one `{error: {code, message, exit_code}}` object to
stderr and no success object to stdout. Exit codes are 0 success, 1 operation
failed, 2 invalid input, 3 sign-in required, 4 not found, 5 temporary service
failure or timeout, and 6 state conflict. Error messages do not echo backend
details or credentials. Writes are never automatically retried: after an
uncertain result, read the thread (or list threads after creation) before repeating
the mutation to avoid duplicate work.

| Command | Existing backend operation |
| --- | --- |
| create | `board.call`: POST `/v1/projects/{id}/requests` |
| steer | `board.call`: POST `/v1/projects/{id}/requests/{n}/continue` |
| status | `board.call`: GET `/v1/projects/{id}/requests/{n}` (`?view=summary` with `--summary`) |
| output | Read the thread, then `sessions.read` for its current session |
| answer | `board.call`: POST `/v1/projects/{id}/requests/{n}/answer` |
| stop | Read the thread, then `sessions.stop` for its current session |
| download | Read the thread, then `sessions.download.open` and `fennec-terminal session-download` on the cloud computer |
| retry | `board.call`: POST `/v1/projects/{id}/requests/{n}/retry` |
| done | `board.call`: PATCH `/v1/projects/{id}/requests/{n}` with `status: resolved` |

## Verifying Kimi termination on Linux

The opt-in `TestLiveKimiStopProcessTree` regression starts real Kimi processes
in a separate Herdr runtime and temporary board store. It submits mark done
through the board HTTP handler, and exercises the stop and retry transitions
through the scheduler's real cloud executor. No model prompt is submitted.
Each process has an ordinary background child and a detached child that ignores
HUP and TERM. The test checks that the terminal finishes, all three PIDs disappear,
no process retains the terminal's ownership scope, and the board clears the stop
request before completing the transition. Production threads are not modified.

Run it explicitly with installed binary paths (otherwise it skips):

```sh
fennec-terminal build-exec --platform linux -- env \
  FENNEC_STOP_HERDR="$HOME/.local/bin/herdr-core" \
  FENNEC_STOP_KIMI="$HOME/.local/fennec/agents/bin/kimi" \
  go test -race ./internal/threadrunner \
  -run '^TestLiveKimiStopProcessTree$' -count=1 -v
```

The log includes before/after PIDs. A saved agent conversation or an agent status
of `done` is not evidence that its OS process is alive or that its thread
has been marked done; inspect the terminal lifecycle state and process ownership.

## Wake an external agent with a webhook

Use an updated CLI and cloud thread service. The cloud board delivers events for
managed threads, including threads run with `--local` once the Mac syncs the
change. The calling CLI can exit immediately. Standalone `fen launch` terminals
have no board thread and do not emit these events.

For an always-on Grok Bot routine, copy its HTTPS trigger URL into
`GROK_WEBHOOK_URL` and save the secret in a private file. Use Bearer if the
routine checks an Authorization header.

```sh
fen webhook add --url "$GROK_WEBHOOK_URL" --auth bearer \
  --secret-file ./grok.secret --workspace my-project \
  --events review,needs-you,failed,stopped
fen webhook list
fen webhook test "$WEBHOOK_ID"
```

Use the ID from add or list for `WEBHOOK_ID`. Test sends a signed or
authenticated `webhook.test` immediately and returns `delivery_id` and
`delivered`. A test can trigger the routine. It leaves a one-shot watch intact.
To stop future events, run `fen webhook rm "$WEBHOOK_ID"`. Already queued
deliveries may still arrive.

Omit `--workspace` for every workspace on the account's cloud board. Omit
`--events` for all five events. A session can reach review before the person
marks it resolved. Subscribe to review for an agent's completion report.

To watch a single thread, supply the callback at creation. It is consumed
when the first matching event is queued, even if the receiver later fails.
For Stripe-style signing use the following command.

```sh
fen session create --workspace my-project --title 'Check the build' \
  --body 'Run the build and report any failures.' \
  --webhook-url "$GROK_WEBHOOK_URL" --webhook-secret-file ./grok.secret \
  --webhook-auth hmac --webhook-events review,needs-you,failed,stopped
```

A secret defaults to HMAC. Explicit HMAC and Bearer both require a secret.
Omitting both secret and auth sends unsigned JSON. Inline `--secret` or
`--webhook-secret` values can appear in shell history and process listings.
Prefer the file flags. The CLI strips one trailing newline. Treat the URL
itself as sensitive. The board saves registrations and pending deliveries
in mode 0600 files outside the replica journal. API responses omit both
URL and secret. Only register receivers trusted with the thread content.

The authenticated board API accepts `POST /v1/webhooks` with `url` and
optional `secret`, `auth`, `workspace_id` and `events` (an array of filter names).
Use `GET /v1/webhooks`, `POST /v1/webhooks/{id}/test` and
`DELETE /v1/webhooks/{id}` to manage registrations. The existing create request
accepts the same object as `webhook`, scoped automatically to that thread.

| Filter | X-Fennec-Event | When |
| --- | --- | --- |
| `review` | `session.review` | Agent submitted a report for review |
| `resolved` | `session.resolved` | Thread marked done or closed |
| `needs-you` | `session.needs_you` | Input needed or a new pending question arrived |
| `failed` | `session.failed` | Board recorded a failure |
| `stopped` | `session.stopped` | Run explicitly stopped |

Each POST uses `Content-Type: application/json`. The body carries `event`,
`delivery_id`, RFC 3339 `timestamp`, `workspace_id`, `workspace_key`, `number`,
`thread_id` (for example `FEN-42`), execution `session_id`, `title`, `status`,
`previous_status`, `agent`, `model`, `run_location` and nullable `done_at`.
Statuses retain board values, including `you` for input and ordinary stops.
Use the event to distinguish them. Reports include `summary` or
`last_message_preview` up to 4096 bytes. Input events include a
`waiting_question` object and failures include `error`.

Verify `X-Fennec-Signature: t=<unix_seconds>,v1=<hex_digest>` using
HMAC-SHA256 keyed by the secret over the decimal timestamp, a literal dot,
and the exact raw body bytes. Check timestamp freshness and compare the
digest in constant time. Bearer mode sends `Authorization: Bearer <secret>`.
Deduplicate by `X-Fennec-Delivery-Id`, the same UUID as `delivery_id`. Return
2xx promptly. The service uses a 10-second timeout per attempt, retries
network errors, 429 and 5xx after one and two seconds, and never follows
redirects. A service restart can replay an interrupted delivery with its
original ID. Only public HTTPS destinations are allowed.
