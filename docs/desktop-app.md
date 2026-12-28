# Fennec Desktop

The [native desktop window](../desktop/README.md) opens Sessions immediately.
Local terminals and cloud agents appear in the sidebar. Use the plus button
or Command-N to open a local terminal, a cloud shell or an agent with a
configured account. Command-K searches sessions. Select a session to attach
to its terminal. Right-click a session and choose **Copy Fennec deep link**
to copy a `fennec://session/open?id=<id>` link, including for Codex sessions.
Opening the link on a Mac with access to the session selects it in Desktop.
Local terminal links only work on the original Mac. Closing the desktop
window leaves the remote sessions running.

Tasks created with Codex TUI's `create_thread` appear separately in Sessions.
Select a task to open its original conversation in the Codex TUI. You can
continue working while the main session stays open when both use the shared
Codex server. If an older session still holds the write lock, Codex opens
the task read-only. Press **R** to retry once the original session releases it.

When an agent finishes in the background, a blue dot stays beside the
session until you view the finished tab. A notification in the lower
right opens the exact tab that finished or needs input. Dismissing the
notification leaves the dot in place. **Message notification sound** in
Desktop Settings controls the chime.

In a cloud coding session, select **Show sub-agents** at the right end of
the tab bar. The sidebar follows the selected tab, including tabs grouped
in one session. It lists the agent's children with the same icons and
status marks as Sessions and indents nested work. Codex shows the task
name assigned by the parent when available. Hover over a row for its role
and status. Drag the sidebar's left edge to adjust its width or double-click
the edge to reset it. The two sidebars remember their widths independently.

Select a child to open its recent messages in a read-only tab. Selecting
it again returns to the same tab. Closing the tab leaves the agent running.
The selected conversation keeps updating when you collapse the sidebar.
Refreshes pause when the window is hidden or when neither the sidebar nor
a child conversation is visible.

Fennec reads parent and child records from Codex, Claude Code, Cursor,
Kimi Code, Antigravity CLI, OpenCode, Grok and ZCode. It leaves the list
unavailable when the cloud service lacks support or multiple conversations
could own the same work. An empty list means the selected session has no
recorded children. Pi extensions have no shared parent and child format.

The bottom status bar shows the remaining allowance for each subscription.
Each bar shows the lowest remaining percentage among the displayed windows.
Below 15% it turns red. Hover for the plan, window and time until reset.
Select the status bar to see individual windows and reset options. A reset
requires explicit confirmation. Escape returns focus to the terminal.

The menu bar manages sign-in, permissions, providers and cloud computers.
Desktop uses the daemon for session discovery and management. The terminal
stream remains independent of the usage query.
