# Thread delivery isolation

FEN-1163: shared workspace paths are not conversation identities. On December 7,
2026, FEN-1155 and FEN-1161 had distinct terminal/session labels but the same cwd.
The agy transcript resolver selected whichever conversation in that directory
was most recently updated. The typed-input mirror then imported another thread's
initial prompt and follow-ups as `in_session` messages. These were already marked
delivered, not a transferred pending queue, but contaminated later thread prompts.

Thread agy transcript reads now require the first user input to identify the
requested session, or a file staged for its exact terminal. Later messages cannot
claim ownership. Missing or ambiguous bindings fail closed instead of selecting
the newest conversation. This covers the local reader and remote transcript CLI.
Standalone terminals without a thread retain their existing lookup behavior.

Live terminal reuse checks project and request labels before binding. Scheduled
initial sends and follow-ups verify project, request, agent, execution session and
current run; a mismatch refuses delivery and logs the identifiers without prompt
contents. Follow-up validation runs before journal retries as well as immediately
before sending, leaving mismatched input pending.

Resume chains reject foreign thread labels. An ended session in a shared workspace
has no persisted native conversation identity in its launch record, so it starts a
fresh conversation with that thread's full history instead of resuming the newest
conversation in the directory. Live sessions still continue in place; isolated
legacy session directories keep their existing resume behavior.

Long prompt transport is implemented by FEN-1162 (`6c927df3`): launch prompt files
and `terminal.put` files replace large TUI pastes with short references, with
attachments staged separately. The transcript binding recognizes those references.

Regression coverage: shared cwd with interleaved transcripts, a foreign session
mentioned only in a later message, staged prompt references, missing bindings,
foreign delivery labels, and shared-workspace resume refusal. Per project policy,
tests are added for the shared test pipeline and are not run in this fix thread.
