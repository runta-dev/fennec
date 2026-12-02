import XCTest

final class RoutinesUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testRoutineNavigationAndChannelEditing() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", "light"]
        app.launch()
        XCTAssertTrue(app.buttons["queue-menu"].waitForExistence(timeout: 10))
        app.buttons["queue-menu"].tap()
        app.buttons["Routines"].tap()
        XCTAssertTrue(app.staticTexts["Keep CI healthy"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["Board patrol"].exists)
        XCTAssertFalse(app.buttons["New routine"].exists)
        XCTAssertFalse(app.buttons["Project channel"].exists)
        shot(app, "routines-ios-list-light")
        app.staticTexts["Keep CI healthy"].tap()
        XCTAssertTrue(app.staticTexts["Latest results"].waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.buttons["routine-builtins"].tap()
        XCTAssertTrue(app.staticTexts["Board patrol"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["Keep CI healthy"].exists)
        shot(app, "routines-ios-builtins-light")
        app.staticTexts["Board patrol"].tap()
        XCTAssertTrue(app.staticTexts["When it runs"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Latest results"].exists)
        shot(app, "routines-ios-detail-light")
        app.buttons["Change in channel"].tap()
        XCTAssertTrue(app.textFields.firstMatch.waitForExistence(timeout: 5) || app.textViews.firstMatch.exists)
        XCTAssertFalse(app.buttons["Stop routine"].isHittable)
        shot(app, "routines-ios-edit-light")
        app.buttons["Close"].tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["Board patrol"].exists)
        XCTAssertFalse(app.buttons["New routine"].exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["Keep CI healthy"].exists)
        XCTAssertFalse(app.staticTexts["Board patrol"].exists)
    }

    private func shot(_ app: XCUIApplication, _ name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    func testChineseDarkRoutineDetails() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "zh-CN", "-appearance", "dark"]
        app.launch()
        XCTAssertTrue(app.buttons["queue-menu"].waitForExistence(timeout: 10))
        app.buttons["queue-menu"].tap()
        app.buttons["\u{4f8b}\u{884c}\u{4efb}\u{52a1}"].tap()
        shot(app, "routines-ios-list-dark-zh")
        app.buttons["routine-builtins"].tap()
        shot(app, "routines-ios-builtins-dark-zh")
        app.staticTexts["\u{770b}\u{677f}\u{5de1}\u{68c0}"].tap()
        XCTAssertTrue(app.staticTexts["\u{6700}\u{8fd1}\u{7ed3}\u{679c}"].waitForExistence(timeout: 5))
        shot(app, "routines-ios-detail-dark-zh")
    }
}
