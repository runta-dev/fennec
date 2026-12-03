<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**N'importe quel agent, sur le long terme.**

Exécutez Codex, Claude Code, Antigravity et d'autres agents CLI sur un ordinateur cloud persistant connecté à votre Mac. Fermez votre ordinateur portable : vos agents continuent de travailler et votre iPhone vous tient informé.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Dernière version" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Télécharger pour macOS</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Auto-hébergé →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Site web →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <a href="README_KO.md" lang="ko">한국어</a> &nbsp;·&nbsp;
    <a href="README_ES.md" lang="es">Español</a> &nbsp;·&nbsp;
    <b>Français</b> &nbsp;·&nbsp;
    <a href="README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Des sessions Codex, Claude Code et Antigravity lancées sur votre Mac basculent vers un ordinateur cloud 24/7 et poursuivent leur exécution pendant la veille, avec suivi sur votre iPhone" width="960" />
</p>

## Fonctionnalités

<table>
<tr>
<td width="46%" valign="middle">

### Gardez votre terminal

Lancez vos agents comme d'habitude — dans votre propre terminal avec **tmux**, **cmux**, **Herdr** ou **Rex** — et suivez les sessions actives depuis la barre des menus macOS.

[Bien démarrer →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Menu déroulant Fennec dans la barre des menus à côté d'un terminal exécutant une session Codex dans le cloud" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Exécution cloud 24/7

Le cerveau dans le cloud, les mains sur votre Mac. Fermez votre terminal ou mettez votre Mac en veille sans interrompre les tâches longues — sur Runta Cloud ou votre propre serveur Linux.

[Guide d'auto-hébergement →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Schéma d'architecture montrant votre Mac connecté en SSH à Runta Cloud ou à un serveur Linux auto-hébergé exécutant des sessions d'agents persistantes" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Détacher et rattacher avec `fen`

Appuyez sur `Ctrl+C` pour détacher votre terminal sans arrêter la session cloud. Lancez `fen` à tout moment pour revenir immédiatement dans n'importe quelle session active.

```sh
fen                    # Choisir une session active
fen attach <name>      # Se rattacher directement
fen stop <name>        # Arrêter une session
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="Exécution de fen dans le terminal pour rejoindre une session Codex cloud active" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Gouvernance et sandbox

Les fichiers et outils de votre Mac restent protégés par des règles d'approbation explicites. Choisissez **Ask for approval**, **Approve for me** ou **Full access** selon votre workflow.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Sélecteur de mode d'autorisation affichant Ask for approval, Approve for me et Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Application compagnon iPhone

Consultez chaque session en cours, suivez les réponses et les appels d'outils, puis répondez ou arrêtez vos agents depuis votre iPhone lorsque vous êtes loin de votre bureau.

[Rejoindre iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="Application compagnon Fennec iOS affichant une session Codex cloud en direct" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Routage de modèles optionnel

Utilisez par défaut les comptes natifs de vos agents, ou activez **Magpie** (`fen settings magpie on`) pour router entre clés API, abonnements et modèles locaux.

[Documentation Magpie →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Schéma de routage Magpie reliant des agents de code aux clés API, abonnements et modèles locaux" width="100%" />
</td>
</tr>
</table>

---

## Agents pris en charge

L'exécution dans le cloud est intégrée pour les agents suivants, avec synchronisation native des identifiants dans un sandbox cloud isolé :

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

<sub>Relie également <a href="codex-desktop-cloud.md">Codex Desktop</a> au cloud. Voir <a href="agent-shims.md">agent shims</a> et <a href="native-agent-credentials.md">synchronisation des identifiants</a> pour les détails par agent.</sub>

---

<a id="install"></a>

## Installation

### macOS (Apple Silicon)

- **[Télécharger Fennec (dernière version stable)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Ouvrez Fennec depuis la barre des menus, connectez-vous avec Runta (ou associez votre propre serveur ci-dessous), passez un agent en mode **Cloud computer**, puis lancez-le dans votre terminal (`codex`, `claude`, `agy`, etc.).

### Application compagnon iOS

- **[Rejoindre TestFlight](https://testflight.apple.com/join/D7rsJRPs)** pour superviser et piloter vos sessions cloud depuis votre iPhone.

### CLI `fen` (Linux et macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Installe la dernière version stable de `fen` pour votre OS et votre processeur dans `~/.local/bin` après vérification du SHA256. Sans sudo ni Go. Téléchargements directs : `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) et [`checksums`](https://runfennec.com/download/fen/latest/checksums). Les binaires macOS sont signés Developer ID et notariés.

### Pour les agents (Grok Bot, Muse, Dots et autres agents personnels)

Envoyez ce prompt à votre agent personnel (Grok Bot, Muse, Dots) ou à tout agent disposant d'un shell pour installer `fen` et effectuer la connexion par appareil :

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

### Auto-hébergé (Votre propre serveur)

Exécutez l'ordinateur cloud sur n'importe quel serveur Linux (`amd64` ou `arm64`) équipé de Docker et SSH — aucun compte Runta requis :

```sh
fen cloud byoc deploy you@your-server
```

Voir [deploy/byoc/README.md](../deploy/byoc/README.md) pour le déploiement Docker manuel et les options.

---

## Développement et retours

- **Contribuer :** Consultez [DEVELOP.md](../DEVELOP.md) pour l'architecture, la compilation, la signature et les vérifications.
- **Documentation :** Parcourez [docs/](README.md) pour les guides de configuration, CLI et runtime.
- **Issues :** [Signaler un bug ou partager un retour](https://github.com/runta-dev/fennec/issues). Les mentions tierces figurent dans [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
