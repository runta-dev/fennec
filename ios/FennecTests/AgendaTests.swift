import XCTest
@testable import Fennec

@MainActor
final class AgendaTests: XCTestCase {
    func testArchiveUsesProjectEndpointAndReplacesOnlyConfirmedContent() async throws {
        let store = ProjectStore(core: nil)
        store.knowledgeReader = { path in
            XCTAssertEqual(path, "/v1/projects/example/agenda")
            return Data(#"{"id":"AGENDA","title":"Agenda","sections":[{"title":"Recently done","role":"done","body":"- [x] Shipped"},{"title":"Now","role":"now","body":"- [ ] Next"}]}"#.utf8)
        }
        await store.loadKnowledgeNote("example", "AGENDA")
        XCTAssertEqual(store.knowledgeNote("example", "AGENDA")?.sections?.first?.canArchive, true)
        store.agendaWriter = { path in
            XCTAssertEqual(path, "/v1/projects/example/agenda/archive")
            XCTAssertTrue(store.agendaArchiving.contains("example"))
            return Data(#"{"id":"AGENDA","title":"Agenda","sections":[{"title":"Recently done","role":"done","body":""},{"title":"Now","role":"now","body":"- [ ] Next"}]}"#.utf8)
        }
        try await store.archiveAgenda("example", reduceMotion: true)
        XCTAssertEqual(store.knowledgeNote("example", "AGENDA")?.sections?.first?.canArchive, false)
        XCTAssertEqual(store.knowledgeNote("example", "AGENDA")?.sections?.last?.body, "- [ ] Next")
        XCTAssertTrue(store.agendaArchiving.isEmpty)
    }

    func testArchiveFailureKeepsContentAndAllowsRetry() async throws {
        let store = ProjectStore(core: nil)
        let note = try JSONDecoder().decode(KnowledgeConcept.self, from: Data(#"{"id":"AGENDA","title":"Agenda","sections":[{"title":"Done","role":"done","body":"- [x] Shipped"}]}"#.utf8))
        store.knowledgeNotes["example/AGENDA"] = note
        store.agendaWriter = { _ in throw URLError(.timedOut) }
        do {
            try await store.archiveAgenda("example")
            XCTFail("Expected failure")
        } catch {}
        XCTAssertEqual(store.knowledgeNote("example", "AGENDA"), note)
        XCTAssertTrue(store.agendaArchiving.isEmpty)
    }

    func testArchiveAvailabilityUsesRoleAndContent() {
        XCTAssertFalse(AgendaSection(title: "Recently done", role: "done", body: " \n").canArchive)
        XCTAssertFalse(AgendaSection(title: "Recently done", role: "now", body: "Task").canArchive)
        XCTAssertTrue(AgendaSection(title: "Localized title", role: "done", body: "Task").canArchive)
    }

    func testLegacyAndNewHeadingsOrderAndMapToCanonicalRoles() {
        let sections = [
            AgendaSection(title: "目标", role: "", body: "1. Direction"),
            AgendaSection(title: "最近完成", role: "", body: "- [x] Shipped item"),
            AgendaSection(title: "进行中", role: "", body: "- [ ] Agent work"),
            AgendaSection(title: "接下来", role: "", body: "- [ ] Milestone"),
        ]
        let ordered = AgendaSection.ordered(sections)
        XCTAssertEqual(ordered.map(\.canonicalRole), ["goal", "working", "next", "done"])
        XCTAssertTrue(ordered.last?.canArchive == true)
        XCTAssertEqual(AgendaSection(title: "Goal", role: "", body: "").canonicalRole, "goal")
        XCTAssertEqual(AgendaSection(title: "Goals", role: "", body: "").canonicalRole, "goal")
        XCTAssertEqual(AgendaSection(title: "Recently done", role: "", body: "").canonicalRole, "done")
        XCTAssertEqual(AgendaSection(title: "Working", role: "", body: "").canonicalRole, "working")
        XCTAssertEqual(AgendaSection(title: "Next", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "Upcoming milestones", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "Shipped", role: "", body: "").canonicalRole, "done")
        XCTAssertEqual(AgendaSection(title: "进行中", role: "", body: "").canonicalRole, "working")
        XCTAssertEqual(AgendaSection(title: "后续里程碑", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "已交付", role: "", body: "").canonicalRole, "done")
        XCTAssertFalse(ordered[0].displayTitle.isEmpty)
        XCTAssertNotEqual(ordered[0].displayTitle, "desktop.agenda_section_goal")
        XCTAssertNotEqual(ordered[1].displayTitle, "desktop.agenda_section_working")
        XCTAssertNotEqual(ordered[3].displayTitle, "desktop.agenda_section_done")
    }

    func testAgendaLineParsesTopLevelAndNestedItemsAndChannelQuote() {
        let body = """
        Summary line

        - [ ] Ship Apple Sign-In in production
          - [x] Verify [docs](https://example.com/apple) (FEN-6)
        - Plain bullet
        """
        let lines = AgendaLine.parse(body)
        XCTAssertEqual(lines, [
            .text("Summary line"),
            .item(depth: 0, check: false, text: "Ship Apple Sign-In in production"),
            .item(depth: 1, check: true, text: "Verify [docs](https://example.com/apple) (FEN-6)"),
            .item(depth: 0, check: nil, text: "Plain bullet"),
        ])
        let quote = ChannelReplyQuote(text: channelPlainText("Ship Apple Sign-In in production"))
        XCTAssertNil(quote.messageID)
        XCTAssertEqual(quote.body, "Ship Apple Sign-In in production")
    }

    func testRoadmapThreadReferenceParsing() {
        XCTAssertEqual(
            AgendaThread.parse("Retry stalled dispatch (FEN-814)"),
            AgendaThread(text: "Retry stalled dispatch", reference: "FEN-814", number: 814)
        )
        XCTAssertNil(AgendaThread.parse("No thread reference"))
    }

    func testWorkingSectionPropagatesParentSpinnerAndSortsRunningThenRecent() {
        let body = """
        - [ ] Older idle
          - [ ] Idle child (FEN-20)
        - [ ] Newer idle
          - [x] Done child (FEN-21)
        - [ ] Running parent
          - [x] Older done (FEN-22)
          - [ ] Newer review (FEN-23)
          - [ ] Running child (FEN-24)
        - [ ] Untimed idle
        """
        let lines = AgendaLine.parse(body)
        let requests = [
            BoardRequest(number: 20, title: "Idle", status: "review", updated: "2026-12-04T08:00:00Z"),
            BoardRequest(number: 21, title: "Done", status: "resolved", updated: "2026-12-04T11:00:00Z"),
            BoardRequest(number: 22, title: "Old done", status: "resolved", updated: "2026-12-04T09:00:00Z"),
            BoardRequest(number: 23, title: "Review", status: "review", updated: "2026-12-04T12:00:00Z"),
            BoardRequest(number: 24, title: "Active", status: "working", updated: "2026-12-04T10:00:00Z"),
        ]
        let working = AgendaDisplayRow.build(lines: lines, role: "working", requests: requests, lineTimes: [:])
        let workingTexts = working.compactMap { row -> String? in
            if case let .item(_, _, text) = row.line { return text }
            return nil
        }
        XCTAssertEqual(workingTexts, [
            "Running parent",
            "Running child (FEN-24)",
            "Newer review (FEN-23)",
            "Older done (FEN-22)",
            "Newer idle",
            "Done child (FEN-21)",
            "Older idle",
            "Idle child (FEN-20)",
            "Untimed idle",
        ])
        XCTAssertTrue(working[0].isRunning, "parent with running child shows spinner")
        XCTAssertTrue(working[1].isRunning, "running child shows spinner")
        XCTAssertFalse(working[4].isRunning, "idle parent does not show spinner")

        let next = AgendaDisplayRow.build(lines: lines, role: "next", requests: requests, lineTimes: [:])
        let nextTexts = next.compactMap { row -> String? in
            if case let .item(_, _, text) = row.line { return text }
            return nil
        }
        XCTAssertEqual(nextTexts.first, "Older idle", "Next section keeps written order")
    }
}
