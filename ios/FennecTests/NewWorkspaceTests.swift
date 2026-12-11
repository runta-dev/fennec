import XCTest
@testable import Fennec

@MainActor
final class NewWorkspaceTests: XCTestCase {
    func testNewWorkspaceBodyUsesReadyAgentsInOrderWithoutDuplicates() {
        let body = WorkspaceStore.newWorkspaceBody(
            name: "Mobile",
            key: "MOB",
            repository: "runta-dev/fennec",
            org: "runta",
            readyAgents: ["codex", "kimi", "", "codex", "claude"]
        )
        XCTAssertEqual(body["name"] as? String, "Mobile")
        XCTAssertEqual(body["key"] as? String, "MOB")
        XCTAssertEqual(body["repository"] as? String, "runta-dev/fennec")
        XCTAssertEqual(body["org"] as? String, "runta")
        XCTAssertEqual(body["agents"] as? [String], ["codex", "kimi", "claude"])
        let workers = body["workers"] as? [[String: Any]] ?? []
        XCTAssertEqual(workers.compactMap { $0["agent"] as? String }, ["codex", "kimi", "claude"])
        XCTAssertTrue(workers.allSatisfy { ($0["on"] as? Bool) == true && ($0["model"] as? String) == "" })
    }

    func testNewWorkspaceBodyFallsBackToClaudeWhenNoReadyAgents() {
        let body = WorkspaceStore.newWorkspaceBody(
            name: "Mobile",
            key: "",
            repository: "",
            org: "",
            readyAgents: []
        )
        XCTAssertNil(body["key"])
        XCTAssertNil(body["agents"])
        let workers = body["workers"] as? [[String: Any]] ?? []
        XCTAssertEqual(workers.count, 1)
        XCTAssertEqual(workers.first?["agent"] as? String, "claude")
        XCTAssertEqual(workers.first?["model"] as? String, "")
        XCTAssertEqual(workers.first?["on"] as? Bool, true)
    }

    func testCreateReadsBoardAgentsEndpointAndLeavesExistingWorkspacesUntouched() async {
        let store = WorkspaceStore(core: nil)
        let existing = BoardWorkspace(id: "existing", key: "EXT", name: "Existing", workers: [BoardWorker(agent: "claude")])
        store.workspaces = [existing]

        var calls: [(String, String)] = []
        var postedAgents: [String]?
        var postedWorkers: [String] = []
        store.boardCaller = { method, path, body in
            // The store syncs telemetry preferences with its first board call
            // (40c09372); this test counts only its own calls (FEN-828).
            if path == "/v1/telemetry/preferences" { return Data("{}".utf8) }
            calls.append((method, path))
            if method == "GET", path == "/v1/agents" {
                return Data(#"{"agents":[{"agent":"codex","models":[]},{"agent":"claude","models":[]},{"agent":"kimi","models":[]}]}"#.utf8)
            }
            if method == "POST", path == "/v1/workspaces", let dict = body as? [String: Any] {
                postedAgents = dict["agents"] as? [String]
                let workers = dict["workers"] as? [[String: Any]] ?? []
                postedWorkers = workers.compactMap { $0["agent"] as? String }
                return Data(#"{"id":"mobile","key":"MOB","name":"Mobile","agents":["codex","claude","kimi"],"workers":[{"agent":"codex","on":true},{"agent":"claude","on":true},{"agent":"kimi","on":true}]}"#.utf8)
            }
            if method == "GET", path == "/v1/workspaces/mobile/requests?view=mobile&paged=1&done_limit=\(WorkspaceStore.initialDoneLimit)" {
                return Data("[]".utf8)
            }
            throw URLError(.badURL)
        }

        let created = await store.create(name: "Mobile", key: "MOB", repository: "", org: "")
        XCTAssertEqual(calls.map { "\($0.0) \($0.1)" }, [
            "GET /v1/agents",
            "POST /v1/workspaces",
            "GET /v1/workspaces/mobile/requests?view=mobile&paged=1&done_limit=\(WorkspaceStore.initialDoneLimit)",
        ])
        XCTAssertEqual(postedAgents, ["codex", "claude", "kimi"])
        XCTAssertEqual(postedWorkers, ["codex", "claude", "kimi"])
        XCTAssertEqual(created?.pool, [.codex, .claudeCode, .kimiCode])
        XCTAssertEqual(store.workspace("existing")?.pool, [.claudeCode])
        XCTAssertNil(store.workspace("existing")?.agents)
    }

    func testCreateFallsBackToClaudeWhenAgentsEndpointFails() async {
        let store = WorkspaceStore(core: nil)
        var postedAgentsKeyPresent = false
        var postedWorkers: [String] = []
        store.boardCaller = { method, path, body in
            if method == "GET", path == "/v1/agents" {
                throw URLError(.timedOut)
            }
            if method == "POST", path == "/v1/workspaces", let dict = body as? [String: Any] {
                postedAgentsKeyPresent = dict["agents"] != nil
                let workers = dict["workers"] as? [[String: Any]] ?? []
                postedWorkers = workers.compactMap { $0["agent"] as? String }
                return Data(#"{"id":"fallback","key":"FAL","name":"Fallback","workers":[{"agent":"claude","on":true}]}"#.utf8)
            }
            if method == "GET", path == "/v1/workspaces/fallback/requests?view=mobile&paged=1&done_limit=\(WorkspaceStore.initialDoneLimit)" {
                return Data("[]".utf8)
            }
            throw URLError(.badURL)
        }

        let created = await store.create(name: "Fallback", key: "FAL", repository: "", org: "")
        XCTAssertFalse(postedAgentsKeyPresent)
        XCTAssertEqual(postedWorkers, ["claude"])
        XCTAssertEqual(created?.pool, [.claudeCode])
    }

    func testCreateFallsBackToClaudeWhenAgentsListIsEmpty() async {
        let store = WorkspaceStore(core: nil)
        var postedAgentsKeyPresent = false
        var postedWorkers: [String] = []
        store.boardCaller = { method, path, body in
            if method == "GET", path == "/v1/agents" {
                return Data(#"{"agents":[]}"#.utf8)
            }
            if method == "POST", path == "/v1/workspaces", let dict = body as? [String: Any] {
                postedAgentsKeyPresent = dict["agents"] != nil
                let workers = dict["workers"] as? [[String: Any]] ?? []
                postedWorkers = workers.compactMap { $0["agent"] as? String }
                return Data(#"{"id":"empty","key":"EMP","name":"Empty","workers":[{"agent":"claude","on":true}]}"#.utf8)
            }
            if method == "GET", path == "/v1/workspaces/empty/requests?view=mobile&paged=1&done_limit=\(WorkspaceStore.initialDoneLimit)" {
                return Data("[]".utf8)
            }
            throw URLError(.badURL)
        }

        let created = await store.create(name: "Empty", key: "EMP", repository: "", org: "")
        XCTAssertFalse(postedAgentsKeyPresent)
        XCTAssertEqual(postedWorkers, ["claude"])
        XCTAssertEqual(created?.pool, [.claudeCode])
    }
}
