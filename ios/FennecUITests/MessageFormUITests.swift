import XCTest

final class MessageFormUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testFormRenderingAndStepNavigation() {
        let app = XCUIApplication()
        for language in ["en-US", "zh-CN"] {
            for kind in ["single", "multi", "other", "steps", "password", "fields", "task", "decision"] {
                app.launchArguments = ["-PreviewSignedIn", "YES", "-PreviewMessageForm", kind, "-appLanguage", language, "-appearance", "light"]
                app.launch()
                XCTAssertTrue(app.staticTexts["Please fill in the details below."].waitForExistence(timeout: 10))
                if kind == "steps" {
                    app.staticTexts["Singapore"].tap()
                    app.buttons["form-next"].tap()
                    XCTAssertTrue(app.staticTexts["Your name"].waitForExistence(timeout: 3))
                    app.buttons["form-back"].tap()
                    XCTAssertTrue(app.staticTexts["Choose a region"].exists)
                }
                if kind == "other" {
                    app.buttons["form-other-region"].tap()
                    XCTAssertTrue(app.textFields["form-other-input-region"].exists)
                }
                if kind == "password" {
                    XCTAssertFalse(app.secureTextFields["API key"].exists)
                    XCTAssertFalse(app.buttons["form-submit"].exists)
                }
                let screenshot = XCTAttachment(screenshot: app.screenshot())
                screenshot.name = "ios-form-" + language + "-" + kind
                screenshot.lifetime = .keepAlways
                add(screenshot)
                app.terminate()
            }
        }
    }
}
