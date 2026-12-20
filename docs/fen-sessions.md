# Agent session commands

## Installing `fen`

`curl -fsSL https://runfennec.com/install.sh | sh` installs the latest stable
`fen` for the current OS and CPU into `~/.local/bin` after checking its SHA256.
It needs no sudo and no Go. Direct downloads are
`https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`,
`linux-arm64`, `darwin-amd64`, `darwin-arm64`), with
[`checksums`](https://runfennec.com/download/fen/latest/checksums) alongside.
macOS builds are Developer ID signed and notarized.

## Sessions

Run `fen workspaces --active` to find a workspace. Keep its ID and the `number`
returned by `create` for the whole conversation. The run ID in `session` can
change between turns. `--project` is an alias for `--workspace`.

```sh
fen session create --workspace my-project --title 'Check the build' \
  --body 'Run the build and report any failures.' --agent codex --json
fen session status --workspace my-project --number 12 --summary --json
fen session output --workspace my-project --number 12 --json
fen session steer --workspace my-project --number 12 --body 'Also run the tests.'
```

Use a [webhook](#wake-an-external-agent-with-a-webhook) to hear when the state
changes. `fen session` and webhooks use the same four values for `status`.

| Status | Event | Meaning |
| --- | --- | --- |
| `working` | `session.working` (opt in) | The agent is starting or running. |
| `idle` | `session.idle` | The agent finished its turn or is waiting for input. Read the report, answer a question, or use `steer` for another turn. |
| `failed` | `session.failed` | The run failed or execution could not be confirmed. Check the error before retrying. |
| `stopped` | `session.stopped` | Someone explicitly stopped the run. |

`status --summary` reads one snapshot with the current run's latest `summary`
and any `question`. Full `status` also includes messages, related threads and,
when available, `input_pending` for unsubmitted terminal input. `output` returns
the session snapshot in `request` and the terminal read in `result`. If the
terminal is gone, `ended` is true, `result` is null and `text` contains the
latest agent report when available.

Use `--body -` or `--text -` for up to 64 KiB on stdin. `create` and `steer`
also take `--body-file` and up to eight `--attach <file>` flags (8 MiB each).
`steer` waits for confirmation that the agent received the instruction.

To choose a model, pass `--agent codex --model <id> --effort <level>` to
`create`. Check `fen model codex` for valid choices, or add `--refresh` if
the catalog is stale. An unsupported choice fails before the run starts.

## Answer, stop or retry

```sh
fen session answer --workspace my-project --number 12 --question "$QUESTION_ID" --text 'Use the existing config.'
fen session stop --workspace my-project --number 12
fen session retry --workspace my-project --number 12
```

For a supported Claude Code dialog, use the current `question.id` from `status`.
Use `--picks '[[0],[1,2]]'` for zero-based options, one array per question item.
For permissions, use `--allow` only with authorization, or `--deny` with optional
`--text`. For a question in a plain report, reply with `steer`.

`stop` returns the snapshot from before the stop. `session.stopped` confirms
the explicit stop. `retry` starts a new run after a failure or stop.

## Wake an external agent with a webhook

Register a public HTTPS endpoint before creating work. An updated cloud thread
service delivers notifications even after the CLI exits. This includes `--local`
runs once the Mac syncs. Standalone `fen launch` terminals use `fen sessions`
and have no managed session webhooks.

For an ongoing Grok Bot routine that checks a Bearer token, use its HTTPS trigger
URL and a private secret file. Omit `--workspace` for account-wide delivery.

```sh
fen webhook add --url "$GROK_WEBHOOK_URL" --workspace my-project \
  --auth bearer --secret-file ./grok.secret
fen webhook list
fen webhook test "$WEBHOOK_ID"
fen webhook rm "$WEBHOOK_ID"
```

Use the ID from `add` or `list`. `test` sends `webhook.test` immediately and can
trigger the routine. It leaves a one-shot registration intact. Removing a
registration leaves already queued deliveries in place.

For a single callback, register the endpoint on `create` instead. The first
matching event consumes the registration when queued, even if delivery fails.

```sh
fen session create --workspace my-project --title 'Check the build' \
  --body 'Run the build and report any failures.' \
  --webhook-url "$GROK_WEBHOOK_URL" --webhook-secret-file ./grok.secret
```

Both forms default to `idle,failed,stopped`. Use `--events working,idle,failed,stopped`
on `add` to include starts. `--webhook-events` on `create` accepts the same list.
Including `working` can consume the one-shot callback at creation. Each transition to `idle`
queues one event per matching registration. Changes while idle stay silent.
Existing subscriptions automatically use the new event names.

Each JSON POST includes `event`, `delivery_id`, `timestamp`, `workspace_id`,
`workspace_key`, `number`, `thread_id`, execution `session_id`, `title`,
`status`, `previous_status`, `agent`, `model`, `run_location` and `done_at`.
`previous_status` is empty on creation. An idle event can carry a
`waiting_question`. Reports include `summary` or `last_message_preview` up to
4096 bytes. Failures include `error`. The `X-Fennec-Event` header matches `event`.

Keep the URL and secret private. A secret defaults to HMAC. Use `--auth bearer`
or `--webhook-auth bearer` for `Authorization: Bearer <secret>`. Omitting both
secret and auth sends unsigned JSON. File flags keep secrets out of shell
history and process listings. The CLI strips one trailing newline.

Verify `X-Fennec-Signature: t=<unix_seconds>,v1=<hex_digest>` using HMAC-SHA256
over the decimal timestamp, a literal dot and the exact raw body bytes. Check
freshness and compare in constant time. Deduplicate by `X-Fennec-Delivery-Id`,
the same UUID as `delivery_id`. Return 2xx promptly. Each attempt times out in
10 seconds. Network errors, 429 and 5xx retry after one and two seconds.
Redirects are refused. An interrupted delivery can replay with its original ID.

## Download a file

```sh
fen session download --workspace my-project --number 12 out/0001.mbox -o /tmp/0001.mbox --json
```

`download` copies a regular file from the cloud workspace. Relative paths start
at `~/.fen/workspaces/<id>`. Absolute paths must stay inside it. `..` and
symlinks leaving the workspace are refused. The default size limit is 64 MiB.
Set `--max-bytes` for up to 512 MiB. A local run has no cloud workspace.

The CLI streams to a temporary file, verifies the byte count and SHA256 against
the session, then renames the file into place. `-o` accepts a file or directory
and defaults to the base name. Use `--force` to replace an existing file.
A successful response includes `local_path`, `bytes`, `sha256`, `remote_sha256`
and `verified: true`.

## Timeouts and errors

Success writes JSON to stdout. With `--json`, failures write
`{error: {code, message, exit_code}}` to stderr. Exit codes are 1 for an
operation failure, 2 for invalid input, 3 for sign-in required, 4 for missing
resources, 5 for unavailability or timeout, and 6 for a conflict.

`--timeout` defaults to 60 seconds, 2m30s for `steer` and 10 minutes for
`download`, with more time for large transfers. After an uncertain write,
check `status` or `fen threads <workspace>` before repeating it.
