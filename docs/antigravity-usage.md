# Antigravity CLI usage availability

FEN-530, verified on 2026-12-02 at 09:59 (UTC+8).

The configured cloud Antigravity CLI account uses GCP Agent Platform
(`auth_method: gcp`), rather than a consumer Antigravity subscription.
The native CLI's supported structured command succeeds but reports no
allowance groups:

```sh
agy -p /usage --output-format json
```

```json
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}
```

This is an excerpt of the actual output, not a quota estimate. Repeated reads
before and after a successful cloud conversation returned the same empty groups.
The startup logs confirm successful GCP authentication. Early asynchronous
cache warnings saying the CLI is not logged in precede that authentication;
they do not establish a sign-in failure.

FEN-472 reads subscription allowances from Magpie's `/v1/magpie/quotas`.
That report has no Antigravity account on this cloud computer. Magpie's
consumer Antigravity integration and the native CLI's GCP account are different
sources; the former must not be substituted for the latter. Fennec intentionally
runs agy natively (`internal/setup/native_agy.go`). Do not import its credentials
into a reverse proxy just to obtain a usage row.

There is currently no remaining percentage or reset time to add to Usages or
dispatch for this account. Empty groups mean unknown, not zero or unlimited.
This finding is limited to the configured GCP account and tested CLI; it does
not establish that every consumer account lacks quota data. No vendor quota
endpoint, parallel cache, or fabricated percentage was added. The subsequently
approved dispatch change is described below.

## Sharing selected agents (approved in FEN-530)

The owner approved sharing work across all selected agents on 2026-12-02
at 10:29 (UTC+8). Multiple-agent projects now choose the agent with the fewest
running threads across projects on the same board. Starting runs count too,
so simultaneous requests reserve their share before the processes launch.
Finished, failed, review and waiting-for-user threads do not count.

Equal running counts rotate to the least recently assigned agent. If neither
has a previous assignment, the existing Codex, Claude, other ordering breaks
the tie. This also rotates short tasks that finish before the next task arrives.
An owner agent's suggested agent does not override sharing or leave the selected
pool. Single-agent projects keep their fixed agent.

The existing allowance-level calculation still excludes known tight
subscriptions when alternatives exist. Unknown or missing quota remains eligible
without being converted into a percentage. If every selected subscription is
tight, work still stays within the selected set, using the same load comparison.
Account readiness remains the launcher's responsibility.

The count, selection and request creation share the board's existing write lock,
including across processes. Usage is read before taking the lock. Load and
rotation history come from existing request summaries; no new polling loop,
quota source, or dispatch cursor is needed. Regression tests cover concurrent
owners in different projects, completed short tasks, unknown quota, tight
subscriptions, selected-agent boundaries and single-agent settings.

## Cloud startup verification

A disposable project used `dispatch: single`, `agent: agy`, and an enabled agy
worker. Request AGC-1 started session `6a34bff9fe3dcbe35a5a882d87b33132`, received
the initial request, and called the thread reply command with
`FEN530_AGY_QUEUE_OK` at 09:58:51 (UTC+8). The project was deleted after collecting
the request and reply. No startup fix was required.

Evidence is retained in the FEN-530 cloud workspace:
`/root/.fen/cf876d7bc9336f5a00410122459ce03a/agy-usage-before.json`,
`agy-usage-after.json`, and `agy-queue-verification.json`.
