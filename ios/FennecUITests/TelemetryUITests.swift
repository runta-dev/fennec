import XCTest

final class TelemetryUITests: XCTestCase {
    @MainActor
    func testInstalledOwnerReplyChain() async throws {
        let bridge = URL(string: "http://127.0.0.1:18746/qa/evidence")!
        var request = URLRequest(url: bridge)
        request.timeoutInterval = 2
        guard let (data, _) = try? await URLSession.shared.data(for: request),
              let fixture = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              fixture["project"] as? String == "telemetry-qa" else {
            throw XCTSkip("Start the isolated installed guest fixture and its loopback bridge")
        }
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-telemetry.enabled", "YES"]
        app.launchEnvironment["FENNEC_TELEMETRY_TEST"] = "1"
        app.launchEnvironment["FENNEC_OWNER_QA_BRIDGE"] = "http://127.0.0.1:18746"
        app.launch()
        let composer = app.textFields["owner-channel-composer"]
        XCTAssertTrue(composer.waitForExistence(timeout: 15))
        composer.tap()
        composer.typeText("Owner telemetry acceptance")
        app.buttons["owner-channel-send"].tap()
        XCTAssertTrue(app.staticTexts["Telemetry reply"].waitForExistence(timeout: 30))
        try await Task.sleep(for: .seconds(4))
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "owner-telemetry-visible-reply"
        screenshot.lifetime = .keepAlways
        add(screenshot)
        let (evidence, _) = try await URLSession.shared.data(from: bridge)
        let attachment = XCTAttachment(data: evidence, uniformTypeIdentifier: "public.json")
        attachment.name = "owner-telemetry-correlation"
        attachment.lifetime = .keepAlways
        add(attachment)
        app.terminate()
    }
    // Signed in, events carry the account ID, so Settings shows the switch and
    // its description but no install ID (#3481).
    @MainActor
    private func settings(language: String, appearance: String, account: String, title: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-appLanguage", language, "-appearance", appearance, "-telemetry.enabled", "YES"]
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
