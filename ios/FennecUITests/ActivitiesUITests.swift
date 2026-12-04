import XCTest

final class ActivitiesUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func openActivities(language: String, title: String, empty: String, appearance: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language, "-appearance", appearance]
        app.launch()
        let menu = app.buttons["project-menu"]
        XCTAssertTrue(menu.waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["integrations-button"].exists)
        menu.tap()
        let activities = app.buttons[title]
        XCTAssertTrue(activities.waitForExistence(timeout: 5))
        activities.tap()
        XCTAssertTrue(app.navigationBars[title].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts[empty].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["routine-builtins"].exists)
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = "activities-ios-" + appearance + "-" + language
        attachment.lifetime = .keepAlways
        add(attachment)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(menu.waitForExistence(timeout: 5))
    }

    func testEnglishLightActivitiesNavigation() {
        openActivities(language: "en-US", title: "Activities", empty: "No wakeups in the last 30 days", appearance: "light")
    }

    func testChineseDarkActivitiesNavigation() {
        openActivities(language: "zh-CN", title: "活动", empty: "过去 30 天没有唤醒记录", appearance: "dark")
    }
}
