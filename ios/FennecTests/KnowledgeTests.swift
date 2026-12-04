import XCTest
@testable import Fennec

@MainActor
final class KnowledgeTests: XCTestCase {
    func testFirstPageDoesNotReadAheadOrFetchBodies() async {
        let store = ProjectStore(core: nil)
        var paths: [String] = []
        store.knowledgeReader = { path in
            paths.append(path)
            return Data(#"{"items":[{"id":"one","title":"One","type":"decision"}],"next":40}"#.utf8)
        }
        await store.loadKnowledge("project")
        XCTAssertEqual(paths, ["/v1/projects/project/knowledge/index"])
        XCTAssertEqual(store.knowledge["project"]?.first?.type, "decision")
        XCTAssertNil(store.knowledge["project"]?.first?.body)
        XCTAssertEqual(store.knowledgeNext["project"], 40)
        XCTAssertTrue(store.knowledgeNotes.isEmpty)
        XCTAssertFalse(store.knowledgeLoading.contains("project"))
    }

    func testPagingFailureKeepsRowsAndRetriesSameOffset() async {
        let store = ProjectStore(core: nil)
        var paths: [String] = []
        var fail = true
        store.knowledgeReader = { path in
            paths.append(path)
            if path.hasSuffix("/40") {
                if fail { throw URLError(.timedOut) }
                return Data(#"{"items":[{"id":"one","title":"Updated"},{"id":"two","title":"Two"}]}"#.utf8)
            }
            return Data(#"{"items":[{"id":"one","title":"One"}],"next":40}"#.utf8)
        }
        await store.loadKnowledge("project")
        await store.loadKnowledge("project", more: true)
        XCTAssertEqual(store.knowledge["project"]?.count, 1)
        XCTAssertTrue(store.knowledgeFailed.contains("project"))
        XCTAssertTrue(store.knowledgeRetryMore.contains("project"))
        XCTAssertFalse(store.knowledgeLoading.contains("project"))
        fail = false
        await store.loadKnowledge("project", more: true)
        await store.loadKnowledge("project", more: true)
        XCTAssertEqual(paths, ["/v1/projects/project/knowledge/index", "/v1/projects/project/knowledge/index/40", "/v1/projects/project/knowledge/index/40"])
        XCTAssertEqual(store.knowledge["project"]?.map(\.title), ["Updated", "Two"])
        XCTAssertFalse(store.knowledgeFailed.contains("project"))
        XCTAssertEqual(store.knowledgeNext["project"], 0)
    }

    func testInitialFailureAndEmptyRetryEndSkeleton() async {
        let store = ProjectStore(core: nil)
        store.knowledgeReader = { _ in throw URLError(.timedOut) }
        await store.loadKnowledge("project")
        XCTAssertTrue(store.knowledgeFailed.contains("project"))
        XCTAssertFalse(store.knowledgeLoading.contains("project"))
        XCTAssertNil(store.knowledge["project"])
        store.knowledgeReader = { _ in Data(#"{"items":[]}"#.utf8) }
        await store.loadKnowledge("project")
        XCTAssertEqual(store.knowledge["project"]?.count, 0)
        XCTAssertFalse(store.knowledgeFailed.contains("project"))
        await store.loadKnowledge("project", more: true)
        XCTAssertFalse(store.knowledgeLoading.contains("project"))
    }

    func testFailedRefreshRetriesFirstPageEvenWithCachedRows() async {
        let store = ProjectStore(core: nil)
        store.knowledge["project"] = [KnowledgeConcept(id: "old", title: "Old")]
        store.knowledgeNext["project"] = 40
        store.knowledgeReader = { _ in throw URLError(.timedOut) }
        await store.loadKnowledge("project")
        XCTAssertFalse(store.knowledgeRetryMore.contains("project"))
        store.knowledgeReader = { path in
            XCTAssertEqual(path, "/v1/projects/project/knowledge/index")
            return Data(#"{"items":[]}"#.utf8)
        }
        await store.loadKnowledge("project", more: store.knowledgeRetryMore.contains("project"))
        XCTAssertEqual(store.knowledge["project"]?.count, 0)
    }

    func testNoteFailureIsIsolatedAndRetryFetchesBody() async {
        let store = ProjectStore(core: nil)
        store.knowledge["project"] = [KnowledgeConcept(id: "decisions/one", title: "One")]
        store.knowledgeReader = { _ in throw URLError(.cannotDecodeContentData) }
        await store.loadKnowledgeNote("project", "decisions/one")
        XCTAssertTrue(store.knowledgeNoteFailed.contains("project/decisions/one"))
        XCTAssertTrue(store.knowledgeFailed.isEmpty)
        XCTAssertEqual(store.knowledge["project"]?.count, 1)
        store.knowledgeReader = { path in
            XCTAssertEqual(path, "/v1/projects/project/knowledge/doc/decisions/one")
            return Data(#"{"id":"decisions/one","title":"One","body":"Full note"}"#.utf8)
        }
        await store.loadKnowledgeNote("project", "decisions/one")
        XCTAssertEqual(store.knowledgeNote("project", "decisions/one")?.body, "Full note")
        XCTAssertTrue(store.knowledgeNoteFailed.isEmpty)
        XCTAssertTrue(store.knowledgeNoteLoading.isEmpty)
        XCTAssertNil(store.knowledgeNote("other", "decisions/one"))
    }

    func testSlowFirstPageAndDuplicateRequests() async throws {
        let store = ProjectStore(core: nil)
        let items = (0..<40).map { KnowledgeConcept(id: "note-\($0)", title: "Note \($0)", description: String(repeating: "summary ", count: 20)) }
        let data = try JSONSerialization.data(withJSONObject: ["items": try JSONSerialization.jsonObject(with: JSONEncoder().encode(items)), "next": 40])
        var calls = 0
        store.knowledgeReader = { _ in
            calls += 1
            try await Task.sleep(for: .seconds(0.5 + Double(data.count) / 30_000))
            return data
        }
        let started = Date()
        async let first: Void = store.loadKnowledge("project")
        async let second: Void = store.loadKnowledge("project")
        _ = await (first, second)
        let elapsed = Date().timeIntervalSince(started)
        print("FEN517 simulated 30000 B/s + 500 ms latency, bytes=\(data.count), list-ready seconds=\(elapsed)")
        XCTAssertLessThan(elapsed, 2)
        XCTAssertEqual(calls, 1)
        XCTAssertEqual(store.knowledge["project"]?.count, 40)
    }

    func testNonAdvancingPageStopsWithRetry() async {
        let store = ProjectStore(core: nil)
        store.knowledgeNext["project"] = 40
        store.knowledgeReader = { _ in Data(#"{"items":[],"next":40}"#.utf8) }
        await store.loadKnowledge("project", more: true)
        XCTAssertTrue(store.knowledgeFailed.contains("project"))
        XCTAssertFalse(store.knowledgeLoading.contains("project"))
    }

    /// FEN-608: the agent that works for the person reads as "Fennec", never "owner agent".
    func testActorNamesReadAsTheUserSeesThem() {
        for recorded in ["owner agent", "Owner agent", "owner", "fennec", " fennec "] {
            XCTAssertEqual(ActorName.display(recorded), "Fennec", recorded)
        }
        XCTAssertEqual(ActorName.display("claude (DEE-2)"), "Claude Code")
        XCTAssertEqual(ActorName.display("codex"), "Codex")
        XCTAssertEqual(ActorName.display("human:shiqimei"), "shiqimei")
        XCTAssertEqual(ActorName.display("shiqimei"), "shiqimei")
    }
}
