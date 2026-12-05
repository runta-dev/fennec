# Implicit invariants

This is an inventory of invariants Fennec relies on without stating or enforcing them, each checked by the strongest practical method: a TLA+ model checked exhaustively by TLC, a bounded exploration of the real `board.Store`, a race-detector concurrency test, or a fuzz/property test. Bugs found are reported here with reproductions and a suggested fix; none is fixed by this change.

Rerun everything with `sh scripts/check-invariants.sh` (sections: `tla guards fuzz explore repro`). It fetches `tla2tools.jar` v1.7.4 (TLC 2.19, pinned by SHA-256) and needs Java 11 or later. The guard tests also run in `make test`. The counterexample reproductions are behind the `invariantrepro` build tag, so `make test` stays green; the script checks that each one still fails, and a reproduction that starts passing means its bug was fixed and it should become a guard.

Verified on 2026-12-05 (UTC) on a Linux cloud VM (4 vCPU, Go 1.26.0 linux/amd64, OpenJDK 21.0.13, TLC 2.19), against `main` at `4a8d121c`.

## Scorecard

| Outcome | Count | Invariants |
| --- | --- | --- |
| Found | 39 | everything below |
| Proved (within the stated bound) | 15 | B3, B5, B6, B9, R2, L1, L2, P1, P2, G1, A1, W2, V1, S1, I1 |
| Refuted, with a counterexample | 18 | B0, B1, B2, B4, B7, B8, H1, H2, R1, R3, P3, P4, P5, A2, O1, W1, S2, T1 |
| Not mechanized (untestable here) | 6 | B10, X1 to X5 |

Six refuted invariants hold on a stated sub-domain, which is proved and guarded: B4 (without the routing filter), R1 (with production's two lock callers), R3 (with no crash and no failed board write), W1 (payloads without the frame prefix), S2 (whole seconds), T1 (escape sequences within the decoder's hold limits).

Highest cost first, the refuted ones are: B1 (writes silently lost after `fen takeover`), H1 (one run started on two Macs), B7 (a thread whose agent can no longer report), B2 (two requests merged into one), R3, B8, H2, B4, P3, O1, then the low-cost R1, A2, P4, P5, W1, T1, S2 and the root cause B0.

## How to read the bounds

TLC results are exhaustive breadth-first searches of the whole reachable state graph of the model with the stated constants; "holds" means no reachable state violates the invariant, and the shortest counterexample is reported otherwise. The bound is the model's constants, not the code: a model abstracts the code it names, and its header lists the source lines it follows. Fuzz results are coverage-guided runs of 30 s per target (the script's default `FUZZTIME`) plus the seed corpus, which `go test` replays on every run; P3 and T1 also ran 60 s each on their restricted domains. Bounded exploration enumerates every combination in its stated space.

## Board replication (`internal/board/replica.go`)

Model: `formal/tla/BoardReplication.tla`. Two client replicas and the cloud; 4 writes in total (routing claims or data), pages of 2 events, answers that can be lost. `Stamp` selects how the cloud stores an accepted routing claim (`bump` is production, COD-91), `Filter` the FEN-697 rejection of non-owner claims. Every configuration below is a complete search to depth 23.

| ID | Invariant | Method | Outcome |
| --- | --- | --- | --- |
| B0 | The cloud never acknowledges a clock its origin has not reached: `Seen[origin] <= origin's clock`. Every "already seen" skip in `Sync` relies on it. | TLC `BoardReplication_production_seen` | **Refuted**, 4 states |
| B1 | Acknowledged means stored: every event a client wrote at or below the cloud's cursor for it is in the cloud journal (unless rejected on purpose). | TLC `_production_loss`; Go `TestReproCloudRoutingClockBumpDropsLaterEvents` | **Refuted**, 5 states; reproduced |
| B2 | `(project, number)` is unique across replicas. | Go `TestReproOfflineRequestNumberCollision` | **Refuted**; reproduced |
| B3 | Per origin, journal order is clock order, so paging a prefix of the journal (`More`) never acknowledges a gap. | TLC, every configuration; Go `TestReplicationConformsToModelWithoutRoutingClaims` | **Proved** (2,397,479 states in production) |
| B4 | When neither side has anything to send by its cursors, every replica materializes the same board. | TLC `_production_converge`, `_lww`, `_restamp_nofilter`; Go conformance test | **Refuted** in production, 7 states; holds without the filter (2,466,381 states) |
| B5 | The cloud holds each logical write once. | TLC, every configuration | **Proved** |
| B6 | The routing claim the cloud accepted last is the one it materializes (COD-91). | TLC `_production` (holds), `_plain` (5-state counterexample) | **Proved** for production; it fails without the clock rewrite, which is why the rewrite exists |
| B7 | `Request.Session`, the fence token every agent verb checks, names the last run. | Exploration `TestLifecycleMergeExploration`; Go `TestReproConcurrentRunsBreakSessionFence` | **Refuted** in 3 to 4 of 4,050 merges (which ones depends on the random replica ids); reproduced deterministically |
| B8 | A merge of two replicas' lifecycle writes is a state one replica can reach. | Exploration; Go `TestReproMergeMakesUnreachableLifecycleState` | **Refuted** in 71 to 77 of 4,050 merges; reproduced deterministically |
| B9 | A tombstone survives writes to the same request made apart. | Go `TestDeletedRequestStaysDeletedAcrossOfflineReplies` | **Proved** for deletes on either side against 3 offline replies |
| B10 | Display message ids, rewritten on every merge, never pick a run's input. | Inspection of `SendRequest` and `PendingFollowUps` | **Not mechanized**: inputs are chosen by UID; the numeric `InputAfter` is only a fallback for legacy runs without `InputUIDs` |

**B0/B1 counterexample (5 states).** The peer writes a routing claim (its clock 1) and then a data write (clock 2); the cloud has written once (clock 1). In one exchange the cloud accepts the claim, rewrites its clock to `state.Clock+1 = 2` and sets `Seen[peer] = 2`, then skips the peer's data write as already seen. The client loop only ever sends events above the cloud's returned cursor, so the write never reaches the cloud or any other device. In the real code (reproduction): after `fen takeover` on a Mac whose clock is behind the cloud's, every board write the Mac commits before the exchange answer arrives (for example run-state changes of the local runs it now starts) is lost, and the gap grows with how much the cloud wrote since the Mac's last exchange. Disabling the rewrite makes the reproduction pass and keeps the COD-91 regression test passing. *Suggested fix:* store the accepted claim as a new cloud-origin event at `max(state.Clock, event.Clock) + 1` and keep `Seen[origin]` at the claim's own clock, keeping a separate origin-to-device record for the `local-control.json` filter. The `restamp` configuration proves this keeps B0, B1, B3, B5 and B6 (4,176,125 states).

**B2 counterexample.** The cloud counts on by one (FEN-438) and a local replica only bumps an even `Next` to odd, so once both have filed #1 and #2, the cloud and an offline Mac each file #3. After the exchange the cloud holds one merged request titled from one and carrying both first messages. *Suggested fix:* give local filings numbers the cloud can never issue (a reserved range, or provisional numbers renumbered when they first reach the cloud), or refuse local filing when the cloud is the numbering authority.

**B4 counterexample (7 states).** Two Macs claim routing without takeover; the cloud accepts the first and rejects the second, acknowledging its clock. The rejected Mac keeps its own claim locally, where it ties or outranks the owner's, so with nothing left to send it still believes it owns routing while the cloud names the other Mac. Its `mayClaimBoardPrimary` reads that local copy. *Suggested fix:* when the cloud rejects a claim, return the owner's routing as a fresh event that outranks the claim, so the claimer converges.

**B7 counterexample.** From a run whose session finished, the Mac retries and the cloud gets a follow-up while apart; each begins a new run. `Session` merges as a plain field while runs are ordered by the clock each was first seen at, and one commit stamps the scalar fields and each run row with different clocks, so with the Mac one write ahead (pad 1) `Session` names the cloud's run while the Mac's run is last. The last run's agent then gets `ErrConflict` from `Complete`. *Suggested fix:* derive `Session` from the last run when materializing (or keep status, session and the current run's state in one field), so they merge as a unit.

**B8 counterexample.** The Mac records a session ended (`Failed`, run `failed`) while the cloud confirms it live (`Working`, run `running`); the merge is `failed/running`. Across 4,050 merges (no base or one base operation, every pair of 9 lifecycle operations, 0 to 4 padding writes) the merged pairs `failed/running`, `resolved/starting` and `you/running` appear, none of which a single replica reaches with these operations within 4 steps (the reachable set is the same 10 pairs at depth 3 and 4). The replicas still converged in every case. *Suggested fix:* as for B7.

## Routing handoff and run start

Models: `formal/tla/PrimaryHandoff.tla` (two Macs, two routing claims, one run filed on the cloud) and `formal/tla/RunStart.tla` (one computer: the run's creator and its scheduler, three `pickUp` attempts each).

| ID | Invariant | Method | Outcome |
| --- | --- | --- | --- |
| H1 | At most one Mac starts a run routed `local`. | TLC `PrimaryHandoff_takeover`, `_skew`, `_rundevice`; Go `TestReproTakeoverStartsLocalRunOnTwoMacs` | **Refuted**, 10 states with takeover alone; reproduced through the real scheduler `Step` |
| H2 | At most one Mac is `Primary` at a time. | TLC `PrimaryHandoff_primary` | **Refuted**, 4 states |
| R1 | At most one process is inside a run's start lock (`TryStartLock`). | TLC `RunStart_production`, `_three_callers_lock`; Go `TestReproStartLockUnlinkLetsTwoHoldersIn`, `TestReproStartLockContention` | **Refuted** with three callers (14 states; 2 to 3 holders at once in Go); holds with production's two callers (167 states) |
| R2 | A run's input delivery is begun once (`beginDelivery`). | Go `TestBeginDeliveryWinsOncePerSession` (32 concurrent callers, `-race`) | **Proved** |
| R3 | A run's session is started once on one computer. | TLC `RunStart_production`, `_crash`, `_reconcile_fails`, `_three_callers_start`; Go `TestReproStaleListingRestartsCrashedCreatorsRun` | **Refuted** with a creator crash (11 states) or a failed `Reconcile(live)` write (12 states); holds otherwise, even with three lock callers (7,823 states) |

**H1 counterexample (10 states).** A run is filed routed `local` while Mac A owns routing; A picks it up and starts it. Mac B runs `fen takeover`, its exchange is accepted, it becomes Primary and still sees the run `starting` because A's `running` has not reached the cloud, so B starts it too. Runs name only `local`, never a device, and each Mac starts them when its own replica says Primary; A keeps Primary until its next caught-up exchange (H2). With clock skew a plain stale-lease claim does the same (`_skew`). *Suggested fix:* record the routing Device on runs routed `local` when they are filed and have `pickUp` start only runs naming this Mac; `PrimaryHandoff_rundevice` proves `AtMostOneStart` with that change (4,966 states).

**R1 counterexample.** `TryStartLock`'s release unlinks the lock file before unlocking it. A caller that opened the file just before the unlink locks the orphaned inode once it is unlocked, while the next caller creates and locks a new file at the same path. In production only the run's creator (`holdStart`) and one scheduler (`LockService`) take a run's lock, and the re-read under the lock keeps the race from causing a second start (`_three_callers_start` holds), so today it is latent. *Suggested fix:* keep the file (never unlink it), or after `flock` compare `fstat` of the descriptor with `stat` of the path and retry on a mismatch.

**R3 counterexample.** The creator starts the session and crashes (or its `Reconcile(live)` write fails) before the run leaves `starting`; the scheduler tick that read its session listing before the session came up takes the free lock and starts the run again from that stale reading. The reproduction drives `pickUp` with a fake executor. The production cloud executor absorbs a repeated `Start` (it lists terminals again under the per-thread lock and reuses the live one, and the delivery marker of R2 keeps the prompt from being typed twice), so the cost on the cloud is low; the Mac executor was not checked. *Suggested fix:* list sessions again after taking the start lock, before deciding to start.

## Connections and launches (`internal/launcher`)

| ID | Invariant | Method | Outcome |
| --- | --- | --- | --- |
| L1 | One request id launches at most once, from any number of concurrent callers in one process or several (the `O_EXCL` pending record), and every receipt returned is that launch's. | Go `TestLaunchJournalLaunchesOncePerRequestUnderContention`: 20 rounds of 48 callers over 3 journals on one directory, `-race` | **Proved** in that bound |
| L2 | `SharedConnection` coalesces: initialization never overlaps itself and runs once per outage. | Go `TestSharedConnectionInitializesOncePerOutage`: 50 outages of 16 callers, `-race` | **Proved** in that bound |

## Permissions (`internal/sandbox`, `internal/guardian`, settings)

| ID | Invariant | Method | Outcome |
| --- | --- | --- | --- |
| P1 | Every `permission_mode` (or legacy `sandbox_mode`) spelling maps to one of the three presets, idempotently, and the compatibility fields derive from it: only Full access is unconfined, networked and never asks. | Go `TestPresetSpellingsMapToThreePresets` (every documented spelling) and `FuzzPresetMapping` (30 s) | **Proved** |
| P2 | `ShellQuote` makes one POSIX word `/bin/sh` reads back exactly. | `FuzzShellQuote` (30 s, every input run through `/bin/sh`) | **Proved** for inputs without NUL |
| P3 | The escalation form `EscalationHint` tells an agent to send parses back to the same command. | `FuzzParseEscalationOfHintForm` (30 s); Go `TestReproEscalationHintKeepsOddQuotedCommandQuoted` | **Refuted** for any command with an odd number of `'`; holds otherwise |
| P4 | An unknown `permission_mode` fails closed to Ask for approval. | Go `TestReproUnknownPermissionPresetIsNotAsk` | **Refuted** (design question) |
| P5 | (AGENTS.md) Turning Magpie off globally keeps each agent's own Magpie choice. | Existing tests | **Refuted against the documentation** |
| G1 | The reviewer's output yields a verdict only as an explicit `allow` or `deny`; anything else is an error, which `Review` turns into a denial. | `FuzzParseAssessmentFailsClosed` (30 s) | **Proved** for `ParseAssessment` |

**P3.** `quotedWord` decides whether the inner command is one quoted word by counting single quotes, but `ShellQuote` writes each embedded quote as `'\''`, three quote characters. With an odd number of quotes in the command the inner text stays quoted, and the shell then runs the whole command line as one command name: the approved `echo "it's done"` exits 127 with `not found`. It fails safe (nothing unintended runs) but breaks approved escalations. *Suggested fix:* decide "one quoted word" with `shellSegments` alone (one segment of one word spanning the input), not by quote parity.

**P4.** `NormalizePreset` maps every unknown spelling to `auto`, so a `permission_mode` written by a newer client or a hand edit is enforced as Approve for me: escalations go to the automatic reviewer instead of the person. `settings.set` validates, so this is reachable only through the settings file. *Suggested fix, if fail-closed is intended:* map unknown values to `ask`.

**P5.** `AGENTS.md` says the global switch must not erase per-agent choices and that `magpie_agent` persists as `magpie_off_agents`. Since FEN-843 Magpie follows installation, `settings.set` clears `MagpieOffAgents`, and `TestMagpieAlwaysEnabledWhenInstalled` and `TestMagpieMigratesSavedOptOuts` (`internal/cli/agent_magpie_off_test.go`) assert exactly that. *Suggested fix:* update `AGENTS.md` (the code and its tests are consistent with each other).

## Data invariants

| ID | Invariant | Method | Outcome |
| --- | --- | --- | --- |
| A1 | `audit.Redact` never keeps an `sk-`, `ghp_`, bearer or `*_API_KEY=` credential it recognizes, and returns at most `maxChars` bytes plus the ellipsis. | `FuzzRedactRemovesCredentials` (30 s) | **Proved** |
| A2 | `audit.Redact` returns valid UTF-8. | Go `TestReproRedactSplitsMultibyteText` | **Refuted**: the length cut is by byte |
| O1 | An owner turn's fallback reply, cut to `board.MainMaxBody`, is posted. | Go `TestReproLongMultibyteOwnerReplyIsDropped` | **Refuted**: a cut inside a multibyte character makes `PostMainReply` refuse it, and the reply is dropped |
| W1 | `boardwire.Decode(Encode(x)) == x`, and `Encode` never grows a payload. | `FuzzEncodeDecodeRoundTrip` (30 s); Go `TestReproPrefixedPayloadIsNotRoundTripped` | **Refuted** for payloads starting with `FENNEC-BR1\n`; proved for all others, which includes every JSON board payload |
| W2 | Command-stream records read back as sent, boundaries kept. | `FuzzRecordFraming` (30 s) | **Proved** |
| V1 | `updater.Newer` is a strict order: irreflexive, asymmetric, transitive. | `FuzzNewerIsStrictOrder` (30 s) | **Proved** |
| S1 | `RunHandle.String` and `ParseRunHandle` round-trip. | `FuzzRunHandleRoundTrip` (30 s) | **Proved** for non-empty, slash-free fields without surrounding space and `Number >= 1` |
| S2 | `Span.String` and `ParseSpan` round-trip. | `FuzzSpanRoundTrip` (30 s); Go `TestReproSubSecondSpanReadsBackAsZero` | **Refuted** below one second (written `0s`, read as zero); proved for whole seconds |
| T1 | How reads split terminal input does not change what reaches the agent or whether it detaches. | `FuzzDecoderIgnoresReadBoundaries` (30 s); Go `TestReproLongEscapeSplitChangesDetach` | **Refuted** for escape sequences over the 64-byte CSI hold limit (a Ctrl-C after one detaches only if a read ended inside it); proved within the limits |
| I1 | Generated session ids are valid, and a memorable id is valid. | `TestRandomIDsAreValid` (1,000 ids), `FuzzMemorableImpliesValid` (30 s) | **Proved** |

*Suggested fixes:* A2 and O1, cut at a rune boundary (`utf8.RuneStart`, as `board.clipField` already does); W1, always prefix compressed frames and escape or reject raw payloads that begin with the prefix; S2, write sub-second spans in milliseconds or reject them; T1, flush or hold an over-long CSI the same way whether or not the read ends inside it, and stop CSI scanning at C0 controls as terminals do.

## Not mechanized here

| ID | Invariant | Why |
| --- | --- | --- |
| B10 | Merge-renumbered message ids never select a run's input. | Checked by reading `SendRequest` and `PendingFollowUps` only (see above). |
| X1 | Warm session operations finish end to end within 500 ms (`make test-e2e-ops`). | Needs a prepared, isolated cloud runtime; none is available here, and the user's production cloud computer must not be used (FEN-697). |
| X2 | All session operations use the one resident protocol channel, and `terminalChannel`'s generation fences late refreshes. | Driving `terminalChannel` needs `terminalstream.StartSSHContext` against an SSH server and cloud service; only its `SharedConnection` analogue is covered (L2). |
| X3 | Secrets never reach argv, logs or RPC responses. | A whole-program information-flow property; only the redaction component is checked (A1). |
| X4 | A build-exec command that started on a worker is never run again (`internal/builddispatch`). | Its existing tests fail in this VM before any change (the fake `ssh` is bypassed by git), so it could not be re-verified. |
| X5 | Native credential sync isolation and Keychain denial handling. | macOS only. |

## Files

- `formal/tla/*.tla`, `*.cfg`, `expected.txt`: the models, their configurations and expected outcomes.
- `internal/*/invariants_test.go`: guards for proved invariants (run by `make test`).
- `internal/board/merge_explore_test.go`: the lifecycle merge exploration (`FENNEC_INVARIANT_EXPLORE=1`).
- `internal/*/invariant_repro_test.go`: counterexample reproductions (`-tags invariantrepro`).
- `scripts/check-invariants.sh`: reruns all of it.
