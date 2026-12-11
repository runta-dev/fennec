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
(`internal/fenbaselink`, daemon `fenbase.*` control methods). Pages:
`zh/index.html`, `en/index.html` (and their `index.png`).

| Screen | 屏幕 |
| --- | --- |
| 1 Not connected: one button, Create on Runta; text link for a connection string | 未连接：一个「在 Runta 上新建」按钮，连接串是文字链接 |
| 2 Creating: thin orange progress bar | 新建中：细橙色进度条 |
| 3 Connected: target without password, Copy, Disconnect | 已连接：不含密码的地址、复制、断开 |
| 4 Enter a connection string (secondary) | 输入连接串（次要入口） |
| 5 Wrong user name or password | 用户名或密码不对 |
| 6 Runta could not create it | Runta 新建失败 |

Where: one Fenbase card under the account card on the Account page; no new tab.
位置：账户页账户卡下面一张 Fenbase 卡，不加新标签页。

Wiring (no new client in Swift or JS): the panel calls the daemon over the
existing control bridge: `fenbase.status`, `fenbase.connect {uri}` (saves a
context and makes it current, like `fen login`), `fenbase.logout`, and, once
Runta offers it, `fenbase.hosted.create`. The daemon owns the one connection
to the current context of the shared context file, so `fen login` /
`fen context use` and Desktop switch the menu bar too (`docs/fenbase-connection.md`). 接入：面板只调用守护进程的 `fenbase.*` 方法，不在 Swift/JS 里另写客户端。

Today Runta has no hosted Fenbase API (see [runta-hosting.md](runta-hosting.md)),
so `fenbase.status` returns `hosting: "unavailable"` and the panel shows screen
4 directly until it changes. 现在 Runta 没有托管接口，面板先直接显示屏幕 4。

Regenerate: `python3 -I build.py zh zh && python3 -I build.py en en && ./shoot.sh zh && ./shoot.sh en`
(needs google-chrome and Pillow).
