import XCTest

final class AppleLoginUITests: XCTestCase {
    @MainActor
    func testFailedExchangeDetailsAreTappable() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-RuntaEnvironment", "integration", "-PreviewLoginFailure", "YES", "-appLanguage", "en-US"]
        app.launch()
        app.signOutIfSignedIn()
        let error = app.descendants(matching: .any).matching(identifier: "sign-in-error").firstMatch
        XCTAssertTrue(error.waitForExistence(timeout: 15))
        error.tap()
        let detail = app.staticTexts["sign-in-error-detail"]
        XCTAssertTrue(detail.waitForExistence(timeout: 5))
        XCTAssertTrue(detail.label.contains("stage=id_token"))
        XCTAssertTrue(detail.label.contains("code=audience_mismatch"))
        XCTAssertTrue(detail.label.contains("environment=integration"))
        XCTAssertTrue(detail.label.contains("time="))
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = "Apple-exchange-error-details"
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    @MainActor
    func testAppleButtonEnglishLight() { checkButton(language: "en-US", appearance: "light") }

    @MainActor
    func testAppleButtonChineseDark() { checkButton(language: "zh-CN", appearance: "dark") }

    @MainActor
    private func checkButton(language: String, appearance: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-RuntaEnvironment", "integration", "-appLanguage", language, "-appearance", appearance]
        app.launch()
        app.signOutIfSignedIn()
        let button = app.buttons["sign-in-with-apple"]
        XCTAssertTrue(button.waitForExistence(timeout: 15))
        XCTAssertTrue(button.isHittable)
        XCTAssertFalse(button.label.isEmpty)
        if language == "en-US" { XCTAssertEqual(button.label, "Sign in with Apple") }
        else { XCTAssertFalse(button.label.contains("Sign in")) }
        XCTAssertGreaterThanOrEqual(button.frame.height, 44)
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "Apple-login-\(language)-\(appearance)"
        shot.lifetime = .keepAlways
        add(shot)
    }
}
