import XCTest

final class MessageFormUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testSingleSubmitsImmediatelyAndMultiWaitsForSendInBothThemes() {
        let app = XCUIApplication()
        for appearance in ["light", "dark"] {
            for kind in ["onboarding", "single", "multi"] {
                app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", kind, "-PreviewFormFailure", "NO", "-appLanguage", "en-US", "-appearance", appearance]
                app.launch()
                let option = app.buttons[kind == "onboarding" ? "form-option-first_tasks-code" : "form-option-region-sg"]
                XCTAssertTrue(option.waitForExistence(timeout: 10))
                let before = XCTAttachment(screenshot: app.screenshot())
                before.name = "fen794-" + kind + "-" + appearance + "-empty"
                before.lifetime = .keepAlways
                add(before)
                let send = app.buttons["form-send"]
                if kind == "multi" {
                    XCTAssertTrue(send.exists)
                    XCTAssertFalse(send.isEnabled)
                    option.tap()
                    XCTAssertTrue(send.isEnabled)
                    XCTAssertTrue(option.isSelected)
                    XCTAssertEqual(app.staticTexts["form-selection-count"].label, "1 selected")
                    XCTAssertFalse(app.staticTexts["✓ Submitted"].exists)
                    let selected = XCTAttachment(screenshot: app.screenshot())
                    selected.name = "fen794-multi-" + appearance + "-selected"
                    selected.lifetime = .keepAlways
                    add(selected)
                    option.tap()
                    XCTAssertFalse(send.isEnabled)
                    XCTAssertEqual(app.staticTexts["form-selection-count"].label, "0 selected")
                    option.tap()
                    app.buttons["form-option-region-jp"].tap()
                    XCTAssertEqual(app.staticTexts["form-selection-count"].label, "2 selected")
                    send.tap()
                } else {
                    XCTAssertFalse(send.exists)
                    option.tap()
                }
                // A direct single choice settles as Submitted too, not "Selected B" (FEN-1083).
                XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Submitted")).firstMatch.waitForExistence(timeout: 5))
                app.terminate()
            }
        }
    }

    func testSubmissionReturnsFocusToComposerForEveryInputForm() {
        let app = XCUIApplication()
        for kind in ["other", "multi-other", "text", "fields", "steps"] {
            app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", kind, "-PreviewFormFailure", "NO", "-appLanguage", "en-US"]
            app.launch()
            XCTAssertTrue(app.textFields["preview-composer"].waitForExistence(timeout: 10))
            if kind == "other" || kind == "multi-other" || kind == "steps" {
                let other = app.textFields["form-other-input-region"]
                other.tap()
                other.typeText("Another region\n")
            }
            if kind == "text" || kind == "steps" {
                let name = app.textFields["Your name"]
                XCTAssertTrue(name.waitForExistence(timeout: 3))
                name.tap()
                name.typeText("Alex\n")
            }
            if kind == "fields" {
                for label in ["Street address", "City", "Postal code"] {
                    let field = app.textFields[label]
                    field.tap()
                    field.typeText(label == "Postal code" ? "12345\n" : "Example")
                }
            }
            XCTAssertTrue(app.staticTexts["✓ Submitted"].waitForExistence(timeout: 3))
            app.typeText("Composer")
            XCTAssertEqual(app.textFields["preview-composer"].value as? String, "Composer")
            XCTAssertEqual(app.textFields.count, 1)
            app.terminate()
        }
    }

    func testClosedFormDisablesInputsAndReturnsFocus() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "other", "-appLanguage", "en-US"]
        app.launch()
        let other = app.textFields["form-other-input-region"]
        XCTAssertTrue(other.waitForExistence(timeout: 10))
        other.tap()
        other.typeText("Unfinished")
        app.buttons["preview-form-close"].tap()
        XCTAssertTrue(app.staticTexts["No longer needs an answer."].waitForExistence(timeout: 3))
        XCTAssertFalse(other.isEnabled)
        app.typeText("Composer")
        XCTAssertEqual(app.textFields["preview-composer"].value as? String, "Composer")
    }

    func testFailedSubmissionKeepsAnswerEditable() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "other", "-PreviewFormFailure", "YES", "-appLanguage", "en-US"]
        app.launch()
        let other = app.textFields["form-other-input-region"]
        XCTAssertTrue(other.waitForExistence(timeout: 10))
        other.tap()
        other.typeText("Another region\n")
        XCTAssertTrue(app.staticTexts["Couldn't submit. Try again."].waitForExistence(timeout: 3))
        XCTAssertTrue(other.isEnabled)
        XCTAssertEqual(other.value as? String, "Another region")
    }

    func testFormRenderingAndStepNavigation() {
        let app = XCUIApplication()
        for language in ["en-US", "zh-CN"] {
            for kind in ["single", "multi", "other", "steps", "password", "fields", "task", "decision", "submitted"] {
                app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", kind, "-appLanguage", language, "-appearance", "light"]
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
                if kind == "task" {
                    // FEN-643: the secondary button reads Ignore, never "Can't do it".
                    XCTAssertTrue(app.buttons[language == "en-US" ? "Ignore" : "\u{5ffd}\u{7565}"].exists)
                    XCTAssertFalse(app.buttons["Can't do it"].exists)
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
                app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "long", "-appLanguage", language, "-appearance", appearance]
                app.launch()
                let other = app.textFields["form-other-input-region"]
                XCTAssertTrue(other.waitForExistence(timeout: 10))
                XCTAssertEqual(other.placeholderValue, language == "en-US" ? "Something else" : "其他想法")
                let short = app.staticTexts["Singapore"]
                let long = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Restore the latest backup")).firstMatch
                XCTAssertGreaterThan(long.frame.height, short.frame.height * 2)
                XCTAssertEqual(long.frame.minX, short.frame.minX, accuracy: 1)
                XCTAssertLessThanOrEqual(long.frame.maxX, app.frame.maxX)
                // FEN-734 #2856: typed text starts where option text does.
                XCTAssertEqual(other.frame.minX, short.frame.minX, accuracy: 1)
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

    /// FEN-734: a submitted form keeps its answers, read-only, above the
    /// badge; a one-time code shows only its ends.
    func testSubmittedFormShowsAnswers() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "submitted", "-appLanguage", "en-US"]
        app.launch()
        XCTAssertTrue(app.staticTexts["✓ Submitted"].waitForExistence(timeout: 10))
        let region = app.descendants(matching: .any)["form-answer-region"]
        XCTAssertTrue(region.exists)
        XCTAssertTrue(region.label.contains("Tokyo"))
        XCTAssertFalse(region.label.contains("Singapore"))
        let code = app.descendants(matching: .any)["form-answer-code"]
        XCTAssertTrue(code.exists)
        XCTAssertTrue(code.label.contains("4/0A\u{2022}\u{2022}\u{2022}\u{2022}\u{2022}\u{2022}TkdT"), code.label)
        XCTAssertFalse(code.label.contains("3qG3g3VEGfhHJ60"))
        XCTAssertEqual(app.textFields.count, 1)
    }

    /// FEN-734: typed text starts inside the box, not on its outline.
    func testTextFieldKeepsInnerPadding() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "text", "-appLanguage", "en-US", "-appearance", "dark"]
        app.launch()
        let name = app.textFields["Your name"]
        XCTAssertTrue(name.waitForExistence(timeout: 10))
        name.tap()
        name.typeText(String(repeating: "4/0AUn6Hd__3qG3g3VEGfhHJ60v2WL1utfJ7P3RHfPmxUsglrXb7GJTkdT", count: 2))
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = "ios-form-text-padding"
        screenshot.lifetime = .keepAlways
        add(screenshot)
    }

    func testOtherReturnAdvancesAndPreservesAnswer() {
        let app = XCUIApplication()
        app.launchArguments = ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewMessageForm", "steps", "-appLanguage", "en-US"]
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
