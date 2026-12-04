import XCTest
@testable import Fennec

/// FEN-687: the reasons the board writes on a request read as fixed,
/// translated copy; the raw start or delivery error never reaches the person.
final class BoardFailureTests: XCTestCase {
    func testBoardFailuresAreTranslatedAndHideTheRawError() {
        let cases: [(String, String)] = [
            ("", "desktop.stalled"),
            ("The agent stopped without reporting back", "desktop.stalled"),
            ("Stopped before the agent reported back", "desktop.failure_stopped"),
            ("The session ended without a result", "desktop.failure_session_ended"),
            ("The session could not start: exec: \"claude\": executable file not found in $PATH", "desktop.failure_could_not_start"),
            ("queued, not submitted: tmux: pane %3 not found", "desktop.failure_not_submitted"),
            ("No agent to work on it: pick one in the New Request box", "desktop.failure_no_agent"),
            ("Its images did not reach the computer that runs it", "desktop.failure_images_missing"),
            ("Inkwell is not signed in on cloud. Sign in from the Fennec app or `fen agent login inkwell`.", "desktop.failure_agent_sign_in"),
            ("dial tcp 10.0.0.4:22: i/o timeout", "desktop.failure_other"),
        ]
        for (failure, key) in cases {
            XCTAssertEqual(BoardFailure.key(failure), key, failure)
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
