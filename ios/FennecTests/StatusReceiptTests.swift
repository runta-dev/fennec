import XCTest
@testable import Fennec

@MainActor
final class StatusReceiptTests: XCTestCase {
    private func store() throws -> WorkspaceStore {
        let store = WorkspaceStore(core: nil)
        let request = try JSONDecoder().decode(BoardRequest.self, from: Data(#"{"number":1,"title":"A thread","status":"you","messages":[{"id":1,"body":"Keep this history"}]}"#.utf8))
        store.requests["workspace"] = [request]
        store.threads["workspace/1"] = request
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
            XCTAssertTrue(store.pendingStatus.contains("workspace/1"))
            let status = method == "POST" ? "resolved" : "you"
            return Data("{\"number\":1,\"title\":\"A thread\",\"status\":\"\(status)\",\"updated\":\"2026-12-02T20:00:00Z\"}".utf8)
        }
        await store.markDone("workspace", 1)
        XCTAssertEqual(store.thread("workspace", 1)?.status, "resolved")
        await store.reopen("workspace", 1)
        XCTAssertEqual(store.thread("workspace", 1)?.status, "you")
        XCTAssertEqual(store.thread("workspace", 1)?.messages?.first?.body, "Keep this history")
        XCTAssertEqual(store.list("workspace").first?.status, "you")
        XCTAssertTrue(store.pendingStatus.isEmpty)
        XCTAssertEqual(calls, ["POST /v1/workspaces/workspace/requests/1/actions?receipt=1", "PATCH /v1/workspaces/workspace/requests/1?receipt=1"])
    }

    func testFailedOrInvalidReceiptRollsBack() async throws {
        for response in ["failure", "{}", #"{"number":2,"title":"Wrong thread","status":"resolved"}"#] {
            let store = try store()
            store.boardCaller = { _, _, _ in
                if response == "failure" { throw URLError(.notConnectedToInternet) }
                return Data(response.utf8)
            }
            await store.markDone("workspace", 1)
            XCTAssertEqual(store.thread("workspace", 1)?.status, "you")
            XCTAssertEqual(store.list("workspace").first?.status, "you")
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
        async let first: Void = store.loadThread("workspace", 1)
        async let second: Void = store.loadThread("workspace", 1)
        _ = await (first, second)
        XCTAssertEqual(calls, 1)
        XCTAssertEqual(store.thread("workspace", 1)?.messages?.first?.body, "Loaded")
        await store.loadThread("workspace", 1)
        XCTAssertEqual(calls, 2)
    }
}
