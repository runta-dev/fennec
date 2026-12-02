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
                    XCTAssertTrue(app.staticTexts["Your name"].waitForExistence(timeout: 3))
                    app.buttons["form-back"].tap()
                    XCTAssertTrue(app.staticTexts["Choose a region"].exists)
                }
                if kind == "other" {
                    XCTAssertTrue(app.textFields["form-other-input-region"].exists)
                    XCTAssertFalse(app.buttons["form-other-region"].exists)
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

    func testLongLabelsAndDirectOtherInBothThemes() {
        let app = XCUIApplication()
        for language in ["en-US", "zh-CN"] {
            for appearance in ["light", "dark"] {
                app.launchArguments = ["-PreviewSignedIn", "YES", "-PreviewMessageForm", "long", "-appLanguage", language, "-appearance", appearance]
                app.launch()
                let other = app.textFields["form-other-input-region"]
                XCTAssertTrue(other.waitForExistence(timeout: 10))
                XCTAssertEqual(other.placeholderValue, language == "en-US" ? "Something else" : "其他想法")
                let short = app.staticTexts["Singapore"]
                let long = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Restore the latest backup")).firstMatch
                XCTAssertGreaterThan(long.frame.height, short.frame.height * 2)
                XCTAssertEqual(long.frame.minX, short.frame.minX, accuracy: 1)
                XCTAssertLessThanOrEqual(long.frame.maxX, app.frame.maxX)
                other.tap()
                other.typeText("Another recovery method")
                XCTAssertFalse(app.buttons["form-submit"].exists)
                XCTAssertFalse(app.buttons["form-send"].exists)
                let screenshot = XCTAttachment(screenshot: app.screenshot())
                screenshot.name = "ios-form-" + language + "-" + appearance + "-long-other"
                screenshot.lifetime = .keepAlways
                add(screenshot)
                app.terminate()
            }
        }
    }

    func testOtherReturnAdvancesAndPreservesAnswer() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-PreviewMessageForm", "steps", "-appLanguage", "en-US"]
        app.launch()
        let other = app.textFields["form-other-input-region"]
        XCTAssertTrue(other.waitForExistence(timeout: 10))
        other.tap()
        other.typeText("Another region\n")
        XCTAssertTrue(app.textFields["Your name"].waitForExistence(timeout: 3))
        app.buttons["form-back"].tap()
        XCTAssertEqual(other.value as? String, "Another region")
    }
}
