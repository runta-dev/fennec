# Fennec Desktop

The [native desktop window](../desktop/README.md) opens Sessions immediately.
Local terminals and cloud agents appear in the sidebar. Use the plus button
or Command-N to open a local terminal, a cloud shell or an agent with a
configured account. Command-K searches sessions. Select a session to attach
to its terminal, or use its context menu to stop it. Closing the desktop
window leaves the remote sessions running.

When an agent finishes in the background, a blue dot stays beside the
session until you view the finished tab. A notification in the lower
right opens the exact tab that finished or needs input. Dismissing the
notification leaves the dot in place. **Message notification sound** in
Desktop Settings controls the chime.

In a cloud coding session, select **Show sub-agents** at the right end of
the tab bar. The sidebar follows the selected tab, including tabs grouped
in one session. It lists the agent's children and indents nested work.
Names, roles and status depend on what the agent records. Select the same
button to collapse the sidebar. Refreshes pause while the sidebar or
window is hidden.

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
