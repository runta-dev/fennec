import XCTest
@testable import Fennec

/// FEN-938: structured failure_code values map to fixed, translated copy;
/// unknown or missing codes fall back to generic copy, never raw error text.
final class BoardFailureTests: XCTestCase {
    func testBoardFailuresAreTranslatedAndHideTheRawError() {
        let cases: [(String?, String?, String)] = [
            (nil, nil, "desktop.failure_other"),
            ("stalled", nil, "desktop.stalled"),
            ("stopped", nil, "desktop.failure_stopped"),
            ("session_ended", nil, "desktop.failure_session_ended"),
            ("could_not_start", nil, "desktop.failure_could_not_start"),
            ("unconfirmed", nil, "desktop.failure_unconfirmed"),
            ("not_submitted", nil, "desktop.failure_not_submitted"),
            ("no_agent", nil, "desktop.failure_no_agent"),
            ("images_missing", nil, "desktop.failure_images_missing"),
            ("messages_missing", nil, "desktop.failure_messages_missing"),
            ("agent_sign_in", nil, "desktop.failure_agent_sign_in"),
            ("other", nil, "desktop.failure_other"),
            (nil, "dial tcp 10.0.0.4:22: i/o timeout", "desktop.failure_other"),
        ]
        for (code, failure, key) in cases {
            XCTAssertEqual(BoardFailure.key(code: code, failure: failure), key, code ?? failure ?? "")
            for language in ["en-US", "zh-CN"] {
                let shown = L10n.text(key, language: language)
                XCTAssertNotEqual(shown, key, "\(key) has no \(language) copy")
                for raw in ["exec:", "tmux", "New Request box", "dial tcp", "fen agent login"] {
                    XCTAssertFalse(shown.contains(raw), "\(language) \(key): \(shown)")
                }
            }
        }
        XCTAssertTrue(L10n.text("desktop.failure_stopped", language: "zh-CN").unicodeScalars.contains { (0x4E00...0x9FFF).contains($0.value) })
    }
}
