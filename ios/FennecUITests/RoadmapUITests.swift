import XCTest

final class RoadmapUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func openRoadmap(language: String, menuTitle: String) -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language]
        app.launch()
        XCTAssertTrue(app.buttons["queue-menu"].waitForExistence(timeout: 10))
        app.buttons["queue-menu"].tap()
        let entry = app.buttons[menuTitle]
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        return app
    }

    private func assertRoadmapOrder(_ app: XCUIApplication, titles: [String], screenshotName: String) {
        let ids = ["agenda-section-goal", "agenda-section-now", "agenda-section-working", "agenda-section-next", "agenda-section-later", "agenda-section-done"]
        var frames: [CGRect] = []
        for (id, expected) in zip(ids, titles) {
            let heading = app.staticTexts[id]
            XCTAssertTrue(heading.waitForExistence(timeout: 5), "missing \(id)")
            XCTAssertEqual(heading.label, expected)
            frames.append(heading.frame)
        }
        for i in 0..<(frames.count - 1) {
            XCTAssertLessThan(frames[i].minY, frames[i + 1].minY, "\(ids[i]) should appear above \(ids[i + 1])")
        }
        XCTAssertTrue(app.buttons["agenda-archive"].waitForExistence(timeout: 5))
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
        assertRoadmapOrder(
            app,
            titles: ["Goals", "Priorities", "Working", "Upcoming milestones", "Backlog", "Shipped"],
            screenshotName: "ios-roadmap-en"
        )
    }

    func testChineseRoadmapSectionsAndOrder() {
        let app = openRoadmap(language: "zh-CN", menuTitle: "\u{8def}\u{7ebf}\u{56fe}")
        XCTAssertTrue(app.navigationBars["\u{8def}\u{7ebf}\u{56fe}"].waitForExistence(timeout: 5))
        assertRoadmapOrder(
            app,
            titles: ["\u{76ee}\u{6807}", "\u{5f53}\u{524d}\u{4f18}\u{5148}\u{7ea7}", "\u{8fdb}\u{884c}\u{4e2d}", "\u{540e}\u{7eed}\u{91cc}\u{7a0b}\u{7891}", "\u{6682}\u{7f13}", "\u{5df2}\u{4ea4}\u{4ed8}"],
            screenshotName: "ios-roadmap-zh"
        )
    }
}
