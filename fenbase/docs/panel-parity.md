# FEN-1337 backend parity audit

- Resident cloud stats use internal/runtime.SystemMetrics, including history and network rates; Fenbase had no server metrics endpoint. Added runtime.metrics and machines.list, with the same fields, live sampling and owner authorization.
- Resident workers use internal/tailnet, not compute leases or the paired Mac. Added the same status/login/logout/add/remove/primary/this_mac operations. Tenant-owned state, service names, SSH keys, probe caches and short socket paths are isolated. Enrolled workers are included in session SSH machines through the existing scoped SSH agent and pinned host keys.
- Resident Providers use Magpie /api/providers and its account/key/sign-in operations. provider.profile is an agent routing profile, not a provider account. Added magpie.providers with the shared path allowlist, provider removal semantics, scoped web processes and existing localhost OAuth callback bridge over Fenbase RPC. Operator config magpie_binary selects the same pinned Magpie binary; no credential imports from the Mac are implicit.
- Agents: harness.list is protocol capability metadata, not installation/account state. Added agents.list using the shared agent catalog and actual executable availability. Existing provider.account, provider.models, provider.configure and provider.model.set remain scoped. The dev VM has no configured harness commands; do not label harness capabilities as installed agents.
- Sessions: existing sessions.list/attach/send/read/stop and daemon Fenbase listing adapter already exist; session ownership/routing stays explicit. Menubar keeps the existing session renderer.

## Shared Menubar integration (FEN-1337)

Use fenbase.call op runtime.metrics for the existing runtime metrics renderer, tailnet.status (params probe:true) for worker rows, and the same tailnet.* operation names for controls. machines.list aggregates cloud/tailnet/paired data. Use magpie.providers with the unchanged params {method,path,body} for the existing provider list and account/API-key dialogs; daemon wraps it with the existing OAuth bridge. Use agents.list for catalog rows; provider.account/models for per-agent detail. Retain compute.list for leases and machine.read for paired Mac only. Never synthesize a cloud machine as a lease or provider accounts from routing profiles.

Menubar now routes the shared metrics, workers, agent discovery and provider management calls through the selected service. Duplicate Fenbase lists are removed. Service changes discard provider editors/pending requests, worker dialogs/cache and telemetry history; late replies cannot repaint another context. The paired local Mac is not counted as a Fenbase worker without enrollment. Agents show configured harness installation state using the existing catalog rows; Runta takeover controls are not applied to Fenbase harnesses.

Development VM provider accounts and Tailscale identity must be authorized independently; production cloud/Mac credentials are not copied. Mac provider import now uses the same local discovery and selection UI, captured Fenbase link, native-to-Magpie conversion, scoped SyncMagpie merge and explicit provider unhide. Import consent is scoped to server/user/workspace and never enables Runta sync. Tailscale installed successfully on fenbase-dev. Runta-hosted deployments need the same `*.tailscale.com` TLS passthrough rule as Fennec (`internal/runta/passthrough.go`); without it registration returns HTTP 400. The dev VM now has that rule and has produced an authorization URL. Joining awaits the owner's browser authorization; real worker enrollment remains unverified.


## Provider import and agent installation

`providers.local_imports` is handled on the Mac by `fenbase.call`: list contains account labels only; import_agent/import_magpie sends only the selected credential stores to the owner-only `providers.import` endpoint. The server reuses credential validation, refresh-aware merge and explicit provider unhide in the scoped service home. No secrets are returned to the WebView.

`agents.install` validates the shared installer allowlist and starts a bounded, deduplicated background installation in the user/workspace service home using Fennec's NodeSetupScript and EnsureAgentScript. `agents.list` reports executable presence plus installing/install_error; the existing agent row offers installation, progress, retry and completion. Installation does not imply a configured session model or certified harness launch profile. Operator profiles remain separate from installed binaries.

## Session launch

A session of an installed agent starts without operator configuration: the server derives the launch profile from the workspace's installed executable and enables the imported account's native profile at the first start (see README, Harness setup). The sandbox proxy binds each allowed provider host on its real port inside the private network namespace, which real HTTPS providers need. On the Mac, `sessions.read` returns `{terminal, screen}` like the cloud computer, and the Menubar session view opens its terminal on `fen fenbase attach --context NAME SESSION` for a live session. The Menubar has no control that creates a session for either service; `sessions.start` with `backend: "fenbase"` creates one.

## Agent defaults and local sessions (FEN-1340)

The shared Agents fold now uses Fenbase `agents.settings` / `agents.settings.set`
for cloud/local location, and `model.get` / `model.set` for the existing native
model and reasoning-effort picker. Preferences are workspace-owner scoped in the
Fenbase journal. Existing installations default to cloud. These are defaults for
new sessions; model changes do not unload running hosts. Account read/sign-out
uses the selected service; a local account operation explicitly uses this Mac.

The Mac daemon's `sessions.start {backend:"fenbase",agent:...}` reads those
preferences before launching. Cloud sessions retain the FEN-1339 harness path.
Local sessions use the existing local-agent resolver and resident terminal core,
with context-scoped labels and Fenbase-selected model/effort arguments. They are
included in the same session listing and support read, send, stop and CLI attach.
The attach command pins its context. Local credentials stay on the Mac.

Control comparison:

| Tab | Controls | Fenbase behavior |
| --- | --- | --- |
| Sessions | Refresh, groups/counts, row expansion, terminal input/resize, stop menu, copy attach | Same UI, Fenbase cloud sessions plus context-scoped local terminals |
| Sessions | Open in browser | Disabled with explanation: no Fenbase browser-terminal attach protocol; use inline terminal or CLI attach |
| Agents | Fold, show more/less, install/progress/retry | Shared rows; installation remains a scoped server operation |
| Agents | Run in cloud, location | Persisted on Fenbase; new Mac daemon sessions launch on cloud or this Mac |
| Agents | Native model, effort, new-session note | Shared picker and native catalog; saved on Fenbase, running hosts stay loaded |
| Agents | Account identity, refresh, sign out | Cloud uses scoped Fenbase accounts, local uses the Mac's native account |
| Agents | Cloud account sign-in/import | Providers import works; no Fenbase-native agent browser-login session bridge yet |
| Agents | Cross-provider Magpie model routing | Provider management works, but automatic per-agent Magpie gateway provisioning remains unavailable; native model picker is used |
| Providers | Account list, presets, API-key/OAuth dialogs, refresh/delete, local import/consent | Existing shared management calls the scoped Fenbase Magpie service; OAuth still needs the person's consent |
| Machines | Cloud details/metrics, this Mac details/metrics, worker rows | Shared renderers; this Mac is no longer hidden |
| Machines | Tailnet login/logout, add/remove, primary, allow this Mac | Existing scoped Fenbase tailnet operations; enrollment still requires authorization |

Known limits: worker computers can execute tools/builds but are not agent-host
locations in the current Menubar implementation (Fennec itself has a cloud/local
switch, not a worker agent-host selector). A remote worker host, credential scope,
terminal attachment and recovery protocol must exist before offering it here.
The Mac's local terminals are retained by its terminal core; they are not durable
Fenbase trajectory records and cannot be resumed by Fenbase on another client.
Local project binding and durable event export are unsupported. The local command
builder accepts models/effort only for agents supported by Fennec's shared
threadrunner; unsupported choices fail instead of silently choosing another model.
Codex Desktop remains a cloud harness; local desktop-app launch is not a local
CLI session. No new Menubar New Session control is added (neither backend had one).

The experimental service selector is not a global CLI interception selector.
Existing ordinary `codex`/other shims and unqualified Fennec operations keep
Fennec routing; use the explicit Fenbase daemon session API or attach command.
Raw server `session.create` cannot host a process on the caller's Mac and rejects
a local default rather than silently launching it in the cloud. Global shim
switching needs an explicit daemon-owned active-service protocol (a saved context
or the experimental feature flag must not redirect existing Fennec operations).

Verified on fenbase-dev and the installed Mac build: cloud `snowy-barley` returned
`FEN1340_CLOUD_OK`; local `tomato-cookie` returned `FEN1340_LOCAL_OK`, both listed
and stopped. The signed-in Codex provider supplies nine native choices including
GPT-6 Astra. `light-butter` retained its GPT-6.2 Sol runtime after model/location
changes and returned `FEN1340_MODEL_OK`; newly created `reef-food` used GPT-6
Astra. Original defaults were restored. Location survived a server restart.
