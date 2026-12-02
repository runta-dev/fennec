import XCTest

final class MessageFormUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testFormRenderingAndStepNavigation() {
        let app = XCUIApplication()
        for kind in ["single", "multi", "other", "steps", "password", "fields", "task", "decision"] {
            app.launchArguments = ["-PreviewSignedIn", "YES", "-PreviewMessageForm", kind, "-appLanguage", "en-US", "-appearance", "light"]
            app.launch()
            XCTAssertTrue(app.staticTexts["Please fill in the details below."].waitForExistence(timeout: 10))
            if kind == "steps" {
                app.staticTexts["Singapore"].tap()
                app.buttons["Next"].tap()
                XCTAssertTrue(app.staticTexts["Your name"].waitForExistence(timeout: 3))
                app.buttons["Back"].tap()
                XCTAssertTrue(app.staticTexts["Choose a region"].exists)
            }
            if kind == "other" {
                app.buttons["Other"].tap()
                XCTAssertTrue(app.textFields["Other"].exists)
            }
            if kind == "password" {
                XCTAssertTrue(app.secureTextFields["API key"].exists)
            }
            let screenshot = XCTAttachment(screenshot: app.screenshot())
            screenshot.name = "ios-form-" + kind
            screenshot.lifetime = .keepAlways
            add(screenshot)
            app.terminate()
        }
    }
}
