import XCTest
@testable import Fennec

final class TelemetryProtocol: URLProtocol {
    static let lock = NSLock()
    static var captured: [URLRequest] = []
    static var stopped = 0
    static func reset() {
        lock.lock()
        defer { lock.unlock() }
        captured = []
        stopped = 0
    }
    static func stopCount() -> Int {
        lock.lock()
        defer { lock.unlock() }
        return stopped
    }
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        Self.lock.lock()
        Self.captured.append(request)
        Self.lock.unlock()
    }
    override func stopLoading() {
        Self.lock.lock()
        Self.stopped += 1
        Self.lock.unlock()
    }
    static func requests() -> [URLRequest] {
        lock.lock()
        defer { lock.unlock() }
        return captured
    }
}

@MainActor
final class TelemetryTests: XCTestCase {
    func testLoginFailureCategories() {
        let cases = [
            "credential_save_failed": "disk", "credentials_unavailable": "disk",
            "access_approval_required": "auth", "account_access_blocked": "auth",
            "apple_email_required": "auth", "apple_session_email_required": "auth",
            "organization_unavailable": "auth", "account_deletion_pending": "auth",
            "credential_creation_failed": "auth", "authorization_failed": "auth",
            "session_expired": "auth", "invalid_email_code": "auth",
            "network_unavailable": "network", "authorization_expired": "timeout",
            "access_denied": "canceled", "canceled": "canceled", "future_failure": "unknown"
        ]
        for (code, expected) in cases {
            XCTAssertEqual(Telemetry.category(Telemetry.LoginFailure(code: code)), expected, code)
        }
    }

    private var defaults: UserDefaults!
    private var suite: String!
    private var telemetry: Telemetry!

    override func setUp() async throws {
        suite = "telemetry-tests-\(UUID())"
        defaults = UserDefaults(suiteName: suite)!
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [TelemetryProtocol.self]
        TelemetryProtocol.reset()
        telemetry = Telemetry(defaults: defaults, endpoint: URL(string: "https://telemetry.invalid/api/telemetry")!, session: URLSession(configuration: config))
    }

    override func tearDown() async throws {
        telemetry.setEnabled(false)
        for _ in 0..<500 {
            if TelemetryProtocol.stopCount() >= TelemetryProtocol.requests().count { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        defaults.removePersistentDomain(forName: suite)
    }

    private func capturedEvents() async throws -> [[String: Any]] {
        for _ in 0..<500 {
            if !TelemetryProtocol.requests().isEmpty { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        let request = try XCTUnwrap(TelemetryProtocol.requests().first)
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
        XCTAssertNil(request.value(forHTTPHeaderField: "Cookie"))
        var data = request.httpBody ?? Data()
        if let stream = request.httpBodyStream {
            stream.open()
            defer { stream.close() }
            var buffer = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let count = stream.read(&buffer, maxLength: buffer.count)
                if count <= 0 { break }
                data.append(contentsOf: buffer.prefix(count))
            }
        }
        return try XCTUnwrap((JSONSerialization.jsonObject(with: data) as? [String: Any])?["events"] as? [[String: Any]])
    }

    func testOptOutClearsPendingEventsCancelsRequestAndRotatesIdentity() async throws {
        let original = telemetry.installID
        let span = telemetry.begin(.messageSend)
        telemetry.start()
        telemetry.setEnabled(false)
        XCTAssertNil(defaults.string(forKey: "telemetry.installID"))
        telemetry.flush()
        XCTAssertTrue(TelemetryProtocol.requests().isEmpty)
        telemetry.setEnabled(true)
        XCTAssertNotEqual(original, telemetry.installID)
        telemetry.finish(span)
        telemetry.start()
        telemetry.flush()
        let events = try await capturedEvents()
        XCTAssertEqual(events.count, 1)
        XCTAssertEqual(events.first?["install_id"] as? String, telemetry.installID)
        telemetry.setEnabled(false)
        for _ in 0..<500 {
            if TelemetryProtocol.stopCount() > 0 { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        XCTAssertGreaterThan(TelemetryProtocol.stopCount(), 0)
        telemetry.start()
        telemetry.flush()
        XCTAssertEqual(TelemetryProtocol.requests().count, 1)
    }

    func testFieldsAndIdentityAreCapturedAtEventTime() async throws {
        let user = UUID().uuidString.lowercased()
        telemetry.start()
        telemetry.identify(user)
        telemetry.finish(telemetry.begin(.login))
        let sending = telemetry.begin(.messageSend)
        telemetry.identify(nil)
        telemetry.finish(sending)
        telemetry.identify("private@example.com")
        telemetry.finish(telemetry.begin(.messagesLoad), error: NSError(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, userInfo: [NSLocalizedDescriptionKey: "private@example.com secret prompt"]))
        telemetry.flush()
        let events = try await capturedEvents()
        XCTAssertEqual(events.count, 4)
        XCTAssertNil(events[0]["user_id"])
        XCTAssertEqual(events[1]["user_id"] as? String, user)
        XCTAssertEqual(events[2]["user_id"] as? String, user)
        XCTAssertNil(events[3]["user_id"])
        XCTAssertEqual(events[3]["outcome"] as? String, "timeout")
        // env splits integration from prod analytics (FEN-886).
        let allowed: Set<String> = ["event", "schema", "client", "os", "env", "version", "channel", "arch", "install_id", "session_id", "user_id", "op", "duration_ms", "outcome", "error", "occurred_at_ms", "instrumentation"]
        for event in events {
            XCTAssertTrue(Set(event.keys).isSubset(of: allowed), "unexpected fields: \(Set(event.keys).subtracting(allowed))")
            XCTAssertNotNil(event["env"] as? String)
            XCTAssertEqual(event["client"] as? String, "ios")
            XCTAssertEqual(event["os"] as? String, "ios")
        }
        let text = String(decoding: try JSONSerialization.data(withJSONObject: events), as: UTF8.self)
        XCTAssertFalse(text.contains("private@example.com"))
        XCTAssertFalse(text.contains("secret prompt"))
    }

    func testDisabledPreferenceSurvivesRelaunch() {
        telemetry.setEnabled(false)
        let restarted = Telemetry(defaults: defaults, endpoint: URL(string: "https://telemetry.invalid")!)
        XCTAssertFalse(restarted.enabled)
        XCTAssertNil(restarted.installID)
        XCTAssertEqual(restarted.diagnosticSummary, "telemetry=off")
    }

    func testOperationsMatchBundledContract() throws {
        let url = try XCTUnwrap(Bundle.main.url(forResource: "telemetry-schema", withExtension: "json"))
        let schema = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
        XCTAssertEqual(Telemetry.schemaVersion, schema["schema"] as? Int)
        XCTAssertGreaterThanOrEqual(try XCTUnwrap(Telemetry.schemaVersion), 2)
        let common = try XCTUnwrap(schema["common"] as? [String: String])
        XCTAssertNotNil(common["user_id"])
        let enums = try XCTUnwrap(schema["enums"] as? [String: [String]])
        let operations = try XCTUnwrap(enums["op"])
        XCTAssertTrue(Telemetry.Operation.allCases.allSatisfy { operations.contains($0.rawValue) })
        let envs = try XCTUnwrap(enums["env"])
        XCTAssertTrue(envs.contains("prod"))
        XCTAssertTrue(envs.contains("integration"))
    }

    func testEnvironmentRouting() async throws {
        telemetry.setEnvironment(.production)
        telemetry.start()
        telemetry.setEnvironment(.integration)
        telemetry.start()
        XCTAssertEqual(telemetry.cloudPreferences["env"] as? String, "integration")
        telemetry.flush()
        let events = try await capturedEvents()
        XCTAssertEqual(events.count, 2)
        XCTAssertEqual(events[0]["env"] as? String, "prod")
        XCTAssertEqual(events[1]["env"] as? String, "integration")
    }

    func testTestWorkerDelivery() async throws {
        guard ProcessInfo.processInfo.environment["FENNEC_TELEMETRY_LIVE_TEST"] == "1" else { throw XCTSkip("Explicit test Worker opt-in required") }
        let client = Telemetry(defaults: defaults, endpoint: URL(string: "https://fennec-website-test.runta-inc.workers.dev/api/telemetry")!)
        print("FEN798_INSTALL_ID=\(client.installID!)")
        client.start()
        client.identify("79800000-0000-4000-8000-000000000001")
        for operation in Telemetry.Operation.allCases { client.finish(client.begin(operation)) }
        client.finish(client.begin(.messagesLoad), error: URLError(.timedOut))
        client.flush()
        try await Task.sleep(for: .seconds(5))
        client.setEnabled(false)
        client.start()
        client.finish(client.begin(.login))
        client.flush()
        try await Task.sleep(for: .seconds(3))
    }
}
