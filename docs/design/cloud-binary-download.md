# Version-pinned cloud binary downloads (FEN-792)

## Transfer inventory

Audited `internal/cli/prepare_runtime.go`, `preparation_inputs.go`, and
`internal/setup` at base commit `fc421658`. Sizes below distinguish measured
release artifacts from per-user data, whose sizes cannot be fixed in advance.
The reference payload is the official v0.5.35 macOS archive used in FEN-702.
Only the guest's architecture is sent; the client contains both architectures.

| Mac-to-cloud material | Size | Purpose and handling |
| --- | --- | --- |
| `fennec-terminal-linux-amd64` | 24,277,257 bytes raw; 11,883,220 bytes with the existing Go BestSpeed upload; 10,172,368 bytes with release gzip | Resident terminal, RPC, configuration, file operations, and cloud CLI. This is the only bundled Linux executable uploaded by preparation. An available matching old binary can instead receive a zstd delta, whose size depends on the two builds. |
| `fennec-terminal-linux-arm64` | 22,216,969 bytes raw | Same service for ARM64 guests; never sent to an amd64 guest. |
| `~/.config/fennec/agents.json` | Variable JSON inventory of selected agents and versions | Desired agent manifest; generated on the Mac and sent in a short shell command. No agent executable is embedded. |
| `~/.gitconfig` name/email entries | At most 256 + 320 bytes of field values, plus shell syntax | Populate missing global Git identity only. The entire Mac Git config is not copied. |
| `providers.json`, `logins.json`, `plugin-auth.json`, `migrations.json`, `plugin-providers.json` | Each absent file sends zero; each input is limited to 4 MiB; base64 adds approximately one third before JSON/frame compression | Selected Magpie identity/provider data from `~/.config/magpie`; actual totals depend on accounts and plugins. Remain on authenticated SSH/resident stdin. |
| Native agent files listed below | Each absent/disabled source sends zero; file inputs limited to 4 MiB, then sanitized and base64 encoded | Opt-in credential/model synchronization. Never uploaded to public storage. |
| Plugin specs, selected routes/models/reasoning, agent inventory, cloud-sync preferences | Variable JSON metadata | Sent as RPC/stdin with accounts or route reconciliation; packages themselves install on the guest. |
| Preparation/check/launch scripts and checkpoint markers | Small generated text; varies with selected agents, identity and fingerprints | Sent as SSH commands/stdin; capacity checks, service startup, installation scripts and prepared markers. Not separate executable uploads. |

Native file allowlist, relative to the cloud native-agent root:

- `zcode/.zcode/v2/credentials.json`, `zcode/.zcode/v2/provider_config.json`
- `cursor/auth.json`, `cursor/cli-config.json`
- `grok/auth.json`, `grok/config.toml`
- `agy/antigravity-oauth-token`
- `codex/auth.json`, `codex/config.toml`
- `claude/.credentials.json`, `claude/settings.json`, `claude/.claude.json`
- `pi/auth.json`, `pi/settings.json`, `pi/models.json`
- `opencode/data/opencode/auth.json`, `opencode/config/opencode/opencode.json`
- `kimi/config.toml`, `kimi/credentials/kimi-code.json`, `kimi/region`
- `env.json` containing only explicitly allowed agent environment variables

There is no fixed total for personal data. The existing
`cmd/profile-config-payload` measures sizes without printing credential contents
on an authorized signed-in client. The reported binary sizes do not imply that
every user's preparation has the same credential payload.

Contrary to the original issue description, **herdr-core is already downloaded
by the guest**, from `releases.herdr.dev/core/0.1.18/`, with architecture-specific
SHA-256 verification. Mac upload size for that binary is zero. Node, fd, Magpie,
vendor CLIs and npm agent packages likewise download/install on the guest;
their Mac upload size is zero. Board replication, project-file synchronization
and later worker-build synchronization are separate from this preparation path.

## Download and trust contract

The client requests
`https://runfennec.com/download/fennec/v<VERSION>/fennec-terminal-linux-<ARCH>.gz`.
The R2 key is `fennec/v<VERSION>/fennec-terminal-linux-<ARCH>.gz`, sharing the
FEN-790 product/version namespace and existing download worker route. It never
resolves `latest` or calls GitHub during terminal installation.

The installed Mac app's `Info.plist` supplies the exact build version; standalone
executables use `updater.BuildVersion`. The Mac daemon is not stamped with the
release version by the existing packager, so reading its link-time value alone
would incorrectly classify release builds as development builds. Only stable versions
and the existing nightly format are eligible. Development, dirty and git-describe
versions directly retain the existing upload path. Even a local build stamped
with a real release number cannot activate different R2 bytes: the expected
SHA-256 is computed from the binary bundled with that exact client.

The downloaded gzip is staged beside the destination, decompressed, checked
against that trusted raw-binary hash, and only then atomically renamed. The
stable link changes only after successful verification. Update prewarming
passes the incoming verified bundle's version explicitly, since it can differ
from the still-running client, and installs without activation. Unversioned
prewarming retains the existing upload instead of guessing a release.
Both temporary files are removed on failure. A matching
installed hash returns before any network download.

The download permits HTTPS only, has a 5-second connect timeout, a 30-second
total timeout, and abandons sustained transfers below 1 KiB/s after 5 seconds.
Missing releases, HTTP failures, unavailable curl/gzip, corrupt/truncated data,
and hash mismatches fall through to the existing verified delta/full SSH upload.
Cancellation remains cancellation. A failed attempt can add bounded latency;
fallback preserves availability, not a guarantee of zero extra seconds during
an R2 outage. Logs identify download, patch, whole upload and already-installed
paths and report bytes sent and elapsed milliseconds.

## Release handoff

`scripts/package-release-macos.sh` compresses the two Linux executables **from
the completed app bundle**, with reproducible `gzip -n`, and includes the two
archives in `SHA256SUMS`. It does not rebuild them independently. The existing
errand release workflow already collects `release/*`.

Publish both `fennec-terminal-linux-amd64.gz` and
`fennec-terminal-linux-arm64.gz` alongside the existing release assets.
`scripts/nightly-release-macos.sh` includes them automatically. Stable-release
operators must include them when publishing the errand artifacts. No release
or latest-pointer update is performed by this request.

`scripts/sync-release-r2.sh` detects the new filenames in `SHA256SUMS`, requires
both files, verifies their checksums, and uploads them before advancing either
stable or nightly metadata. Old releases whose manifests predate these assets
remain syncable, and their clients fall back to upload. A damaged archive or
an omitted architecture prevents R2 publication rather than silently advancing
the pointer with incomplete artifacts.

## Reproduction and measurement boundary

`cmd/benchmark-terminal-download` runs on a Mac with the existing protected
Integration patrol test account. It creates its own `isolated-v1` runtime,
uses authenticated API host-key verification, alternates old upload and new
download, and deletes only that newly created runtime afterward. It never
selects or changes the patrol runtime, production account or user cloud.

With `--client <installed-app>/Contents/MacOS/fen`, it additionally invokes the
installed client's actual `prepare-runtime` command after removing the terminal
cache on its own runtime. The child has a temporary home, explicit Integration
environment, test mode, and only that new runtime selected. Its token travels
through stdin. The tool rejects a successful command unless its log confirms
`download, 0 bytes sent`. This extra measurement covers the client's preparation
command, including agent setup, but does not claim an input-ready TUI.

Run through `fennec-terminal build-exec --platform macos` with
`go run ./cmd/benchmark-terminal-download --artifacts <directory> --version <version> --samples 3`.
Both paths use identical release bytes and reset terminal and Herdr state
between samples. Herdr and terminal install concurrently, as they do in the
client. The measured boundary is **core preparation over an established SSH
connection**, through verified binary installation and Herdr readiness. It
excludes VM allocation, SSH establishment, personal account/model sync, agent
package installation, resident/TUI readiness and UI rendering. These results
must not be described as complete first-login or input-ready TUI timings.

Raw artifact SHA-256 values for the v0.5.35 size reference (not a live timing run):

```text
df87099e53d6ae28e7b668479a49951c8bff47c1a5bb0b3690afb596b799f2a3  fennec-terminal-linux-amd64
b251ce77b7e9a2e0604f7e7913433adf8cef8b7e4076a29dee96347620f3095a  fennec-terminal-linux-amd64.gz
dd2cc8070c1eabf271710e6d87f126fe699fd3c37a193fd26618eb5065567c4a  fennec-terminal-linux-arm64
```

## Validation status (2026-12-04 00:43 UTC+8)

The owner removed the requirement to wait for main CI. The subsequent project
policy publishes completed code to main for shared batch builds; live acceptance
still requires an installed Jarvis app and actual cloud preparation logs.

Before that policy change, focused setup/CLI/updater race checks passed on
`1908eb49` after integrating the shared build-pool changes (10.473s, 1.124s,
1.013s respectively). These cover download/fallback, terminal patches, incoming
version prewarming, session updates and standalone version selection. Benchmark
vet, 20 release/nightly tests, Bash syntax, source-language/localization-reference
and changed-file formatting checks also passed. The implementation was then
rebased without conflicts onto newer main; no functional changes were added.

Earlier broad-suite attempts encountered baseline test failures, shared-cache
removal and resource-related compiler termination. Those results are not green
and are not a substitute for the focused checks. No full-CI success is claimed.

Jarvis signing was verified with the existing development identity. Repeated
build-exec requests still could not start the app build due to worker resource
admission. The private build request was withdrawn in favor of the project's
new main batch policy. No isolated benchmark runtime has been created and no
before/after preparation timings are available yet. The v0.5.35 temporary R2
measurement object has been removed. The live run must use the exact bytes and
version of the new installed app; it must not reuse that old release's object.

Remaining acceptance: obtain the shared main build, install it on Jarvis,
publish only its temporary versioned test assets, run three paired core-prep
samples and the installed client's preparation command, retain the provenance
logs and remove the temporary objects. No formal release has been published.
