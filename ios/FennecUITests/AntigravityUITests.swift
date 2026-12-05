import XCTest

/// Antigravity CLI (agy) is an agent of its own on the phone: offered with
/// its mark in the new-request agent picker, and a request filed for it opens
/// as a thread. Runs in the App Review demo, which needs no account or cloud
/// computer. (Before FEN-108 it was offered in the new-session menu, which
/// home no longer has.)
final class AntigravityUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testAntigravityRequestInDemo() {
        let app = XCUIApplication()
        app.launchArguments += ["-homeMode", "tasks", "-RuntaEnvironment", "production", "-appLanguage", "en-US"]
        app.launch()
        app.signOutIfSignedIn()
        app.signInToReviewDemo()

        let picker = app.buttons["agent-picker"]
        XCTAssertTrue(picker.waitForExistence(timeout: 5))
        picker.tap()
        let agy = app.buttons["new-request-agent-antigravity"]
        XCTAssertTrue(agy.waitForExistence(timeout: 5), "Antigravity CLI is not offered")
        XCTAssertTrue(agy.label.contains("Antigravity CLI"), agy.label)
        attach(app, "Antigravity-Agent-Picker")
        agy.tap()
        XCTAssertTrue(picker.label.contains("Antigravity CLI"), "picker shows \(picker.label)")

        app.buttons["new-request"].tap()
        XCTAssertTrue(app.buttons["send-request"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Antigravity CLI"].firstMatch.exists, "the blank page isn't Antigravity CLI's")
        let text = app.textViews["new-request-text"]
        text.tap()
        text.typeText("Add tests for the retry backoff")
        app.buttons["send-request"].tap()
        // Send opens the new thread in place of the blank page.
        XCTAssertTrue(app.staticTexts["Add tests for the retry backoff"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["send-request"].exists)
        attach(app, "Antigravity-Request")

        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.projectHome.waitForExistence(timeout: 5))
        app.signOutIfSignedIn()
    }

    private func attach(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }
}
