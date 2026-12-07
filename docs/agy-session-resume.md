# agy thread identity and resume (FEN-1163)

Investigated on 2026-12-07 (UTC+8).

## Incident evidence

FEN-1165 used terminal `t8nx`, execution session
`f11c97b2bd4c9cf2c049112ee730e973`, and native conversation
`7db44951-7c1a-4370-9692-e421808b6937`. Its native first input at
18:14:31 (UTC+8) was the FEN-1165 request. Its next input was the checkout
preservation reminder. Neither input contained the full FEN-1161 prompt.

The full FEN-1161 prompt belonged to terminal `t8nw`, execution session
`364c52c7af6a9c9b15c4c861d841d515`, native conversation
`79ebd951-4858-402d-bf5d-00e9aa175552`, at 18:12:57 (UTC+8).
The board imported this other conversation's input through its transcript mirror.

The resident terminal service logged build `0.3.12071758-dev` at 18:13:21
(UTC+8), and again at 18:26:31 (UTC+8). Fix `85e6f2c0` was pushed at
18:09:38 (UTC+8), after that build. It was not running when FEN-1165 began.
The executable currently selected during this investigation reports
`0.3.12071908-dev`; this does not establish deployment of the changes below.

## Identity lifecycle

When the first native input becomes readable, session listing or transcript
reading matches its execution-session identifier or its exact terminal prompt
file reference. Ambiguous ownership is an error. The native conversation ID,
original execution identity, directory and terminal are persisted atomically in
`~/.local/fennec/agy-sessions/<execution-session>.json`. Existing bindings cannot
be replaced with a different conversation.

Resume first validates the prior launch's agent, project and request. It loads
the persisted native identity, verifies the original transcript, records the same
binding for the new execution session, and launches `agy --conversation <id>`.
It never selects the latest conversation by workspace. Missing native identity
can start a fresh conversation with a logged reason; conflicting or invalid
bindings fail closed.

An agy continued turn carries only the current run's new user messages and
attachments. It does not require an earlier board reply to avoid replaying old
input. Long messages continue to use FEN-1162's file transport. Fresh fallback
history omits mirrored generated prompts and mirrored duplicate bodies. The
mirror also refuses generated request envelopes before importing them.

## Native CLI verification

The installed `agy --help` advertises `--conversation`, with `--resume` and `-r`
as aliases; `--continue` explicitly means the most recent conversation and is
unsuitable for shared thread workspaces. Print mode with
`--output-format stream-json` emits the native ID in its `init` and `result`
events. Interactive sessions expose it in the native conversation index and
transcript directory.

A separate diagnostic conversation, with no board thread mutations, completed
three real turns starting at 19:25:37 (UTC+8):

| Turn | Input | Native ID | Result |
| --- | --- | --- | --- |
| Initial | Remember marker `FEN1163-RESUME-DEC07` | `16b5be12-a435-4887-99f0-9e4458af0319` | `ACK` |
| First follow-up | Return the marker from the previous message | same | `FEN1163-RESUME-DEC07` |
| Second follow-up | Reply with the same remembered marker only | same | `FEN1163-RESUME-DEC07` |

The first follow-up used `--conversation`; the second used `--resume`. Native
`USER_INPUT` steps 0, 2 and 5 contain separate messages. The follow-up inputs
contain neither the initial prompt nor the marker itself. All result events
report `SUCCESS`, with `num_turns` increasing from 1 to 3. Raw stream events are
retained in the task workspace's `agy-resume-evidence/` directory.

This verifies the installed native CLI's resume behavior, not deployment or an
end-to-end run of the newly patched Fennec scheduler. Regression cases cover
durable identity, two consecutive resumes, foreign-thread rejection, current
input and attachment selection, and polluted-history filtering. They were added
but not executed under the project's no-build/no-test delivery policy.
