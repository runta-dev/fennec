import XCTest

/// App Review's sign-in: appreview@runta.com sends no code, any code opens the
/// demo, and every main screen works in it with nothing from the network:
/// the workspace home, threads (reply, Mark done), the session behind a thread's
/// live card with recorded replies and its terminal, file and web page
/// previews, Account's cloud usage, the privacy policy links, and Sign out.
/// Also the QR sign-in page a reviewer may open first.
/// Runs in Release too (no Debug-only launch arguments). Screenshots go to
/// /tmp/fennec-review-demo.
final class ReviewDemoUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    func testReviewEmailOpensDemoWithRecordedReplies() {
        let app = launch()
        app.signOutIfSignedIn()
        // Case and a trailing space don't matter; any code opens the demo.
        app.signInToReviewDemo(address: "AppReview@runta.com ", code: "1")
        attach(app, "01-home")

        // Request 121's live card opens its session, which answers with a
        // recorded reply. Its second message plays the third recording.
        app.openLiveSession(request: 121)
        let input = app.textViews["chat-composer"]
        input.tap()
        input.typeText("Review authorization in my project")
        app.buttons["composer-send"].tap()
        XCTAssertTrue(text(app, "RetryDelay").waitForExistence(timeout: 15))
        XCTAssertTrue(text(app, "No commit was created").waitForExistence(timeout: 25))
        attach(app, "02-reply")

        // The demo survives a relaunch, and Sign out returns to sign-in.
        app.terminate()
        app.launch()
        XCTAssertTrue(app.workspaceHome.waitForExistence(timeout: 10))
        app.signOutIfSignedIn()
        XCTAssertTrue(app.buttons["Sign in with email"].waitForExistence(timeout: 10))
    }

    /// The terminal opens from the session menu of the session behind a
    /// thread's live card and replays its recorded terminal, read only.
    func testDemoTerminal() {
        let app = signedInDemo()
        app.openLiveSession(request: 121)
        app.buttons["Session menu"].tap()
        let open = app.buttons["Open terminal"]
        XCTAssertTrue(open.waitForExistence(timeout: 3))
        XCTAssertTrue(open.isEnabled, "Open terminal is disabled in the demo")
        attach(app, "03-session-menu")
        open.tap()
        XCTAssertTrue(app.descendants(matching: .any)["demo-terminal"].firstMatch.waitForExistence(timeout: 5))
        sleep(3) // the replay ends
        XCTAssertFalse(app.keyboards.firstMatch.exists, "the read-only terminal raised the keyboard")
        attach(app, "04-terminal")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.buttons["Session menu"].waitForExistence(timeout: 5))
    }

    /// A reply's web page and image cards load and open from the phone.
    func testDemoPreviewCards() {
        let app = previewDemo()
        let page = app.buttons["Preview SSH latency by office"]
        let chart = app.buttons["Preview p95 latency by office"]
        XCTAssertTrue(page.waitForExistence(timeout: 10))
        XCTAssertTrue(chart.waitForExistence(timeout: 10))
        XCTAssertFalse(text(app, "Couldn't load the preview").exists, "a preview card failed")
        // A card is disabled while it loads its file and thumbnail.
        let enabled = NSPredicate(format: "isEnabled == true")
        wait(for: [expectation(for: enabled, evaluatedWith: page), expectation(for: enabled, evaluatedWith: chart)], timeout: 20)
        attach(app, "05-preview-cards")

        page.tap()
        XCTAssertTrue(app.buttons["Close"].waitForExistence(timeout: 10), "the web page didn't open")
        XCTAssertTrue(app.webViews.staticTexts.containing(NSPredicate(format: "label CONTAINS '200 round trips'")).firstMatch.waitForExistence(timeout: 10), "the offline page body did not load")
        attach(app, "06-web-page", screen: true)
        app.buttons["Close"].tap()

        for _ in 0..<3 { if chart.isHittable { break }; app.swipeUp() }
        let menu = app.buttons["Session menu"]
        XCTAssertTrue(menu.isHittable)
        chart.tap()
        // Quick Look draws in its own process on iOS 26, so its buttons
        // aren't in the app's tree; the chat behind it stops being hittable.
        let covered = expectation(for: NSPredicate(format: "isHittable == false"), evaluatedWith: menu)
        wait(for: [covered], timeout: 10)
        sleep(2)
        // The whole screen: an app screenshot leaves Quick Look's view black.
        attach(app, "07-image", screen: true)
        // Close it with its xmark. It opens full screen, where the first
        // tap only brings back its controls.
        let xmark = app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.098))
        for _ in 0..<3 where !menu.isHittable {
            xmark.tap()
            sleep(2)
        }
        attach(app, "07b-image-closed", screen: true)
        XCTAssertTrue(menu.isHittable, "the image preview didn't close")
    }

    func testDocumentPreviewOpensAgainInsideTheApp() {
        let app = previewDemo()
        let document = app.buttons["Preview Latency data"]
        for _ in 0..<5 { if document.isHittable { break }; app.swipeUp() }
        XCTAssertTrue(document.waitForExistence(timeout: 10))
        let menu = app.buttons["Session menu"]
        for sample in 1...2 {
            let started = Date()
            document.tap()
            XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS 'Office,Median,P95'")).firstMatch.waitForExistence(timeout: 10))
            print("FEN761 local-render document sample=\(sample) elapsed_ms=\(Date().timeIntervalSince(started) * 1000)")
            attach(app, "fen761-document-\(sample)", screen: true)
            app.buttons["Close"].tap()
            XCTAssertTrue(menu.isHittable)
        }
    }

    /// Workspaces: the home list, a thread, a reply the sample agent answers,
    /// Mark done, and a working request's live card.
    func testDemoWorkspaces() {
        let app = signedInDemo()
        let reviewed = app.descendants(matching: .any)["request-117"].firstMatch
        XCTAssertTrue(reviewed.waitForExistence(timeout: 5))
        attach(app, "08-workspaces")

        reviewed.tap()
        XCTAssertTrue(app.buttons["Mark done"].waitForExistence(timeout: 5))
        attach(app, "09-thread")
        let composer = app.textFields["thread-composer"].exists ? app.textFields["thread-composer"] : app.textViews["thread-composer"]
        composer.tap()
        composer.typeText("Please also cover the empty state.")
        app.buttons["thread-send"].tap()
        XCTAssertTrue(text(app, "cover the empty state").waitForExistence(timeout: 5))
        // Send keeps the keyboard; a tap on the thread puts it away (FEN-62).
        XCTAssertTrue(app.keyboards.firstMatch.exists, "Send closed the keyboard")
        text(app, "cover the empty state").tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 3), "a tap outside the composer left the keyboard up")
        XCTAssertTrue(text(app, "Ready for your review").waitForExistence(timeout: 15))
        XCTAssertTrue(app.buttons["Mark done"].waitForExistence(timeout: 5))
        attach(app, "10-thread-reply")
        app.buttons["Mark done"].tap()
        // Done: Reopen sits in the composer where Send goes (FEN-220); a new
        // message reopens it too (FEN-118).
        XCTAssertTrue(app.buttons["undo-mark-done"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Mark done"].waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.buttons["thread-reopen"].waitForExistence(timeout: 5), "a done thread offers no Reopen in the composer")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        let working = app.descendants(matching: .any)["request-121"].firstMatch
        XCTAssertTrue(working.waitForExistence(timeout: 5))
        working.tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-live"].firstMatch.waitForExistence(timeout: 5))
        attach(app, "11-thread-live")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.workspaceHome.waitForExistence(timeout: 5))
    }

    /// Account: the cloud computer's meters and billing are filled in.
    func testDemoAccountUsage() {
        let app = signedInDemo()
        app.buttons["Account"].tap()
        XCTAssertTrue(text(app, "App Review").waitForExistence(timeout: 5))
        XCTAssertTrue(text(app, "14.2%").waitForExistence(timeout: 5))
        XCTAssertTrue(text(app, "$25.00").exists)
        XCTAssertTrue(text(app, "61.40 vCPU-h").exists)
        attach(app, "12-account")
    }

    /// The QR sign-in page, which a reviewer may open before using the demo.
    func testScanSignInPage() {
        let app = launch()
        app.signOutIfSignedIn()
        let scan = app.buttons["Scan QR code"]
        XCTAssertTrue(scan.waitForExistence(timeout: 10))
        scan.tap()
        // The camera prompt on first use.
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        // iOS 27's camera alert has more than one button labelled Allow.
        let allow = springboard.alerts.buttons["Allow"].firstMatch
        if allow.waitForExistence(timeout: 3) { allow.tap() }
        XCTAssertTrue(app.buttons["Back"].waitForExistence(timeout: 5))
        let error = app.descendants(matching: .any)["sign-in-error"].firstMatch
        XCTAssertFalse(error.exists, "the scan page shows an error: \(error.exists ? error.staticTexts.allElementsBoundByIndex.map(\.label).joined(separator: " / ") : "")")
        attach(app, "13-scan")
        app.buttons["Back"].tap()
        XCTAssertTrue(app.buttons["Sign in with email"].waitForExistence(timeout: 5))
    }

    /// The privacy policy App Store Connect points to opens from sign-in and
    /// from Account (in the demo, as App Review sees it).
    func testPrivacyPolicyLinksOpenInSafari() {
        let app = launch()
        app.signOutIfSignedIn()

        let signInLink = privacyLink(app)
        XCTAssertTrue(signInLink.waitForExistence(timeout: 10))
        attach(app, "Privacy-Link-Sign-In")
        signInLink.tap()
        assertSafariOpensPrivacyPolicy()
        app.activate()
        // Back from Safari: a tap before Fennec is in front again is lost.
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        let email = app.buttons["Sign in with email"]
        wait(for: [expectation(for: NSPredicate(format: "isHittable == true"), evaluatedWith: email)], timeout: 10)
        app.signInToReviewDemo(code: "1")

        app.buttons["Account"].tap()
        let accountLink = privacyLink(app)
        for _ in 0..<4 { if accountLink.isHittable { break }; app.swipeUp() }
        attach(app, "Privacy-Link-Account")
        accountLink.tap()
        assertSafariOpensPrivacyPolicy()
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.signOutIfSignedIn()
    }

    // MARK: Helpers

    /// SwiftUI's Link is a link, not a button, to accessibility.
    private func privacyLink(_ app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: "privacy-policy").firstMatch
    }

    private func assertSafariOpensPrivacyPolicy(site: String = "runfennec.com") {
        let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
        XCTAssertTrue(safari.wait(for: .runningForeground, timeout: 15))
        // Safari's address bar (TextField "TabBarItemTitle", label "Address")
        // shows the site's host. Only that field is checked: the page body is
        // in Safari's web content process, which XCTest on CI often cannot
        // read even when the page has loaded (FEN-828).
        let address = safari.textFields["TabBarItemTitle"]
        let showsSite = NSPredicate(format: "value CONTAINS[c] %@", site)
        let matched = XCTNSPredicateExpectation(predicate: showsSite, object: address)
        let found = XCTWaiter().wait(for: [matched], timeout: 30) == .completed
        let seen = address.exists ? "type=\(address.elementType.rawValue) id=\(address.identifier) label=\(address.label) value=\(String(describing: address.value))" : "no address bar"
        print("Safari address bar: \(seen)")
        let note = XCTAttachment(string: seen)
        note.name = "Safari-Address-Bar"
        note.lifetime = .keepAlways
        add(note)
        XCTAssertTrue(found, "Safari's address bar does not show \(site): \(seen)")
        _ = safari.staticTexts["Privacy Policy"].firstMatch.waitForExistence(timeout: 10)
        attach(safari, "Privacy-Policy-Safari")
    }


    private func launch() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments += ["-homeMode", "tasks", "-RuntaEnvironment", "production", "-appLanguage", "en-US"]
        app.launch()
        return app
    }

    private func previewDemo() -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments += ["-homeMode", "tasks", "-PreviewSignedIn", "YES", "-PreviewWorkspaceSession", "s10", "-RuntaEnvironment", "integration", "-appLanguage", "en-US"]
        app.launch()
        return app
    }

    /// The demo, signed in from the sign-in page as App Review would.
    private func signedInDemo() -> XCUIApplication {
        let app = launch()
        app.signOutIfSignedIn()
        app.signInToReviewDemo()
        return app
    }

    private func text(_ app: XCUIApplication, _ fragment: String) -> XCUIElement {
        app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", fragment)).firstMatch
    }

    private func attach(_ app: XCUIApplication, _ name: String, screen: Bool = false) {
        let screenshot = screen ? XCUIScreen.main.screenshot() : app.screenshot()
        let shot = XCTAttachment(screenshot: screenshot)
        shot.name = "Review-Demo-" + name
        shot.lifetime = .keepAlways
        add(shot)
        let directory = URL(fileURLWithPath: "/tmp/fennec-review-demo")
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? screenshot.pngRepresentation.write(to: directory.appendingPathComponent("\(name).png"))
    }
}
