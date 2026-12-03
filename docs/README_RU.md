<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**Любой агент — для долгих задач.**

Запускайте Codex, Claude Code, Antigravity и другие CLI-агенты на постоянном облачном компьютере, подключённом к вашему Mac. Закройте ноутбук — агенты продолжат работу, а iPhone будет держать вас в курсе.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="Последний релиз" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>Скачать для macOS</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>Свой сервер →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>Сайт →</b></a>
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
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <b>Русский</b>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Сессии Codex, Claude Code и Antigravity, запущенные на Mac, переходят на облачный компьютер 24/7 и продолжают выполняться во время сна Mac, пока вы следите за ними с iPhone" width="960" />
</p>

## Возможности

<table>
<tr>
<td width="46%" valign="middle">

### Привычный терминал остаётся с вами

Запускайте агентов так, как привыкли — в своём терминале с **tmux**, **cmux**, **Herdr** или **Rex** — и следите за активными сессиями из строки меню macOS.

[Быстрый старт →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Окно Fennec в строке меню рядом с терминалом, в котором работает облачная сессия Codex" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Облачное выполнение 24/7

Мозг в облаке, руки на вашем Mac. Закрывайте терминал или отправляйте ноутбук в сон, не прерывая долгую работу — в Runta Cloud или на собственном Linux-сервере.

[Руководство по self-hosted →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Схема архитектуры: ваш Mac подключён по SSH к Runta Cloud или собственному Linux-серверу с постоянными сессиями агентов" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Отключение и переподключение через `fen`

Нажмите `Ctrl+C`, чтобы отключить терминал, не останавливая облачную сессию. Выполните `fen` в любой момент, чтобы сразу вернуться в нужную активную сессию.

```sh
fen                    # Выбрать активную сессию
fen attach <name>      # Подключиться напрямую
fen stop <name>        # Остановить сессию
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="Запуск fen в терминале для быстрого возврата в активную облачную сессию Codex" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Контроль доступа и песочница

Файлы и инструменты на вашем Mac защищены явными границами подтверждения. Выбирайте **Ask for approval**, **Approve for me** или **Full access** под каждый сценарий.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Переключатель режимов разрешений: Ask for approval, Approve for me и Full access" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Приложение для iPhone

Проверяйте все запущенные сессии, следите за ответами и вызовами инструментов, а также отвечайте агентам или останавливайте их с iPhone, когда вы не за рабочим столом.

[Присоединиться к iOS TestFlight →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="Приложение-компаньон Fennec для iOS с активной облачной сессией Codex" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### Опциональная маршрутизация моделей

По умолчанию используйте родные аккаунты агентов или включите **Magpie** (`fen settings magpie on`) для маршрутизации между API-ключами, подписками и локальными моделями.

[Документация Magpie →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="Схема маршрутизации Magpie, соединяющая агентов с API-ключами, подписками и локальными моделями" width="100%" />
</td>
</tr>
</table>

---

## Поддерживаемые агенты

Облачное выполнение встроено для следующих агентов с нативной синхронизацией учётных данных в изолированную облачную песочницу:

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

<sub>Также подключает <a href="codex-desktop-cloud.md">Codex Desktop</a> к облаку. Подробности по каждому агенту см. в разделах <a href="agent-shims.md">agent shims</a> и <a href="native-agent-credentials.md">синхронизация учётных данных</a>.</sub>

---

<a id="install"></a>

## Установка

### macOS (Apple Silicon)

- **[Скачать Fennec (последняя стабильная версия)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- Откройте Fennec в строке меню, войдите через Runta (или подключите свой сервер ниже), переключите агента на **Cloud computer** и запустите его в терминале (`codex`, `claude`, `agy` и т. д.).

### Приложение для iOS

- **[Присоединиться к TestFlight](https://testflight.apple.com/join/D7rsJRPs)**, чтобы отслеживать и направлять облачные сессии с iPhone.

### CLI `fen` (Linux и macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

Устанавливает последнюю стабильную версию `fen` для вашей ОС и архитектуры в `~/.local/bin` с проверкой SHA256. Без sudo и без Go. Прямые ссылки: `https://runfennec.com/download/fen/latest/<os>-<arch>` (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) и [`checksums`](https://runfennec.com/download/fen/latest/checksums). Сборки для macOS подписаны Developer ID и нотаризованы.

### Для агентов (Grok Bot, Muse, Dots и другие персональные агенты)

Отправьте этот промпт вашему персональному агенту (Grok Bot, Muse, Dots) или любому агенту с доступом к shell, чтобы установить `fen` и выполнить вход устройства:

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

### Self-hosted (Собственный сервер)

Запустите облачный компьютер на любом Linux-сервере (`amd64` или `arm64`) с Docker и SSH — аккаунт Runta не требуется:

```sh
fen cloud byoc deploy you@your-server
```

Ручное развёртывание через Docker и параметры описаны в [deploy/byoc/README.md](../deploy/byoc/README.md).

---

## Разработка и обратная связь

- **Участие в разработке:** См. [DEVELOP.md](../DEVELOP.md) — архитектура, сборка, подпись и проверки.
- **Документация:** Руководства по настройке, CLI и среде выполнения собраны в [docs/](README.md).
- **Issues:** [Сообщить об ошибке или оставить отзыв](https://github.com/runta-dev/fennec/issues). Уведомления о стороннем ПО находятся в [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).
