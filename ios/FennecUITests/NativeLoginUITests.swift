import XCTest

/// Live smoke test: starts authorization but never enters provider credentials.
final class NativeLoginUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testAppleButtonInEnglish() {
        assertAppleButton(language: "en-US", title: "Continue with Apple")
    }

    func testAppleButtonInChinese() {
        assertAppleButton(language: "zh-CN", title: "\u{4f7f}\u{7528} Apple \u{7ee7}\u{7eed}")
    }

    private func assertAppleButton(language: String, title: String) {
        let app = XCUIApplication()
        app.launchArguments += ["-RuntaEnvironment", "integration", "-appLanguage", language]
        app.launch()
        let button = app.buttons["login-apple"]
        XCTAssertTrue(button.waitForExistence(timeout: 20))
        XCTAssertEqual(button.label, title)
        XCTAssertTrue(button.isEnabled)
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "Apple-Login-\(language)"
        shot.lifetime = .keepAlways
        add(shot)
    }

    func testNativeProvidersAndEmailKeepScanAvailable() {
        let app = XCUIApplication()
        app.launchArguments += ["-RuntaEnvironment", "integration", "-appLanguage", "en-US"]
        app.launch()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        XCTAssertTrue(app.buttons["Continue with Google"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Continue with GitHub"].exists)
        XCTAssertTrue(app.buttons["Continue with Apple"].exists)
        XCTAssertTrue(app.buttons["Sign in with email"].exists)
        XCTAssertTrue(app.buttons["Scan QR code"].exists)
        XCTAssertFalse(app.buttons["Choose from Photos"].exists)
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "Native-Login-Choices"
        shot.lifetime = .keepAlways
        add(shot)
        app.buttons["Sign in with email"].tap()
        XCTAssertTrue(app.textFields["login-email-address"].exists)
        XCTAssertTrue(app.buttons["Send code"].exists)
        app.buttons["Back"].tap()
        app.buttons["Scan QR code"].tap()
        let cameraPrompt = springboard.alerts.firstMatch
        if cameraPrompt.waitForExistence(timeout: 3), cameraPrompt.buttons["Allow"].firstMatch.exists {
            cameraPrompt.buttons["Allow"].firstMatch.tap()
        }
        XCTAssertTrue(app.staticTexts["Scan from Fennec on your Mac"].exists)
        XCTAssertTrue(app.buttons["Choose from Photos"].exists)
        app.buttons["Back"].tap()
        for provider in ["Google", "GitHub", "Apple"] {
            let button = app.buttons["Continue with \(provider)"]
            let enabled = NSPredicate(format: "enabled == true")
            expectation(for: enabled, evaluatedWith: button)
            waitForExpectations(timeout: 10)
            button.tap()
            let prompt = springboard.alerts.firstMatch
            XCTAssertTrue(prompt.waitForExistence(timeout: 30), "Native provider did not open authentication")
            let text = prompt.staticTexts.allElementsBoundByIndex.map(\.label).joined(separator: " ")
            XCTAssertTrue(text.contains("runta.xyz"), "Wrong authentication environment")
            prompt.buttons["Cancel"].tap()
            XCTAssertTrue(app.buttons["Scan QR code"].exists)
        }
    }
}
