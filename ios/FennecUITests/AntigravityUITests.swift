import XCTest

/// Antigravity CLI (agy) is an agent of its own on the phone. The + menu offers
/// only the agents you already have sessions with (8b9b6e71), and the App Review
/// demo, which needs no account or cloud computer, has none with Antigravity, so
/// it is not offered there; a request filed for another non-default agent with
/// its own mark (Grok Build) opens as a thread. (Before FEN-108 agents were
/// offered in the new-session menu, which home no longer has.)
final class AntigravityUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testAntigravityRequestInDemo() {
        let app = XCUIApplication()
        app.launchArguments += ["-homeMode", "tasks", "-RuntaEnvironment", "production", "-appLanguage", "en-US"]
        app.launch()
        app.signOutIfSignedIn()
        app.signInToReviewDemo()

        let picker = app.buttons["new-request"]
        XCTAssertTrue(picker.waitForExistence(timeout: 5))
        picker.tap()
        let grok = app.buttons["new-request-agent-grokBuild"]
        XCTAssertTrue(grok.waitForExistence(timeout: 5), "Grok Build, which has a demo session, is not offered")
        XCTAssertTrue(grok.label.contains("Grok Build"), grok.label)
        XCTAssertFalse(app.buttons["new-request-agent-antigravity"].exists, "Antigravity CLI has no demo session")
        attach(app, "Antigravity-Agent-Picker")
        grok.tap()

        XCTAssertTrue(app.buttons["send-request"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Grok Build"].firstMatch.exists, "the blank page isn't Grok Build's")
        let text = app.textViews["new-request-text"]
        text.tap()
        text.typeText("Add tests for the retry backoff")
        app.buttons["send-request"].tap()
        // Send opens the new thread in place of the blank page.
        XCTAssertTrue(app.staticTexts["Add tests for the retry backoff"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["send-request"].exists)
        attach(app, "Antigravity-Request")

        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.workspaceHome.waitForExistence(timeout: 5))
        app.signOutIfSignedIn()
    }

    private func attach(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }
}
