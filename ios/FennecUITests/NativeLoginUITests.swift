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

    @MainActor
    func testAppleAuthorizationBoundary() async throws {
        var request = URLRequest(url: URL(string: "https://backend.runta.xyz/v1/auth/oauth/start")!)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = Data(#"{"provider":"apple"}"#.utf8)
        let (data, response) = try await URLSession.shared.data(for: request)
        let body = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        let backendError = body?["error"] as? [String: Any]
        let backendUnavailable = (response as? HTTPURLResponse)?.statusCode == 400
            && backendError?["code"] as? String == "invalid_argument"
            && (backendError?["message"] as? String)?.contains("unknown variant `apple`") == true
        let app = XCUIApplication()
        app.launchArguments += ["-RuntaEnvironment", "integration", "-appLanguage", "en-US"]
        app.launch()
        let button = app.buttons["login-apple"]
        XCTAssertTrue(button.waitForExistence(timeout: 20))
        button.tap()
        if backendUnavailable {
            let error = app.descendants(matching: .any)["sign-in-error"].firstMatch
            XCTAssertTrue(error.waitForExistence(timeout: 30))
            XCTAssertTrue(app.staticTexts["Couldn't finish sign-in. Try again."].exists)
            XCTAssertTrue(button.isEnabled)
            let shot = XCTAttachment(screenshot: app.screenshot())
            shot.name = "Apple-Backend-Not-Deployed"
            shot.lifetime = .keepAlways
            add(shot)
            throw XCTSkip("Runta integration rejects provider=apple; deploy PR 2070 before checking Apple authorization.")
        }
        XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let prompt = springboard.alerts.firstMatch
        XCTAssertTrue(prompt.waitForExistence(timeout: 30))
        XCTAssertTrue(prompt.staticTexts.allElementsBoundByIndex.map(\.label).joined(separator: " ").contains("runta.xyz"))
        prompt.buttons["Cancel"].tap()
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
