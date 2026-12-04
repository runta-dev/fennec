import XCTest
@testable import Fennec

/// FEN-830: Lock Screen notifications.
final class PushNotificationsTests: XCTestCase {
    func testTokenIsLowerCaseHex() {
        XCTAssertEqual(PushNotifications.hex(Data([0x00, 0x0f, 0xab, 0xff])), "000fabff")
    }

    func testNotificationNamesItsThread() {
        let info: [AnyHashable: Any] = ["aps": ["alert": ["title": "Waiting for Mac"]], "fennec": ["project": "fennec-c98514", "number": 830]]
        XCTAssertEqual(PushNotifications.thread(from: info), PushThread(project: "fennec-c98514", number: 830))
    }

    func testNotificationWithoutAThreadOpensNothing() {
        XCTAssertNil(PushNotifications.thread(from: ["aps": [:]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["project": "", "number": 1]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["project": "p", "number": 0]]))
        XCTAssertNil(PushNotifications.thread(from: ["fennec": ["project": "p", "number": "830"]]))
    }

    func testDebugBuildsUseTheAPNsSandbox() {
        XCTAssertEqual(PushNotifications.apnsEnvironment, "sandbox")
        XCTAssertTrue(PushNotifications.deviceID.hasPrefix("ios-"))
    }
}
