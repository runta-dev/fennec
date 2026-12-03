# Update feed availability

The updater checks `https://runfennec.com/download/fennec/latest.json` first.
Normal checks and archive downloads use only runfennec.com and R2. If the R2
request fails (including HTTP errors, network errors, or invalid metadata), it
tries the official GitHub latest-release API. The R2 attempt has a
10-second deadline within the service's 30-second check budget, leaving time for
GitHub after a stalled connection. Caller cancellation stops both attempts.
Explicit custom feeds (`FENNEC_UPDATE_FEED`) do not use the official fallback.

R2 is primary to avoid GitHub's shared-IP API rate limit. The endpoint exposes
the existing stable `fennec/latest.json`
pointer as updater metadata with `Cache-Control: no-store`. The publisher writes
that pointer after uploading the release files. Nightly pointers are rejected.
Archive and checksum URLs are pinned to the same version, so a release arriving
during a check cannot mix versions. The mirror currently publishes arm64 only;
unsupported architectures do not receive an incompatible archive.

The R2 feed uses the full ZIP and its published `SHA256SUMS`. Missing or invalid
digests still prevent downloading; checksum verification and macOS signature,
signer identity, and installation checks are unchanged. An R2 check does
not require the GitHub API or GitHub checksum downloads.

Verification:

```sh
go test ./internal/updater
node --test scripts/tests/download-channels.mjs
FENNEC_LIVE_UPDATE_FALLBACK=1 go test ./internal/updater -run '^TestLiveFeedFallback$' -v -count=1
FENNEC_LIVE_R2_INSTALL=1 go test ./internal/updater -run '^TestLiveR2UpdateWithoutGitHub$' -v -count=1 -timeout=25m
```

The opt-in live check blocks `api.github.com` with HTTP 403, then reads
production R2 metadata and checksums through the real HTTP transport. It also
runs the updater service's check without downloading or installing an update.
Run it on a macOS worker for release-discovery acceptance.

The macOS live installation test permits only runfennec.com requests. It
downloads the signed 0.5.35 baseline and the current stable archive, verifies
checksums and signatures, and updates a private temporary installation using
the production updater and transactional installer. It never launches the
fixture app or touches the user's installed app. Both live tests require zero
GitHub requests on the normal path.

The installation test has a twenty-minute budget for downloading both archives
and verifying the installed result over slower worker connections. This budget
belongs only to the opt-in test; run it with the twenty-five-minute test timeout
shown above.

The `release-r2.yml` workflow runs for published releases and supports manual
dispatch for retries. `sync-release-r2.sh` verifies the ZIP and DMG checksums,
uploads the archives and `SHA256SUMS`, and only then advances the stable
pointer. Prereleases cannot advance it. The workflow checks the public updater
metadata, version-pinned ZIP availability, and checksum entry after publication.
