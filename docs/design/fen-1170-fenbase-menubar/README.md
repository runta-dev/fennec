# FEN-1170: Menubar Fenbase connection (design)

Design only for the Menubar UI; it waits for approval before implementation.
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
