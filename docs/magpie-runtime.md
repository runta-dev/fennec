# Managed Magpie runtime

Fennec installs the Runta-maintained Magpie runtime only when Magpie integration
is enabled. Source lives in the private `runta-dev/magpie` repository; runtime
binaries and their notices are public dependency assets in `runta-dev/fennec`.
Cloud installation does not need a GitHub token or access to private source.

`internal/setup/toolchain.go` pins the runtime version, release URL and SHA-256
for Linux amd64 and arm64. Matching binaries are reused. New or mismatched
binaries are downloaded to a temporary directory and verified before an atomic
rename; a failed download or checksum leaves the installed binary untouched.

The setup script participates in preparation, installation, configuration and
gateway fingerprints. Changing the pin invalidates the old preparation cache.
After installation, `MagpieServiceScript` calls the managed gateway installer,
whose `Refresh` compares the systemd process's executable inode with the target
and restarts the owned service when necessary. It does not kill agent sessions
or alter credentials, models, reasoning effort or the saved Magpie toggle.

The runtime, `0.1.5916-runta.9`, is based on upstream commit
`003ea565e1e3097cc60c3c581a3c295c1b640778`, with Runta release source
`cc459455e`. It preserves the downstream fixes described below. Codex omits the backend's output
`metadata.turn_id` from replayed history. The downstream excludes this
top-level attribution when checking WebSocket continuation. Version `runta.3`
extends that comparison as described below; substantive content changes still
force full requests. Runta versions do not self-update
from the upstream release feed, which would otherwise overwrite the fix.

Version `runta.9` integrates upstream through the commit immediately after
`v0.1.5916`. It improves account/model discovery, routing, Claude continuation,
and plugin renewal locking. A print fallback stays alive across turns, but
after a gateway restart another failed interactive submission can start a new
print session and replay history. Antigravity migration is outside this rollout.

Installed WorkBuddy, Qoder, Factory and ZCode auth plugins require at least
0.2.63, 0.2.92, 0.1.66 and 0.1.77 respectively. The first three use the new
host's shared credential renewal lock. Do not install unused providers merely
to meet this list. Keep exact installed package versions and lockfiles with the
deployment record. Fennec synchronizes those installed plugin versions from
the Mac during preparation.

On Linux, first use migrates the complete Bun runtime from
`~/.cache/magpie/bun` to `~/.config/magpie/runtimes/bun` (respecting XDG
overrides). Preserve that configuration directory as persistent data. Bun's
minimum remains 1.4.2. macOS storage does not change.

The macOS dependency archive contains the complete arm64 Magpie app, signed
with the existing Fennec Local Development identity; it is not a notarized
upstream installer. Fennec Desktop and Menubar discover the installed Magpie
app rather than embedding a separate version. Their cloud setup and bootstrap
use the same Go runtime pin.

Before upgrading, retain the old executable/app, launch configuration, full Bun
runtime, plugin manifest and package lockfiles. Roll back by stopping the owned
gateway, restoring that executable/app and the old runtime location, and
restarting it. Keep the latest credentials: a refresh token in an old backup
may already have been consumed. New lock-aware plugins can fall back on the old
host, but lose its new renewal lock protection. Verify the listening gateway's
version, models and a continued conversation after either change.

Version `runta.2` also disables unused next-prompt suggestions in Magpie's hidden
Claude child. These requests resent full history even when the main Messages
request used thread continuation. User preferences are unchanged, and feature
fetching remains enabled. The pinned source is Magpie commit
`f33819cf9f45dba32dcf48b60ec79db309b1c3c5`.

Version `runta.3` also handles backend assistant messages whose top-level
`internal_chat_message_metadata_passthrough` is omitted by Codex 0.169.0 on
replay. Comparison ignores only its string `turn_id` and numeric `create_time`
and `content_token_count`. Unknown fields, unexpected types, other roles and
substantive history changes still require a full request; transmitted items
are unchanged.

Version `runta.5` lists the model catalog of an account signed in after the
gateway started. Fennec starts a new cloud computer's gateway before it copies
the Mac's sign-ins in; `magpie serve` fetched account lists only at start and
while one was missing, and the hourly relist leaves accounts without a list to
that fetch, so the Codex account was never listed and Codex was offered only
Claude models until the gateway restarted. The gateway now looks for such
accounts every minute. It also re-reads catalog, memory and session database
files written within two seconds of their last read, so a same-size rewrite is
not missed. The pinned source is Magpie commit
`9f7f7faa2d5b364951a8fdee2731550c910557aa`; `runta.4` was not released.

Version `runta.6` fixes cloud Claude sessions that returned 502 on every
request ("interactive mode didn't start … exited before it answered magpie's
initialize request"). Interactive mode resumes the conversation in a nested
Claude Code TUI, and the readiness check took the words "trust this folder" or
"Bypass Permissions mode" anywhere on screen for Claude Code's own dialog, so a
conversation whose last reply quoted them never became ready. A question now
counts only when one of its choice lines is drawn. Source: Magpie commit
`abab94c2e23d10feb45f8475140aec2855b1fb0b`.

Version `runta.7` does the same for the two remaining first-run screens, the
Claude in Chrome offer and the theme (text style) screen. On `runta.6`, a
resumed reply that quoted their words made the helper press keys at the prompt
until it gave up, so the session returned 502 on every request again (THI-215,
THI-217). The pinned source is Magpie commit
`331bebff03e722f4ea22c702b7ae1174f4eb64e4`.

Version `runta.8` fixes resumed sessions whose earlier reply quoted both a
dialog phrase and its choice inline (e.g. `"Bypass Permissions mode"` and
`` `❯ No, exit` `` in FEN-540 / FEN-612). `claudetui` now checks the ready
input prompt (`❯\u00a0`) first, anchors dialog choice regexes to line start on
the current terminal grid, requires the corresponding accept/trust choice text,
and waits `trustSettle` before failing or sending keys. It also preserves the
start of the `claude-tui:` error reason in `endedBefore()` instead of clipping
to the trailing status bar, and returns HTTP 400 (`tuiRefusal`) instead of
retriable HTTP 502 when interactive startup fails deterministically. The pinned
source is Magpie commit `3f2a4c670`.

To upgrade:

1. Validate and tag the private downstream on `main`. Build with its `Runta
   runtime` workflow or `fennec-terminal build-exec` from a clean checkout;
   verify the embedded source SHA and artifact checksums. Exclude validation
   fixtures from the release tree, since worker snapshots include untracked files.
2. Publish its Linux binaries, `LICENSE`, `THIRD_PARTY_NOTICES`, `SHA256SUMS`
   and `provenance.txt` in a Fennec dependency release named `magpie-v<version>`.
   Mark it non-latest so it does not replace the Fennec application update feed.
   Include the complete signed macOS app archive when upgrading the Mac too,
   retaining upstream entitlements and disclosing its signing/notarization status.
3. Update the version and both checksums in `internal/setup/toolchain.go`.
   Run `TestMagpieRuntimeInstall`, the setup/gateway/cli suites and UI/language
   checks. Build and install the development application according to the macOS
   development skill, or publish an application release when requested.
4. Verify the managed process actually runs the pinned binary, and inspect
   consecutive successful Codex requests for incremental upstream messages.
   Keep request sizes separate from compressed network bytes and distinguish
   first full requests from subsequent continuation requests.
