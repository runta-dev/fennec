import XCTest
@testable import Fennec

/// FEN-650: Settings reads the models Fennec replies on from the board and
/// saves a new order there.
@MainActor
final class ModelOrderTests: XCTestCase {
    func testReadsAndSavesTheOrder() async throws {
        let store = WorkspaceStore(core: nil)
        var calls: [(String, String, [String])] = []
        store.boardCaller = { method, path, body in
            // The store syncs telemetry preferences with its first board call
            // (40c09372); this test counts only its own calls (FEN-828).
            if path == "/v1/telemetry/preferences" { return Data("{}".utf8) }
            let providers = (body as? [String: [String]])?["providers"] ?? []
            calls.append((method, path, providers))
            let order = providers.isEmpty ? ["claude", "codex"] : providers
            let rows = order.map { #"{"provider":"\#($0)","provider_name":"\#($0)","model":"\#($0)/m","model_name":"M"}"# }
            return Data(#"{"models":[\#(rows.joined(separator: ","))],"in_use":{"model":"codex/m"},"custom":true}"#.utf8)
        }
        let list = try await store.modelOrder()
        XCTAssertEqual(list.models.map(\.provider), ["claude", "codex"])
        XCTAssertEqual(list.in_use?.model, "codex/m")
        let saved = try await store.saveModelOrder(["codex", "claude"])
        XCTAssertEqual(saved.models.map(\.provider), ["codex", "claude"])
        XCTAssertEqual(calls.map { "\($0.0) \($0.1)" }, ["GET /v1/model_order", "POST /v1/model_order"])
        XCTAssertEqual(calls.last?.2, ["codex", "claude"])
    }

    func testDemoOrderMovesProviders() {
        let ordered = ModelOrderList.demo.ordered(["cursor"])
        XCTAssertEqual(ordered.models.map(\.provider), ["cursor", "claude", "codex"])
    }
}
