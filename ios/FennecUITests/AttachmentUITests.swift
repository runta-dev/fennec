import XCTest

final class AttachmentUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func pickPhoto(language: String) throws {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-appLanguage", language, "-AppleLanguages", "(en)"]
        app.launch()
        XCTAssertTrue(app.buttons["new-request"].waitForExistence(timeout: 10))
        app.buttons["new-request"].tap()
        let pick = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'new-request-agent-'")).firstMatch
        XCTAssertTrue(pick.waitForExistence(timeout: 5))
        pick.tap()
        XCTAssertTrue(app.buttons["new-request-image"].waitForExistence(timeout: 5))
        app.buttons["new-request-image"].tap()
        let photo = app.images.matching(identifier: "PXGGridLayout-Info").firstMatch
        guard photo.waitForExistence(timeout: 10) else {
            throw XCTSkip("Seed the simulator photo library before running photo picker checks")
        }
        photo.tap()
        let add = app.buttons["Done"].firstMatch
        XCTAssertTrue(add.waitForExistence(timeout: 5))
        add.tap()
        XCTAssertTrue(app.buttons["remove-draft-image"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["send-request"].isEnabled)
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "ios-photo-" + language
        screenshot.lifetime = .keepAlways
        self.add(screenshot)
    }

    func testPhotoThumbnailEnglish() throws { try pickPhoto(language: "en-US") }
    func testPhotoThumbnailChinese() throws { try pickPhoto(language: "zh-CN") }
}
