import XCTest

final class AppleLoginUITests: XCTestCase {
    @MainActor
    func testAppleButtonEnglishLight() { checkButton(language: "en-US", appearance: "light") }

    @MainActor
    func testAppleButtonChineseDark() { checkButton(language: "zh-CN", appearance: "dark") }

    @MainActor
    private func checkButton(language: String, appearance: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-RuntaEnvironment", "integration", "-appLanguage", language, "-appearance", appearance]
        app.launch()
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
