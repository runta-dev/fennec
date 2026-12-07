# Workspace Migration Plan (FEN-1133)

Aligns Fennec Desktop, Menubar, `fen` CLI, and Fennec's board/runtime layer with the Fenbase model (`fenbase/DESIGN.md`, FEN-1130): `user → workspace → session`, removing the `project` concept.

A **workspace** is a persistent, isolated working directory with a globally unique name and an immutable ID (`<id>`). All sessions and threads in a workspace share one persistent directory (`~/.fen/workspaces/<id>`) so repositories and working files are fetched once and updated incrementally instead of being re-pulled per session or thread.

## 1. Current Inventory & `project → workspace` Mapping

| Surface / Capability | Current (`project`) | Action | Target (`workspace`) |
| --- | --- | --- | --- |
| **Desktop sidebar & rail** (`desktop/src/app/rail.rs`) | `Projects` group header, `+` New project, drag reorder, archived footer & section | **Rename** | `Workspaces` / `\u{5de5}\u{4f5c}\u{533a}`, `+` New workspace, drag reorder, archived workspaces |
| **New workspace dialog** (`desktop/src/app.rs`) | `NewProject` modal (`Name your project`), creates metadata only | **Rename + Merge behavior** | `NewWorkspace` modal (`Name your workspace`); provisions persistent isolated `~/.fen/workspaces/<id>` |
| **Workspace settings & context menu** (`desktop/src/project_settings.rs`, `context_menu.rs`) | `Project settings`, `Archive project`, `Unarchive`, `Rename`, `key_taken` error | **Rename + Add uniqueness** | `Workspace settings`, `Archive workspace`, `Unarchive`, `Rename`; enforce globally unique workspace name (`name_taken`) |
| **Main channel & archived bar** (`desktop/src/app/main_channel.rs`) | `This project is archived`, owner agent channel, threads/activities, roadmap, usages | **Rename** | `This workspace is archived`; channel, owner agent, threads/activities, roadmap, usages belong directly to the workspace |
| **Keyboard shortcuts & Preferences** (`desktop/src/app_preferences.rs`, `keys.rs`) | `project.select:1..9`, `project.prev`, `project.next`, Archive export/import copy | **Rename + Alias** | `workspace.select:1..9`, `workspace.prev`, `workspace.next` (keep `project.*` aliases for existing user keymaps) |
| **Desktop & Menubar Archive UI** (`desktop/src/app_archive.rs`, `native/macos/UI/index.html`, `archive.js`) | `Projects` export/import item and counts | **Rename** | `Workspaces` / `\u{5de5}\u{4f5c}\u{533a}` / `\u{5de5}\u{4f5c}\u{5340}` / `\u{30ef}\u{30fc}\u{30af}\u{30b9}\u{30da}\u{30fc}\u{30b9}` / `\u{c6cc}\u{d06c}\u{c2a4}\u{d398}\u{c774}\u{c2a4}` |
| **Translations** (`native/macos/UI/translations.json`) | `desktop.*` and `ui.*` strings saying Project / `\u{9879}\u{76ee}` / `\u{5c08}\u{6848}` | **Rename** | Sync `en-US`, `en-GB`, `zh-CN`, `zh-TW`, `ja`, `ko` (keep `ui.gcp_project` since it refers to Google Cloud) |
| **CLI (`fen` & `fennec-terminal`)** (`internal/cli/`, `internal/board/agent_command.go`) | `fen projects`, `fen thread project`, `fen session --project`, `fen computer start PROJECT` | **Rename + Alias** | `fen workspaces`, `fen thread workspace`, `fen session --workspace`, `fen computer start WORKSPACE` (keep `projects` / `project` / `--project` aliases) |
| **Working directory for sessions & threads** (`internal/runtime/session_workspace.go`, `local_resume.go`, `threadrunner/`, `cli/board_thread_session.go`) | Per-session `~/.fen/<session-id>` (cloud) and `~/.fen/thread-sessions/<id>` (Mac) | **Merge / Replace** | Single shared persistent `~/.fen/workspaces/<id>` per workspace (both cloud and Mac); all sessions & threads in the workspace share it; `AGENTS.md` is workspace-scoped and updated safely |
| **Previews & Downloads** (`internal/preview/store.go`, `internal/sessiondownload/serve.go`) | Confined only to `~/.fen/<session-id>` | **Extend** | Resolve launch record's `Workspace` → `~/.fen/workspaces/<id>` (fallback to `~/.fen/<session-id>` for pre-upgrade sessions) |
| **Board Go data model & HTTP API** (`internal/board/`) | `board.Project`, `/v1/projects/...` | **Rename + Compat alias** | `board.Workspace` (`type Project = Workspace` alias); serve `/v1/workspaces/...` with `/v1/projects/...` compatibility routes |
| **Desktop local state & caches** (`local_state.rs`, `startup_cache.rs`, `disk_cache.rs`) | `last_project`, `Caches/Fennec/projects/<scope>.json`, `pending-messages/<scope>/<id>.json` | **Migrate losslessly** | `last_workspace` with `#[serde(alias = "last_project")]`; `Caches/Fennec/workspaces/<scope>.json` with fallback read from `projects/`; pending-messages & channel caches keep `<id>.json` |
| **Owner agent, repository, threads, knowledge, routines** | Scoped under project | **Keep under workspace** | Belong directly to the workspace; no separate `project` layer |
| **Legacy `delete_project` UI** | Already removed (FEN-619) | **Keep removed** | Archive/unarchive only |

## 2. Shared Persistent Workspace Directory (No Duplicate Pulls)

1. **Creation**: `Store.CreateWorkspace` creates `~/.fen/workspaces/<id>` (mode `0700`) using the immutable workspace ID (never the mutable display name).
2. **Cloud threads & sessions**: `threadrunner` sets `LocalLaunch.Workspace = workspaceID` and labels both `fennec.workspace` and `fennec.project`. `prepareSessionWorkspace` uses `~/.fen/workspaces/<id>` as `cwd` instead of creating a new `~/.fen/<session-id>` directory per thread.
3. **Mac local threads**: `board_thread_session.go` uses `~/.fen/workspaces/<id>` instead of `~/.fen/thread-sessions/<id>`.
4. **Instructions (`AGENTS.md`)**: Workspace-scoped `AGENTS.md` explicitly tells agents that `~/.fen/workspaces/<id>` is shared across all sessions and threads in this workspace — clone/fetch repositories once and update incrementally. Fennec-managed `AGENTS.md` (starting with `# Fennec\n`) is updated in place without conflicting across sessions.
5. **Resume, Preview & Download**: `local_resume.go`, `preview/store.go`, and `sessiondownload/serve.go` read the launch record's `Workspace` field to resolve `~/.fen/workspaces/<id>`, falling back to `~/.fen/<session-id>` for sessions launched before this change.

## 3. Lossless Migration & Compatibility Boundaries

Existing users upgrade with **zero manual steps**: every existing project becomes a workspace with its immutable ID, channel history, threads, knowledge, routines, settings, archived state, unread cursors, drafts, and pending messages preserved intact.

The following compatibility boundaries intentionally retain `project` on the wire or on disk so in-review iOS builds, older cloud/Mac replicas, and external terms do not break:
- **Synced board files** (`~/.fen/board/projects/<id>/project.json`, `main/projects/<id>/`): shared with Mac/iOS replicas via `POST /v1/sync`.
- **HTTP routes & `board-watch`**: `/v1/projects/...` remains an alias for `/v1/workspaces/...`; `board-watch` keeps `"projects"` / `"project"` event fields for iOS.
- **Terminal labels**: `fennec.project` is emitted alongside `fennec.workspace` for iOS `SessionStore` and `mobile/fennecmobile.go`.
- **Fixed wire contracts**: `cloudops.Operation.Project` (`TestOperationWireFormat`), APNs push payload `fennec["project"]`, `formvault` AAD binding, and `telemetry` `project_id`.
- **External terms**: `ui.gcp_project` (Google Cloud Project) and Claude Code's `~/.claude/projects` path.
- **iOS (`ios/`, `mobile/`)**: Frozen for App Store submission; see Section 4.

## 4. iOS Follow-Up Checklist (Deferred During App Store Review)

Once the App Store submission clears, follow up on `ios/` and `mobile/`:
1. Rename SwiftUI views/routes/models: `ProjectsView`, `ProjectRoute`, `ProjectSettingsView`, `NewProjectSheet`, `ProjectStore`, `BoardProject` → Workspace equivalents.
2. Update `ios.*` keys in `native/macos/UI/translations.json` (`ios.projects`, `ios.projects_stale`, `ios.project_demo_only`) and switch iOS views to workspace copy.
3. Migrate `UserDefaults` keys (`projects.selected`, `projects.timeZone`, `newRequestAgentByProject`) and cache file `projects-<env>.json` with fallback reads.
4. Update `mobile/board.go` (`requestList` regex & `/v1/workspaces` routing) and `mobile/fennecmobile.go` (`fennec.workspace` label) alongside `ios/Fennec/Projects/ProjectStore.swift` and `PushNotifications.swift`.
5. Update `ios/FennecTests/NewProjectTests.swift` and `ios/FennecUITests/ProjectsUITests.swift`, `NewProjectUITests.swift`, `ProjectHomeSupport.swift`.
