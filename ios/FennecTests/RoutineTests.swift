import XCTest
@testable import Fennec

final class RoutineTests: XCTestCase {
    func testChannelKeepsUnrelatedProposalsReadable() throws {
        let data = Data(#"{"messages":[{"id":1,"body":"Agenda","proposal":{"action":"agenda","state":"pending","watcher":{}}},{"id":2,"body":"Keep CI healthy","proposal":{"action":"create","state":"started","watcher":{"name":"ci","title":"CI"}}}]}"#.utf8)
        let channel = try JSONDecoder().decode(RoutineChannel.self, from: data)
        XCTAssertEqual(channel.messages?.count, 2)
        XCTAssertFalse(channel.messages![0].proposal!.isRoutine)
        XCTAssertTrue(channel.messages![1].proposal!.isRoutine)
    }

    func testZeroTimeIsNotARun() {
        XCTAssertNil(RoutineTime.date("0001-01-01T00:00:00Z"))
        XCTAssertNotNil(RoutineTime.date("2026-12-01T18:00:00.123456Z"))
    }

    func testStoppedRoutineKeepsPurposeAndScript() throws {
        let data = Data(#"{"ingestions":[{"name":"ci","title":"CI","cadence":60000000000}],"faces":{"ci":{"state":"retired","what":"Keep CI healthy","script":"echo FIRE"}}}"#.utf8)
        let feed = try JSONDecoder().decode(RoutineFeed.self, from: data)
        XCTAssertEqual(feed.faces?["ci"]?.state, "retired")
        XCTAssertEqual(feed.ingestions?.first?.purpose(feed.faces?["ci"]), "Keep CI healthy")
        XCTAssertEqual(feed.faces?["ci"]?.script, "echo FIRE")
    }
}
