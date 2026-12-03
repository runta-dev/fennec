import XCTest

final class TelemetryUITests: XCTestCase {
    @MainActor
    private func settings(appearance: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", appearance, "-telemetry.enabled", "YES"]
        app.launchEnvironment["FENNEC_TELEMETRY_TEST"] = "1"
        app.launch()
        XCTAssertTrue(app.buttons["Account"].waitForExistence(timeout: 10))
        app.buttons["Account"].tap()
        let toggle = app.switches["telemetry-toggle"]
        for _ in 0..<8 {
            if toggle.exists && toggle.isHittable { break }
            app.swipeUp()
        }
        XCTAssertTrue(toggle.isHittable)
        let identity = app.buttons["telemetry-install-id"]
        if !identity.isHittable { app.swipeUp() }
        XCTAssertTrue(identity.waitForExistence(timeout: 5))
        app.swipeUp()
        XCTAssertTrue(toggle.isHittable)
        XCTAssertLessThan(identity.frame.maxY, app.frame.maxY)
        let before = identity.value as? String
        XCTAssertNotNil(before)
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "ios-telemetry-\(appearance)"
        screenshot.lifetime = .keepAlways
        add(screenshot)
        identity.tap()
        toggle.tap()
        XCTAssertFalse(identity.exists)
        toggle.tap()
        XCTAssertTrue(identity.waitForExistence(timeout: 5))
        XCTAssertNotEqual(identity.value as? String, before)
        toggle.tap()
    }

    @MainActor func testLightSettings() { settings(appearance: "light") }
    @MainActor func testDarkSettings() { settings(appearance: "dark") }
}
