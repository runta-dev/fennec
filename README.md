<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="docs/images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/fennec-wordmark-dark.svg" /><img src="docs/images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**Any agent, long-horizon.**

Run Codex, Claude Code, Antigravity, and other CLI agents in a persistent cloud computer connected to your Mac. Close your laptop—your agents keep working, and your iPhone stays in the loop.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Latest release" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Download for macOS</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Self-hosted →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Website →</b></a>
</p>

<p align="center">
  <sub>
    <b>English</b> &nbsp;·&nbsp;
    <a href="docs/README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="docs/README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="docs/README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <a href="docs/README_KO.md" lang="ko">한국어</a> &nbsp;·&nbsp;
    <a href="docs/README_ES.md" lang="es">Español</a> &nbsp;·&nbsp;
    <a href="docs/README_FR.md" lang="fr">Français</a> &nbsp;·&nbsp;
    <a href="docs/README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <a href="docs/README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="docs/README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="docs/images/hero-loop.gif" alt="Codex, Claude Code, and Antigravity sessions launched on your laptop hand off to a 24/7 cloud computer and keep running while your Mac sleeps, with your iPhone following along" width="960" />
</p>

## Features

<table>
<tr>
<td width="46%" valign="middle">

### Keep Your Terminal

Launch agents the way you already do—in your own terminal with **tmux**, **cmux**, **Herdr**, or **Rex**—and monitor live sessions from the macOS menu bar.

[Get started →](#install)

</td>
<td width="54%">
  <img src="docs/images/feature-demo.png" alt="Fennec menu-bar popover alongside a terminal running a cloud Codex session" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7 Cloud Execution

Brain in the cloud, hands on your Mac. Close your terminal or sleep your laptop without stopping long-running work—on Runta Cloud or your own Linux server.

[Self-hosted guide →](deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="docs/images/feature-cloud.png" alt="Architecture diagram showing Your Laptop connected over SSH to Runta Cloud or a self-hosted Linux server running persistent agent sessions" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Detach &amp; Reattach with `fen`

Press `Ctrl+C` to detach your terminal without ending the cloud session. Run `fen` anytime to jump straight back into any live session.

```sh
fen                    # Pick a live session
fen attach <name>      # Reattach directly
fen stop <name>        # Stop a session
```

</td>
<td width="54%">
  <img src="docs/images/feature-reattach.png" alt="Running fen in the terminal to jump back into a live Codex cloud session" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Governance &amp; Sandbox

Your Mac's files and tools stay behind explicit approval boundaries. Pick **Ask for approval**, **Approve for me**, or **Full access** per workflow.

</td>
<td width="54%">
  <img src="docs/images/feature-permissions.png" alt="Permission mode selector showing Ask for approval, Approve for me, and Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone Companion

Check every running session, follow replies and tool runs, and reply or stop agents from your iPhone when you're away from your desk.

[Join iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="docs/images/feature-mobile.png" alt="Fennec iOS companion app showing a live Codex cloud session" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Optional Model Routing

Use your agents' native accounts by default, or enable **Magpie** (`fen settings magpie on`) to route across API keys, subscriptions, and local models.

[Magpie docs →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="docs/images/feature-magpie.png" alt="Magpie routing diagram connecting coding agents to API keys, subscriptions, and local models" width="100%" />
</td>
</tr>
</table>

---

## Supported Agents

Cloud execution is built in for the following agents, with native credential sync into an isolated cloud sandbox:

<p>
  <a href="https://github.com/openai/codex"><kbd><img src="native/macos/UI/icons/codex-color.svg" alt="Codex" width="16" valign="middle" /> Codex</kbd></a> &nbsp;
  <a href="https://docs.anthropic.com/en/docs/claude-code"><kbd><img src="native/macos/UI/icons/claudecode-color.svg" alt="Claude Code" width="16" valign="middle" /> Claude Code</kbd></a> &nbsp;
  <a href="https://antigravity.google/docs/getting-started?tab=cli"><kbd><img src="native/macos/UI/icons/antigravity-color.svg" alt="Antigravity CLI" width="16" valign="middle" /> Antigravity CLI</kbd></a> &nbsp;
  <a href="https://pi.dev"><kbd><img src="native/macos/UI/icons/pi.svg" alt="Pi" width="16" valign="middle" /> Pi</kbd></a> &nbsp;
  <a href="https://cursor.com/cli"><kbd><img src="native/macos/UI/icons/cursor.svg" alt="Cursor CLI" width="16" valign="middle" /> Cursor CLI</kbd></a> &nbsp;
  <a href="https://x.ai/cli"><kbd><img src="native/macos/UI/icons/xai.svg" alt="Grok Build" width="16" valign="middle" /> Grok Build</kbd></a> &nbsp;
  <a href="https://runfennec.com/#for-agent"><kbd><img src="native/macos/UI/icons/grok-bot.svg" alt="Grok Bot" width="16" valign="middle" /> Grok Bot</kbd></a> &nbsp;
  <a href="https://opencode.ai"><kbd><img src="native/macos/UI/icons/opencode.svg" alt="OpenCode" width="16" valign="middle" /> OpenCode</kbd></a> &nbsp;
  <a href="https://github.com/zai-org/ZCode"><kbd><img src="native/macos/UI/icons/zcode-color.svg" alt="ZCode" width="16" valign="middle" /> ZCode</kbd></a> &nbsp;
  <a href="https://www.kimi.com/code"><kbd><img src="native/macos/UI/icons/kimi-color.svg" alt="Kimi Code" width="16" valign="middle" /> Kimi Code</kbd></a> &nbsp;
  <a href="https://github.com/shiqimei/inkwell"><kbd><img src="native/macos/UI/icons/inkwell.svg" alt="inkwell" width="16" valign="middle" /> inkwell</kbd></a>
</p>

<sub>Also bridges <a href="docs/codex-desktop-cloud.md">Codex Desktop</a> to the cloud. See <a href="docs/agent-shims.md">agent shims</a> and <a href="docs/native-agent-credentials.md">credential sync</a> for per-agent details.</sub>

---

<a id="install"></a>

## Install

### macOS (Apple Silicon)

- **[Download Fennec (Latest Stable)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Open Fennec from your menu bar, sign in with Runta (or pair your own server below), switch an agent to **Cloud computer**, and launch it in your terminal (`codex`, `claude`, `agy`, etc.).

### iOS Companion

- **[Join TestFlight](https://testflight.apple.com/join/D7rsJRPs)** to monitor and steer your cloud sessions from your iPhone.

### `fen` CLI (Linux &amp; macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Installs the latest stable `fen` for your OS and CPU into `~/.local/bin` after checking its SHA256. No sudo, no Go. Direct downloads: `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) and [`checksums`](https://runfennec.com/download/fen/latest/checksums). macOS builds are Developer ID signed and notarized.

### For Agent (Grok Bot, Muse, Dots &amp; other personal agents)

Send this prompt to your personal agent (Grok Bot, Muse, Dots) or any shell-capable agent to install `fen` and complete device sign-in:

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

### Self-hosted (Bring Your Own Server)

Run the cloud computer on any Linux server (`amd64` or `arm64`) with Docker and SSH—no Runta account required:

```sh
fen cloud byoc deploy you@your-server
```

See [deploy/byoc/README.md](deploy/byoc/README.md) for manual Docker deployment and options.

---

## Developing &amp; Feedback

- **Contribute:** See [DEVELOP.md](DEVELOP.md) for architecture, builds, signing, and checks.
- **Docs:** Browse [docs/](docs/README.md) for setup, CLI, and runtime guides.
- **Issues:** [Report a bug or share feedback](https://github.com/runta-dev/fennec/issues). Third-party notices are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
