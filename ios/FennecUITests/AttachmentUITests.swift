import XCTest

final class AttachmentUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    private func pickPhoto(language: String) {
        let app = XCUIApplication()
        app.launchArguments = ["-PreviewSignedIn", "YES", "-appLanguage", language, "-AppleLanguages", "(en)"]
        app.launch()
        XCTAssertTrue(app.buttons["new-request"].waitForExistence(timeout: 10))
        app.buttons["new-request"].tap()
        XCTAssertTrue(app.buttons["new-request-image"].waitForExistence(timeout: 5))
        app.buttons["new-request-image"].tap()
        let photo = app.collectionViews.cells.firstMatch
        XCTAssertTrue(photo.waitForExistence(timeout: 10))
        photo.tap()
        let add = app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Add'")).firstMatch
        XCTAssertTrue(add.waitForExistence(timeout: 5))
        add.tap()
        XCTAssertTrue(app.buttons["remove-draft-image"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["send-request"].isEnabled)
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "ios-heic-" + language
        screenshot.lifetime = .keepAlways
        self.add(screenshot)
    }

    func testHEICPhotoThumbnailEnglish() { pickPhoto(language: "en-US") }
    func testHEICPhotoThumbnailChinese() { pickPhoto(language: "zh-CN") }
}
