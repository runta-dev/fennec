import XCTest

extension XCUIApplication {
    var sessionsHome: XCUIElement { buttons["open-account"] }

    /// The App Review demo lasts until Sign out, across launches, so a test
    /// that needs the sign-in page signs out of whatever an earlier test left.
    /// Does nothing on the sign-in page.
    func signOutIfSignedIn() {
        guard sessionsHome.waitForExistence(timeout: 5) else { return }
        sessionsHome.tap()
        let signOut = buttons["sign-out"]
        XCTAssertTrue(signOut.waitForExistence(timeout: 5), "Account has no Sign out")
        for _ in 0..<6 { if signOut.isHittable { break }; swipeUp() }
        signOut.tap()
        XCTAssertTrue(sessionsHome.waitForNonExistence(timeout: 10), "still signed in after Sign out")
    }

    /// Signs in to the App Review demo from the email page, as App Review
    /// does: the address sends no code and any code opens the demo.
    func signInToReviewDemo(address: String = "appreview@runta.com", code: String = "000000") {
        let email = buttons["Sign in with email"]
        XCTAssertTrue(email.waitForExistence(timeout: 10))
        email.tap()
        let field = textFields["login-email-address"]
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText(address)
        buttons["Send code"].tap()
        // No request is made, so the code field appears at once.
        let codeField = textFields["login-email-code"]
        XCTAssertTrue(codeField.waitForExistence(timeout: 2))
        codeField.tap()
        codeField.typeText(code)
        buttons["login-email-verify"].tap()
        XCTAssertTrue(sessionsHome.waitForExistence(timeout: 10), "the demo's home did not open")
    }


    func openLiveSession() {
        let row = descendants(matching: .any)["session-s3"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        for _ in 0..<5 { if row.isHittable { break }; swipeUp() }
        row.tap()
        XCTAssertTrue(textViews["chat-composer"].waitForExistence(timeout: 5))
    }
}
