import XCTest
@testable import Fennec

final class ActorNameTests: XCTestCase {
    /// FEN-608: the agent that works for the person reads as "Fennec", never "owner agent".
    func testActorNamesReadAsTheUserSeesThem() {
        for recorded in ["owner agent", "Owner agent", "owner", "fennec", " fennec "] {
            XCTAssertEqual(ActorName.display(recorded), "Fennec", recorded)
        }
        XCTAssertEqual(ActorName.display("claude (DEE-2)"), "Claude Code")
        XCTAssertEqual(ActorName.display("codex"), "Codex")
        XCTAssertEqual(ActorName.display("human:jordanlee"), "jordanlee")
        XCTAssertEqual(ActorName.display("jordanlee"), "jordanlee")
    }
}
