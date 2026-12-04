# Project monitor migration (FEN-915, user #4159)

Verified 2026-12-04 21:58 (UTC+8), on the existing cloud computer. All nine collectors belong to this project/account. They now have independent implementations inside the eight repository skills. No live command or cadence has been switched. The old executable dependencies remain available until the owner obtains approval for the command-change cards.

## Proposed commands

These are complete `watch.run` values for the existing routine names. Bun 1.4.5 is installed at `/root/.local/bin/bun`. The scripts also run from copies outside the repository. The two private scope files were prepared from the existing declarations; they contain account/project selectors, not credentials. Credentials stay at their existing protected locations documented by each skill.

| Existing routine | Proposed run | every |
| --- | --- | --- |
| discord-server-monitor | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/discord/discord.ts listen --scope-file /root/.config/fennec-project-skills/discord.json` | empty; continuous stream |
| discord-personal-dm | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/discord/discord.ts web-monitor` | `5m` |
| gmail-inbox | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/gmail/gmail.ts monitor --account 0` | `5m` |
| linear-feedback | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/linear/linear.ts monitor --scope-file /root/.config/fennec-project-skills/linear.json` | `1m` |
| notion-monitor | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/notion/notion.ts monitor` | `5m` |
| pr-review-comments | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/github/github.ts monitor --repos runta-dev/runta,runta-dev/fennec --approval-watchers /root/.fen/board/main/projects/fennec-c98514/watchers.json` | `5m` |
| google-docs | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/google-docs/google-docs.ts monitor --state /root/.fen/google-docs/health_state.json` | `30m` |
| fennec-analytics | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/fennec-analytics/fennec-analytics.ts monitor --env prod` | `30m` |
| browser-keepalive-google | `exec /root/.local/bin/bun /root/repos/runta-dev/fennec/.agent/skills/google-account/google-account.ts monitor` | `6h` |

The GitHub optional declaration input preserves the existing rule that a dedicated approval watcher owns its PR approval. It is read-only JSON input to this project script, not a product import, registration or skill loader. Other installations can pass explicit `--approval-owners` instead. No script imports a product package or invokes a product/private executable.

## Live read and comparison evidence

All commands below used copies at `/root/.fen/26c29ae72ff4d9f70b66305211045d00/standalone-monitors/`, launched outside the checkout with `/root/.local/bin/bun`. `COPY` denotes that directory; `SHADOW` denotes the sibling `monitor-shadow/`. Private selectors are loaded from the prepared scope files in the final commands. Earlier verification supplied equivalent flags; no credential values are included here.

| Monitor | Read-only verification command suffix | Actual result |
| --- | --- | --- |
| Discord server | `$COPY/discord/discord.ts listen --capture --seconds 6 --state $SHADOW/gateway-resume.json --scope-file /root/.config/fennec-project-skills/discord.json` | 3 guilds, 841 channels, 0 incoming/matched messages, pending 0; a second connection received `RESUMED` (`resumed=1`). The older bot read also returned 3 guilds. Capture never emitted FIRE. |
| Discord personal | `$COPY/discord/discord.ts web-monitor --shadow --state $SHADOW/dm-seen.json` | 16 conversations; 5 inspected, 43 rendered messages; 0 new events; proposed seen count 234. Old `discord web-poll --shared-browser --state COPY` from the same input: 0 events, same seen count 234. Its reused tab rendered 70 historical messages; DOM history counts are not claimed identical. |
| Gmail | `$COPY/gmail/gmail.ts monitor --shadow --state $SHADOW/gmail-seen.json` | 50 inbox rows, 1 previously unseen original read and filtered as automated; 0 events; seen count 89. Old `email gmail-poll --state COPY`: 0 events, seen count 89 from the same input. |
| Linear | `$COPY/linear/linear.ts monitor --shadow --state $SHADOW/state.json --scope-file /root/.config/fennec-project-skills/linear.json` | Exact legacy scope hash accepted; 0 new issues/comments/events, seen 0. Old `linear poll` with the same scope and copied checkpoint: 0 events, seen 0. |
| Notion | `$COPY/notion/notion.ts monitor --shadow --state $SHADOW/notion-state.json` | 40 pages, 1 database, 23 database rows read, 0 comments/events. Old `notion poll --state COPY`: same 40-page/1-database scope, 0 events; legacy seen comments 4 and seen entries 48 retained. |
| GitHub | `$COPY/github/github.ts monitor --shadow --state $SHADOW/github.json --repos runta-dev/runta,runta-dev/fennec` | 13 requests, 2 recently updated issues, 70 open PRs, 6 reviews; 0 events, pending 0. Existing live collector logs: 13 requests, 0 events, pending 0. Its original Python was not re-run because it writes removed connection metadata. This comparison is against its actual existing execution, not a fabricated isolated replay. |
| Google Docs | `$COPY/google-docs/google-docs.ts monitor --shadow` | `authenticated=true`, `drive_available=true` from the same Drive `about` read used by the old health script. Earlier shared-quota errors were transient; no new login was needed. |
| Analytics | `$COPY/fennec-analytics/fennec-analytics.ts monitor --env prod --shadow` | Direct Cloudflare aggregate SQL: 1 result row. The old check is credential/dataset health; the new read additionally proves actual SQL access. |
| Google browser | `$COPY/google-account/google-account.ts monitor --shadow` | `authenticated=true` from the same Google account page used by old keepalive. |

Input SHA256 values, before either old/new copied-state comparison:

| Checkpoint | SHA256 |
| --- | --- |
| Linear state.json | `2bd5a5ca60e563dbccff3f929e22d961d15705856378732adc9bffce153a59f2` |
| GitHub github.json | `046128d9db30cc84d0a9154882e011a4fb6dd0d21fca7aa253d055dfb0dcef64` |
| Gmail gmail-seen.json | `5258a0b18d1fe27e71d5d5c5d5a5f8828fe596fa12c7bc537654e36f862037c0` |
| Notion notion-state.json | `f900d3b6ae5f2d82fb71d85f36ca6a717267ba3f163a0d3a0fbf73734903bf3e` |
| Discord dm-seen.json | `717df958754f0573194f59a5f1d440aa8b7ec170e8aad34830f99f4e3c61b424` |

These are real source reads. No synthetic messages, outbound replies, live event delivery or approved cutover were exercised. Zero-event samples prove read/filter/checkpoint compatibility for those observations, not every possible future event. Private raw legacy output stays in the session workspace; only safe counts/hashes are reported.

All nine live declarations were rechecked after implementation: each remains `active`, and every SHA256 of its `watch` object matches the pre-removal snapshot. The existing cadences listed above are unchanged. Their latest checkpoints continue to be advanced only by their existing running collectors.

## State-preserving approved cutover

1. Keep the same routine names, cadence, ordinary supervisor and ingestion ledger. Do not remove/recreate the routines or reset their dedup keys. Continue running the old commands until the owner approves the cards.
2. For periodic collectors, reuse the latest state in the existing FENNEC_TRIGGER_STATE directory. The new filenames and formats match `dm-seen.json`, `gmail-seen.json`, `state.json`, `notion-state.json`, and `github.json`. Do not install an older shadow snapshot over the current state. Scripts reject missing, mismatched or corrupt state rather than silently baselining. Pending GitHub batches and own-comment/send receipts stay intact. Google health reuses its existing file; Analytics/browser checks have no message cursor.
3. Discord server (FEN-932): a continuous `listen --capture` runs in the routine's state directory (`gateway.json`) while the old listener is still active. It keeps a resumable session and a 15-minute outbox. The approved command SIGTERMs the capture through the checkpoint lock and resumes its session, so there is no gap. Overlap duplicates share the old fire keys (message IDs) and are absorbed by the 50-key fire dedup and the history's message-ID dedup. Verified 2026-12-04 (UTC+8): stale lock takeover + RESUMED, capture → listener handover + RESUMED, capture yields to a live listener, refused resume → identify + history recovery. A replay from 2026-12-03 20:00 (UTC+8) produced exactly the old listener's five fire keys (106 channels, 600 messages read).
4. A refused Gateway resume (op 9, close 4007/4009) triggers an automatic identify plus history recovery of every in-scope channel/thread/bot DM with newer messages since the last processed event. It is logged, and it is retried until it completes. The server collector emits reply-to links instead of automatically opening threads, typing, or acknowledging empty mentions; existing approved reply tools stay available. This behavior difference must be included in its change card.
5. Compare the first live run after approval with the old scope and retained cursor. Only after successful approved switch remove the obsolete product polling entrypoints and installed private executables. Rolling back a periodic collector keeps its compatible checkpoint; reconcile any Gateway pending outbox before rolling back its stream. SIGTERM/INT release locks; the scheduler's SIGKILL leaves the lock behind, and the next run removes it once the recorded PID is gone (FEN-932).

Every event uses the existing FIRE/JSON Lines protocol and stable source keys. External text is marked untrusted; attachments and reply metadata accompany relevant events. Discord's durable outbox also retains bot-authored history, subsequent human messages in active conversations and the first matched event's 25-message backfill. Health success produces non-FIRE status, errors return nonzero or a stable expiry FIRE key. There is no connection-status product layer.

## Classification and intentional retention

**Moved to project skills:** the nine account-specific collectors listed above, including Google session keepalive and project-only analytics. Their source, state handling and documentation are in the skill directory. The public Bun runtime is the only executable dependency.

**Product capabilities retained:** generic Routines scheduling/supervision, FIRE parsing, ingestion/deduplication, external message history, shared browser/computer automation, board-patrol/task inspection, and ordinary health. They are useful to all users and contain no reference to these repository skills.

**Compatibility pending approved switch:** `fennec-terminal discord listen/web-poll`, `email gmail-poll`, `linear poll`, `notion poll`; private pinned Linear executable; `cmd/fennec-analytics`/`internal/analytics` and installed analytics executable; shipped `scripts/browser-keepalive.mjs`; existing private Google Docs Python and embedded GitHub Python. None was deleted or redirected underneath a running routine. No new product-to-skill shim was introduced.

**Shared/uncertain pieces retained:** Discord/Notion/email authorized reply adapters, authentication files and receipt handling; browser automation and externally used analytics administration. A monitoring-only subset can be removed after approved cutover, but deleting their shared transport/authentication packages now could break outbound replies. Existing native agent support and the isolated environment named `integration` are unrelated.

Product-reference audit:

```sh
rg -n --fixed-strings .agent/skills cmd internal desktop/src native mobile ios scripts deploy .github
```

Result: no matches (exit 1). Repository instructions and developer documentation intentionally mention the skills; product runtime/build/package code does not. No compatibility shim loads or invokes them. Cancelled billing-service skill directories/scripts/documentation references remain absent.
