import XCTest
@testable import Fennec

final class AccountDeletionTests: XCTestCase {
    func testProfileParsesPendingAccountDeletion() {
        let active = Profile(object: [
            "display_name": "Alex",
            "email": "alex@example.com",
            "account_status": "active",
        ])
        XCTAssertFalse(active.isDeletionPending)
        XCTAssertEqual(active.accountStatus, "active")
        XCTAssertNil(active.deletionRequestedAt)

        let pending = Profile(object: [
            "display_name": "Alex",
            "email": "alex@example.com",
            "account_status": "account_deletion_pending",
            "deletion_requested_at": "2026-12-02T03:30:00Z",
        ])
        XCTAssertTrue(pending.isDeletionPending)
        XCTAssertEqual(pending.deletionRequestedAt, "2026-12-02T03:30:00Z")
    }

    func testSignInErrorMapsAccountDeletionPending() {
        let message = RuntaAuth.message(for: "account_deletion_pending")
        XCTAssertEqual(message, L10n.text("ios.account_deletion_pending"))
        XCTAssertNotEqual(message, "ios.account_deletion_pending")
    }

    func testAccountDeletionCopyLocalizedInEnglishAndChinese() {
        let keys = [
            "ios.delete_account",
            "ios.delete_account_confirm_title",
            "ios.delete_account_confirm_message",
            "ios.delete_account_confirm_action",
            "ios.account_deletion_pending",
            "ios.account_deletion_pending_title",
            "ios.account_deletion_pending_body",
        ]
        for key in keys {
            let en = L10n.text(key, language: "en-US")
            let zh = L10n.text(key, language: "zh-CN")
            XCTAssertNotEqual(en, key, "Missing en-US translation for \(key)")
            XCTAssertNotEqual(zh, key, "Missing zh-CN translation for \(key)")
            XCTAssertNotEqual(en, zh, "Expected localized zh-CN copy for \(key)")
        }
    }
}
