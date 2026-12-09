import XCTest
@testable import Fennec

/// FEN-1272: what a version that said "project" kept on the phone is still
/// there, under the workspace names, after the update.
final class LegacyProjectStateTests: XCTestCase {
    private var suite = ""
    private var defaults: UserDefaults!
    private var caches: URL!

    override func setUpWithError() throws {
        suite = "legacy-project-state-\(UUID().uuidString)"
        defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        caches = FileManager.default.temporaryDirectory.appending(path: suite)
        try FileManager.default.createDirectory(at: caches, withIntermediateDirectories: true)
    }

    override func tearDown() {
        defaults.removePersistentDomain(forName: suite)
        try? FileManager.default.removeItem(at: caches)
    }

    func testSelectionTimeZoneAndAgentPicksMoveToTheWorkspaceKeys() {
        defaults.set("fennec-c98514", forKey: "projects.selected")
        defaults.set("Asia/Singapore", forKey: "projects.timeZone")
        defaults.set(#"{"fennec-c98514":"codex"}"#, forKey: "newRequestAgentByProject")

        LegacyProjectState.migrate(defaults: defaults, caches: caches)
        LegacyProjectState.migrate(defaults: defaults, caches: caches)

        XCTAssertEqual(defaults.string(forKey: "workspaces.selected"), "fennec-c98514")
        XCTAssertEqual(defaults.string(forKey: "workspaces.timeZone"), "Asia/Singapore")
        XCTAssertEqual(defaults.string(forKey: "newRequestAgentByWorkspace"), #"{"fennec-c98514":"codex"}"#)
        for old in LegacyProjectState.defaultsKeys.keys { XCTAssertNil(defaults.object(forKey: old), old) }
    }

    func testAWorkspaceChoiceMadeAfterTheUpdateIsKept() {
        defaults.set("old", forKey: "projects.selected")
        defaults.set("new", forKey: "workspaces.selected")
        LegacyProjectState.migrate(defaults: defaults, caches: caches)
        XCTAssertEqual(defaults.string(forKey: "workspaces.selected"), "new")
        XCTAssertNil(defaults.object(forKey: "projects.selected"))
    }

    func testTheCachedListMovesAndReadsUnderItsOldNames() throws {
        let old = #"{"projects":[{"id":"fennec-c98514","key":"FEN","name":"Fennec"}],"project":"fennec-c98514","requests":[],"doneTotal":3}"#
        try Data(old.utf8).write(to: caches.appending(path: "projects-production.json"))
        try Data("stale".utf8).write(to: caches.appending(path: "projects-staging.json"))
        try Data("current".utf8).write(to: caches.appending(path: "workspaces-staging.json"))

        LegacyProjectState.migrate(defaults: defaults, caches: caches)

        XCTAssertFalse(FileManager.default.fileExists(atPath: caches.appending(path: "projects-production.json").path))
        XCTAssertFalse(FileManager.default.fileExists(atPath: caches.appending(path: "projects-staging.json").path))
        XCTAssertEqual(try String(contentsOf: caches.appending(path: "workspaces-staging.json"), encoding: .utf8), "current")
        let moved = try Data(contentsOf: caches.appending(path: "workspaces-production.json"))
        let cached = try JSONDecoder().decode(WorkspaceStore.Cached.self, from: moved)
        XCTAssertEqual(cached.workspace, "fennec-c98514")
        XCTAssertEqual(cached.workspaces.map(\.name), ["Fennec"])
        XCTAssertEqual(cached.doneTotal, 3)

        // What this version writes reads back under the workspace names.
        let written = try JSONEncoder().encode(cached)
        let keys = try XCTUnwrap(JSONSerialization.jsonObject(with: written) as? [String: Any]).keys
        XCTAssertTrue(keys.contains("workspaces") && keys.contains("workspace"))
        XCTAssertFalse(keys.contains("projects") || keys.contains("project"))
        XCTAssertEqual(try JSONDecoder().decode(WorkspaceStore.Cached.self, from: written), cached)
    }
}
