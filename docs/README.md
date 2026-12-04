# Documentation index

Reviewed on 2026-11-17 against source `9553de0`. Source capabilities, installed
behavior, and release acceptance are separate evidence levels. This cleanup did
not rebuild the application or rerun historical live benchmarks.

## Current entry points

- [User guide](../README.md) and localized guides ([Simplified Chinese](README_ZH.md), [Traditional Chinese](README_ZH_TW.md), [Japanese](README_JA.md), [Korean](README_KO.md), [Spanish](README_ES.md), [French](README_FR.md), [German](README_DE.md), [Portuguese](README_PT.md), [Russian](README_RU.md)): written for
  end users (what Fennec does, supported agents, install). Keep implementation
  details out of them and link the technical pages from this index instead.
- [Design](../DESIGN.md): implemented architecture and remaining offline-task
  requirements. The old scaffold descriptions have been removed.
- [Development](../DEVELOP.md): builds, signing, source checks, and installed tests.
- [Release requirements](../TODO.md): acceptance gates; unchecked means not accepted,
  not necessarily unimplemented.
- [Backlog](../BACKLOG.md): remaining billing and account items.

## Implementation references

- [Threads design](threads.md): Request/Run/session identity, cloud-primary and
  local-backup scheduling, replication, recovery and acceptance requirements.

- [Deep-link contract](deep-links.md): shared route names, existing pairing,
  reserved auth callbacks, environment binding, and rollout requirements.
- [Native credentials](native-agent-credentials.md), [managed Magpie](magpie-runtime.md),
  and [gateway lifetime](cloud-gateway.md).
- [Transport lifecycle](transport-worker.md), [TUI reattachment](tasks/tui-auto-reconnect.md),
  [predictive echo](predictive-echo.md), and [cmux hooks](cmux-hooks.md).
- [SSH port forwarding](ssh-port-forwarding.md): local, dynamic, and remote TCP
  forwarding through the paired Mac alias, policy, and lifecycle.
- [Mac relay connection health](mac-relay-health.md): independent authenticated
  probes that do not queue behind data transfers or forwarding approval.
- [Cloud handoff workflow](../skills/cloud-handoff/SKILL.md): use available tools;
  synchronization is not a production offline-readiness guarantee.
- [Hidden dependency audit](hidden-dependency-audit.md): source inventory, not
  clean-device acceptance.
- [Codex Desktop research](codex-desktop-cloud.md): protocol research with its own
  acceptance boundary; CLI support does not imply Desktop support.
- [Installing `fen` and session commands](fen-sessions.md): direct downloads,
  checksums, and the `fen session` commands personal agents use.
- [Local agent shims](agent-shims.md): how terminal commands reach the cloud
  computer, the environments that break it, the proposed redesign, and safe
  removal after Trash or uninstall, including Codex Desktop's environment.

## Historical evidence and investigations

- [Archived acceptance records](archive/README.md): previous candidates, onboarding
  observations, and the superseded acceptance snapshot. Preserve failures as well
  as passes; neither proves the current installed state.
- [Performance ledger](performance-baseline.md): measurements tied to named builds.
- [Terminal responsiveness](tui-responsiveness-proposal.md): current source summary
  followed by dated implementation and experiment records.
- [SSH backlog investigation](ssh-backlog-investigation.md) and
  [Mac relay investigation](mac-relay-recovery-investigation.md): historical diagnoses.
- [Mac relay heartbeat investigation](mac-relay-heartbeat-investigation.md):
  reproduced five-second keepalive false disconnects during bulk transfers.
- [Benchmark provenance](benchmarks/README.md): raw artifact catalog, measurement
  boundaries, source versions, and known metadata gaps.

When updating a feature, update its current reference and retain dated evidence
separately. Do not append contradictory present-tense implementation claims to a
design document. A new source commit does not retroactively turn a historical
failure into a pass or an old proposed experiment into a current instruction.
