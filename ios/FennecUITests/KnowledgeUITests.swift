import XCTest

final class KnowledgeUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func launch(_ state: String, language: String = "en-US") -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-PreviewKnowledgeState", state, "-appLanguage", language]
        app.launch()
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        app.buttons["project-menu"].tap()
        app.buttons[language == "en-US" ? "Knowledge" : "\u{77e5}\u{8bc6}\u{5e93}"].tap()
        return app
    }

    func testSlowListScrollsToNextPageAndOpensBody() {
        let app = launch("slow")
        XCTAssertTrue(app.staticTexts["Note 0"].waitForExistence(timeout: 2))
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "knowledge-first-page"
        screenshot.lifetime = .keepAlways
        add(screenshot)
        XCTAssertFalse(app.staticTexts["The complete note is read only when opened."].exists)
        app.staticTexts["Note 0"].tap()
        XCTAssertTrue(app.staticTexts["The complete note is read only when opened."].waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        for _ in 0..<24 {
            if app.staticTexts["Note 40"].isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(app.staticTexts["Note 40"].waitForExistence(timeout: 3))
        app.staticTexts["Note 40"].tap()
        XCTAssertTrue(app.staticTexts["The complete note is read only when opened."].waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["Note 40"].isHittable)
    }

    func testChineseListAndNoteFailureCanRetry() {
        let app = launch("failed", language: "zh-CN")
        let retry = app.buttons["\u{91cd}\u{8bd5}"]
        XCTAssertTrue(retry.waitForExistence(timeout: 3))
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "knowledge-list-failed-zh"
        screenshot.lifetime = .keepAlways
        add(screenshot)
        retry.tap()
        XCTAssertTrue(app.staticTexts["Note 0"].waitForExistence(timeout: 3))
        app.staticTexts["Note 0"].tap()
        XCTAssertTrue(retry.waitForExistence(timeout: 3))
        retry.tap()
        XCTAssertTrue(app.staticTexts["The complete note is read only when opened."].waitForExistence(timeout: 5))
    }
}
