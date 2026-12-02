import XCTest
@testable import Fennec

@MainActor
final class AgendaTests: XCTestCase {
    func testArchiveUsesProjectEndpointAndReplacesOnlyConfirmedContent() async throws {
        let store = QueueStore(core: nil)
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
        let store = QueueStore(core: nil)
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
}
