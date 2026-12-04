# Service skills and ordinary routines

FEN-915 removes the Integrations product surface. Desktop and iOS no longer
offer its entry or grouped detail pages. Monitors show each active service
routine alongside other project routines, without connection badges. The board
no longer emits the `integrations` group or computes credential/event/tool parts.
Menubar has no corresponding service page; its terminal integration settings are
unrelated and remain.

Project skills live in `.agent/skills/`. The skill picker scans this directory
for every agent, and AGENTS.md points agents to it. These skills are repository
content, not embedded `builtin/integrations` knowledge.

| Skill | Existing execution path |
| --- | --- |
| discord | `fennec-terminal discord listen`, `web-read`, `web-poll`, `web-send` |
| gmail | `fennec-terminal email gmail-poll`, `gmail-send` |
| google-account | Skill `scripts/check.sh` delegates to the shared browser keepalive helper |
| google-docs | Existing private, scoped Drive/Docs OAuth adapter |
| notion | `fennec-terminal notion read`, `search`, `poll`, `reply` |
| linear | `fennec-terminal linear issue`, `issues`, `poll`, `draft`, `send` |
| github | `fennec-terminal github issue`, `pr`, `issues`, `prs`, existing `gh` credentials |
| stripe | Skill `scripts/check.sh` delegates to the dashboard keepalive helper |
| metronome | Skill `scripts/check.sh` delegates to the dashboard keepalive helper |
| fennec-analytics | Project-local `fennec-analytics`; only for runta-dev/fennec |

No live watcher declaration, cadence, command, credential, state directory,
checkpoint, pending event, or delivery receipt is migrated or reset. The same
supervisor continues polling or listening and delivering ordinary routine events.
Skill scripts reuse existing adapters rather than replacing live deployments.
Private Google Docs and GitHub deployment scripts are not copied into the public
repository. Stripe and Metronome recipes cover existing helper capabilities;
their presence does not create or activate new routines.

## Compatibility retained deliberately

- The owner's `integration` read-only tool, image handling, service adapters and
  project-local CLI registrations remain. The owner is a restricted Go tool loop
  without a shell. Removing this adapter would break direct reads. Workers use
  corresponding CLI commands in the skills. No worker is needed merely to read
  Discord conversations, Linear issues, Notion pages or GitHub issues/PRs.
- Watcher `service`, `service_title`, `connection`, `connection_parts`, notes and
  authentication follow-up state remain compatible with running pollers, setup
  commands, login recovery and older clients. They no longer drive a service UI.
  Legacy `events` metadata is tolerated without computing group event state.
- Shared browser keepalive, service commands, outbound approval and receipts,
  secret storage, ingestion supervision and ordinary routine health remain.
  No monitor is retired by this change.
- Fennec Analytics stays a project-local CLI registration. Its credentials and
  admin functionality are not distributed to other projects.

Obsolete embedded knowledge, group aggregation/catalog labels and page/badge
tests are removed. Regression fixtures cover service routines remaining visible
when an older server sends legacy groups, and `.agent/skills` discovery across
agent types. Compilation belongs to shared delivery builds; full tests run nightly.
