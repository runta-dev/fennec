import XCTest

/// Steps shared by the UI tests since home became the workspace (FEN-108): there
/// is no Sessions tab or new-session menu, the signed-in home is the workspace
/// screen, and a session's chat opens from a thread's live card.
extension XCUIApplication {
    /// The signed-in home's title menu (the open workspace).
    var workspaceHome: XCUIElement { buttons["workspace-menu"] }

    /// The App Review demo lasts until Sign out, across launches, so a test
    /// that needs the sign-in page signs out of whatever an earlier test left.
    /// Does nothing on the sign-in page.
    func signOutIfSignedIn() {
        guard workspaceHome.waitForExistence(timeout: 5) else { return }
        let account = buttons.matching(NSPredicate(format: "label IN %@", ["Account", "账户"])).firstMatch
        account.tap()
        let signOut = buttons.matching(NSPredicate(format: "label IN %@", ["Sign out", "退出登录"])).firstMatch
        XCTAssertTrue(signOut.waitForExistence(timeout: 5), "Account has no Sign out")
        for _ in 0..<6 { if signOut.isHittable { break }; swipeUp() }
        signOut.tap()
        XCTAssertTrue(workspaceHome.waitForNonExistence(timeout: 10), "still signed in after Sign out")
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
        XCTAssertTrue(workspaceHome.waitForExistence(timeout: 10), "the demo's home did not open")
    }

    /// Opens a request's thread from home.
    func openRequest(_ number: Int) {
        let row = descendants(matching: .any)["request-\(number)"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10), "request \(number) is not on home")
        for _ in 0..<5 { if row.isHittable { break }; swipeUp() }
        row.tap()
    }

    /// Opens the session working on a request through its thread's live
    /// card. In the demo, request 121 is worked on by "Fennec iOS mockups"
    /// (Claude Code).
    func openLiveSession(request number: Int = 121) {
        openRequest(number)
        let live = descendants(matching: .any)["thread-live"].firstMatch
        XCTAssertTrue(live.waitForExistence(timeout: 5), "request \(number) has no live card")
        live.tap()
        XCTAssertTrue(textViews["chat-composer"].waitForExistence(timeout: 5), "the live card did not open the session")
    }
}
