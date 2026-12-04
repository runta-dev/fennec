# FEN-946: iOS nightly failure reconciliation

Reviewed on 2026-12-05 (UTC+8). Historical logs were downloaded through the
GitHub API; no tests, builds, workflow dispatches or CI waits were performed.

## Evidence and baseline

- Original run: `47182357582`, source `a419736a`. Its iOS UI summary reports
  **61 tests, 1 skipped, 26 failures**. There are **21 failed test methods**:
  AppleLogin emits multiple failures per method. The unit suite reports 124
  tests, 1 skipped, 0 failures. The original preview-card tests passed.
- Latest run at investigation: `47344061744`, source `db2c88fc`. Its iOS step
  was cancelled on 2026-12-04 at 21:37 (UTC+8), without a completed test
  result. Cancellation is not evidence of a new set of 26 failures.
- Latest completed full iOS UI run: `47333631815`, source `49581993`, finished
  on 2026-12-04 at 21:13 (UTC+8): **62 UI tests, 3 skipped, 0 failures**.
  Linux, macOS and BYOC verification succeeded. FEN-828 already delivered
  the original repairs; this request does not duplicate or undo them.
- The passing source predates FEN-915/926's removals. Source review of main
  found five stale UI methods, below. These are predicted regressions from
  code inspection, not failures observed in a new run.

## All 26 original assertion failures

Names below are exactly those in the original log. A count greater than one
means multiple assertions/snapshot failures in the same method.

| Class | Method | Count | Cause group |
| --- | --- | ---: | --- |
| AntigravityUITests | testAntigravitySessionInDemo | 1 | A |
| AppleLoginUITests | testAppleButtonChineseDark | 3 | B |
| AppleLoginUITests | testAppleButtonEnglishLight | 3 | B |
| AppleLoginUITests | testFailedExchangeDetailsAreTappable | 2 | B |
| ChatOpenUITests | testLongConversationOpensQuicklyAndScrollsBackToStart | 1 | A |
| ChatOpenUITests | testNewestMessageSitsAboveTheComposerWithRoom | 1 | A |
| ChatWidthUITests | testWebLinkGetsCard | 1 | A |
| ChatWidthUITests | testWideContentDoesNotScrollConversationSideways | 1 | A |
| EnvironmentSwitchUITests | testFiveTapsSwitchToIntegrationAndSignInUsesIntegrationProvider | 1 | B |
| NativeLoginUITests | testNativeProvidersAndEmailKeepScanAvailable | 1 | B |
| ReviewDemoUITests | testDemoAccountUsage | 1 | B |
| ReviewDemoUITests | testDemoQueues | 1 | B |
| ReviewDemoUITests | testDemoTerminal | 1 | B |
| ReviewDemoUITests | testPrivacyPolicyLinksOpenInSafari | 1 | B |
| ReviewDemoUITests | testReviewEmailOpensDemoWithRecordedReplies | 1 | B |
| ReviewDemoUITests | testScanSignInPage | 1 | B |
| RoutinesUITests | testIntegrationGroupingAndMemberNavigation | 1 | C |
| ScreenTourUITests | testAgentMenuCreatesEmptyChatAndKeyboardSendsMessage | 1 | A |
| ScreenTourUITests | testDraftSurvivesNavigationAndRelaunchAboveKeyboard | 1 | A |
| ScreenTourUITests | testSendingWhileWorkingClearsComposer | 1 | A |
| ScreenTourUITests | testSwipingASessionOffersStop | 1 | A |

### A: removed session-list navigation (9 failures)

`0736cd2e` (FEN-108) removed the Sessions home and new-session menu. Tests
continued to query those controls. `1c5d0b36` (FEN-828) changed session tests
to open request 121's live card or the explicit `PreviewWorkspaceSession`
fixture, and tested Antigravity in the request agent picker. Keyboard send
coverage survives as `testChatKeyboardSendKeySendsMessage`.

FEN-828 deleted `testSwipingASessionOffersStop`: the user removed that session
list, so its swipe action no longer exists. No supported feature was skipped.

### B: stale sign-out detection and cascading sign-in failures (16 failures)

The same `0736cd2e` (FEN-108) invalidated the old sign-out guard. The App Review
demo persists across launches, so tests expecting a sign-in screen instead
remained signed in. `1c5d0b36` (FEN-828) introduced shared home/sign-out/sign-in
helpers, now in `ProjectHomeSupport.swift`. It also updated demo navigation.
This is test isolation/navigation drift, not evidence that Apple login broke.

Further failures exposed while repairing that group, documented in FEN-828:

- **Outdated UI:** `ec56399a` (FEN-220) moved Reopen into the done thread's
  composer. FEN-828 updated `testDemoQueues` (now `testDemoProjects`).
- **Environment:** `23e7d3fa` (FEN-789) introduced the nightly iOS script with
  `CODE_SIGNING_ALLOWED=NO`. Unsigned simulator apps could not read Keychain;
  scan sign-in showed `credentials_unavailable`. `1c5d0b36` removed the override
  and restored the project's ad-hoc signing. iOS 27's multiple Allow buttons
  were also disambiguated. These were follow-on findings, not extra original
  failures to add to 26.
- **Timing/accessibility:** the privacy test originally inspected Safari web
  content; CI cannot reliably expose that separate process's text. FEN-828's
  `c020971c` / `e166cf1a` wait for the address-bar host and app foreground /
  hittability on return. An earlier `0b3da88b` timeout increase was not the final
  solution. No timeout increase or new skip is made here.
- **History traversal:** `70299393` (FEN-828) uses larger scroll gestures to
  reach the long-history fixture's first turn. The original failure was the
  obsolete entry point, not proof of a product history-loading bug.

### C: Integrations split from Monitors (1 failure)

`c7c3089a` (FEN-780) moved Integrations to its own page. The test expected a CI
monitor description there, and later matched a duplicated member label.
`1c5d0b36` (FEN-828) corrected the page assertions and member selection.

## Changes in FEN-946 against current main

| Source change / thread | Stale tests | Repair |
| --- | --- | --- |
| `4701e757` (FEN-915), `eae4daee` and `76e75102` (FEN-926) | RoutinesUITests.testServiceMonitorsRemainOrdinaryRoutines, testRoutineNavigationAndChannelEditing, testChineseDarkRoutineDetails | Remove tests of deleted service/Monitors/built-in/detail/editing screens. Replace with ActivitiesUITests covering English/light and Chinese/dark menu navigation, loaded empty feed, screenshot and return to project home. The existing demo backend intentionally supplies an empty feed. |
| `72c006b9` (FEN-926) | RoadmapUITests.testEnglishRoadmapSectionsAndOrder, testChineseRoadmapSectionsAndOrder | Keep Goals/Working/Next order checks; assert the removed Shipped section and archive button are absent. |

The Activities tests use the exact current main title from `76e75102` and
wait for the loaded empty-state text, not a delay. FEN-926's product files
are untouched. Register the Chinese UI strings as an explicit localization
fixture in `cmd/check-english/main.go`.

FEN-934's Working ordering already has
`testWorkingSectionPropagatesParentSpinnerAndSortsRunningThenRecent` from
`1fe51788`; keep its running-first / recent-next / parent-spinner checks.
The preview design still uses Quick Look for images and the in-app viewer for
web/text documents; both `testDemoPreviewCards` and
`testDocumentPreviewOpensAgainInsideTheApp` passed in the completed baseline.
No preview assertion was removed. FEN-901's form masking fixture error
(`86ad7273`: expected three rather than four retained characters) was already
fixed in `49581993` by FEN-828; the nine MessageForm UI methods also passed.

## Remaining limits

No confirmed product bug remains from the original 26 failures. The five
current stale methods have been addressed by source review; this patch has
not been executed and must be verified by the next scheduled nightly.
The historical green run does not establish that today's main is green.

Existing skips in the passing UI run were PushSelfTest (external APNs/worker
fixture), ScreenTour.testTour (real signed-in account), and
Telemetry.testInstalledOwnerReplyChain (isolated installed guest/bridge).
They are not newly skipped failures and are not claimed as coverage here.
Activities event grouping, pagination and non-empty timeline interactions
are outside the empty demo fixture's coverage. No new skip, longer timeout,
product change, or standalone verification run was introduced.
