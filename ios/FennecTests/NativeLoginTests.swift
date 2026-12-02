import FennecCore
import AuthenticationServices
import XCTest
@testable import Fennec

final class NativeLoginTests: XCTestCase {
    func testStaleAppleSessionExplainsFailureWithoutAnotherLogin() {
        XCTAssertEqual(RuntaAuth.message(for: "apple_session_email_required"), L10n.text("ios.apple_session_email_required"))
        let english = L10n.text("ios.apple_session_email_required", language: "en-US")
        let chinese = L10n.text("ios.apple_session_email_required", language: "zh-CN")
        XCTAssertTrue(english.contains("Apple provided your email"))
        XCTAssertNotEqual(english, chinese)
        XCTAssertNotEqual(chinese, "ios.apple_session_email_required")
    }
    func testMissingAppleEmailShowsLocalizedConsentRecovery() {
        XCTAssertEqual(RuntaAuth.message(for: "apple_email_required"), L10n.text("ios.apple_email_required"))
        let english = L10n.text("ios.apple_email_required", language: "en-US")
        let chinese = L10n.text("ios.apple_email_required", language: "zh-CN")
        XCTAssertTrue(english.contains("Settings"))
        XCTAssertTrue(english.contains("stop using Fennec/Runta"))
        XCTAssertNotEqual(english, chinese)
        XCTAssertNotEqual(chinese, "ios.apple_email_required")
    }

    @MainActor
    func testAppleRequestAlwaysIncludesEmailAndNameScopes() {
        let request = ASAuthorizationAppleIDProvider().createRequest()
        RuntaAuth.configureAppleRequest(request, nonce: "nonce-digest", epoch: 7)
        XCTAssertEqual(request.requestedScopes, [.email, .fullName])
        XCTAssertEqual(request.nonce, "nonce-digest")
        XCTAssertEqual(request.state, "7")
    }

    func testExchangeFailuresAlwaysHaveSafeVisibleDetails() throws {
        for detail in ["", "private-token", "stage=id_token http=400 code=nonce_mismatch time=2026-12-02T22:24:00+08:00"] {
            let data = try JSONSerialization.data(withJSONObject: ["status": "signed_out", "error": "authorization_failed", "detail": detail])
            let snapshot = try JSONDecoder().decode(AccountSnapshot.self, from: data)
            let diagnostic = try XCTUnwrap(RuntaAuth.loginFailureDetail(snapshot, environment: "integration"))
            XCTAssertTrue(diagnostic.contains("environment=integration"))
            XCTAssertTrue(diagnostic.contains("time="))
            XCTAssertFalse(diagnostic.contains("private-token"))
            if detail.hasPrefix("stage=") { XCTAssertTrue(diagnostic.contains("code=nonce_mismatch")) }
        }
    }

    func testAppleAuthorizationDiagnosticsKeepCodesWithoutProviderPayloads() {
        let underlying = NSError(domain: "AKAuthenticationError", code: -7026, userInfo: [NSLocalizedDescriptionKey: "private-token"])
        let error = NSError(domain: ASAuthorizationErrorDomain, code: 1000, userInfo: [
            NSUnderlyingErrorKey: underlying,
            NSLocalizedDescriptionKey: "private-email",
            "token": "private-token"
        ])
        let detail = RuntaAuth.appleAuthorizationFailure(error)
        XCTAssertTrue(detail.contains("code=1000"))
        XCTAssertTrue(detail.contains("AKAuthenticationError code=-7026"))
        XCTAssertFalse(detail.contains("private-"))
        XCTAssertFalse(RuntaAuth.appleAuthorizationFailure(NSError(domain: "private-token", code: 7)).contains("private-token"))
    }

    func testAppleButtonCopyFollowsAppLanguage() {
        let english = L10n.text("ios.apple_signin", language: "en-US")
        let chinese = L10n.text("ios.apple_signin", language: "zh-CN")
        XCTAssertEqual(english, "Sign in with Apple")
        XCTAssertNotEqual(chinese, english)
        XCTAssertNotEqual(chinese, "ios.apple_signin")
    }

    func testBridgeRoutesCallbacksWithoutTreatingThemAsPairing() {
        XCTAssertEqual(FennecmobileDeepLinkRoute("fennec://auth/callback?code=example"), "auth/callback")
        XCTAssertEqual(FennecmobileDeepLinkRoute("fennec://pair#code=example&api=https%3A%2F%2Fapi.runta.com"), "pair")
        for url in ["fennec://auth/callback?code=a&code=b", "fennec://auth/complete?state=example", "fennec://other", "fennec://auth/callback#access_token=example"] {
            XCTAssertEqual(FennecmobileDeepLinkRoute(url), "")
        }
    }

    func testEmailSnapshotKeepsAppSignedOutUntilAPIKeyArrives() throws {
        let json = #"{"status":"authorizing","epoch":7,"revision":8,"email_code":true}"#
        let snapshot = try JSONDecoder().decode(AccountSnapshot.self, from: Data(json.utf8))
        XCTAssertEqual(snapshot.epoch, 7)
        XCTAssertEqual(snapshot.email_code, true)
        XCTAssertEqual(RuntaAuth.status(for: snapshot), .authorizing(nil))
    }
}
