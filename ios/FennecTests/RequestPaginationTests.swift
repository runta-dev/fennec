import XCTest
@testable import Fennec

@MainActor
final class RequestPaginationTests: XCTestCase {
    func testFirstScreenAndDonePagination() async throws {
        let store = WorkspaceStore(core: nil)
        var calls: [String] = []
        store.boardCaller = { method, path, _ in
            if path == "/v1/telemetry/preferences" {
                return Data("{}".utf8)
            }
            calls.append("\(method) \(path)")
            if path == "/v1/workspaces/p/requests?view=mobile&paged=1&done_limit=\(WorkspaceStore.initialDoneLimit)" {
                return Data(#"""
                {
                  "items": [
                    {"number": 100, "title": "Active", "status": "working", "updated": "2026-12-04T04:00:00Z"},
                    {"number": 99, "title": "Recent Done", "status": "resolved", "updated": "2026-12-04T03:00:00Z"}
                  ],
                  "done_total": 3,
                  "done_next": 1,
                  "has_more_done": true
                }
                """#.utf8)
            }
            if path == "/v1/workspaces/p/requests?view=mobile&paged=1&status=resolved&offset=1&limit=\(WorkspaceStore.moreDonePageSize)" {
                return Data(#"""
                {
                  "items": [
                    {"number": 98, "title": "Older Done 1", "status": "resolved", "updated": "2026-12-04T02:00:00Z"},
                    {"number": 97, "title": "Older Done 2", "status": "resolved", "updated": "2026-12-04T01:00:00Z"}
                  ],
                  "done_total": 3,
                  "has_more_done": false
                }
                """#.utf8)
            }
            throw URLError(.badURL)
        }

        try await store.loadRequests("p")
        XCTAssertEqual(store.list("p").map(\.number), [100, 99])
        XCTAssertEqual(store.doneCount("p"), 3)
        XCTAssertTrue(store.hasMoreDoneRequests("p"))

        await store.loadMoreDone("p")
        XCTAssertEqual(Set(store.list("p").map(\.number)), Set([100, 99, 98, 97]))
        XCTAssertEqual(store.doneCount("p"), 3)
        XCTAssertFalse(store.hasMoreDoneRequests("p"))

        // Subsequent first-screen refresh preserves older done rows already loaded.
        try await store.loadRequests("p")
        XCTAssertEqual(Set(store.list("p").map(\.number)), Set([100, 99, 98, 97]))
        XCTAssertFalse(store.hasMoreDoneRequests("p"))
        XCTAssertEqual(calls.count, 3)
    }

    func testLegacyServerArrayResponseRemainsCompatible() async throws {
        let store = WorkspaceStore(core: nil)
        store.boardCaller = { _, _, _ in
            Data(#"""
            [
              {"number": 10, "title": "Active", "status": "you"},
              {"number": 9, "title": "Done", "status": "resolved"}
            ]
            """#.utf8)
        }

        try await store.loadRequests("legacy")
        XCTAssertEqual(store.list("legacy").map(\.number), [10, 9])
        XCTAssertEqual(store.doneCount("legacy"), 1)
        XCTAssertFalse(store.hasMoreDoneRequests("legacy"))
    }

    func testPerfFixtureBoardServesPagedRequests() async throws {
        let board = PerfFixtureBoard.makeRealisticAccountFixture(workspaces: 2, threads: 60, channelMessages: 20)
        let store = WorkspaceStore(core: nil)
        board.attach(to: store)

        try await store.loadRequests(board.primaryWorkspace)
        let firstLoaded = store.list(board.primaryWorkspace)
        let firstActive = firstLoaded.filter { $0.status_ != .resolved }
        let firstDone = firstLoaded.filter { $0.status_ == .resolved }
        XCTAssertEqual(firstActive.count, 30)
        XCTAssertEqual(firstDone.count, WorkspaceStore.initialDoneLimit)
        XCTAssertEqual(store.doneCount(board.primaryWorkspace), 30)
        XCTAssertTrue(store.hasMoreDoneRequests(board.primaryWorkspace))

        await store.loadMoreDone(board.primaryWorkspace)
        let afterMore = store.list(board.primaryWorkspace)
        XCTAssertEqual(afterMore.filter { $0.status_ == .resolved }.count, 30)
        XCTAssertFalse(store.hasMoreDoneRequests(board.primaryWorkspace))
    }
}
