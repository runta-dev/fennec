import Foundation
import XCTest

final class WatchdogFixture: XCTestCase {
    @objc func testExample() {
        switch ProcessInfo.processInfo.environment["FENNEC_WATCHDOG_XCTEST_MODE"] {
        case "hang":
            while true { Thread.sleep(forTimeInterval: 1) }
        case "fail":
            XCTFail("Deliberate watchdog fixture failure")
        default:
            XCTAssertEqual(2 + 2, 4)
        }
    }
}

let suite = XCTestSuite(forTestCaseClass: WatchdogFixture.self)
suite.run()
exit(suite.testRun?.hasSucceeded == true ? 0 : 1)
