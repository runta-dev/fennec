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
endpoint, parallel cache, fabricated percentage, or dispatch policy was added.

## Dispatch behavior and proposed follow-up

The current dispatcher compares allowance levels (plenty, normal, tight),
not raw percentages. An unmetered agy has unknown allowance, ranked alongside
normal. Codex and Claude win ties. A requested agy is retained, a single-agent
agy project uses agy, and agy can win when both known subscriptions are tight.
`TestAntigravityDispatchWithoutQuota` covers these cases without changing policy.

For the owner's decision: when allocating new work among the selected, usable
agents, consider active-thread count for agents whose allowance is unknown,
with the existing priority order only breaking equal-load ties. Known tight
subscriptions should retain their current protection. Keep unknown quota
distinct from an authentication failure. This would allow agy to receive work
without pretending it has a subscription percentage; it is a policy change and
has deliberately not been implemented.

## Cloud startup verification

A disposable project used `dispatch: single`, `agent: agy`, and an enabled agy
worker. Request AGC-1 started session `6a34bff9fe3dcbe35a5a882d87b33132`, received
the initial request, and called the queue reply command with
`FEN530_AGY_QUEUE_OK` at 09:58:51 (UTC+8). The project was deleted after collecting
the request and reply. No startup fix was required.

Evidence is retained in the FEN-530 cloud workspace:
`/root/.fen/cf876d7bc9336f5a00410122459ce03a/agy-usage-before.json`,
`agy-usage-after.json`, and `agy-queue-verification.json`.
