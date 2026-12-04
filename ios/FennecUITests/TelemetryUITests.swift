import XCTest

final class TelemetryUITests: XCTestCase {
    // Signed in, events carry the account ID, so Settings shows the switch and
    // its description but no install ID (#3481).
    @MainActor
    private func settings(language: String, appearance: String, account: String, title: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language, "-appearance", appearance, "-telemetry.enabled", "YES"]
        app.launchEnvironment["FENNEC_TELEMETRY_TEST"] = "1"
        app.launch()
        XCTAssertTrue(app.buttons[account].waitForExistence(timeout: 10))
        app.buttons[account].tap()
        let toggle = app.switches["telemetry-toggle"]
        for _ in 0..<8 {
            if toggle.exists && toggle.isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(toggle.isHittable)
        XCTAssertTrue(app.staticTexts[title].exists || (toggle.label == title))
        XCTAssertFalse(app.buttons["telemetry-install-id"].exists)
        let name = "ios-telemetry-\(language)-\(appearance)"
        let shot = app.screenshot()
        let attachment = XCTAttachment(screenshot: shot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/fennec-fen785")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? shot.pngRepresentation.write(to: directory.appendingPathComponent("\(name).png"))
        toggle.tap()
        toggle.tap()
        XCTAssertFalse(app.buttons["telemetry-install-id"].exists)
    }

    @MainActor func testLightSettings() {
        settings(language: "en-US", appearance: "light", account: "Account", title: "Share analytics")
    }

    @MainActor func testDarkSettingsChinese() {
        settings(language: "zh-CN", appearance: "dark", account: "\u{8d26}\u{6237}", title: "\u{5171}\u{4eab}\u{5206}\u{6790}\u{6570}\u{636e}")
    }
}
