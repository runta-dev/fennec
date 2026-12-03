<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**Jeder Agent, dauerhaft im Einsatz.**

Führe Codex, Claude Code, Antigravity und andere CLI-Agents auf einem persistenten Cloud-Computer aus, der mit deinem Mac verbunden ist. Klapp dein MacBook zu – deine Agents arbeiten weiter, und dein iPhone hält dich auf dem Laufenden.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Aktuelles Release" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Für macOS herunterladen</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Self-Hosted →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Website →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <a href="README_KO.md" lang="ko">한국어</a> &nbsp;·&nbsp;
    <a href="README_ES.md" lang="es">Español</a> &nbsp;·&nbsp;
    <a href="README_FR.md" lang="fr">Français</a> &nbsp;·&nbsp;
    <b>Deutsch</b> &nbsp;·&nbsp;
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Auf dem Mac gestartete Codex-, Claude-Code- und Antigravity-Sessions laufen auf einem 24/7-Cloud-Computer weiter, während der Mac schläft und das iPhone den Fortschritt verfolgt" width="960" />
</p>

## Funktionen

<table>
<tr>
<td width="46%" valign="middle">

### Behalte dein gewohntes Terminal

Starte Agents genau wie bisher – in deinem eigenen Terminal mit **tmux**, **cmux**, **Herdr** oder **Rex** – und behalte laufende Sessions über die macOS-Menüleiste im Blick.

[Erste Schritte →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Fennec-Menüleisten-Popover neben einem Terminal mit laufender Cloud-Codex-Session" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7-Cloud-Ausführung

Kopf in der Cloud, Hände auf deinem Mac. Schließe das Terminal oder versetze deinen Laptop in den Ruhezustand, ohne langlaufende Aufgaben zu unterbrechen – auf Runta Cloud oder deinem eigenen Linux-Server.

[Self-Hosted-Anleitung →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Architekturdiagramm mit Verbindung per SSH vom Mac zu Runta Cloud oder einem selbst gehosteten Linux-Server mit persistenten Agent-Sessions" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Trennen &amp; Wiederverbinden mit `fen`

Mit `Ctrl+C` trennst du dein Terminal, ohne die Cloud-Session zu beenden. Führe jederzeit `fen` aus, um sofort wieder in eine laufende Session einzusteigen.

```sh
fen                    # Laufende Session auswählen
fen attach <name>      # Direkt wiederverbinden
fen stop <name>        # Session beenden
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="Ausführung von fen im Terminal zum direkten Wiederverbinden mit einer laufenden Cloud-Codex-Session" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Governance &amp; Sandbox

Dateien und Tools auf deinem Mac bleiben hinter klaren Freigabegrenzen geschützt. Wähle je nach Workflow **Ask for approval**, **Approve for me** oder **Full access**.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Auswahl für Berechtigungsmodi mit Ask for approval, Approve for me und Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone-Companion-App

Prüfe alle laufenden Sessions, verfolge Antworten und Tool-Aufrufe und antworte oder stoppe Agents unterwegs direkt vom iPhone.

[iOS TestFlight beitreten →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="Fennec iOS-Companion-App mit einer laufenden Cloud-Codex-Session" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Optionales Modell-Routing

Nutze standardmäßig die nativen Konten deiner Agents oder aktiviere **Magpie** (`fen settings magpie on`), um über API-Keys, Abonnements und lokale Modelle hinweg zu routen.

[Magpie-Dokumentation →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Magpie-Routing-Diagramm zwischen Coding-Agents und API-Keys, Abonnements sowie lokalen Modellen" width="100%" />
</td>
</tr>
</table>

---

## Unterstützte Agents

Die Cloud-Ausführung ist für folgende Agents direkt integriert – inklusive nativer Synchronisierung der Zugangsdaten in eine isolierte Cloud-Sandbox:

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

<sub>Bindet außerdem <a href="codex-desktop-cloud.md">Codex Desktop</a> an die Cloud an. Details zu einzelnen Agents findest du unter <a href="agent-shims.md">Agent-Shims</a> und <a href="native-agent-credentials.md">Zugangsdaten-Synchronisierung</a>.</sub>

---

<a id="install"></a>

## Installation

### macOS (Apple Silicon)

- **[Fennec herunterladen (aktuelle stabile Version)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Öffne Fennec über die Menüleiste, melde dich bei Runta an (oder kopple unten deinen eigenen Server), stelle einen Agent auf **Cloud computer** um und starte ihn im Terminal (`codex`, `claude`, `agy` usw.).

### iOS Companion

- **[TestFlight beitreten](https://testflight.apple.com/join/D7rsJRPs)**, um deine Cloud-Sessions vom iPhone aus zu überwachen und zu steuern.

### `fen` CLI (Linux &amp; macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Installiert die neueste stabile Version von `fen` für dein Betriebssystem und deine CPU-Architektur nach SHA256-Prüfung in `~/.local/bin`. Kein sudo, kein Go erforderlich. Direkte Downloads: `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) und [`checksums`](https://runfennec.com/download/fen/latest/checksums). macOS-Builds sind mit Developer ID signiert und notarisiert.

### Für Agents (Grok Bot, Muse, Dots &amp; andere persönliche Agents)

Sende diesen Prompt an deinen persönlichen Agent (Grok Bot, Muse, Dots) oder jeden shellfähigen Agent, um `fen` zu installieren und die Geräteanmeldung abzuschließen:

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

### Self-Hosted (Eigener Server)

Betreibe den Cloud-Computer auf jedem Linux-Server (`amd64` oder `arm64`) mit Docker und SSH – ganz ohne Runta-Konto:

```sh
fen cloud byoc deploy you@your-server
```

Siehe [deploy/byoc/README.md](../deploy/byoc/README.md) für manuelles Docker-Deployment und Optionen.

---

## Entwicklung &amp; Feedback

- **Mitwirken:** Siehe [DEVELOP.md](../DEVELOP.md) für Architektur, Builds, Signierung und Prüfungen.
- **Dokumentation:** In [docs/](README.md) findest du Anleitungen zu Einrichtung, CLI und Runtime.
- **Issues:** [Fehler melden oder Feedback geben](https://github.com/runta-dev/fennec/issues). Hinweise zu Drittanbietersoftware stehen in [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
