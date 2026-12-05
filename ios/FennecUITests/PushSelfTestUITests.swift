import XCTest

/// FEN-830: on the simulator the app registers with the real APNs sandbox and
/// trades its token at the test Worker. scripts/qa/ios-push.sh then sends a
/// notification through the Worker and screenshots it.
final class PushSelfTestUITests: XCTestCase {
    func testRegistersWithAPNsAndTheWorker() throws {
        let worker = ProcessInfo.processInfo.environment["PUSH_WORKER_URL"] ?? ""
        try XCTSkipIf(worker.isEmpty, "PUSH_WORKER_URL not set")
        let app = XCUIApplication()
        app.launchArguments += ["-homeMode", "tasks", "-PushSelfTest", "YES", "-PushWorkerURL", worker, "-PreviewSignedIn", "YES"]
        app.launch()
        // On a freshly erased simulator the permission alert can take most of
        // a minute to appear; it may be hosted by SpringBoard or the app.
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deadline = Date().addingTimeInterval(90)
        while Date() < deadline {
            if springboard.buttons["Allow"].exists { springboard.buttons["Allow"].tap(); break }
            if app.alerts.buttons["Allow"].exists { app.alerts.buttons["Allow"].tap(); break }
            Thread.sleep(forTimeInterval: 1)
        }
        let state = app.staticTexts["push-self-test"]
        let registered = NSPredicate(format: "label == %@", "push: registered")
        expectation(for: registered, evaluatedWith: state)
        waitForExpectations(timeout: 60)
    }
}
