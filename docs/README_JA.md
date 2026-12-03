<div align="center">

<p align="center">
  <a href="https://runfennec.com/"><img src="images/fennec-logo.png" alt="Fennec" height="56" valign="middle" /></a>&nbsp;&nbsp;<a href="https://runfennec.com/"><picture><source media="(prefers-color-scheme: dark)" srcset="images/fennec-wordmark-dark.svg" /><img src="images/fennec-wordmark-light.svg" alt="Fennec" height="44" valign="middle" /></picture></a>
</p>

**あらゆるエージェントを、長時間のクラウド実行へ。**

Codex、Claude Code、Antigravity などの CLI エージェントを、Mac とつながる常時稼働クラウドコンピュータ上で実行。Mac を閉じてもエージェントは動き続け、iPhone からいつでも状況を確認できます。

<p align="center">
  <a href="https://github.com/runta-dev/fennec"><img src="https://img.shields.io/github/stars/runta-dev/fennec?style=flat&amp;label=%E2%98%85&amp;color=F38D25" alt="GitHub stars" /></a>
  <a href="https://github.com/runta-dev/fennec/releases/latest"><img src="https://img.shields.io/github/v/release/runta-dev/fennec?style=flat&amp;color=181818&amp;label=release" alt="最新リリース" /></a>
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon-181818?style=flat&amp;logo=apple&amp;logoColor=white" alt="macOS Apple Silicon" />
  <a href="https://testflight.apple.com/join/D7rsJRPs"><img src="https://img.shields.io/badge/iOS-TestFlight-0D96F6?style=flat&amp;logo=apple&amp;logoColor=white" alt="iOS TestFlight" /></a>
  <a href="https://runta.com/"><img src="https://img.shields.io/badge/Powered%20by-Runta-F38D25?style=flat" alt="Powered by Runta" /></a>
</p>

<p align="center">
  <a href="https://runfennec.com/download/fennec/latest"><b>macOS 版をダウンロード</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/self-hosted/"><b>セルフホスト →</b></a> &nbsp;·&nbsp;
  <a href="https://runfennec.com/"><b>公式サイト →</b></a>
</p>

<p align="center">
  <sub>
    <a href="../README.md" lang="en">English</a> &nbsp;·&nbsp;
    <a href="README_ZH.md" lang="zh-CN">简体中文</a> &nbsp;·&nbsp;
    <a href="README_ZH_TW.md" lang="zh-TW">繁體中文</a> &nbsp;·&nbsp;
    <b>日本語</b> &nbsp;·&nbsp;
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
  <img src="images/hero-loop.gif" alt="Mac で起動した Codex、Claude Code、Antigravity のセッションを 24/7 クラウドコンピュータへ引き継ぎ、Mac のスリープ中も作業を続けながら iPhone で確認する様子" width="960" />
</p>

## 主な機能

<table>
<tr>
<td width="46%" valign="middle">

### いつものターミナルをそのまま使う

**tmux**、**cmux**、**Herdr**、**Rex** など、使い慣れたターミナルからこれまで通りエージェントを起動し、macOS メニューバーで稼働中のセッションを一覧できます。

[はじめに →](#install)

</td>
<td width="54%">
  <img src="images/feature-demo.png" alt="Fennec のメニューバーポップオーバーとクラウド Codex セッションを実行中のターミナル" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### 24/7 クラウド実行

頭脳はクラウドに、手は Mac に。ターミナルを閉じたりノート PC をスリープさせたりしても、長時間の作業は止まりません。Runta Cloud でも、自前の Linux サーバーでも動かせます。

[セルフホストガイド →](../deploy/byoc/README.md)

</td>
<td width="54%">
  <img src="images/feature-cloud.png" alt="Mac から SSH 経由で Runta Cloud またはセルフホスト Linux サーバーに接続し、永続エージェントセッションを実行する構成図" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### `fen` でいつでもデタッチ＆再接続

`Ctrl+C` でターミナルを切り離しても、クラウド上のセッションは終了しません。いつでも `fen` を実行して、稼働中のセッションへすぐ戻れます。

```sh
fen                    # 稼働中のセッションを選択
fen attach <name>      # 指定したセッションへ直接再接続
fen stop <name>        # セッションを停止
```

</td>
<td width="54%">
  <img src="images/feature-reattach.png" alt="ターミナルで fen を実行し、稼働中のクラウド Codex セッションへ再接続する様子" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### ガバナンスとサンドボックス

Mac 上のファイルやツールは明確な承認境界で保護されます。ワークフローに合わせて **Ask for approval**、**Approve for me**、**Full access** から選択できます。

</td>
<td width="54%">
  <img src="images/feature-permissions.png" alt="Ask for approval、Approve for me、Full access を選べる権限モードセレクター" width="100%" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### iPhone コンパニオンアプリ

デスクを離れていても、実行中のセッションや応答・ツール実行の進捗を iPhone から確認し、そのまま返信や停止ができます。

[iOS TestFlight に参加 →](https://testflight.apple.com/join/D7rsJRPs)

</td>
<td width="54%" align="center">
  <img src="images/feature-mobile.png" alt="稼働中のクラウド Codex セッションを表示する Fennec iOS コンパニオンアプリ" width="260" />
</td>
</tr>
<tr>
<td width="46%" valign="middle">

### オプションのモデルルーティング

デフォルトでは各エージェントのネイティブアカウントをそのまま利用します。API キー、サブスクリプション、ローカルモデルを横断してルーティングしたい場合は、**Magpie**（`fen settings magpie on`）を有効にできます。

[Magpie ドキュメント →](https://usemagpie.ai)

</td>
<td width="54%">
  <img src="images/feature-magpie.png" alt="コーディングエージェントを API キー、サブスクリプション、ローカルモデルへ接続する Magpie のルーティング構成図" width="100%" />
</td>
</tr>
</table>

---

## 対応エージェント

以下のエージェントはクラウド実行に標準対応しており、ネイティブ認証情報を隔離されたクラウドサンドボックスへ同期します：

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

<sub><a href="codex-desktop-cloud.md">Codex Desktop</a> のクラウドブリッジにも対応しています。エージェントごとの詳細は <a href="agent-shims.md">agent shims</a> および <a href="native-agent-credentials.md">認証情報の同期</a> をご覧ください。</sub>

---

<a id="install"></a>

## インストール

### macOS（Apple Silicon）

- **[Fennec をダウンロード（最新安定版）](https://runfennec.com/download/fennec/latest)** · [GitHub Releases](https://github.com/runta-dev/fennec/releases/latest)
- メニューバーから Fennec を開き、Runta でサインイン（または下の方法で自前サーバーとペアリング）します。エージェントを **Cloud computer** に切り替え、ターミナルで `codex`、`claude`、`agy` などを実行してください。

### iOS コンパニオン

- **[TestFlight に参加](https://testflight.apple.com/join/D7rsJRPs)**して、iPhone からクラウドセッションを監視・操作できます。

### `fen` CLI（Linux &amp; macOS）

```sh
curl -fsSL https://runfennec.com/install.sh | sh
```

OS と CPU アーキテクチャに応じた最新安定版の `fen` を取得し、SHA256 を検証した上で `~/.local/bin` にインストールします。sudo も Go も不要です。直接ダウンロード：`https://runfennec.com/download/fen/latest/<os>-<arch>`（`linux-amd64`、`linux-arm64`、`darwin-amd64`、`darwin-arm64`）および [`checksums`](https://runfennec.com/download/fen/latest/checksums)。macOS ビルドは Developer ID 署名・公証済みです。

### For Agent（Grok Bot、Muse、Dots などのパーソナルエージェント）

お使いのパーソナルエージェント（Grok Bot、Muse、Dots）やシェルを実行できるエージェントに以下のプロンプトを渡すと、`fen` のインストールとデバイスサインインを行えます：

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

### セルフホスト（自前サーバー）

Docker と SSH が使える Linux サーバー（`amd64` または `arm64`）でクラウドコンピュータを動かせます。Runta アカウントは不要です：

```sh
fen cloud byoc deploy you@your-server
```

手動の Docker デプロイ手順やオプションは [deploy/byoc/README.md](../deploy/byoc/README.md) を参照してください。

---

## 開発とフィードバック

- **コントリビュート：** アーキテクチャ、ビルド、署名、各種チェックについては [DEVELOP.md](../DEVELOP.md) をご覧ください。
- **ドキュメント：** セットアップ、CLI、ランタイムのガイドは [docs/](README.md) にまとまっています。
- **Issue：** [バグ報告やフィードバックはこちら](https://github.com/runta-dev/fennec/issues)。サードパーティライセンス表記は [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) にあります。
