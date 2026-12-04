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
            AgendaSection(title: "目标", role: "", body: "- Direction"),
            AgendaSection(title: "最近完成", role: "", body: "- [x] Shipped item"),
            AgendaSection(title: "进行中", role: "", body: "- [ ] Agent work"),
            AgendaSection(title: "现在", role: "", body: "- [ ] Priority"),
            AgendaSection(title: "接下来", role: "", body: "- [ ] Milestone"),
            AgendaSection(title: "以后", role: "", body: "- Later"),
        ]
        let ordered = AgendaSection.ordered(sections)
        XCTAssertEqual(ordered.map(\.canonicalRole), ["now", "goal", "working", "next", "later", "done"])
        XCTAssertTrue(ordered.last?.canArchive == true)
        XCTAssertEqual(AgendaSection(title: "Goal", role: "", body: "").canonicalRole, "goal")
        XCTAssertEqual(AgendaSection(title: "Recently done", role: "", body: "").canonicalRole, "done")
        XCTAssertEqual(AgendaSection(title: "Now", role: "", body: "").canonicalRole, "now")
        XCTAssertEqual(AgendaSection(title: "Working", role: "", body: "").canonicalRole, "working")
        XCTAssertEqual(AgendaSection(title: "Next", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "Later", role: "", body: "").canonicalRole, "later")
        XCTAssertEqual(AgendaSection(title: "Goals", role: "", body: "").canonicalRole, "goal")
        XCTAssertEqual(AgendaSection(title: "Priorities", role: "", body: "").canonicalRole, "now")
        XCTAssertEqual(AgendaSection(title: "Upcoming milestones", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "Backlog", role: "", body: "").canonicalRole, "later")
        XCTAssertEqual(AgendaSection(title: "Deferred", role: "", body: "").canonicalRole, "later")
        XCTAssertEqual(AgendaSection(title: "Shipped", role: "", body: "").canonicalRole, "done")
        XCTAssertEqual(AgendaSection(title: "当前优先级", role: "", body: "").canonicalRole, "now")
        XCTAssertEqual(AgendaSection(title: "进行中", role: "", body: "").canonicalRole, "working")
        XCTAssertEqual(AgendaSection(title: "后续里程碑", role: "", body: "").canonicalRole, "next")
        XCTAssertEqual(AgendaSection(title: "暂缓", role: "", body: "").canonicalRole, "later")
        XCTAssertEqual(AgendaSection(title: "已交付", role: "", body: "").canonicalRole, "done")
        XCTAssertFalse(ordered[0].displayTitle.isEmpty)
        XCTAssertNotEqual(ordered[0].displayTitle, "desktop.agenda_section_goal")
        XCTAssertNotEqual(ordered[2].displayTitle, "desktop.agenda_section_working")
        XCTAssertNotEqual(ordered[5].displayTitle, "desktop.agenda_section_done")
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

    func testRoadmapKeyResultsAndThreadsKeepReadableLines() {
        let dated = AgendaSection(title: "OKR (12-04 → 12-17)", role: "now", body: "")
        XCTAssertEqual(dated.displayTitle, "OKR")
        let result = AgendaKeyResult(
            id: "O1·KR1", title: "Rescues", line: "KR1 Rescues: 3 → 1 (baseline: 5)",
            current: "3", target: "1", progress: 0.5, done: false
        )
        XCTAssertEqual(result.displayLine, "O1·KR1 Rescues: 3 → 1 (baseline: 5)")
        XCTAssertEqual(
            AgendaThread.parse("Retry stalled dispatch (FEN-814)"),
            AgendaThread(text: "Retry stalled dispatch", reference: "FEN-814", number: 814)
        )
        XCTAssertNil(AgendaThread.parse("No thread reference"))
    }

    func testOkrTreeNestsInitiativesShippedUnlinkedAndBacklog() {
        let sections = [
            AgendaSection(
                title: "OKR",
                role: "now",
                body: "",
                objectives: [
                    AgendaObjective(id: "O1", title: "Reliable work", results: [
                        AgendaKeyResult(id: "O1·KR1", title: "Rescues", line: "KR1 Rescues: 3 → 1", current: "3", target: "1", progress: 0.5, done: false),
                        AgendaKeyResult(id: "O1·KR2", title: "Recovery verified", line: "KR2 Recovery verified", current: nil, target: nil, progress: nil, done: true),
                    ])
                ]
            ),
            AgendaSection(
                title: "Working",
                role: "working",
                body: "- [ ] [O1·KR1] Retry work\n  - [ ] Implement retry (FEN-814)\n- [ ] Orphan initiative\n"
            ),
            AgendaSection(
                title: "Next",
                role: "next",
                body: "- [ ] [O1·KR1] Add monitor\n"
            ),
            AgendaSection(
                title: "Backlog",
                role: "later",
                body: "- [ ] [O1·KR2] Later polish\n"
            ),
            AgendaSection(
                title: "Shipped",
                role: "done",
                body: "- [x] [O1·KR1] First recovery fix\n  - [x] Shipped thread (FEN-800)\n"
            ),
        ]
        let tree = try? XCTUnwrap(OkrTree.build(sections: sections))
        XCTAssertEqual(tree?.objectives.count, 1)
        XCTAssertEqual(tree?.byKR["O1·KR1"]?.map(\.title), ["Retry work", "Add monitor"])
        XCTAssertEqual(tree?.byKR["O1·KR1"]?.map(\.status), [.working, .next])
        XCTAssertEqual(tree?.byKR["O1·KR1"]?.first?.threads.first?.thread?.reference, "FEN-814")
        XCTAssertEqual(tree?.shippedByKR["O1·KR1"]?.map(\.title), ["First recovery fix"])
        XCTAssertEqual(tree?.unlinkedActive.map(\.title), ["Orphan initiative"])
        XCTAssertEqual(tree?.backlog.map(\.title), ["Later polish"])
        XCTAssertEqual(tree?.hasShipped, true)
    }
}
