<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**Qualquer agente, em execução contínua.**

Execute Codex, Claude Code, Antigravity e outros agentes CLI em um computador na nuvem persistente conectado ao seu Mac. Feche o notebook: seus agentes continuam trabalhando e seu iPhone mantém você por dentro de tudo.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Versão mais recente" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Baixar para macOS</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Auto-hospedado →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Site oficial →</b></a>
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
    <a href="README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <b>Português</b> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Sessões do Codex, Claude Code e Antigravity iniciadas no seu Mac passam para um computador na nuvem 24/7 e continuam rodando enquanto o Mac hiberna, com acompanhamento no iPhone" width="960" />
</p>

## Recursos

<table>
<tr>
<td width="46%" valign="middle">

### Mantenha seu terminal

Inicie agentes do jeito que você já faz — no seu próprio terminal com **tmux**, **cmux**, **Herdr** ou **Rex** — e acompanhe sessões ativas pela barra de menus do macOS.

[Primeiros passos →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Popover da barra de menus do Fennec ao lado de um terminal executando uma sessão do Codex na nuvem" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Execução na nuvem 24/7

Cérebro na nuvem, mãos no seu Mac. Feche o terminal ou coloque o notebook em repouso sem interromper tarefas longas — na Runta Cloud ou no seu próprio servidor Linux.

[Guia de auto-hospedagem →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Diagrama de arquitetura mostrando seu Mac conectado via SSH à Runta Cloud ou a um servidor Linux auto-hospedado executando sessões persistentes de agentes" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Desconecte e reconecte com `fen`

Pressione `Ctrl+C` para desconectar o terminal sem encerrar a sessão na nuvem. Execute `fen` a qualquer momento para voltar direto a qualquer sessão ativa.

```sh
fen                    # Escolher uma sessão ativa
fen attach <name>      # Reconectar diretamente
fen stop <name>        # Parar uma sessão
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="Executando fen no terminal para voltar a uma sessão ativa do Codex na nuvem" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Governança e sandbox

Os arquivos e ferramentas do seu Mac ficam protegidos por limites explícitos de aprovação. Escolha **Ask for approval**, **Approve for me** ou **Full access** para cada fluxo de trabalho.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Seletor de modo de permissão exibindo Ask for approval, Approve for me e Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### App complementar para iPhone

Verifique cada sessão em andamento, acompanhe respostas e execuções de ferramentas, e responda ou pare agentes pelo iPhone quando estiver longe da mesa.

[Entrar no iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="App complementar Fennec para iOS exibindo uma sessão do Codex na nuvem ao vivo" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Roteamento opcional de modelos

Use as contas nativas dos seus agentes por padrão ou ative o **Magpie** (`fen settings magpie on`) para rotear entre chaves de API, assinaturas e modelos locais.

[Documentação do Magpie →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Diagrama de roteamento do Magpie conectando agentes de código a chaves de API, assinaturas e modelos locais" width="100%" />
</td>
</tr>
</table>

---

## Agentes compatíveis

A execução na nuvem já vem integrada para os agentes abaixo, com sincronização nativa de credenciais em um sandbox isolado na nuvem:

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

<sub>Também conecta o <a href="codex-desktop-cloud.md">Codex Desktop</a> à nuvem. Veja <a href="agent-shims.md">agent shims</a> e <a href="native-agent-credentials.md">sincronização de credenciais</a> para detalhes de cada agente.</sub>

---

<a id="install"></a>

## Instalação

### macOS (Apple Silicon)

- **[Baixar Fennec (versão estável mais recente)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Abra o Fennec na barra de menus, entre com sua conta Runta (ou pareie seu próprio servidor abaixo), alterne um agente para **Cloud computer** e execute-o no terminal (`codex`, `claude`, `agy`, etc.).

### App complementar iOS

- **[Entrar no TestFlight](https://testflight.apple.com/join/D7rsJRPs)** para acompanhar e orientar suas sessões na nuvem pelo iPhone.

### CLI `fen` (Linux e macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Instala a versão estável mais recente do `fen` para seu sistema operacional e arquitetura em `~/.local/bin` após verificar o SHA256. Sem sudo e sem Go. Downloads diretos: `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) e [`checksums`](https://runfennec.com/download/fen/latest/checksums). Os builds de macOS são assinados com Developer ID e notarizados.

### Para agentes (Grok Bot, Muse, Dots e outros agentes pessoais)

Envie este prompt ao seu agente pessoal (Grok Bot, Muse, Dots) ou a qualquer agente com acesso ao shell para instalar o `fen` e concluir o login do dispositivo:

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

### Auto-hospedado (Seu próprio servidor)

Execute o computador na nuvem em qualquer servidor Linux (`amd64` ou `arm64`) com Docker e SSH — sem precisar de conta Runta:

```sh
fen cloud byoc deploy you@your-server
```

Veja [deploy/byoc/README.md](../deploy/byoc/README.md) para deploy manual com Docker e opções.

---

## Desenvolvimento e feedback

- **Contribuir:** Consulte [DEVELOP.md](../DEVELOP.md) para arquitetura, builds, assinatura e verificações.
- **Documentação:** Explore [docs/](README.md) para guias de configuração, CLI e runtime.
- **Issues:** [Relate um bug ou envie feedback](https://github.com/runta-dev/fennec/issues). Os avisos de terceiros estão em [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
