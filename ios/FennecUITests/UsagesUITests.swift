import XCTest

final class UsagesUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func saveScreenshot(_ app: XCUIApplication, name: String) {
        let screenshot = app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["SCREENSHOT_DIR"], !dir.isEmpty {
            let url = URL(fileURLWithPath: dir, isDirectory: true)
            try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
            try? screenshot.pngRepresentation.write(to: url.appendingPathComponent("\(name).png"))
        }
    }

    func testChineseDarkUsages() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "zh-CN", "-appearance", "dark"]
        app.launch()

        let usages = app.buttons["open-usages"]
        XCTAssertTrue(usages.waitForExistence(timeout: 10))
        usages.tap()
        XCTAssertTrue(app.navigationBars["用量"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.otherElements["usages-list"].waitForExistence(timeout: 5) || app.staticTexts["Codex"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Codex"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Claude Code"].waitForExistence(timeout: 5))
        saveScreenshot(app, name: "ios-usages-dark")
    }

    func testEnglishLightUsages() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", "light"]
        app.launch()

        let usages = app.buttons["open-usages"]
        XCTAssertTrue(usages.waitForExistence(timeout: 10))
        usages.tap()
        XCTAssertTrue(app.navigationBars["Usages"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Codex"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Claude Code"].waitForExistence(timeout: 5))
        saveScreenshot(app, name: "ios-usages-light")
    }
}
