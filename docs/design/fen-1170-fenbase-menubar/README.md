# FEN-1170: Menubar Fenbase connection (design)

> **Superseded (FEN-1321, FEN-1327, 2026-12-11).** The public entry drawn
> here (a Fenbase card under the account card on the Account page, the
> primary "Create on Runta" button and the connection-string link) will not
> be built. Fenbase must not change anything for existing users, so its only
> entries are hidden in the developer panels:
>
> - Menubar: the existing developer options dialog
>   (`native/macos/UI/developer.js`; hold Ctrl and click the avatar five times
>   within 1.8 s) has one "Fenbase (experimental)" switch. Account, Machines,
>   onboarding and Settings have no Fenbase entry, and Sessions keep their
>   existing backend.
> - Desktop: a hidden developer panel (`desktop/src/app/developer.rs`; hold
>   Ctrl and click the avatar at the foot of the sidebar five times within
>   1.8 s) has the same switch and, while it is on, the connection and context
>   rows. Ordinary Settings shows nothing about Fenbase and makes no
>   `fenbase.*` call.
> - Both switches read and write the daemon's `fenbase` setting (off by
>   default; also `fen settings fenbase on|off`). Turning it off closes the
>   connection and returns session lists to their existing source; saved
>   contexts, credentials and remote sessions are left alone.
> - Hosted creation ("Create on Runta") stays disabled and has no entry.
>
> The screens below are kept as a record of the earlier direction only.

Design only for the Menubar UI; it was never implemented.
The connection layer under it is already on the `fenbase` branch
(`internal/fenbaselink`, daemon `fenbase.*` control methods). Static archive
pages: `en/index.html`, `en/index.png`, and `zh/index.png`.

| Screen |
| --- |
| 1 Not connected: one button, Create on Runta; text link for a connection string |
| 2 Creating: thin orange progress bar |
| 3 Connected: target without password, Copy, Disconnect |
| 4 Enter a connection string (secondary) |
| 5 Wrong user name or password |
| 6 Runta could not create it |

Where: one Fenbase card under the account card on the Account page; no new tab.

Wiring (no new client in Swift or JS): the panel calls the daemon over the
existing control bridge: `fenbase.status`, `fenbase.connect {uri}` (saves a
context and makes it current, like `fen login`), `fenbase.logout`, and, once
Runta offers it, `fenbase.hosted.create`. The daemon owns the one connection
to the current context of the shared context file, so `fen login` /
`fen context use` and Desktop switch the menu bar too (`docs/fenbase-connection.md`).

Today Runta has no hosted Fenbase API (see [runta-hosting.md](runta-hosting.md)),
so `fenbase.status` returns `hosting: "unavailable"` and the panel shows screen
4 directly until it changes.
