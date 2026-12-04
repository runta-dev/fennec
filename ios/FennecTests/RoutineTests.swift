import AVFoundation
import XCTest
@testable import Fennec

final class RoutineTests: XCTestCase {
    func testSummaryAndDetailLoadImplementationSeparately() throws {
        let summary = Data(#"{"ingestions":[{"name":"ci","title":"CI","builtin":false,"health":"ok"}],"faces":{"ci":{"what":"Watch CI","state":"active"}}}"#.utf8)
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: summary)
        XCTAssertEqual(feed.activeRoutines(builtins: false).count, 1)
        XCTAssertNil(feed.faces?["ci"]?.script)
        let payload = Data(#"{"status":{"name":"ci","logs":["finished"]},"face":{"what":"Watch CI","script":"run-ci","state":"active"},"events":[],"more":false}"#.utf8)
        let detail = try JSONDecoder().decode(RoutineDetail.self, from: payload)
        XCTAssertEqual(detail.face?.script, "run-ci")
        XCTAssertEqual(detail.status.logs, ["finished"])
        let legacy = try JSONDecoder().decode(RoutineDetail.self, from: Data(#"{"status":{"name":"ci"},"events":[]}"#.utf8))
        XCTAssertNil(legacy.face)
    }

    func testBundledMessageSoundIsShortPCM() throws {
        let url = try XCTUnwrap(Bundle.main.url(forResource: "message", withExtension: "wav"))
        let data = try Data(contentsOf: url)
        XCTAssertEqual(String(data: data.prefix(4), encoding: .ascii), "RIFF")
        let player = try AVAudioPlayer(contentsOf: url)
        XCTAssertEqual(player.duration, 0.58, accuracy: 0.001)
        XCTAssertEqual(player.numberOfChannels, 1)
        XCTAssertEqual(player.currentTime, 0)
    }

    func testIntegrationFeedPreservesMembersAndPartialConnection() throws {
        let data = Data(#"{"ingestions":[{"name":"bot","builtin":false},{"name":"dm","builtin":false}],"faces":{"bot":{"what":"Server channels","connection":"connected"},"dm":{"what":"Personal messages","connection":"reauth"}},"integrations":[{"id":"chat","title":"Team chat","members":["bot","dm"],"face":{"what":"Server channels","connection":"reauth","connection_parts":[{"name":"Bot","state":"connected"},{"name":"Messages","state":"reauth"}]},"parts":{"credentials":{"state":"reauth"},"events":{"state":"connected"},"tools":{"state":"connected","items":["chat read"]}}}]}"#.utf8)
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: data)
        let integration = try XCTUnwrap(feed.integrations?.first)
        XCTAssertEqual(integration.members, ["bot", "dm"])
        XCTAssertEqual(integration.face.connection, "reauth")
        XCTAssertEqual(feed.activeRoutines(builtins: false).count, 2)
        XCTAssertEqual(integration.loginTarget(in: feed), "dm")
        XCTAssertEqual(integration.parts?.credentials.state, "reauth")
        XCTAssertEqual(integration.parts?.events.state, "connected")
        XCTAssertEqual(integration.parts?.tools.items, ["chat read"])
        let badge = try XCTUnwrap(integration.face.connectionBadge(language: "en-US"))
        XCTAssertTrue(badge.text.contains("Bot"))
        XCTAssertTrue(badge.actionable)
        XCTAssertNil(try JSONDecoder().decode(RoutineFeed.self, from: Data(#"{"ingestions":[]}"#.utf8)).integrations)
    }
    func testConnectedStatusIsQuietAndAttentionStatesAreBadges() {
        XCTAssertTrue(badgeStyle(state: "connected", failed: false).quiet)
        XCTAssertEqual(badgeStyle(state: "connected", failed: false).background, .clear)
        XCTAssertFalse(badgeStyle(state: "connected", failed: true).quiet)
        for state in ["reauth", "disconnected", "error"] {
            XCTAssertFalse(badgeStyle(state: state, failed: false).quiet)
            XCTAssertNotEqual(badgeStyle(state: state, failed: false).border, .clear)
        }
    }
    @MainActor func testChannelCopyUsesPlainMessageContent() {
        XCTAssertEqual(channelPlainText("## Heading\n\n**Bold** and `code`\n\n- [Read](https://example.com)\n- Second"), "Heading\nBold and code\nRead\nSecond")
        XCTAssertEqual(channelLinks("[Read](https://example.com)"), [URL(string: "https://example.com")!])
        for key in ["main_quote_reply", "context_copy_text", "context_copy_link", "context_copy_image"] {
            XCTAssertNotEqual(L10n.text("desktop.\(key)", language: "en-US"), L10n.text("desktop.\(key)", language: "zh-CN"))
        }
    }

    func testBuiltinsHaveDistinctIconsAndConditionalSchedules() throws {
        let names = ["agenda", "agenda-align", "board-patrol", "watcher-review"]
        let rows = try names.map { name in
            try JSONDecoder().decode(RoutineStatus.self, from: Data("{\"name\":\"\(name)\",\"builtin\":true,\"cadence\":600000000000}".utf8))
        }
        let icons = rows.compactMap { $0.icon(nil) }
        XCTAssertEqual(icons.count, 4)
        XCTAssertEqual(Set(icons).count, 4)
        XCTAssertNotEqual(rows[0].displayTitle, "Agenda")
        XCTAssertNotEqual(rows[0].schedule(nil), L10n.text("desktop.routine_every", values: ["every": RoutineTime.span(600)]))
    }

    func testBuiltinRoutineProposalAndStatusTitlesLocalizeInBothLanguages() throws {
        let builtins: [(name: String, key: String, legacyTitle: String)] = [
            ("board-patrol", "board_patrol", "Board patrol"),
            ("watcher-review", "watcher_review", "Routine review"),
            ("demand-review", "demand_review", "Demand review"),
            ("agenda", "agenda", "Agenda"),
            ("agenda-align", "agenda_align", "Agenda alignment"),
        ]
        for item in builtins {
            let expectedEN = L10n.text("desktop.ingestion_title_\(item.key)", language: "en-US")
            let expectedZH = L10n.text("desktop.ingestion_title_\(item.key)", language: "zh-CN")
            XCTAssertNotEqual(expectedEN, expectedZH)
            XCTAssertNotEqual(expectedEN, item.name)
            XCTAssertNotEqual(expectedZH, item.name)
            XCTAssertNotEqual(expectedZH, "Board patrol")

            let ref = RoutineReference(name: item.name, title: item.legacyTitle)
            XCTAssertEqual(ref.displayTitle(language: "en-US"), expectedEN)
            XCTAssertEqual(ref.displayTitle(language: "zh-CN"), expectedZH)

            let emptyRef = RoutineReference(name: item.name, title: "")
            XCTAssertEqual(emptyRef.displayTitle(language: "en-US"), expectedEN)
            XCTAssertEqual(emptyRef.displayTitle(language: "zh-CN"), expectedZH)

            let status = RoutineStatus(name: item.name, builtin: true, title: item.legacyTitle, cadence: 300_000_000_000)
            XCTAssertEqual(status.displayTitle(language: "en-US"), expectedEN)
            XCTAssertEqual(status.displayTitle(language: "zh-CN"), expectedZH)
            XCTAssertEqual(status.summary(nil, language: "en-US"), L10n.text("desktop.ingestion_line_\(item.key)", language: "en-US"))
            XCTAssertEqual(status.summary(nil, language: "zh-CN"), L10n.text("desktop.ingestion_line_\(item.key)", language: "zh-CN"))
            XCTAssertNotEqual(status.purpose(nil, language: "en-US"), status.purpose(nil, language: "zh-CN"))
        }

        let customRef = RoutineReference(name: "ci-main-standing-fix", title: "Keep CI green")
        XCTAssertEqual(customRef.displayTitle(language: "en-US"), "Keep CI green")
        XCTAssertEqual(customRef.displayTitle(language: "zh-CN"), "Keep CI green")

        let customStatus = RoutineStatus(name: "ci-main-standing-fix", builtin: false, title: "Keep CI green")
        XCTAssertEqual(customStatus.displayTitle(language: "en-US"), "Keep CI green")
        XCTAssertEqual(customStatus.displayTitle(language: "zh-CN"), "Keep CI green")
    }

    func testChannelDropsAgendaEventsAndKeepsOtherMessages() throws {
        let data = Data(#"{"messages":[{"id":1,"author":"agenda","system":true,"body":"Agenda updated"},{"id":2,"author":"system","system":true,"body":"Agenda updated","event":{"number":0,"state":"agenda_updated"}},{"id":3,"author":"person","body":"Agenda updated"},{"id":4,"author":"system","system":true,"body":"Thread ended","event":{"number":494,"status":"done"}},{"id":5,"author":"system","system":true,"body":"Other event","event":{"number":0}}],"older":true,"working":true}"#.utf8)
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: data)
        XCTAssertEqual(channel.messages?.map(\.id), [3, 4, 5])
        XCTAssertEqual(channel.older, true)
        XCTAssertEqual(channel.working, true)
    }

    func testChannelCollapsesInterleavedThreadEventsAndHidesRoutineEvents() throws {
        let data = Data(#"{"messages":[{"id":201,"author":"system","system":true,"body":"FEN-627 failed","event":{"number":627,"status":"failed"}},{"id":202,"author":"system","system":true,"body":"FEN-647 failed","event":{"number":647,"status":"failed"}},{"id":203,"author":"system","system":true,"body":"FEN-559 review","event":{"number":559,"status":"review"}},{"id":204,"author":"system","system":true,"body":"FEN-543 routine","event":{"number":543,"status":"resolved","trigger":"ci-main-standing-fix"}},{"id":205,"author":"system","system":true,"body":"FEN-647 working","event":{"number":647,"status":"working"}},{"id":206,"author":"system","system":true,"body":"FEN-627 working","event":{"number":627,"status":"working"}},{"id":206,"author":"system","system":true,"body":"FEN-627 dup","event":{"number":627,"status":"working"}},{"id":207,"author":"owner","agent":true,"body":"Checking in"},{"id":208,"author":"system","system":true,"body":"FEN-627 review","event":{"number":627,"status":"review"}}]}"#.utf8)
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: data)
        XCTAssertEqual(channel.messages?.map(\.id), [203, 205, 206, 207, 208])
    }

    func testRoutineGroupsUseFlagsAndLegacyDeclarations() throws {
        let data = Data(#"{"ingestions":[{"name":"renamed-system","builtin":true},{"name":"custom","builtin":false},{"name":"reauth","builtin":false},{"name":"legacy-system"},{"name":"retired"},{"name":"retired-health","builtin":false,"health":"retired"}],"faces":{"renamed-system":{"what":"System"},"reauth":{"state":"active","connection":"reauth"},"retired":{"state":"retired"}}}"#.utf8)
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: data)
        XCTAssertEqual(feed.routines(builtins: true).map(\.name), ["renamed-system", "legacy-system"])
        XCTAssertEqual(feed.routines(builtins: false).map(\.name), ["custom", "reauth", "retired", "retired-health"])
        XCTAssertEqual(feed.activeRoutines(builtins: false).map(\.name), ["custom", "reauth"])
        XCTAssertEqual(feed.archivedRoutines().map(\.name), ["retired", "retired-health"])
        XCTAssertEqual(L10n.text("desktop.routine_archived", language: "en-US"), "Archived")
        XCTAssertEqual(L10n.text("desktop.routine_archived", language: "zh-CN"), "\u{5df2}\u{5f52}\u{6863}")
    }

    func testChannelKeepsImageReferencesWithoutInlineThumbnails() throws {
        let data = Data(#"{"messages":[{"id":1,"attachments":[{"id":"image-id","size":123,"width":640,"height":480}]}]}"#.utf8)
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: data)
        let image = try XCTUnwrap(channel.messages?.first?.attachments?.first)
        XCTAssertEqual(image.id, "image-id")
        XCTAssertEqual(image.width, 640)
        XCTAssertNil(image.thumbnail)
    }

    @MainActor
    func testSharedSVGIconRenders() async {
        let source = RoutineDemo.feed.ingestions!.first!.icon(nil)
        XCTAssertNotNil(source)
        let image = await RoutineIconRenderer.render(source ?? "")
        XCTAssertNotNil(image)
        XCTAssertEqual(image?.size.width, 72)
    }

    func testChannelKeepsUnrelatedProposalsReadable() throws {
        let data = Data(#"{"messages":[{"id":1,"body":"Agenda","proposal":{"action":"agenda","state":"pending","watcher":{}}},{"id":2,"body":"Keep CI healthy","proposal":{"action":"create","state":"started","watcher":{"name":"ci","title":"CI"}}}]}"#.utf8)
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: data)
        XCTAssertEqual(channel.messages?.count, 2)
        XCTAssertFalse(channel.messages![0].proposal!.isRoutine)
        XCTAssertTrue(channel.messages![1].proposal!.isRoutine)
    }

    /// FEN-769 (#2949): an ended screen keeps its text and says what ended.
    func testEndedScreenSaysScreenSharingEndedNotDone() throws {
        let data = Data(#"{"messages":[{"id":2946,"agent":true,"author":"owner","body":"Sign in to Z.ai","computer":{"id":"c8f11913ae965463e4a2a8d5485a6b41","state":"done"}},{"id":2947,"agent":true,"author":"owner","body":"Live","computer":{"id":"a","state":"active"}},{"id":2948,"agent":true,"author":"owner","body":"Closed","computer":{"id":"b","state":"failed"}}]}"#.utf8)
        let messages = try JSONDecoder().decode(RoutineChannel.self, from: data).messages ?? []
        XCTAssertEqual(messages.map(\.body), ["Sign in to Z.ai", "Live", "Closed"])
        XCTAssertEqual(messages[0].screenEndedLabel, L10n.text("desktop.computer_ended"))
        XCTAssertNil(messages[1].screenEndedLabel)
        XCTAssertEqual(messages[2].screenEndedLabel, L10n.text("desktop.computer_closed"))
        XCTAssertNotEqual(messages[0].screenEndedLabel, L10n.text("desktop.done"))
    }
    func testZeroTimeIsNotARun() {
        XCTAssertNil(RoutineTime.date("0001-01-01T00:00:00Z"))
        XCTAssertNotNil(RoutineTime.date("2026-12-01T18:00:00.123456Z"))
    }

    func testStructuredResultsUseAppLanguage() throws {
        let data = Data(#"{"id":1,"kind":"action","verb":"retry","text":"Legacy English text"}"#.utf8)
        let event = try JSONDecoder().decode(RoutineEvent.self, from: data)
        XCTAssertEqual(event.displayText, L10n.text("desktop.ingestion_v_retry"))
    }

    func testStoppedRoutineKeepsPurposeAndScript() throws {
        let data = Data(#"{"ingestions":[{"name":"ci","title":"CI","cadence":60000000000}],"faces":{"ci":{"state":"retired","what":"Keep CI healthy","script":"echo FIRE"}}}"#.utf8)
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: data)
        XCTAssertEqual(feed.faces?["ci"]?.state, "retired")
        XCTAssertEqual(feed.ingestions?.first?.purpose(feed.faces?["ci"]), "Keep CI healthy")
        XCTAssertEqual(feed.faces?["ci"]?.script, "echo FIRE")
    }

    func testRoutineFaceDecodesConnectionStatus() throws {
        let json = """
        {
          "ingestions": [{"name": "discord-server-monitor", "builtin": false, "title": "Discord"}],
          "faces": {
            "discord-server-monitor": {
              "what": "Server channels and DMs",
              "state": "active",
              "connection": "reauth",
              "connection_note": "Awaiting QR login"
            }
          }
        }
        """
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: Data(json.utf8))
        let face = try XCTUnwrap(feed.faces?["discord-server-monitor"])
        XCTAssertEqual(face.connection, "reauth")
        XCTAssertEqual(face.connection_note, "Awaiting QR login")
        XCTAssertEqual(face.connectionKey, "desktop.connection_reauth")
        XCTAssertEqual(face.connectionBadge(language: "en-US"), RoutineConnectionBadge(text: "Needs re-login", state: "reauth", actionable: true))

        var connectedFace = face
        connectedFace.connection = "connected"
        XCTAssertEqual(connectedFace.connectionBadge(language: "en-US"), RoutineConnectionBadge(text: "Connected", state: "connected", actionable: false))
        XCTAssertEqual(connectedFace.connectionBadge(language: "zh-CN"), RoutineConnectionBadge(text: "\u{5df2}\u{8fde}\u{63a5}", state: "connected", actionable: false))

        var errorFace = face
        errorFace.connection = "error"
        XCTAssertEqual(errorFace.connectionBadge(language: "en-US"), RoutineConnectionBadge(text: "Connection error", state: "error", actionable: true))

        var disconnectedFace = face
        disconnectedFace.connection = "disconnected"
        XCTAssertEqual(disconnectedFace.connectionBadge(language: "en-US"), RoutineConnectionBadge(text: "Disconnected", state: "disconnected", actionable: true))

        var emptyFace = face
        emptyFace.connection = ""
        XCTAssertNil(emptyFace.connectionKey)
        XCTAssertNil(emptyFace.connectionText)
        XCTAssertNil(emptyFace.connectionBadge(language: "en-US"))

        XCTAssertEqual(L10n.text("desktop.connection_reauth", language: "en-US"), "Needs re-login")
        XCTAssertEqual(L10n.text("desktop.connection_reauth", language: "zh-CN"), "\u{9700}\u{8981}\u{91cd}\u{65b0}\u{767b}\u{5f55}")
    }

    /// FEN-689 / FEN-722: a service whose parts connect separately says which
    /// part works and which waits, in the app's language; connected shows a
    /// quiet non-actionable Connected badge.
    func testConnectionStatusNamesEachPart() throws {
        let json = """
        {"what": "Server and DMs", "state": "active", "connection": "reauth",
         "connection_parts": [{"name": "Bot", "state": "connected"}, {"name": "Personal DMs", "state": "reauth"}]}
        """
        var face = try JSONDecoder().decode(RoutineFace.self, from: Data(json.utf8))
        XCTAssertEqual(face.connectionText(language: "en-US"), "Bot online, Personal DMs awaiting login")
        face.connection_parts = [RoutineConnectionPart(name: "\u{673a}\u{5668}\u{4eba}", state: "connected"),
                                 RoutineConnectionPart(name: "\u{4e2a}\u{4eba}\u{79c1}\u{4fe1}", state: "reauth")]
        XCTAssertEqual(face.connectionText(language: "zh-CN"),
                       "\u{673a}\u{5668}\u{4eba}\u{5728}\u{7ebf}\u{ff0c}\u{4e2a}\u{4eba}\u{79c1}\u{4fe1}\u{5f85}\u{767b}\u{5f55}")
        face.connection_parts = []
        XCTAssertEqual(face.connectionText(language: "en-US"), "Needs re-login")
        face.connection = "connected"
        face.connection_parts = [RoutineConnectionPart(name: "Bot", state: "connected")]
        XCTAssertEqual(face.connectionBadge(language: "en-US"), RoutineConnectionBadge(text: "Connected", state: "connected", actionable: false))
    }

    func testRoutineMessageDecodesNotifyFlag() throws {
        let json = """
        {
          "messages": [
            {"id": 1, "agent": true, "notify": true, "body": "Need your decision"},
            {"id": 2, "agent": true, "notify": false, "body": "Routine update"},
            {"id": 3, "agent": false, "body": "Hi"}
          ],
          "working": false
        }
        """
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: Data(json.utf8))
        let messages = try XCTUnwrap(channel.messages)
        XCTAssertEqual(messages.count, 3)
        XCTAssertEqual(messages[0].notify, true)
        XCTAssertEqual(messages[1].notify, false)
        XCTAssertNil(messages[2].notify)
    }

    @MainActor
    func testNotificationSoundPlaysSameFrameAndUnder50ms() throws {
        let sound = NotificationSound.shared
        sound.reset()
        sound.onPlayForTesting = nil
        sound.prewarm()
        XCTAssertTrue(sound.isPrewarmed)

        let baseline = [
            RoutineMessage(id: 10, body: "History", author: "owner", agent: true, notify: true)
        ]
        // Initial load records baseline without chiming.
        XCTAssertNil(sound.playIfNeeded(project: "fennec", messages: baseline, isInitialLoad: true, enabled: true))

        // Silent owner-agent message must not chime.
        let silent = baseline + [
            RoutineMessage(id: 11, body: "Silent", author: "owner", agent: true, notify: false)
        ]
        XCTAssertNil(sound.playIfNeeded(project: "fennec", messages: silent, isInitialLoad: false, enabled: true))

        // Notifying owner-agent message chimes immediately on the same update under 50 ms.
        let loud = silent + [
            RoutineMessage(id: 12, body: "Decision needed", author: "owner", agent: true, notify: true)
        ]
        let delay = sound.playIfNeeded(project: "fennec", messages: loud, isInitialLoad: false, enabled: true)
        let measured = try XCTUnwrap(delay, "expected prewarmed sound playback to start")
        XCTAssertLessThan(measured, 50.0, "iOS trigger-to-play latency \(measured) ms exceeded 50 ms budget")

        // Same message id must not double-chime.
        XCTAssertNil(sound.playIfNeeded(project: "fennec", messages: loud, isInitialLoad: false, enabled: true))

        // Disabled notification setting suppresses playback.
        let muted = loud + [
            RoutineMessage(id: 13, body: "Muted", author: "owner", agent: true, notify: true)
        ]
        XCTAssertNil(sound.playIfNeeded(project: "fennec", messages: muted, isInitialLoad: false, enabled: false))
        XCTAssertNil(sound.playIfNeeded(project: "fennec", messages: muted, isInitialLoad: false, enabled: true))
        sound.reset()
    }

    func testDecisionProposalKindDecoding() throws {
        let json = """
        {
          "messages": [
            {
              "id": 1,
              "agent": true,
              "body": "Rename the TV in Tailscale.",
              "proposal": {
                "action": "decision",
                "state": "pending",
                "decision": {"number": 9, "ref": "PRI-9", "kind": "action"}
              }
            },
            {
              "id": 2,
              "agent": true,
              "body": "Switch DNS back to AdGuard?",
              "proposal": {
                "action": "decision",
                "state": "pending",
                "decision": {"number": 10, "ref": "PRI-10"}
              }
            }
          ],
          "working": false
        }
        """
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: Data(json.utf8))
        let messages = try XCTUnwrap(channel.messages)
        XCTAssertEqual(messages.count, 2)
        let actionProposal = try XCTUnwrap(messages[0].proposal)
        XCTAssertTrue(actionProposal.isDecision)
        XCTAssertTrue(actionProposal.isActionDecision)
        XCTAssertEqual(actionProposal.decision?.ref, "PRI-9")
        let approveProposal = try XCTUnwrap(messages[1].proposal)
        XCTAssertTrue(approveProposal.isDecision)
        XCTAssertFalse(approveProposal.isActionDecision)
        XCTAssertEqual(approveProposal.decision?.ref, "PRI-10")
    }

    func testReopenSummaryLayoutParsesCompactRowsWithUTF8Offsets() throws {
        let intro = "Today's self-accepted updates are live on main — café ready."
        let item1 = "**BLO-11** · First-paint guard — CI budget check"
        let item2 = "- [BLO-12](fennec://thread/12): Article `JSON-LD` résumé metadata"
        let tail = "No other routine issues."
        let firstBlock = "\(intro)\n\n\(item1)"
        let secondBlock = "\(firstBlock)\n\n\(item2)"
        let body = "\(secondBlock)\n\n\(tail)"
        let end1 = firstBlock.utf8.count
        let end2 = secondBlock.utf8.count
        let json = """
        {
          "messages": [
            {
              "id": 42,
              "agent": true,
              "body": \(String(data: try JSONEncoder().encode(body), encoding: .utf8)!),
              "reviews": [11, 12],
              "review_items": [
                {"number": 11, "end": \(end1), "reopen": true},
                {"number": 12, "end": \(end2), "reopen": true}
              ]
            }
          ],
          "working": false
        }
        """
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: Data(json.utf8))
        let message = try XCTUnwrap(channel.messages?.first)
        let layout = try XCTUnwrap(message.reopenSummaryLayout(projectKey: "BLO"))
        XCTAssertEqual(layout.lead, intro)
        XCTAssertEqual(layout.tail, tail)
        XCTAssertEqual(layout.rows, [
            ReopenSummaryRow(number: 11, reference: "BLO-11", summary: "First-paint guard — CI budget check"),
            ReopenSummaryRow(number: 12, reference: "BLO-12", summary: "Article JSON-LD résumé metadata"),
        ])
    }
}
