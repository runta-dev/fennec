# Public nightly signing verification

Rechecked on 2026-12-02 at 10:52 (UTC+8), on `shiqis-jarvis` running macOS 27.0.1 (26A434). Downloaded the current public `https://runfennec.com/download/fennec/nightly` DMG afresh, compared its SHA256 with `/nightly/checksums`, mounted it read-only, and verified both the DMG and enclosed app. No application was installed or restarted.

- Version: `0.5.27-nightly.20261202.de65ed19c2e7`.
- Source: `de65ed19c2e7c579572968597ca68d7a7925a7e0`.
- DMG SHA256: `8a9807a25e13b950ec271ed0a372fac7d5d73f00a2ba21c7e1f29a7925006953`.
- Build: errand Actions run `46785899877`, successful.
- Stable comparison: v0.5.27, errand Actions run `46395671090`, successful.

Both builds use errand's `fennec-release.yml`, GitHub-hosted `macos-15` runners, `apple-release` credentials, and `./scripts/package-release-macos.sh` without arguments. Comparing their workflow revisions (`539dce8502f387996d08f9b0b0c219022126b5d1` for stable and `495d54a895e24053e8269c05ff56f9225718e505` for nightly) shows only a new `run-name`; the build/signing steps are identical. GitHub provisions a fresh machine for each job; the shared release environment is not a persistent physical Mac.

The packager requires Developer ID Application signing, sets `FENNEC_RELEASE=1` and the release signing keychain/identity, submits app and DMG to Apple, staples both, validates signatures and Gatekeeper, and produces DMG and SHA256SUMS. Neither `--dry-run` nor the local development installer is invoked. The verified artifact already follows the stable release pipeline, so this audit did not rebuild or republish it.

## Verification commands

`nightly.dmg` is the freshly downloaded public DMG; `mounted/Fennec.app` is its enclosed app. Every command below exited zero. The captured output is in [nightly-signing-output.txt](nightly-signing-output.txt); curl progress and hdiutil mount progress are omitted, while codesign, spctl, and stapler output is retained.

```sh
codesign -dv --verbose=4 nightly.dmg
codesign --verify --strict nightly.dmg
spctl -a -t open --context context:primary-signature -vv nightly.dmg
xcrun stapler validate nightly.dmg
codesign -dv --verbose=4 mounted/Fennec.app
codesign --verify --deep --strict mounted/Fennec.app
spctl -a -vv mounted/Fennec.app
xcrun stapler validate mounted/Fennec.app
```

Both signatures report this authority chain:

```text
Authority=Developer ID Application: Runta inc (4J499G24H7)
Authority=Developer ID Certification Authority
Authority=Apple Root CA
```

Both Gatekeeper assessments report `accepted`, `source=Notarized Developer ID`, and `origin=Developer ID Application: Runta inc (4J499G24H7)`. Both stapler validations report `The validate action worked!`. Both signatures include `Notarization Ticket=stapled`.
