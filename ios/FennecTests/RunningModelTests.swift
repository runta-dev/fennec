import XCTest
@testable import Fennec

/// FEN-757: the thread header shows the model the thread really runs, read
/// the same way as Desktop's `Request::running_model` (FEN-743).
final class RunningModelTests: XCTestCase {
    private func decode(_ json: String) throws -> BoardRequest {
        try JSONDecoder().decode(BoardRequest.self, from: Data(json.utf8))
    }

    func testTheLatestRunNamesTheModel() throws {
        let started = try decode(#"{"number":1,"title":"t","status":"working","agent":"codex","model":"gpt-6","runs":[{"id":"a","model":"gpt-6"},{"id":"b","model":"gpt-6.2-sol"}]}"#)
        XCTAssertEqual(started.runningModel, "gpt-6.2-sol")
    }

    func testTheAgentsDefaultShowsWhenNoneWasAsked() throws {
        let defaulted = try decode(#"{"number":1,"title":"t","status":"review","agent":"kimi","runs":[{"id":"a","model":"magpie/kimi-code/k3.1-pro"}]}"#)
        XCTAssertEqual(defaulted.runningModel, "magpie/kimi-code/k3.1-pro")
    }

    func testTheAskedModelShowsUntilARunKnowsBetter() throws {
        let asked = try decode(#"{"number":1,"title":"t","status":"working","agent":"kimi","model":"magpie/zai/glm-5.3","runs":[{"id":"a"},{"id":"b","model":""}]}"#)
        XCTAssertEqual(asked.runningModel, "magpie/zai/glm-5.3")
        let notStarted = try decode(#"{"number":1,"title":"t","status":"working","agent":"codex","model":"gpt-6.2-sol"}"#)
        XCTAssertEqual(notStarted.runningModel, "gpt-6.2-sol")
    }

    func testNothingShowsWhenItIsNotKnown() throws {
        XCTAssertNil(try decode(#"{"number":1,"title":"t","status":"resolved","agent":"claude","runs":[{"id":"a"}]}"#).runningModel)
        XCTAssertNil(try decode(#"{"number":1,"title":"t","status":"working","model":"","runs":[{"id":"a","model":""}]}"#).runningModel)
        // Desktop shows the model only beside an agent.
        XCTAssertNil(try decode(#"{"number":1,"title":"t","status":"working","model":"gpt-6.2-sol"}"#).runningModel)
    }
}
