<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**任意编程代理，长程云端运行。**

在持久运行的云电脑上托管 Codex、Claude Code、Antigravity 等终端代理，并与你的 Mac 保持连接。合上笔记本，代理照常干活；用 iPhone 随时跟进。

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="最新正式版" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="由 Runta 提供支持" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>下载 macOS 正式版</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>自托管部署 →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>官方网站 →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <b>简体中文</b> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <a href="README_KO.md" lang="ko">한국어</a> &nbsp;·&nbsp;
    <a href="README_ES.md" lang="es">Español</a> &nbsp;·&nbsp;
    <a href="README_FR.md" lang="fr">Français</a> &nbsp;·&nbsp;
    <a href="README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="在 Mac 上启动 Codex、Claude Code 与 Antigravity 会话后交由云端 24/7 持续运行，Mac 休眠时代理继续工作，iPhone 实时跟进" width="960" />
</p>

## 核心特性

<table>
<tr>
<td width="46%" valign="middle">

### 沿用你熟悉的终端

继续在自己的终端里使用 **tmux**、**cmux**、**Herdr** 或 **Rex** 启动代理，在 macOS 菜单栏一眼查看所有活跃会话。

[快速上手 →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Fennec 菜单栏面板与终端中运行云端 Codex 会话的界面" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7 云端持久运行

大脑在云端，双手在 Mac。关掉终端或合上笔记本都不会中断长程任务——可运行在 Runta 云电脑，也可部署在自己的 Linux 服务器上。

[自托管指南 →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Mac 通过 SSH 连接 Runta 云端或自托管 Linux 服务器运行持久代理会话的架构图" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 用 `fen` 随时断开与重连

按 `Ctrl+C` 断开终端不会停止云端代理。随时运行 `fen` 选择并重新接入任意正在运行的会话。

```sh
fen                    # 选择活跃会话
fen attach <name>      # 直接重连指定会话
fen stop <name>        # 停止指定会话
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="在终端运行 fen 快速重连云端 Codex 会话" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 权限管理与沙箱

Mac 上的本地文件和工具受明确的审批边界保护。按需选择 **Ask for approval**、**Approve for me** 或 **Full access**。

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="权限模式选择器：Ask for approval、Approve for me 与 Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone 伴侣应用

离开电脑也能在 iPhone 上查看所有运行中的会话、追踪回复和命令执行，随时回复或停止代理。

[加入 iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="Fennec iOS 伴侣应用查看云端 Codex 实时会话" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 可选模型路由（Magpie）

默认直接使用各代理的原生账号；需要跨 API Key、订阅账号或本地模型路由时，开启 **Magpie**（`fen settings magpie on`）即可。

[Magpie 文档 →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Magpie 模型路由架构图：将编程代理连接到 API Key、订阅和本地模型" width="100%" />
</td>
</tr>
</table>

---

## 支持的代理

内置以下代理的云端执行支持，并将原生凭据同步到隔离的云端沙箱：

<p>
  <a href="https://github.com/openai/codex"><kbd><img src="../native/macos/UI/icons/codex-color.svg" alt="Codex" width="16" valign="middle" /> Codex</kbd></a> &nbsp;
  <a href="https://docs.anthropic.com/en/docs/claude-code"><kbd><img src="../native/macos/UI/icons/claudecode-color.svg" alt="Claude Code" width="16" valign="middle" /> Claude Code</kbd></a> &nbsp;
  <a href="https://antigravity.google/docs/getting-started?tab=cli"><kbd><img src="../native/macos/UI/icons/antigravity-color.svg" alt="Antigravity CLI" width="16" valign="middle" /> Antigravity CLI</kbd></a> &nbsp;
  <a href="https://pi.dev"><kbd><img src="../native/macos/UI/icons/pi.svg" alt="Pi" width="16" valign="middle" /> Pi</kbd></a> &nbsp;
  <a href="https://cursor.com/cli"><kbd><img src="../native/macos/UI/icons/cursor.svg" alt="Cursor CLI" width="16" valign="middle" /> Cursor CLI</kbd></a> &nbsp;
  <a href="https://x.ai/cli"><kbd><img src="../native/macos/UI/icons/xai.svg" alt="Grok Build" width="16" valign="middle" /> Grok Build</kbd></a> &nbsp;
  <a href="https://runfennec.com/#for-agent"><kbd><img src="../native/macos/UI/icons/grok-bot.svg" alt="Grok Bot" width="16" valign="middle" /> Grok Bot</kbd></a> &nbsp;
  <a href="https://opencode.ai"><kbd><img src="../native/macos/UI/icons/opencode.svg" alt="OpenCode" width="16" valign="middle" /> OpenCode</kbd></a> &nbsp;
  <a href="https://github.com/zai-org/ZCode"><kbd><img src="../native/macos/UI/icons/zcode-color.svg" alt="ZCode" width="16" valign="middle" /> ZCode</kbd></a> &nbsp;
  <a href="https://www.kimi.com/code"><kbd><img src="../native/macos/UI/icons/kimi-color.svg" alt="Kimi Code" width="16" valign="middle" /> Kimi Code</kbd></a> &nbsp;
  <a href="https://github.com/shiqimei/inkwell"><kbd><img src="../native/macos/UI/icons/inkwell.svg" alt="inkwell" width="16" valign="middle" /> inkwell</kbd></a>
</p>

<sub>同时支持将 <a href="codex-desktop-cloud.md">Codex Desktop</a> 桥接到云端运行。各代理细节见 <a href="agent-shims.md">agent shims</a> 与 <a href="native-agent-credentials.md">凭据同步说明</a>。</sub>

---

<a id="install"></a>

## 安装与使用

### macOS（Apple Silicon）

- **[下载 Fennec 最新正式版](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- 从菜单栏打开 Fennec，登录 Runta 账户（或下方配对自己的服务器），将代理切换为 **Cloud computer**，然后在终端像往常一样运行 `codex`、`claude`、`agy` 等命令即可。

### iOS 伴侣应用

- **[加入 TestFlight](https://testflight.apple.com/join/D7rsJRPs)**，在 iPhone 上随时查看和指挥云端会话。

### `fen` 命令行（Linux 与 macOS）

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

自动识别系统和架构，下载最新正式版 `fen`，校验 SHA256 后装到 `~/.local/bin`。不需要 sudo，也不需要 Go。直接下载地址：`https://runfennec.com/download/fen/latest/<os>-<arch>`（`linux-amd64`、`linux-arm64`、`darwin-amd64`、`darwin-arm64`），校验文件见 [`checksums`](https://runfennec.com/download/fen/latest/checksums)。macOS 版本经过 Developer ID 签名和 Apple 公证。

### For Agent（Grok Bot、Muse、Dots 等个人代理）

将以下提示词发给你的个人代理（Grok Bot、Muse、Dots）或任意具备 shell 能力的代理，安装 `fen` 并完成设备登录：

```text
Install and sign in to Fennec (`fen` CLI):
1. If `fen` is not in PATH, install it: `curl -fsSL https://runfennec.com/install.sh | sh && export PATH="$HOME/.local/bin:$PATH"` (Linux or macOS, amd64 or arm64; needs no Go or sudo).
2. Run `fen login` (it auto-starts the local daemon and outputs JSON with `verification_url` and `user_code`).
3. Send me the `verification_url` and `user_code` so I can approve sign-in in my browser. Never print tokens or credentials.
4. After I approve, run `fen status`, `fen projects`, and `fen threads <project-id>` to confirm access.
5. Create work: `fen session create --project <project-id> --title "Task title" --body - --json` (requirement on stdin; optionally `--agent codex`, and `--model <model>` with it). Keep the returned `number`.
6. Send instructions with `fen session steer --project <project-id> --number <number> --body - --json`. Read `fen session status --project <project-id> --number <number> --json` for state, questions and reports; use `output` for terminal output.
7. Answer with `fen session answer --project <project-id> --number <number> --question <question-id> --text - --json`; use `--picks '[[0]]'` for zero-based choices or `--allow` / `--deny` for authorized permission decisions.
8. Use `fen session stop|retry|done --project <project-id> --number <number> --json`. Poll status after stopping. Run `fen session --help` for details. Errors go to stderr: exit 2 invalid input, 3 sign-in required, 4 not found, 5 unavailable/timeout, 6 conflict, 1 other failure. Inspect status after a timeout before repeating a mutation.
```

### 自托管部署（自有服务器）

在任意装有 Docker 且可 SSH 连接的 Linux 服务器（`amd64` 或 `arm64`）上运行云电脑，无需 Runta 账户：

```sh
fen cloud byoc deploy you@your-server
```

手动部署与参数说明见 [deploy/byoc/README.md](../deploy/byoc/README.md)。

---

## 开发与反馈

- **参与开发：** 查看 [DEVELOP.md](../DEVELOP.md) 了解架构、构建、签名与检查流程。
- **更多文档：** 浏览 [docs/](README.md) 查看入门、CLI 与运行时文档。
- **问题反馈：** 欢迎 [提交 Issue](https://github.com/runta-dev/fennec/issues)。第三方资源许可见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。
