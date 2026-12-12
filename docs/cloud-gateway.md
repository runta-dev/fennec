# Cloud model gateway lifetime

Fennec owns one `fennec-magpie.service` per cloud computer. systemd starts
`magpie serve` directly, restarts failed processes, bounds crash loops, and
contains all gateway/plugin children in its own cgroup. Neither SSH nor a Mac
process owns its lifetime. An explicit stop is not an automatic restart request.

Magpie needs Runta Cloud. A self-hosted computer (`fen cloud byoc`) runs the
cloud image in a container without systemd, so preparation neither installs,
starts nor health-checks the gateway there, whatever the Mac's Magpie setting
says. Its agents use their own accounts, the preparation is checkpointed as
usual, and the state is reported as unavailable on this computer
(`"magpie": "unavailable"` in `fen cloud byoc status`, fault
`magpie_unavailable` from `magpie.panel`), never as a failure (FEN-1352).

`fennec-magpie-health.timer` invokes the Go `magpie-service check` command every
five seconds after the previous check completes. The helper is an atomically
installed copy of the terminal executable, independent of later terminal
symlink replacement. Non-root installation requires an already persistent
systemd user manager; unsupported machines fail preparation rather than silently
falling back to an unsupervised process.

## Health and recovery

Magpie's pinned build has no health endpoint. The checker requests the deliberately
unknown local `/_fennec/liveness` route and requires its structured `404` with
`error.type=not_found_error`. This exercises the HTTP server without invoking a
model or refreshing a provider catalog. `/v1/models` validation remains part of
configuration preparation. Upstream authentication, rate limits and inference
failures do not drive local restarts.

Three consecutive failed checks trigger a service restart. Health recovery is
limited to three restarts in two minutes; systemd independently limits process
starts to five in two minutes. The checker retains the recovery budget across
successful checks. A tripped circuit remains failed until explicit preparation
recovery. An unresponsive process receives the same bounded graceful stop as a
configuration restart, followed by systemd's service-scoped cleanup.

State lives in private `~/.config/fennec/gateway-state.json`. Only its status is
included in the existing resident-channel session listing; timestamps and failure
counters never invalidate the desktop's high-frequency state snapshot. A stale
healthy observation becomes unknown. UI feedback occupies a fixed slot, preserves
session rows, and offers the existing runtime retry action after failure.

## Mode and session ownership

Gateway desire is stored separately from configuration readiness. Mode changes
and timer recovery share a cloud-local lifecycle lock. Turning Magpie off never
installs or probes it when no process depends on it. Existing gateway agents
carry `FENNEC_GATEWAY_DEPENDENCY=1`; the checker derives dependencies from live
processes rather than a persisted reference count. Legacy cloud workspace agents
without isolated native configuration are retained conservatively. While a live
old session depends on the gateway, it remains supervised; after the last
session exits, the timer disables itself and the gateway service.

Native credential copying inside a Magpie synchronization does not change the
routing mode. Only an explicit mode application changes it. New native sessions
use isolated native configuration. Existing requests are never replayed by the
recovery layer, and no agent process pool is prewarmed.

The CPU scheduler excludes the systemd gateway cgroup, including plugin agent
children, from per-session classification. Session shutdown cannot kill the
shared gateway; gateway restart cannot kill user terminal sessions. In-flight
model requests may nevertheless fail when their gateway crashes.

## Configuration and upgrade

Model-account changes hold the shared Magpie configuration lock. Configuration is
written atomically before requesting a service restart. Restart failure is
returned to the caller; there is no process-name `pkill` and no successful result
on a readiness timeout. Unchanged plugin configuration does not restart anything.
The lifecycle lock serializes installation, mode changes, and health recovery.

Preparation retires only the verified legacy supervisor and waits for its own
Magpie child to drain. Unmanaged listeners are neither killed nor adopted.
Existing installed gateway executables are reused; executable replacement is
checked against the systemd main process's inode before a draining restart.
Credentials, model choices and terminal sessions are not reset.

### Model catalog synchronization

For key providers such as Z.ai, Magpie's `providers.json` stores the models
selected for agents. Its models.dev cache and vendor model lists supply discovery
and model metadata; a newer executable is not the source of a user's selections.
The owner agent and gateway-routed workers use the cloud gateway on loopback port
3425. Compare its `/v1/models` response with the provider's selected models before
assuming that a binary upgrade or restart is needed.

While the integration is enabled, `startMagpieCredentialSync` watches
`providers.json` along with the account stores. A model-only edit changes the
content digest even when no key changes. The cloud applies the same atomic,
per-provider merge used during preparation. Local changes to a provider are
applied while unrelated cloud-only providers are preserved. This path does not
restart the gateway. A failed upload retains its pending digest and retries after
five seconds; the file watcher also has a one-minute stat fallback for missed
filesystem events. A disconnected Mac cannot deliver an edit until connectivity
returns.

An explicit cloud model selection also includes the current provider/account
stores in its resident-channel request. The cloud merges them before applying
and verifying the route, so a newly selected local model does not depend on the
file watcher winning a race. No gateway restart or inference probe is involved.
Older clients may omit these stores and retain the existing reconciliation path.
The `reconcile_routes_sync` capability negotiates the combined, compressible
request. For older servers, clients confirm the existing credential-sync
operation before sending the route; they never rely on an ignored extra field.

Kimi Code selects a `magpie/provider/model` table, whose provider must point to
the loopback gateway. Existing tables switch under the shared configuration lock
without invoking the Magpie CLI; missing tables use Magpie's configuration writer.
That fallback explicitly passes the `magpie/` prefix, because the same unprefixed
name can be a native Kimi model. A native model readback never confirms a Magpie
route. Missing gateway models report `model_unavailable`; configuration failures
log the agent and failing stage without recording credential contents.

New Kimi threads resolve their default from the active configuration and
pin that exact model table with `--model`. The run records the same identifier,
including `magpie/` in gateway mode. An explicit thread or thread-agent model
still takes precedence. Native selections use `native_model_set` to update the
isolated cloud account configuration; gateway selections update the Magpie
configuration instead.

`TestMagpieCredentialWatcherSyncsModelEditsAfterOutage` exercises actual atomic
file replacements, a failed upload, recovery without another local edit, model
removal, and preservation of a cloud-only provider. It runs in the Linux suite
and explicitly in the macOS platform job, covering both inotify and kqueue.

## Verification

Run the gateway tests on Linux as well as the setup/runtime tests on the Mac.
Tests cover local-response validation, stale observations, recovery coalescing,
consecutive failure reset, the persistent restart circuit, off-mode dependency
draining, lock cancellation, configuration-before-restart ordering, and native
credential synchronization without a transient mode switch.

Live acceptance must check service/timer ownership, SSH-independent recovery,
unchanged user session processes, and real Codex and Claude requests. Fault
injection intentionally affects the gateway and can interrupt a model request;
never use session termination as a substitute. Warm session/model operation
latency remains governed by `make test-e2e-ops`; recovery duration is a separate
boundary and is not a successful warm-operation sample.
