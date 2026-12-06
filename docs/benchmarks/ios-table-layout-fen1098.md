# iOS table layout investigation (FEN-1098)

One `Grid` can preserve the existing table pixels while avoiding the two
candidate trees in `ViewThatFits`. Measure its ideal size with an unspecified
proposal. Give an overflowing table that same unspecified proposal when placing
it; proposing its measured width again changes column allocation and wraps some
cells. For a fitting table, propose the viewport width so the last column still
fills the remaining space.

The horizontal scroll view must not clip a fitting table: that clips the bottom
border's antialiasing, although all text positions are identical. Keep clipping
for overflowing tables, matching the original scrolling fallback. Cell views,
fonts, alignment, padding, selection, and the rounded border remain unchanged.

## Measurement provenance

- Jarvis, Mac16,11 / arm64, macOS 27.0.1 (26A434), Xcode 27.2 (27B52).
- Existing `FennecPerfGuard` iPhone 18 Pro simulator, iOS 27.2,
  `FE37C8D6-B2E2-440D-A528-1B6DEB8150EE`. Debug application, version 0.1.127 (1).
- Base application commit: `bdd6aa176ba915b219fed46e69eb1ca92db8a3e5`.
  The experiment selects original, single-grid, four-row, and collapsed-table
  rendering in one binary. All other application code is shared.
- Final comparison: 2026-12-07 02:56–02:58 (UTC+8), admitted through
  `fennec-terminal build-exec --platform macos --worker shiqis-jarvis`.
- Existing `IOSPerformanceBenchmarkTests.measureOpenThread` boundary:
  mount the production thread view, load its local fixture, lay out, and await
  the display-link frame. No WAN, provider, or cloud-region latency is measured.
- Six rounds per mode, alternating forward/reverse mode order. Discard the
  entire first round for every mode; retain every subsequent sample, including
  spikes. Each round retains the benchmark's seven opens after its own warm-up.
  P95 uses nearest rank; for five samples it is the maximum.
- Frozen input: `8d5877798df094168d72aa720b76e339fe2e54846b1b19faed99811fe8210e5e`.
  The original `8d53b031` input was measured initially but its shared worker
  cache disappeared during the investigation. The replacement uses the retained
  FEN-1086 historical snapshot plus thread 1086, with the original eight-thread
  selection. Both sides below use the replacement; no old-input samples are
  mixed into this comparison.
- Private fixture, patches, raw rounds, screenshots, checksums and sampled
  stacks are retained in cloud session
  `b19937514f24ad0585520049ec87482a/evidence/`. Do not commit the fixture or its
  message contents. Physical-device, WAN, macOS and Web timings are unknown.
- Worker physical location and carrier are unknown. Destination is the local
  simulator with a frozen HTTP fixture; cloud region is not applicable.

## Thread opening

All values are milliseconds, shown as median / P95. The budget remains 250 ms.

| Workload | Samples per mode | Original | Single grid | Four-row preview | Collapsed table |
| --- | ---: | ---: | ---: | ---: | ---: |
| Existing mixed-thread benchmark | 35 | 266.55 / 1550.74 | 266.52 / 733.18 | 216.68 / 516.06 | 200.41 / 482.97 |
| Thread 1086 | 5 | 850.00 / 916.55 | 366.60 / 399.96 | 216.68 / 233.82 | 199.53 / 233.25 |
| Thread 1082 | 5 | 1549.74 / 1632.94 | 716.60 / 733.28 | 483.10 / 516.53 | 449.99 / 533.18 |

Single-grid median improvements are 56.9% and 53.8% for the two large-table
threads. The mixed benchmark's P95 improves 52.7%; its median is unchanged.
Neither the unchanged rendering nor either prototype meets the overall budget.
Hiding the entire table still leaves substantial work elsewhere in thread 1082.

## Scroll control and limits

The existing channel fixture contains no tables (134 primary-channel bodies,
zero pipe characters). Consequently both mode labels exercise identical
rendering code for this workload. These are environmental control observations,
not evidence about scrolling a table-heavy channel. Two runs each retain five
paired rounds after discarding their first round; the repeat reuses the same
compiled binary and finishes at 2026-12-07 03:10 (UTC+8).

| Per-round metric, median / P95 | Original label | Single-grid label |
| --- | ---: | ---: |
| First run frame P95 (ms), n=5 | 27.96 / 34.92 | 35.98 / 37.15 |
| Repeat frame P95 (ms), n=5 | 26.65 / 36.59 | 28.44 / 36.31 |
| Pooled frame P95 (ms), n=10 | 27.30 / 36.59 | 34.62 / 37.15 |
| Pooled worst frame (ms), n=10 | 49.82 / 64.33 | 44.62 / 55.89 |
| Pooled hitch percentage, n=10 | 5.93 / 10.17 | 8.47 / 10.17 |

Keep the initial unfavorable observations; the repeated identical-path control
does not establish a table-layout regression or prove platform-wide absence of
regressions. Table-heavy scrolling, physical devices, macOS and Web are unknown.
The repeat's baseline-only open warm-ups are retained separately and are not
mixed into the four-mode paired opening comparison.

## Warm profile

A separate 10-second, 1 ms sampling request starts after all timed rounds and
screenshots, with the original renderer and warmed caches. Of 4,652 main-thread
samples containing `measureOpenThread`, these paths appear:

| Inclusive path | Samples | Share |
| --- | ---: | ---: |
| Layout pass | 4634 | 99.6% |
| TextKit layout | 3640 | 78.2% |
| CoreText | 3462 | 74.4% |
| Preferences access | 3451 | 74.2% |
| Grid layout | 2437 | 52.4% |
| ViewThatFits size selection | 2107 | 45.3% |

These are overlapping stack inclusions, not additive CPU-time buckets.
The concrete chain includes `GridLayout.Cache.resize`,
`ResolvedStyledText.TextLayoutManager`, `NSTextLayoutManager`, CoreText glyph
encoding, `TFont::ShapesAnyPreferredLanguage`, `CFLocaleCopyPreferredLanguages`,
and synchronous preferences-service IPC. Warm Markdown parsing did not appear
in the sample; the initial cold-inclusive profile had only 12 parsing samples
among 5,259 thread-opening samples. The preferences wait is a simulator
observation, not a physical-device attribution.

## Pixel equivalence

Capture the same production table blocks in a 393×852 hosting window at 1×
image scale. Narrow, thread-1082 wide, and overflow tables are byte-identical
before/after in both light and dark appearance. All twelve captures also match
their first committed-frame capture. Earlier empty-window captures and rejected
width-proposal variants are retained but are not acceptance evidence.

| Case | Light PNG SHA-256 prefix | Dark PNG SHA-256 prefix |
| --- | --- | --- |
| Narrow | `0c9cfe052c3207f4` | `364cb9af4b018418` |
| Thread 1082 | `42da18f8207c0277` | `c14a622a2d4ddfb0` |
| Overflow | `5bafab731b060403` | `cbdac8164b939df8` |

The full before/after hashes and first-frame checks are in
`evidence/compare4/analysis.json` in the private session.

## Unmerged alternatives

- `fen-1098/table-preview`: tables with more than ten data rows initially show
  four rows and a button to expand all rows. Visible column widths can change
  because the hidden rows no longer participate in measurement.
- `fen-1098/table-summary`: those tables initially show an expand button with
  the row and column counts. Expansion restores the full table.

Both alternatives change displayed content and remain on separate branches for
the owner's decision. They are not part of the main renderer.
