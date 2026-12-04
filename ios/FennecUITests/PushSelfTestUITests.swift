import XCTest

/// FEN-830: on the simulator the app registers with the real APNs sandbox and
/// trades its token at the test Worker. scripts/qa/ios-push.sh then sends a
/// notification through the Worker and screenshots it.
final class PushSelfTestUITests: XCTestCase {
    func testRegistersWithAPNsAndTheWorker() throws {
        let worker = ProcessInfo.processInfo.environment["PUSH_WORKER_URL"] ?? ""
        try XCTSkipIf(worker.isEmpty, "PUSH_WORKER_URL not set")
        let app = XCUIApplication()
        app.launchArguments += ["-PushSelfTest", "YES", "-PushWorkerURL", worker, "-PreviewSignedIn", "YES"]
        app.launch()
        let allow = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Allow"]
        if allow.waitForExistence(timeout: 15) { allow.tap() }
        let state = app.staticTexts["push-self-test"]
        let registered = NSPredicate(format: "label == %@", "push: registered")
        expectation(for: registered, evaluatedWith: state)
        waitForExpectations(timeout: 60)
    }
}
