<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**어떤 에이전트든, 중단 없는 장기 실행.**

Codex, Claude Code, Antigravity 등 CLI 에이전트를 Mac과 연결된 상시 클라우드 컴퓨터에서 실행하세요. 노트북을 닫아도 에이전트는 계속 작업하고, iPhone으로 언제든 진행 상황을 확인할 수 있습니다.

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="최신 릴리스" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>macOS용 다운로드</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>셀프 호스팅 →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>웹사이트 →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <a href="README_JA.md" lang="ja">日本語</a> &nbsp;·&nbsp;
    <b>한국어</b> &nbsp;·&nbsp;
    <a href="README_ES.md" lang="es">Español</a> &nbsp;·&nbsp;
    <a href="README_FR.md" lang="fr">Français</a> &nbsp;·&nbsp;
    <a href="README_DE.md" lang="de">Deutsch</a> &nbsp;·&nbsp;
    <a href="README_PT.md" lang="pt">Português</a> &nbsp;·&nbsp;
    <a href="README_RU.md" lang="ru">Русский</a>
  </sub>
</p>

</div>

<p align="center">
  <img src="images/hero-loop.gif" alt="Mac에서 시작한 Codex, Claude Code, Antigravity 세션이 24/7 클라우드 컴퓨터로 이어져 Mac이 잠든 동안에도 계속 실행되고 iPhone에서 실시간으로 확인하는 모습" width="960" />
</p>

## 주요 기능

<table>
<tr>
<td width="46%" valign="middle">

### 쓰던 터미널 그대로

**tmux**, **cmux**, **Herdr**, **Rex** 등 평소 쓰던 터미널에서 그대로 에이전트를 실행하고, macOS 메뉴 막대에서 진행 중인 세션을 한눈에 살펴보세요.

[시작하기 →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="클라우드 Codex 세션이 실행 중인 터미널과 나란히 열린 Fennec 메뉴 막대 팝오버" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7 클라우드 실행

두뇌는 클라우드에, 손은 Mac에. 터미널을 닫거나 노트북을 잠재워도 오래 걸리는 작업이 멈추지 않습니다. Runta Cloud 또는 직접 운영하는 Linux 서버에서 실행할 수 있습니다.

[셀프 호스팅 가이드 →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Mac이 SSH로 Runta Cloud 또는 셀프 호스팅 Linux 서버에 연결되어 상시 에이전트 세션을 실행하는 아키텍처 다이어그램" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### `fen`으로 자유롭게 분리 및 재접속

`Ctrl+C`로 터미널을 분리해도 클라우드 세션은 종료되지 않습니다. 언제든 `fen`을 실행해 실행 중인 세션으로 바로 돌아갈 수 있습니다.

```sh
fen                    # 실행 중인 세션 선택
fen attach <name>      # 지정한 세션에 바로 재접속
fen stop <name>        # 세션 중지
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="터미널에서 fen을 실행해 실행 중인 클라우드 Codex 세션에 다시 접속하는 모습" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 거버넌스 및 샌드박스

Mac의 파일과 도구는 명확한 승인 경계 안에서 보호됩니다. 워크플로에 맞게 **Ask for approval**, **Approve for me**, **Full access** 중 선택하세요.

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Ask for approval, Approve for me, Full access를 선택할 수 있는 권한 모드 선택기" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone 컴패니언 앱

자리를 비워도 iPhone에서 실행 중인 모든 세션과 응답, 도구 실행 내역을 확인하고 바로 답장하거나 에이전트를 중지할 수 있습니다.

[iOS TestFlight 참여 →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="실시간 클라우드 Codex 세션을 표시하는 Fennec iOS 컴패니언 앱" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 선택형 모델 라우팅

기본적으로는 각 에이전트의 네이티브 계정을 그대로 사용합니다. API 키, 구독, 로컬 모델을 넘나들며 라우팅하려면 **Magpie**(`fen settings magpie on`)를 켜세요.

[Magpie 문서 →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="코딩 에이전트를 API 키, 구독, 로컬 모델에 연결하는 Magpie 라우팅 다이어그램" width="100%" />
</td>
</tr>
</table>

---

## 지원 에이전트

아래 에이전트는 클라우드 실행이 기본 내장되어 있으며, 네이티브 자격 증명을 격리된 클라우드 샌드박스로 동기화합니다:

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

<sub><a href="codex-desktop-cloud.md">Codex Desktop</a>의 클라우드 브리지도 지원합니다. 에이전트별 세부 내용은 <a href="agent-shims.md">agent shims</a>와 <a href="native-agent-credentials.md">자격 증명 동기화</a> 문서를 참고하세요.</sub>

---

<a id="install"></a>

## 설치

### macOS (Apple Silicon)

- **[Fennec 다운로드 (최신 안정판)](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- 메뉴 막대에서 Fennec을 열고 Runta로 로그인한 뒤(또는 아래 방법으로 직접 서버를 페어링), 에이전트를 **Cloud computer**로 전환하고 터미널에서 `codex`, `claude`, `agy` 등을 실행하세요.

### iOS 컴패니언

- **[TestFlight 참여](https://testflight.apple.com/join/D7rsJRPs)**를 통해 iPhone에서 클라우드 세션을 모니터링하고 제어할 수 있습니다.

### `fen` CLI (Linux &amp; macOS)

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

OS와 CPU에 맞는 최신 안정판 `fen`을 SHA256 검증 후 `~/.local/bin`에 설치합니다. sudo나 Go가 필요 없습니다. 직접 다운로드: `https://runfennec.com/download/fen/latest/<os>-<arch>`(`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`) 및 [`checksums`](https://runfennec.com/download/fen/latest/checksums). macOS 빌드는 Developer ID 서명 및 공증이 완료되어 있습니다.

### For Agent (Grok Bot, Muse, Dots 등 개인 에이전트)

개인 에이전트(Grok Bot, Muse, Dots)나 셸을 실행할 수 있는 에이전트에 아래 프롬프트를 보내면 `fen` 설치와 기기 로그인을 마칠 수 있습니다:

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

### 셀프 호스팅 (직접 서버 운영)

Docker와 SSH가 있는 Linux 서버(`amd64` 또는 `arm64`)라면 Runta 계정 없이도 클라우드 컴퓨터를 실행할 수 있습니다:

```sh
fen cloud byoc deploy you@your-server
```

수동 Docker 배포와 옵션은 [deploy/byoc/README.md](../deploy/byoc/README.md)를 참고하세요.

---

## 개발 및 피드백

- **기여하기:** 아키텍처, 빌드, 서명, 검증 절차는 [DEVELOP.md](../DEVELOP.md)를 참고하세요.
- **문서:** 설정, CLI, 런타임 가이드는 [docs/](README.md)에서 확인할 수 있습니다.
- **이슈:** [버그 제보 또는 피드백 남기기](https://github.com/runta-dev/fennec/issues). 서드파티 고지 사항은 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)에 있습니다.
