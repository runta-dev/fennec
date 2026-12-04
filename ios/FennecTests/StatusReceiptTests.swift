import XCTest
@testable import Fennec

@MainActor
final class StatusReceiptTests: XCTestCase {
    private func store() throws -> ProjectStore {
        let store = ProjectStore(core: nil)
        let request = try JSONDecoder().decode(BoardRequest.self, from: Data(#"{"number":1,"title":"A thread","status":"you","messages":[{"id":1,"body":"Keep this history"}]}"#.utf8))
        store.requests["project"] = [request]
        store.threads["project/1"] = request
        return store
    }

    func testStatusUsesOneConfirmedMutationAndPreservesHistory() async throws {
        let store = try store()
        var calls: [String] = []
        store.boardCaller = { method, path, _ in
            // The store syncs telemetry preferences with its first board call
            // (40c09372); this test counts only its own calls (FEN-828).
            if path == "/v1/telemetry/preferences" { return Data("{}".utf8) }
            calls.append("\(method) \(path)")
            XCTAssertTrue(store.pendingStatus.contains("project/1"))
            let status = method == "POST" ? "resolved" : "you"
            return Data("{\"number\":1,\"title\":\"A thread\",\"status\":\"\(status)\",\"updated\":\"2026-12-02T20:00:00Z\"}".utf8)
        }
        await store.markDone("project", 1)
        XCTAssertEqual(store.thread("project", 1)?.status, "resolved")
        await store.reopen("project", 1)
        XCTAssertEqual(store.thread("project", 1)?.status, "you")
        XCTAssertEqual(store.thread("project", 1)?.messages?.first?.body, "Keep this history")
        XCTAssertEqual(store.list("project").first?.status, "you")
        XCTAssertTrue(store.pendingStatus.isEmpty)
        XCTAssertEqual(calls, ["POST /v1/projects/project/requests/1/actions?receipt=1", "PATCH /v1/projects/project/requests/1?receipt=1"])
    }

    func testFailedOrInvalidReceiptRollsBack() async throws {
        for response in ["failure", "{}", #"{"number":2,"title":"Wrong thread","status":"resolved"}"#] {
            let store = try store()
            store.boardCaller = { _, _, _ in
                if response == "failure" { throw URLError(.notConnectedToInternet) }
                return Data(response.utf8)
            }
            await store.markDone("project", 1)
            XCTAssertEqual(store.thread("project", 1)?.status, "you")
            XCTAssertEqual(store.list("project").first?.status, "you")
            XCTAssertTrue(store.pendingStatus.isEmpty)
            XCTAssertNil(store.justResolved)
            XCTAssertNotNil(store.actionError)
        }
    }

    func testConcurrentThreadReadsShareOneRequest() async throws {
        let store = try store()
        var calls = 0
        store.boardCaller = { _, path, _ in
            // The store syncs telemetry preferences with its first board call
            // (40c09372); this test counts only its own calls (FEN-828).
            if path == "/v1/telemetry/preferences" { return Data("{}".utf8) }
            calls += 1
            try await Task.sleep(for: .milliseconds(30))
            return Data(#"{"number":1,"title":"A thread","status":"review","messages":[{"id":1,"body":"Loaded"}]}"#.utf8)
        }
        async let first: Void = store.loadThread("project", 1)
        async let second: Void = store.loadThread("project", 1)
        _ = await (first, second)
        XCTAssertEqual(calls, 1)
        XCTAssertEqual(store.thread("project", 1)?.messages?.first?.body, "Loaded")
        await store.loadThread("project", 1)
        XCTAssertEqual(calls, 2)
    }
}
