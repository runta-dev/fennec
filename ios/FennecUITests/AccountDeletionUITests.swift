import XCTest

final class AccountDeletionUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testAccountDeletionEntryAndConfirmationEnglishLight() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-appLanguage", "en-US", "-appearance", "light"]
        app.launch()

        let accountButton = app.buttons["Account"].firstMatch
        XCTAssertTrue(accountButton.waitForExistence(timeout: 10))
        accountButton.tap()

        let deleteButton = app.buttons["delete-account"]
        for _ in 0..<6 { if deleteButton.exists && deleteButton.isHittable { break }; app.swipeUp() }
        XCTAssertTrue(deleteButton.waitForExistence(timeout: 5))
        saveShot(app, "account-deletion-row-en")

        deleteButton.tap()
        let alert = app.alerts["Delete account?"]
        XCTAssertTrue(alert.waitForExistence(timeout: 5))
        XCTAssertTrue(alert.buttons["Cancel"].exists)
        XCTAssertTrue(alert.buttons["Continue"].exists)
        saveShot(app, "account-deletion-alert-en", screen: true)

        alert.buttons["Cancel"].tap()
        XCTAssertFalse(alert.exists)
    }

    func testAccountDeletionEntryAndConfirmationChineseDark() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-appLanguage", "zh-CN", "-appearance", "dark"]
        app.launch()

        let accountButton = app.buttons["\u{8d26}\u{6237}"].firstMatch
        XCTAssertTrue(accountButton.waitForExistence(timeout: 10))
        accountButton.tap()

        let deleteButton = app.buttons["delete-account"]
        for _ in 0..<6 { if deleteButton.exists && deleteButton.isHittable { break }; app.swipeUp() }
        XCTAssertTrue(deleteButton.waitForExistence(timeout: 5))
        saveShot(app, "account-deletion-row-zh")

        deleteButton.tap()
        let alert = app.alerts["\u{5220}\u{9664}\u{8d26}\u{53f7}\u{ff1f}"]
        XCTAssertTrue(alert.waitForExistence(timeout: 5))
        XCTAssertTrue(alert.buttons["\u{53d6}\u{6d88}"].exists)
        XCTAssertTrue(alert.buttons["\u{7ee7}\u{7eed}"].exists)
        saveShot(app, "account-deletion-alert-zh", screen: true)

        alert.buttons["\u{53d6}\u{6d88}"].tap()
        XCTAssertFalse(alert.exists)
    }

    private func saveShot(_ app: XCUIApplication, _ name: String, screen: Bool = false) {
        let screenshot = screen ? XCUIScreen.main.screenshot() : app.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        let directory = URL(fileURLWithPath: "/tmp/fennec-fen539")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? screenshot.pngRepresentation.write(to: directory.appendingPathComponent("\(name).png"))
    }
}
