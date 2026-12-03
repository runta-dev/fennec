<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**Cualquier agente, a largo plazo.**

Ejecuta Codex, Claude Code, Antigravity y otros agentes CLI en una computadora en la nube persistente conectada a tu Mac. Cierra tu portátil: tus agentes siguen trabajando y tu iPhone te mantiene al tanto.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Última versión" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Descargar para macOS</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Autoalojado →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Sitio web →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <a href="README_KO.md" lang="ko">한국어</a> &nbsp;·&nbsp;
    <b>Español</b> &nbsp;·&nbsp;
    <a href="README_FR.md" lang="fr">Français</a> &nbsp;·&nbsp;
    <a href="README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Sesiones de Codex, Claude Code y Antigravity iniciadas en tu portátil pasan a una computadora en la nube 24/7 y siguen ejecutándose mientras tu Mac duerme, con seguimiento en tu iPhone" width="960" />
</p>

## Características

<table>
<tr>
<td width="46%" valign="middle">

### Conserva tu terminal

Inicia agentes como ya lo haces —en tu propia terminal con **tmux**, **cmux**, **Herdr** o **Rex**— y supervisa las sesiones activas desde la barra de menús de macOS.

[Primeros pasos →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Menú desplegable de Fennec en la barra de menús junto a una terminal ejecutando una sesión de Codex en la nube" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Ejecución en la nube 24/7

El cerebro en la nube, las manos en tu Mac. Cierra la terminal o pon tu portátil en reposo sin detener tareas largas, ya sea en Runta Cloud o en tu propio servidor Linux.

[Guía de autoalojamiento →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Diagrama de arquitectura que muestra tu portátil conectado por SSH a Runta Cloud o a un servidor Linux autoalojado ejecutando sesiones persistentes de agentes" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Desconecta y vuelve a conectar con `fen`

Pulsa `Ctrl+C` para desconectar tu terminal sin finalizar la sesión en la nube. Ejecuta `fen` en cualquier momento para volver al instante a cualquier sesión activa.

```sh
fen                    # Elegir una sesión activa
fen attach <name>      # Reconectar directamente
fen stop <name>        # Detener una sesión
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="Ejecutando fen en la terminal para volver a entrar en una sesión activa de Codex en la nube" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Gobernanza y sandbox

Los archivos y herramientas de tu Mac permanecen tras límites de aprobación explícitos. Elige **Ask for approval**, **Approve for me** o **Full access** según cada flujo de trabajo.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Selector de modo de permisos que muestra Ask for approval, Approve for me y Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### App complementaria para iPhone

Revisa cada sesión en curso, sigue respuestas y ejecuciones de herramientas, y responde o detén agentes desde tu iPhone cuando estés lejos de tu escritorio.

[Unirse a iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="App complementaria Fennec para iOS mostrando una sesión de Codex en la nube en tiempo real" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Enrutamiento opcional de modelos

Usa por defecto las cuentas nativas de tus agentes, o activa **Magpie** (`fen settings magpie on`) para enrutar entre claves API, suscripciones y modelos locales.

[Documentación de Magpie →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Diagrama de enrutamiento de Magpie conectando agentes de programación con claves API, suscripciones y modelos locales" width="100%" />
</td>
</tr>
</table>

---

## Agentes compatibles

La ejecución en la nube está integrada para los siguientes agentes, con sincronización nativa de credenciales hacia un sandbox aislado en la nube:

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

<sub>También conecta <a href="codex-desktop-cloud.md">Codex Desktop</a> con la nube. Consulta <a href="agent-shims.md">agent shims</a> y <a href="native-agent-credentials.md">sincronización de credenciales</a> para ver los detalles de cada agente.</sub>

---

<a id="install"></a>

## Instalación

### macOS (Apple Silicon)

- **[Descargar Fennec (última versión estable)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Abre Fennec desde la barra de menús, inicia sesión con Runta (o vincula tu propio servidor abajo), cambia un agente a **Cloud computer** e inícialo en tu terminal (`codex`, `claude`, `agy`, etc.).

### App complementaria de iOS

- **[Únete a TestFlight](https://testflight.apple.com/join/D7rsJRPs)** para supervisar y dirigir tus sesiones en la nube desde tu iPhone.

### CLI `fen` (Linux y macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Instala la última versión estable de `fen` para tu sistema operativo y CPU en `~/.local/bin` tras verificar su SHA256. Sin sudo y sin Go. Descargas directas: `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) y [`checksums`](https://runfennec.com/download/fen/latest/checksums). Las compilaciones de macOS están firmadas con Developer ID y notarizadas.

### Para agentes (Grok Bot, Muse, Dots y otros agentes personales)

Envía este prompt a tu agente personal (Grok Bot, Muse, Dots) o a cualquier agente con acceso a shell para instalar `fen` y completar el inicio de sesión del dispositivo:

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

### Autoalojado (Tu propio servidor)

Ejecuta la computadora en la nube en cualquier servidor Linux (`amd64` o `arm64`) con Docker y SSH, sin necesidad de cuenta de Runta:

```sh
fen cloud byoc deploy you@your-server
```

Consulta [deploy/byoc/README.md](../deploy/byoc/README.md) para despliegue manual con Docker y opciones.

---

## Desarrollo y comentarios

- **Contribuir:** Consulta [DEVELOP.md](../DEVELOP.md) para arquitectura, compilación, firma y comprobaciones.
- **Documentación:** Explora [docs/](README.md) para guías de configuración, CLI y entorno de ejecución.
- **Incidencias:** [Reporta un error o comparte comentarios](https://github.com/runta-dev/fennec/issues). Los avisos de terceros están en [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
