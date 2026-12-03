# macOS nightly publication

The always-on cloud computer runs `fennec-nightly.timer` daily at **03:00 Asia/Singapore (UTC+8)**. It uses its existing GitHub CLI login to dispatch the same `runta-dev/errand` signing and notarization workflow used for stable releases. No signing credentials are copied to the cloud or the worker Mac. The timer catches a missed run after downtime.

## Shared stable release pipeline

Stable and nightly both build in `runta-dev/errand/.github/workflows/fennec-release.yml`, on GitHub-hosted `macos-15` runners with the same `apple-release` environment. Each run receives a fresh runner; neither channel builds on the cloud scheduler or the user's development Mac. Both invoke `./scripts/package-release-macos.sh` without `--dry-run`, passing the full source SHA and version.

The packager imports the release certificate into a temporary keychain and requires a `Developer ID Application` identity. It explicitly sets `FENNEC_SIGN_IDENTITY`, `FENNEC_SIGN_KEYCHAIN`, and `FENNEC_RELEASE=1` before calling `scripts/build-macos.sh`. The latter's local-development default therefore does not apply. Both channels submit the app and DMG to Apple, require `Accepted`, staple and validate tickets, verify signatures and Gatekeeper acceptance, and generate `SHA256SUMS`. Nightly must never use `scripts/dev-install-mac.sh`, the packager's `--dry-run`, or `Fennec Local Development` signing for published artifacts.

The nightly differences are scheduling, the version suffix, prerelease metadata, and the isolated download pointer. Signing and packaging remain shared. For the public artifact verification record and exact command output, see [nightly-signing-verification.md](nightly-signing-verification.md).

Requires Linux with systemd, Bash, `gh` authenticated for both repositories and workflow dispatch, `jq`, `curl`, `flock`, and `sha256sum`. Install from a reviewed main commit on the cloud computer:

```sh
apt-get install -y jq   # also needs gh (logged in), curl, flock, sha256sum, awk
install -d -m 700 /root/.local/lib/fennec-nightly
install -m 700 scripts/nightly-release-macos.sh /root/.local/lib/fennec-nightly/nightly-release-macos.sh.new
mv /root/.local/lib/fennec-nightly/nightly-release-macos.sh.new /root/.local/lib/fennec-nightly/nightly-release-macos.sh
install -m 644 deploy/nightly/fennec-nightly.{service,timer} /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now fennec-nightly.timer
```

Run the entire pipeline manually with `systemctl start --no-block fennec-nightly.service`. Inspect it with `journalctl -u fennec-nightly.service` and `systemctl list-timers fennec-nightly.timer`. Update the installed script after changing it; it deliberately does not execute arbitrary uncommitted files from the shared checkout. A process lock prevents overlapping manual and timed runs.

The source is the main SHA at the start of the run. There is no separate per-commit check (ci.yml was removed in FEN-789; full tests run in `Nightly tests`): the release build itself is the gate, and nothing is published unless it compiles, signs, notarizes and verifies. Versions are `<stable-version>-nightly.YYYYMMDD.<12-character-source-sha>`, using the Singapore calendar date. The build creates the same signed and notarized DMG, ZIP, component archive, manifest, notarization results, provenance, and SHA256SUMS as a stable release. Artifact checksums, source provenance, and both Apple acceptance results are checked before publishing. The packaging workflow verifies signatures, Gatekeeper, stapler tickets and the app inside the mounted DMG.

GitHub releases use `--prerelease --latest=false`. `release-r2.yml` publishes `fennec/nightly.json`, never `fennec/latest.json`. Download at `https://runfennec.com/download/fennec/nightly` (or the alias `fennec.runta.com`); append `/checksums` or `/zip` for those files. The public DMG is downloaded again and checked before recording the successful source SHA in `/root/.local/state/fennec-nightly/success-sha`. An unchanged main skips the next build. Retrying after partial publication reuses the existing release and retries the R2 synchronization.

The updater still uses GitHub's `/releases/latest` endpoint, which excludes prereleases. There is no nightly channel selector; nightly users install manually. The installed nightly also keeps the stable feed and can offer a stable version when its semantic version compares newer; choosing that update returns to stable. Do not change users' preferences or feed URLs.

Every run dispatches the `macOS nightly` result workflow on Fennec main. Failures exit nonzero there, with the build URL, so the existing main CI failure sensor can handle them. Inspect that workflow, the linked errand build, `Publish release downloads to R2`, and the cloud journal. A failure to report (for example an expired cloud GitHub login) also fails the systemd service; restore the login and rerun the service. State and per-version verification files are retained under `/root/.local/state/fennec-nightly/`. Temporary artifact copies and successfully verified local ZIPs/DMGs are removed; published assets remain on GitHub and R2, so nightly publication does not accumulate large archives on the cloud disk.

The website download worker must be deployed when its routing changes. R2 uploads alone cannot add a new route. Before installing a first nightly on a Mac, verify the downloaded DMG with `shasum`, `codesign`, `spctl`, and `xcrun stapler validate`, mount it read-only, verify the enclosed app, then stage and install the complete bundle using the macOS development skill's restart procedure. Installation requires an explicit request; routine nightlies publish without changing any user's installed app.
