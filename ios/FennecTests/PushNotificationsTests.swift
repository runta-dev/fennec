import XCTest
@testable import Fennec

/// FEN-830: Lock Screen notifications.
final class PushNotificationsTests: XCTestCase {
    func testTokenIsLowerCaseHex() {
        XCTAssertEqual(PushNotifications.hex(Data([0x00, 0x0f, 0xab, 0xff])), "000fabff")
    }

    func testNotificationNamesItsThread() {
        let info: [AnyHashable: Any] = ["aps": ["alert": ["title": "Waiting for Mac"]], "fennec": ["workspace": "fennec-c98514", "number": 830]]
        XCTAssertEqual(PushNotifications.thread(from: info), PushThread(workspace: "fennec-c98514", number: 830))
    }

    /// The cloud's APNs payload still names the workspace "project" (FEN-1133).
    func testNotificationFromTheCloudNamesTheWorkspaceAsProject() {
        let info: [AnyHashable: Any] = ["aps": ["alert": ["title": "Waiting for Mac"]], "fennec": ["project": "fennec-c98514", "number": 830]]
        XCTAssertEqual(PushNotifications.thread(from: info), PushThread(workspace: "fennec-c98514", number: 830))
        XCTAssertEqual(PushNotifications.thread(from: ["fennec": ["workspace": "new", "project": "old", "number": 1]]), PushThread(workspace: "new", number: 1))
        XCTAssertEqual(PushNotifications.thread(from: ["fennec": ["workspace": "", "project": "old", "number": 1]]), PushThread(workspace: "old", number: 1))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["project": "", "number": 1]]))
    }

    func testNotificationWithoutAThreadOpensNothing() {
        XCTAssertNil(PushNotifications.thread(from: ["aps": [:]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["workspace": "", "number": 1]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["workspace": "p", "number": 0]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["workspace": "p", "number": "830"]]))
    }

    func testDebugBuildsUseTheAPNsSandbox() {
        XCTAssertEqual(PushNotifications.apnsEnvironment, "sandbox")
        XCTAssertTrue(PushNotifications.deviceID.hasPrefix("ios-"))
    }

    // MARK: Sign-out (FEN-849)

    @MainActor
    func testSignOutRemovesThisPhoneFromTheBoard() async {
        let store = WorkspaceStore(core: nil)
        var calls: [String] = []
        store.boardCaller = { method, path, _ in
            // The store syncs telemetry preferences with its first board call
            // (40c09372); this test counts only its own calls (FEN-828).
            if path == "/v1/telemetry/preferences" { return Data("{}".utf8) }
            calls.append("\(method) \(path)")
            return Data(#"{"removed":true}"#.utf8)
        }
        await PushNotifications.unregister(from: store, deadline: .seconds(5))
        XCTAssertEqual(calls, ["DELETE /v1/push/devices/\(PushNotifications.deviceID)"])
    }

    @MainActor
    func testAnOfflineBoardDoesNotHoldUpSigningOut() async {
        let store = WorkspaceStore(core: nil)
        var asked = false
        store.boardCaller = { _, _, _ in
            asked = true
            try await Task.sleep(for: .seconds(30))
            return Data()
        }
        let start = ContinuousClock.now
        await PushNotifications.unregister(from: store, deadline: .milliseconds(200))
        XCTAssertTrue(asked)
        XCTAssertLessThan(ContinuousClock.now - start, .seconds(5))
    }

    @MainActor
    func testAFailingBoardStillLetsSignOutFinish() async {
        let store = WorkspaceStore(core: nil)
        store.boardCaller = { _, _, _ in throw URLError(.notConnectedToInternet) }
        await PushNotifications.unregister(from: store, deadline: .seconds(5))
    }

    @MainActor
    func testSignOutForgetsTheRegistrationStamp() async {
        let defaults = UserDefaults.standard
        defaults.set("token|url|env", forKey: "push.registered")
        defaults.set(Date(), forKey: "push.registeredAt")
        await PushNotifications.shared.signOut(deadline: .milliseconds(100))
        XCTAssertNil(defaults.string(forKey: "push.registered"))
        XCTAssertNil(defaults.object(forKey: "push.registeredAt"))
    }
}
