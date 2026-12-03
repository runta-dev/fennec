# Update feed availability

The updater checks the official GitHub latest-release API first. If that request
fails (including HTTP 403/429, network errors, or invalid metadata), it reads
`https://runfennec.com/download/fennec/latest.json`. The GitHub attempt has a
10-second deadline within the service's 30-second check budget, leaving time for
the mirror after a stalled connection. Caller cancellation stops both attempts.
Explicit custom feeds (`FENNEC_UPDATE_FEED`) do not use the official fallback.

GitHub remains primary because a release becomes visible there before its R2
sync completes. The fallback exposes the existing stable `fennec/latest.json`
pointer as updater metadata with `Cache-Control: no-store`. The publisher writes
that pointer after uploading the release files. Nightly pointers are rejected.
Archive and checksum URLs are pinned to the same version, so a release arriving
during a check cannot mix versions. The mirror currently publishes arm64 only;
unsupported architectures do not receive an incompatible archive.

The fallback uses the full ZIP and its published `SHA256SUMS`. Missing or invalid
digests still prevent downloading; checksum verification and macOS signature,
signer identity, and installation checks are unchanged. A fallback check does
not require the GitHub API or GitHub checksum downloads.

Verification:

```sh
go test ./internal/updater
node --test scripts/tests/download-channels.mjs
FENNEC_LIVE_UPDATE_FALLBACK=1 go test ./internal/updater -run '^TestLiveFeedFallback$' -v -count=1
```

The opt-in live check simulates HTTP 403 only for `api.github.com`, then reads
production R2 metadata and checksums through the real HTTP transport. It also
runs the updater service's check without downloading or installing an update.
Run it on a macOS worker for release-discovery acceptance.
