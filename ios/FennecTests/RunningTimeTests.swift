import XCTest
@testable import Fennec

final class RunningTimeTests: XCTestCase {
    func testContinuousOutputDoesNotResetElapsedTime() throws {
        var request = try JSONDecoder().decode(BoardRequest.self, from: Data(#"{"number":1,"title":"Running","status":"working","created":"2026-12-03T06:00:00Z","running_since":"2026-12-03T08:00:00Z","updated":"2026-12-03T08:13:00Z"}"#.utf8))
        let now = try XCTUnwrap(boardDate("2026-12-03T08:13:00Z"))
        let minutes = L10n.text("desktop.minutes").replacingOccurrences(of: "{n}", with: "13")
        XCTAssertEqual(request.runningTime(at: now), minutes)
        request.updated = "2026-12-03T08:13:59Z"
        XCTAssertEqual(request.runningTime(at: now.addingTimeInterval(59)), minutes)
        XCTAssertEqual(request.runningTime(at: now.addingTimeInterval(60)), L10n.text("desktop.minutes").replacingOccurrences(of: "{n}", with: "14"))
        XCTAssertEqual(request.runningTime(at: now.addingTimeInterval(47 * 60)), L10n.text("desktop.hours").replacingOccurrences(of: "{n}", with: "1"))
        request.running_since = request.updated
        XCTAssertEqual(request.runningTime(at: now.addingTimeInterval(59)), L10n.text("desktop.now"))
        request.status = "review"
        XCTAssertEqual(request.updatedDate, boardDate("2026-12-03T08:13:59Z"))
    }

    func testLegacyRunningRequestUsesCreationInsteadOfHeartbeat() throws {
        let request = try JSONDecoder().decode(BoardRequest.self, from: Data(#"{"number":1,"title":"Legacy","status":"working","created":"2026-12-03T08:00:00Z","updated":"2026-12-03T08:13:00Z"}"#.utf8))
        XCTAssertEqual(request.runningSinceDate, boardDate("2026-12-03T08:00:00Z"))
    }
}
