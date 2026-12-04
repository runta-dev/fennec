import XCTest

final class RoadmapUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func openRoadmap(language: String, menuTitle: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language, "-appearance", language == "en-US" ? "light" : "dark"]
        app.launch()
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        app.buttons["project-menu"].tap()
        let entry = app.buttons[menuTitle]
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        return app
    }

    private func assertRoadmapSections(_ app: XCUIApplication, screenshotName: String) {
        let goal = app.staticTexts["agenda-section-goal"]
        let working = app.staticTexts["agenda-section-working"]
        let next = app.staticTexts["agenda-section-next"]
        let done = app.staticTexts["agenda-section-done"]
        XCTAssertTrue(goal.waitForExistence(timeout: 5))
        XCTAssertTrue(working.waitForExistence(timeout: 5))
        XCTAssertTrue(next.waitForExistence(timeout: 5))
        XCTAssertTrue(done.waitForExistence(timeout: 5))
        XCTAssertLessThan(goal.frame.minY, working.frame.minY)
        XCTAssertLessThan(working.frame.minY, next.frame.minY)
        XCTAssertLessThan(next.frame.minY, done.frame.minY)
        XCTAssertTrue(app.buttons["agenda-archive"].exists)
        let screenshot = app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = screenshotName
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["SCREENSHOT_DIR"], !dir.isEmpty {
            let url = URL(fileURLWithPath: dir, isDirectory: true)
            try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
            try? screenshot.pngRepresentation.write(to: url.appendingPathComponent("\(screenshotName).png"))
        }
    }

    func testEnglishRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "en-US", menuTitle: "Roadmap")
        XCTAssertTrue(app.navigationBars["Roadmap"].waitForExistence(timeout: 5))
        assertRoadmapSections(app, screenshotName: "ios-roadmap-light")
    }

    func testChineseRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "zh-CN", menuTitle: "路线图")
        XCTAssertTrue(app.navigationBars["路线图"].waitForExistence(timeout: 5))
        assertRoadmapSections(app, screenshotName: "ios-roadmap-dark")
    }
}
