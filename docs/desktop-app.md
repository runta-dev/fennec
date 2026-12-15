| `POST /v1/projects/{id}/requests/{n}/links` | Link to another request (`related`), merge into one (`duplicate`), or unlink (`""`) |
# Fennec for Mac: the desktop window

Projects and their threads use the [replication and scheduling contract](threads.md).
The user-facing name is Project; Request and New Request remain unchanged. Internal project IDs
and API paths remain stable.

The menu bar panel stays the quick way in: sign-in, agents, approvals, usage.
The desktop window is native Rust/GPUI, using herdr-app's terminal renderer.
It starts on this Mac's bundled herdr-core, without waiting for sign-in or a
cloud connection. There is no extra workspace switch in the sidebar. The
optional `--cloud` process mode remains available for remote access without
blocking local terminals and projects.

The desktop window is where work is organized. Its left column lists
**Projects** (a request board per project) and **Sessions** (the agents running
on the cloud computer); the right side shows the open project, request or
session.

The interactive mockup in [`design/desktop/`](design/desktop/) is the reference
for layout, copy and behavior (`npm install && npm run dev` in that folder, then
open http://127.0.0.1:5188). Screens and routes in the mockup:

| Route | Screen |
| --- | --- |
| `#` | Project: request list beside the open request's thread |
| `#agent-<id>` | Session: the agent's terminal, plus local shell tabs |
| `#new-session` | New session dialog |
| `#settings-<project>-<tab>` | Project settings: General, Execution (the Knowledge page FEN-211 added was removed in FEN-916: the knowledge bundle is for agents only) |

## Layout

**Title bar.** Traffic lights, Fennec, and hide sidebar. Organization switching
and creation are not exposed; existing organization metadata is retained and
does not filter projects.

**Search.** A field on its own row under the title bar (`⌘K` focuses it,
`Esc` clears it). It filters projects, sessions and the open project's
requests as you type.

**Projects.** One row per project: its icon (a color with its initial, or an
uploaded image), name, and the number of requests that need you. `+` creates a
project.

**Sessions.** Grouped *Needs you*, *Working*, *Idle*. Each row shows the agent
icon (the same icons as Fennec for iPhone) with its status dot at the bottom
right, sized as on iPhone (7 pt on a 30 pt icon, so 4 px on the 16 px icon
here), the title and age. `+` opens a menu of agents, as on iPhone: picking one
starts a session on the cloud computer and shows it.

Rows are flat: selected = card fill with a hairline; hover = a faint fill; 1 px
between rows. Typography is medium weight (500) throughout.

### Project

- Middle: the project's channel with its owner agent (FEN-291/298). The
  person writes there; the owner agent files, steers and closes threads, and
  every thread status change shows as a centred event line
  (`FEN-n → review`, FEN-312) followed by the owner agent's reply.
- Right: **Sessions**, the open threads grouped *Needs you*, *Failed*,
  *In review*, *Working* (there is no Queued, FEN-332). Cards: title, status, the latest message
  (on hover), then `KEY-n`, agent icon, age. There is no New Request box and
  no Open/Resolved switch (FEN-296). Fennec has no tags (FEN-326).
- **There is no thread page (FEN-316).** Opening a thread (a card, an event
  line, a `KEY-n` in an owner-agent reply)
  shows its agent's terminal in the session modal over the channel; a thread
  whose session ended is resumed first, one that never started says so.
- *Mark done* (In review threads only): on the Sessions card in place of the
  status badge, in the session modal's header, and under the owner agent's
  reply on the thread's newest `→ review` event (one "Mark done FEN-n" per
  thread the reply covers), which turns into *Done FEN-n* once the thread is
  done. The event line itself only opens the thread. It is held back 5 s behind an *Undo* toast (FEN-302).

### Request numbers

Requests are numbered per project, `KEY-n`, from 1. The key is set in
General settings (up to 6 letters or digits; defaults to the first three
letters of the name in capitals). Changing the key renumbers nothing; only the
prefix changes.

### Session

Tabs across the top: the agent's tab (attached to the cloud session), then any
local shells. `+` opens a new tab running the user's login shell on the Mac in
the home folder. Tabs close with `×`; the agent tab cannot be closed. If the
session came from a request, a button on the right (its title) goes to that
project's channel at what was said about it.

### Project settings

- **General**: icon (8 colors, or *Upload image…*; *Remove* returns to the
  initial), name, key, description, repository (`owner/repo`).
- **Knowledge** is not shown (FEN-916): agents read and write the project's
  [OKF](https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md)
  bundle on the cloud computer, and the owner agent edits it with its
  `knowledge` tool. No client page, route or HTTP endpoint shows it.
- **Execution**: *Requests worked on at once* (1–10, default 3), and *Now*: the
  requests holding a slot (with their agent) then the waiting ones in order,
  "*n* of *limit* in progress · *m* waiting". Rows open the thread's session
  modal.
- There is no Agents tab (FEN-145), and since FEN-316 no agent picker on the
  desktop: threads are filed by the owner agent. A request still carries
  `agent`, `model` and `effort` when its creator sets them; a project's stored
  `workers` remain the fallback for requests posted without an agent.

Controls are drawn by the page (dropdowns, switches, steppers) and match the
panel: 28 px icon buttons with radius 6, `--line` hover fill, `.choice-menu`
dropdowns with an orange check, the panel's 32×19 switch.

## Where the data lives

The Mac and cloud computer each keep the board under `~/.fen/board/`.
Mutations are persisted to an operation journal before their JSON projections,
then exchanged over the authenticated resident board channel. The local UI
remains usable offline and shows whether changes are waiting to synchronize.
Comments merge by stable identity; project settings and ordering are versioned.

The cloud-local `fennec-threads.service` normally schedules work. The Mac
accepts cloud proposals for local runs while connected; while disconnected its
backup schedules local requests only within Mac-owned capacity. Slot ownership
is transferred by its current owner; unknown executions keep their slots.
Agent Run location determines execution, and each run starts a herdr-core
session carrying project, request and run labels. Results are written at the
execution endpoint, so cloud results do not require the Mac to be online.


```
~/.fen/board/
  projects/<project-id>/project.json      settings (name, key, org, icon, workers, channels)
  projects/<project-id>/requests/<n>.json one request and its messages
  projects/<project-id>/knowledge/**.md   OKF concepts (YAML front matter + markdown)
  projects/<project-id>/threads/*.md      derived markdown mirror of every thread (INDEX.md, KEY-n.md)
```

Writes are atomic (temporary file and rename) under one lock file, so the
Mac, the iPhone and agents can write at the same time.

### Access

The cloud serves the board as HTTP inside the authenticated resident `board`
socket (`board_http_v1`), like file previews: no TCP port, no public ingress.
The Mac daemon exposes it to the app as the control method `board.call`
(`{method, path, body}`), restricted to `/v1/` paths.

| Method and path | Purpose |
| --- | --- |
| `GET /v1/projects` | Projects, with request counts |
| `POST /v1/projects` | Create a project |
| `PATCH /v1/projects/{id}` | Change settings |
| `GET /v1/projects/{id}/requests` | Requests without message bodies (cards show the latest message) |
| `POST /v1/projects/{id}/requests` | New request; its agent starts in this call (FEN-332) |
| `GET /v1/projects/{id}/requests/{n}` | One request with its messages |
| `POST /v1/projects/{id}/requests/{n}/messages` | Agent or person comment (no new run) |
| `POST /v1/projects/{id}/requests/{n}/continue` | A person's follow-up: typed into the running session, or starts a new run at once |
| `PATCH /v1/projects/{id}/requests/{n}` | Resolve, reopen (`status`) |
| `GET /v1/running` | Running and stalled requests, for the scheduler |
| `GET /v1/agents` | Agents ready on this computer, with their models and reasoning efforts (FEN-145) |
| `POST /v1/projects/{id}/requests/{n}/release` | Fail a run whose session did not start |
| `POST /v1/projects/{id}/requests/{n}/retry` | Explicitly retry an unknown, failed or needs-you request in a new session |

## Thread operations

The list groups Needs you, Failed, In review and Running, with Done available
separately. Nothing waits (FEN-332): no Queued, ordering or pause. Comment only
appends a message; Continue or Retry starts another run at once, with a new
session identity.
The request keeps its prior runs and can open any still-live session.

The existing project API retains its paths. Requests additionally expose
`continue`, `complete` and `reconcile` operations. Completion carries
an agent and exact run/session identity, preventing late results from completing
a newer attempt. `POST /v1/sync` exchanges bounded operation batches and durable
cursors. Request numbers may have gaps because local and cloud writers allocate
disjoint numbers while offline.

Agents read and answer with `fen thread read/reply` on the Mac or
`fennec-terminal thread read/reply` on the cloud. Result text travels on stdin.
The execution prompt supplies the exact project, number, agent and run identity.

Any agent can also look after a project for the person. `thread list <project>`
prints every request with its status, failure, agent and session, so a stuck
request is visible. `thread retry <project> <n>` is the explicit retry an
unknown ("Execution could not be confirmed"), failed or needs-you request
waits for, as Fennec never relaunches those by itself: the request starts a
new session at once, unchanged, and a late reply from the old session is
refused. Running, review and done requests are left alone. On the Mac these are `fen thread list|retry`
(`POST …/requests/{n}/retry`).

### Thread mirror and links

Every board change rewrites the changed files of
`projects/<id>/threads/`: `INDEX.md` (one line per request) and `KEY-n.md`
(front matter with status, links and backlinks, then the thread). Agents
search it with `rg`/`grep` to find earlier requests. The request JSON stays the
source of truth; the mirror is never read back and can be deleted.

Requests link like GitHub issues. Writing `KEY-n` in any message links the two
requests. The working run can also add an explicit link with
`thread link <project> <n> <agent> <run> KEY-m [related|duplicate|none]`, or
merge its request into an earlier one with `thread merge … KEY-m`. A request is
a duplicate of at most one other. Backlinks are derived, so every link shows on
both threads (a thread lists who mentions it, with the message excerpt; what it
mentions itself is a link in its own text). `GET …/requests/{n}` returns them
as `related`, and the desktop thread lists them under the opening message. A
mention line opens its source thread scrolled to that message, highlighted. The
thread header's Link button adds a Related or Duplicate-of link to a request
picked by number or title, and explicit link rows have a remove button.

## The window and the menu bar

Implementation: the window is a native program, [`desktop/`](../desktop/)
(`Contents/MacOS/fennec-desktop`), built on GPUI with the Herdr desktop app's
terminal core kept unchanged ([`desktop/UPSTREAM.md`](../desktop/UPSTREAM.md),
Apache-2.0). `native/macos/DesktopWindow.swift` starts it, brings it to
the front, stops it with Fennec, and submits its sound-only system notifications.
The window calls the daemon directly:
`board.call`, `sessions.start` (a session on the cloud computer with no Mac
folder), `sessions.local_folder` (a Claude Code session on this Mac starts in
a folder under `~/.fen/desktop-sessions` that Fennec marks trusted, since
Claude Code never remembers trust for the home folder),
`account.organizations` (the switcher) and `account.profile` (who
signs requests and replies). Its terminals are herdr-core terminal views on
the cloud computer's core, reached through `fen hc connect` (control method
`hc.open`: a command stream over the resident connection). Copy comes from the
panel's catalog (`desktop.*` in `native/macos/UI/translations.json`), in the
menu bar app's language.

Notification sounds use a private pair of child stdin/stdout pipes (FEN-994).
Desktop checks its sound preferences and sends a `notification-sound` JSON line;
the bundle's main executable, `Fennec` (`com.runta.fennec`), requests sound
authorization on first use and submits the notification. It replies with
`notification-sound-result`. Desktop's dedicated sound worker waits for that
reply, including while the permission prompt is open; the UI remains responsive.
The parent PID in `FENNEC_DESKTOP_SOUND_BRIDGE` prevents terminal descendants from
mistaking an inherited marker for their own connection. Desktop logs use stderr.
macOS enforces Focus for accepted notifications. Denied permission, submission
errors and a missing/disconnected parent retain direct playback of the embedded
sound; the application sound switch is checked again before delayed delivery
or fallback. The sound is the bundled `fennec-task-done.wav` unless Settings ›
Custom sound file names another (FEN-1152): the daemon copies the picked MP3,
WAV, M4A or AIFF into `~/.config/fennec/sounds/` and records it as
`notification_sound_file` in `desktop-settings.json`. That copy plays directly
(Desktop's `AVAudioPlayer`, the Menubar's `NSSound`), so Focus does not silence
it; a missing or undecodable copy falls back to the default. Restore default
clears it. `desktop-sounds.json` only keeps its legacy `enabled: false` mute;
its old Herdr-era `message` / `done` paths are ignored. The Menubar's own
notifications use the same sound and the same switch. There is no direct fallback merely because Focus suppresses a sound.

Acceptance must use a signed, packaged `Fennec.app` with Desktop launched by its
main executable. A standalone notification probe cannot validate this identity
boundary. QA builds support the `notification-sound` screenshot request in
preview mode to exercise the real Desktop worker and parent pipe without an
account. Record system audio with Focus off/on/off, allow notifications while
sharing the display during recording, and restore that setting afterward.


- The app stays a menu bar app. Opening the window (panel button, menu bar
  right-click *Open Fennec*, or clicking the Dock icon while it is shown) makes
  it a regular app with a Dock icon; closing the window returns it to the menu
  bar only.
- The panel and the window share the daemon: sessions, approvals and sign-in
  state are the same in both. Approvals still appear from the menu bar.
- The menu bar menu has *Restart* and *Quit Fennec*. *Quit Fennec* runs
  `fen daemon stop` (the daemon, `com.runta.fennec.daemon`) and then quits the
  app; local sessions keep running. If the stop fails, the app stays open and
  says the services are still running. While local sessions run, Quit first
  asks for confirmation (Cancel is the default) and names up to five of them;
  the daemon's `app.quit_check` decides. With the daemon stopped, anything
  that needs approval on this Mac is denied at once (no relay connection, and
  hooks report "not registered") until Fennec starts again.
- When a Mac-side approval arrives while the app is closed, the daemon opens
  the app in the background (`open -g`, at most one launch in flight) so the
  approval shows up as usual.
- Agent icons are the iPhone app's (`ios/Fennec/Assets.xcassets/agent-*`).
- Session terminals are herdr-app's terminal views (libghostty-vt, drawn by
  GPUI) attached to the cloud computer's herdr-core, so they look and behave as
  in Herdr. Local shell tabs are terminal views on herdr-core bundled in
  Fennec.app (`Contents/MacOS/hc`), run as Fennec's own instance
  (`HC_SESSION=fennec`) apart from a Herdr app's; shells outlive the window and
  come back as tabs.

## Not in this version

Team boards shared through Runta; +1 by other people (the count is shown
when present); the iPhone board; pushing knowledge into project
repositories.

## Local-first creation

The Sessions `+` menu follows Herdr: **Terminal** (`Command-T`), then
**Start an agent**, with Claude Code, Codex, Pi, OpenCode, Cursor, Grok and
Kimi (keys 1–7 while open). A local agent starts its ordinary command in an
interactive login shell. Menu bar takeover settings remain authoritative;
no environment flag forces local execution. Terminal opens a local shell even
from the cloud window. Local sessions use the bundled, isolated
`HC_SESSION=fennec` core; users do not need an external herdr-core installation.

Background board and connection failures never create global error bubbles.
An explicit failed action uses a reserved inline status line with localized
copy; raw handshake/transport messages remain out of product UI.

## Native design alignment

`docs/design/desktop/src/style.css` is the chrome reference. The native app
uses its 252 px sidebar, 46 px titlebar, 58 px project headers, 42%/460 px
request column, 188 px settings navigation, medium headings, flat row
selection, and original SVG paths. Later user decisions take precedence:

- Selected request cards have a visible 1 px neutral border and no shadow
- Status labels are 19 px high with a 5 px corner radius
- New/Reply editor focus uses a neutral 22% text-color border, not orange
- New Request starts at three lines; Enter sends and Shift+Enter inserts a
  newline, using the input component's submit behavior and IME marked-range
  guard; empty input is not sent and failed submissions retain the draft
- The empty New Request editor reserves a lower-right shortcut hint without
  changing its dimensions; the send button uses that same out-of-flow area
- New icon buttons use the menu bar's 28 px hit area and 6 px radius
- The terminal icon comes verbatim from Herdr, with Herdr's 14/12 px padding
- A collapsed sidebar merges its restore control and the window controls
  into the existing header; terminal tabs share one 46 px row
- Double-clicking titlebar background zooms/restores; controls stop drag events

Native preview instructions and supported Herdr keymap actions are documented
in `desktop/README.md`. The preview uses isolated fixture data, not account or
runtime evidence. Live keyboard acceptance used an isolated herdr-core session:
new-tab selection and immediate typing, Ctrl-J/K traversal, Cmd-B confirmation,
and Cmd-W closure were exercised through the native UI.

Shell tabs show their actual shell executable (for example zsh or bash),
and session rows show the active tab's current working directory. The home
folder is shown as `~`; other folders use their final path component. Live
foreground-directory events update the label and search without reconnecting.

## Moving agent tabs

Drag an agent row from the sidebar onto the tab strip to join that group.
Drop onto a tab to insert before it, or onto the trailing slot to append.
Tabs can be reordered with the same gesture. Drop a tab into the blank area
below the sidebar sessions to split it into a separate session; the tab's
context menu also offers **Move to a separate session**. Escape or an invalid
drop leaves placement unchanged. Hovering over a sidebar row for 450 ms opens
its group while dragging. Each agent retains its own sidebar row, title,
search result and live state even when its terminal shares a tab group.

The local daemon owns `desktop.layout` and atomically saves stable identities,
order and selected tabs in `~/.config/fennec/desktop-layout.json`. A cloud
identity includes the runtime; a local identity includes the terminal creation
time. Transiently missing members stay saved for reconnect. Mutations carry
an expected revision, and the window applies confirmed placement without
starting, killing or renaming the underlying agents. Existing terminal view
keys survive regrouping. Close applies only to the chosen tab, including the
first tab of a group. A late move response cannot override newer navigation.

Tab displacement uses a 280 ms cubic ease-out that can reverse
from its current drawn position. Sidebar state groups reflow immediately,
with stable ordering within each group and no overlapping row animations. A row's
group follows the attention policy's state: terminal events rebuild sessions from
raw labels and then reapply that state, so rows never bounce between groups. Selected terminal
content fades in over 160 ms. The drag preview tracks the pointer directly.
GPUI mouse-event tests cover sidebar-to-strip merge, strip reordering,
sidebar split, invalid drops and Escape. Store tests cover restart, stale
revisions, source isolation, repeated splits and temporary disconnection.

## Sidebar width

Drag the sidebar's right edge to resize it. The native GPUI resize band owns
cursor and pointer capture; the width follows the pointer directly. Mouse-up
saves only the sidebar width through the local daemon's desktop preferences.
Double-click the edge to restore 252 px; Escape cancels the current drag.
The preferred width is 180–480 px, further limited while a narrow window needs
400 px for its main content. This temporary clamp does not overwrite the saved
width. Sidebar collapse/expand uses the saved width and keeps its existing
ease-out motion. Keyboard focus returns to its previous control after resizing.

## Request list width

The project's request list (between the sidebar and the open thread) resizes the
same way: drag its right edge, Escape cancels, focus returns afterwards, and
mouse-up saves `list_width` in the same desktop preferences. Until it is
dragged, the list follows the window (42% of the space beside the sidebar, at
most 460 px), stored as `list_width: 0`; double-clicking the edge returns to
that. A dragged width is 240–720 px, further limited so the thread keeps
360 px; that temporary clamp does not overwrite the saved width.

The original Herdr window used resizable layout nodes and separators. Fennec's
window chrome had replaced that layout with a fixed 252 px column; the terminal
port alone did not carry over the resize interaction or persisted dimensions.
