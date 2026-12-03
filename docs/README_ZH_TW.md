<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**任何 Agent，長程雲端運行。**

在持續運行的雲端電腦上執行 Codex、Claude Code、Antigravity 等 CLI Agent，並與你的 Mac 保持連線。闔上筆電，Agent 照常工作，透過 iPhone 隨時掌握進度。

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="最新正式版" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="由 Runta 提供支援" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>下載 macOS 版</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>自架部署 →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>官方網站 →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <b>繁體中文</b> &nbsp;·&nbsp;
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
  <img src="images/hero-loop.gif" alt="在 Mac 上啟動 Codex、Claude Code 與 Antigravity 工作階段後交由雲端 24/7 持續執行，Mac 休眠時 Agent 繼續運作，iPhone 即時跟進" width="960" />
</p>

## 核心功能

<table>
<tr>
<td width="46%" valign="middle">

### 沿用你熟悉的終端機

照常在自己的終端機裡搭配 **tmux**、**cmux**、**Herdr** 或 **Rex** 啟動 Agent，從 macOS 選單列一眼掌握所有進行中的工作階段。

[快速上手 →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Fennec 選單列視窗與終端機中執行雲端 Codex 工作階段的畫面" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7 雲端持續執行

大腦在雲端，雙手在 Mac。關閉終端機或讓筆電休眠，也不會中斷長程任務——可運行於 Runta Cloud，或部署在自己的 Linux 伺服器上。

[自架部署指南 →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Mac 透過 SSH 連線至 Runta Cloud 或自架 Linux 伺服器執行持久 Agent 工作階段的架構圖" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 使用 `fen` 隨時斷開與重連

按下 `Ctrl+C` 即可斷開終端機連線，不會結束雲端工作階段。隨時執行 `fen` 就能立即回到任何進行中的工作階段。

```sh
fen                    # 選擇進行中的工作階段
fen attach <name>      # 直接重新連線指定工作階段
fen stop <name>        # 停止指定工作階段
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="在終端機執行 fen 立即重連雲端 Codex 工作階段" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 權限治理與沙箱

Mac 上的本機檔案與工具均受明確的核准邊界保護。可依工作流程選擇 **Ask for approval**、**Approve for me** 或 **Full access**。

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="權限模式選擇器：Ask for approval、Approve for me 與 Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone 伴侶 App

離開電腦也能在 iPhone 上檢視所有執行中的工作階段、追蹤回覆與工具執行狀態，隨時回覆或停止 Agent。

[加入 iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="Fennec iOS 伴侶 App 檢視雲端 Codex 即時工作階段" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 選用模型路由

預設直接使用各 Agent 的原生帳號；需要跨 API Key、訂閱方案或本機模型路由時，啟用 **Magpie**（`fen settings magpie on`）即可。

[Magpie 文件 →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Magpie 模型路由架構圖：將程式開發 Agent 連接至 API Key、訂閱與本機模型" width="100%" />
</td>
</tr>
</table>

---

## 支援的 Agent

內建以下 Agent 的雲端執行支援，並將原生憑證同步至隔離的雲端沙箱：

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

<sub>同時支援將 <a href="codex-desktop-cloud.md">Codex Desktop</a> 橋接至雲端。各 Agent 細節請見 <a href="agent-shims.md">agent shims</a> 與 <a href="native-agent-credentials.md">憑證同步說明</a>。</sub>

---

<a id="install"></a>

## 安裝方式

### macOS（Apple Silicon）

- **[下載 Fennec（最新穩定版）](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- 從選單列開啟 Fennec，登入 Runta 帳號（或透過下方方式配對自己的伺服器），將 Agent 切換為 **Cloud computer**，再於終端機照常執行 `codex`、`claude`、`agy` 等指令即可。

### iOS 伴侶 App

- **[加入 TestFlight](https://testflight.apple.com/join/D7rsJRPs)**，在 iPhone 上隨時監控並引導你的雲端工作階段。

### `fen` CLI（Linux 與 macOS）

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

自動偵測作業系統與架構，下載最新穩定版 `fen` 並驗證 SHA256 後安裝至 `~/.local/bin`。不需要 sudo，也不需要 Go。直接下載位址：`https://runfennec.com/download/fen/latest/<os>-<arch>`（`linux-amd64`、`linux-arm64`、`darwin-amd64`、`darwin-arm64`）與 [`checksums`](https://runfennec.com/download/fen/latest/checksums)。macOS 版本皆經 Developer ID 簽章與公證。

### For Agent（Grok Bot、Muse、Dots 等個人 Agent）

將這段提示詞傳送給你的個人 Agent（Grok Bot、Muse、Dots）或任何具備 shell 能力的 Agent，即可安裝 `fen` 並完成裝置登入：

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

### 自架部署（自有伺服器）

在任何安裝 Docker 且可透過 SSH 連線的 Linux 伺服器（`amd64` 或 `arm64`）上運行雲端電腦，無需 Runta 帳號：

```sh
fen cloud byoc deploy you@your-server
```

手動 Docker 部署與設定選項請見 [deploy/byoc/README.md](../deploy/byoc/README.md)。

---

## 開發與回饋

- **參與貢獻：** 請參閱 [DEVELOP.md](../DEVELOP.md) 了解架構、建置、簽章與檢查流程。
- **文件：** 瀏覽 [docs/](README.md) 查看設定、CLI 與執行期指南。
- **問題回報：** 歡迎 [回報問題或提供回饋](https://github.com/runta-dev/fennec/issues)。第三方授權聲明請見 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。
