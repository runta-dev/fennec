import XCTest

final class RoadmapUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func openRoadmap(language: String, menuTitle: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language, "-appearance", language == "en-US" ? "light" : "dark"]
        app.launch()
        XCTAssertTrue(app.buttons["queue-menu"].waitForExistence(timeout: 10))
        app.buttons["queue-menu"].tap()
        let entry = app.buttons[menuTitle]
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        return app
    }

    private func assertRoadmapOrder(_ app: XCUIApplication, titles: [String], screenshotName: String) {
        XCTAssertTrue(app.staticTexts["agenda-section-now"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.staticTexts["agenda-section-now"].label, "OKR")
        XCTAssertTrue(app.staticTexts["agenda-objective-O1"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["O1·KR1 Human rescues per week: 3 → 1 (baseline: 5)"].exists)
        XCTAssertTrue(app.images["agenda-kr-done-O1·KR2"].exists)
        XCTAssertFalse(app.staticTexts["50%"].exists)
        XCTAssertFalse(app.staticTexts["In progress"].exists)
        XCTAssertFalse(app.staticTexts["agenda-section-goal"].exists)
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
        for (id, title) in zip(["working", "next", "later", "done"], titles.dropFirst()) {
            let heading = app.staticTexts["agenda-section-\(id)"]
            for _ in 0..<4 where !heading.isHittable { app.swipeUp() }
            XCTAssertTrue(heading.exists)
            XCTAssertEqual(heading.label, title)
            if id == "working" {
                let initiative = app.buttons["[O1·KR1] Recover interrupted work"]
                XCTAssertTrue(initiative.exists)
                initiative.tap()
                XCTAssertTrue(app.staticTexts["agenda-thread-THI-121"].exists)
                XCTAssertTrue(app.descendants(matching: .any)["agenda-running-121"].exists)
            }
        }
    }

    func testEnglishRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "en-US", menuTitle: "Roadmap")
        XCTAssertTrue(app.navigationBars["Roadmap"].waitForExistence(timeout: 5))
        assertRoadmapOrder(
            app,
            titles: ["OKR", "Working", "Next", "Backlog", "Shipped"],
            screenshotName: "ios-roadmap-light"
        )
    }

    func testChineseRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "zh-CN", menuTitle: "\u{8def}\u{7ebf}\u{56fe}")
        XCTAssertTrue(app.navigationBars["\u{8def}\u{7ebf}\u{56fe}"].waitForExistence(timeout: 5))
        assertRoadmapOrder(
            app,
            titles: ["OKR", "进行中", "接下来", "暂缓", "已交付"],
            screenshotName: "ios-roadmap-dark"
        )
    }
}
