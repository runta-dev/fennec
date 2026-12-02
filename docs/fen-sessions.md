# Agent session commands

`fen session` operates project threads through the same authenticated daemon and
cloud board API as Desktop. A thread is identified by its project ID and positive
`number`; its current run ID (`session`) can change after retry or follow-up.
When a follow-up reuses a terminal, `runs` retains its execution session ID;
the CLI resolves that ID for terminal reads and stops. Discover
projects with `fen projects --json` and threads with `fen threads <project> --json`.
These commands require the session-capable CLI release; older releases only list
projects and threads.

```sh
printf '%s\n' 'Implement the requested change and report the checks.' |
  fen session create --project my-project --title 'Requested change' --body - --agent codex --json
printf '%s\n' 'Also cover the empty-input case.' |
  fen session steer --project my-project --number 12 --body - --json
fen session status --project my-project --number 12 --json
fen session output --project my-project --number 12 --json
```

All successful commands emit JSON, even without `--json`. `status` returns the
complete thread, including `status`, `session`, `runs`, `messages`, and any current
`question`. Agent reports are messages; a missing report does not imply completion.
`output` returns `{request, result}` with the current terminal-read result, or a
null result if no session has been allocated. If the terminal has already been
removed, use `status` for the durable report. Creation and steering acknowledge
persisted work, not completion of the agent's turn. Poll `status` to observe it.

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
Its `request` is the pre-stop snapshot; poll `status` for scheduler reconciliation.
`retry` is valid for failed, unknown or needs-you threads. `done` marks review,
needs-you, failed or unknown threads resolved; it does not silently terminate a
working agent. A follow-up on a non-running thread starts a new run according to
the same backend rules as Desktop.

`--body -` and `--text -` read up to 64 KiB from stdin, preserving newlines.
Use `--timeout 90s` to change the default 60-second operation timeout.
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
| status | `board.call`: GET `/v1/projects/{id}/requests/{n}` |
| output | Read the thread, then `sessions.read` for its current session |
| answer | `board.call`: POST `/v1/projects/{id}/requests/{n}/answer` |
| stop | Read the thread, then `sessions.stop` for its current session |
| retry | `board.call`: POST `/v1/projects/{id}/requests/{n}/retry` |
| done | `board.call`: PATCH `/v1/projects/{id}/requests/{n}` with `status: resolved` |
