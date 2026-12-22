# Invariant checks

The nightly checks in `scripts/check-invariants.sh` cover launch journals,
terminal input, command streams, redaction, sandbox presets, updates and
session IDs. The script lists the current guards and fuzz targets. It also
checks that known counterexamples with the `invariantrepro` build tag
continue to reproduce until their fixes move them into the guard suite.
