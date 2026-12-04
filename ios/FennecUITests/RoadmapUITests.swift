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

    private func assertOkrTree(_ app: XCUIApplication, screenshotName: String) {
        XCTAssertTrue(app.descendants(matching: .any)["agenda-objective-O1"].waitForExistence(timeout: 5))
        let kr1 = app.buttons["agenda-kr-O1·KR1"]
        XCTAssertTrue(kr1.waitForExistence(timeout: 5))
        XCTAssertTrue(app.images["agenda-kr-done-O1·KR2"].exists)
        XCTAssertFalse(app.staticTexts["50%"].exists)
        XCTAssertFalse(app.staticTexts["In progress"].exists)
        XCTAssertFalse(app.staticTexts["agenda-section-goal"].exists)
        kr1.tap()
        let initiative = app.buttons["Recover interrupted work"]
        XCTAssertTrue(initiative.waitForExistence(timeout: 5))
        initiative.tap()
        XCTAssertTrue(app.staticTexts["agenda-thread-THI-121"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.descendants(matching: .any)["agenda-running-121"].exists)
        XCTAssertTrue(app.buttons["agenda-backlog-toggle"].exists)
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
        let app = openRoadmap(language: "en-US", menuTitle: "OKR")
        XCTAssertTrue(app.navigationBars["OKR"].waitForExistence(timeout: 5))
        assertOkrTree(app, screenshotName: "ios-roadmap-light")
    }

    func testChineseRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "zh-CN", menuTitle: "OKR")
        XCTAssertTrue(app.navigationBars["OKR"].waitForExistence(timeout: 5))
        assertOkrTree(app, screenshotName: "ios-roadmap-dark")
    }
}
