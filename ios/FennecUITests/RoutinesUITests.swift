import XCTest

final class RoutinesUITests: XCTestCase {
    func testIntegrationGroupingAndMemberNavigation() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", "light"]
        app.launch()
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["integrations-button"].waitForExistence(timeout: 5))
        app.buttons["integrations-button"].tap()
        XCTAssertTrue(app.navigationBars["Integrations"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Discord"].exists)
        // FEN-730: the integration row is one line without its description.
        XCTAssertFalse(app.staticTexts["Server and direct messages"].exists)
        // Routines are listed under Monitors, not on the Integrations page.
        XCTAssertFalse(app.staticTexts["Keep CI healthy"].exists)
        let title = app.staticTexts["Discord"].frame
        let badge = app.descendants(matching: .any)["integration-connection-chat"].firstMatch
        XCTAssertTrue(badge.exists)
        XCTAssertLessThanOrEqual(abs(badge.frame.midY - title.midY), 2)
        shot(app, "monitors-ios-integrations")
        app.staticTexts["Discord"].tap()
        XCTAssertTrue(app.staticTexts["Credential keep-alive"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Event delivery"].exists)
        XCTAssertTrue(app.staticTexts["Tools"].exists)
        XCTAssertTrue(app.staticTexts["discord web-read"].exists)
        XCTAssertTrue(app.staticTexts["Server messages"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Server and direct messages"].firstMatch.exists)
        XCTAssertTrue(app.staticTexts["Personal messages"].exists)
        shot(app, "monitors-ios-integration-members")
        // Since c7c3089a a member is listed under both Credential keep-alive
        // and Event delivery; either row opens the same routine.
        app.staticTexts["Server messages"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Latest results"].waitForExistence(timeout: 5))
    }
    override func setUp() { continueAfterFailure = false }

    func testRoutineNavigationAndChannelEditing() {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", "light"]
        app.launch()
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        app.buttons["project-menu"].tap()
        app.buttons["Monitors"].tap()
        XCTAssertTrue(app.staticTexts["Keep CI healthy"].waitForExistence(timeout: 5))
        // FEN-730: routine rows keep their description.
        XCTAssertTrue(app.staticTexts["Check failing builds"].exists)
        XCTAssertFalse(app.staticTexts["Discord"].exists)
        XCTAssertFalse(app.staticTexts["Integrations"].exists)
        XCTAssertFalse(app.staticTexts["Task recovery"].exists)
        XCTAssertFalse(app.buttons["New monitor"].exists)
        XCTAssertFalse(app.buttons["New routine"].exists)
        XCTAssertFalse(app.buttons["Project channel"].exists)
        shot(app, "monitors-ios-list-light")
        app.staticTexts["Keep CI healthy"].tap()
        XCTAssertTrue(app.staticTexts["Latest results"].waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.buttons["routine-builtins"].tap()
        XCTAssertTrue(app.staticTexts["Task recovery"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.staticTexts["Keep CI healthy"].exists)
        shot(app, "monitors-ios-builtins-light")
        app.staticTexts["Task recovery"].tap()
        XCTAssertTrue(app.staticTexts["When it runs"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Latest results"].exists)
        shot(app, "monitors-ios-detail-light")
        app.buttons["Change in channel"].tap()
        XCTAssertTrue(app.textFields.firstMatch.waitForExistence(timeout: 5) || app.textViews.firstMatch.exists)
        XCTAssertFalse(app.buttons["Stop monitor"].isHittable)
        shot(app, "monitors-ios-edit-light")
        app.buttons["Close"].tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["Task recovery"].exists)
        XCTAssertFalse(app.buttons["New monitor"].exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["Keep CI healthy"].exists)
        XCTAssertFalse(app.staticTexts["Task recovery"].exists)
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
        XCTAssertTrue(app.buttons["project-menu"].waitForExistence(timeout: 10))
        app.buttons["project-menu"].tap()
        app.buttons["\u{76d1}\u{63a7}"].tap()
        shot(app, "monitors-ios-list-dark-zh")
        app.buttons["routine-builtins"].tap()
        shot(app, "monitors-ios-builtins-dark-zh")
        app.staticTexts["\u{4efb}\u{52a1}\u{6062}\u{590d}"].tap()
        XCTAssertTrue(app.staticTexts["\u{6700}\u{8fd1}\u{7ed3}\u{679c}"].waitForExistence(timeout: 5))
        shot(app, "monitors-ios-detail-dark-zh")
    }
}
