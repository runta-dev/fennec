import Foundation
import CryptoKit
import Observation

@MainActor
@Observable
final class Telemetry {
    struct Trace: Codable, Hashable {
        var project_id: String
        var message_id: String
        var run_id: String?
        var sent_at_ms: Double
        var fields: [String: Any] {
            var result: [String: Any] = ["project_id": project_id, "message_id": message_id]
            if let run_id { result["run_id"] = run_id }
            return result
        }
    }
    @ObservationIgnored var syncCloud: (() async -> Void)?
    @ObservationIgnored private var seenReplies: Set<String> = []
    @ObservationIgnored private var sentMessages: Set<String> = []
    /// FEN-1115: a successful sign-in waits here for the account ID
    /// (`identify`), so it carries user_id like the events after it.
    @ObservationIgnored private var heldLogin: [String: Any]?
    func sent(_ trace: Trace) {
        if sentMessages.count >= 4096 { sentMessages.removeAll() }
        sentMessages.insert(trace.message_id)
    }
    var cloudPreferences: [String: Any] {
        let source = defaults.string(forKey: "telemetry.preferenceID") ?? UUID().uuidString.lowercased()
        defaults.set(source, forKey: "telemetry.preferenceID")
        return ["enabled": enabled && permitted, "user_id": userID ?? "", "env": backendEnv, "source_id": source]
    }

    func reply(_ event: String, traces: [Trace]) {
        guard enabled, permitted else { return }
        let now = Date().timeIntervalSince1970 * 1000
        for trace in traces {
            guard let run = trace.run_id, now - trace.sent_at_ms < 86_400_000 else { continue }
            if seenReplies.count >= 4096 { seenReplies.removeAll() }
            guard seenReplies.insert("\(event):\(trace.message_id):\(run)").inserted else { continue }
            var fields = trace.fields
            fields["duration_ms"] = max(0, now - trace.sent_at_ms)
            fields["outcome"] = "ok"
            fields["step"] = sentMessages.contains(trace.message_id) ? "live" : "history"
            record(event: event, fields: fields, identity: userID)
        }
    }
    enum Operation: String, CaseIterable {
        case login, channelOpen = "channel_open", workspaceSwitch = "project_switch"
        case messageSend = "message_send", workspacesLoad = "projects_load"
        case threadsLoad = "threads_load", messagesLoad = "messages_load"
    }

    struct Span {
        let operation: Operation
        let started = ContinuousClock.now
        let generation: UUID
        let timingGeneration: UUID
        let userID: String?
    }

    static let shared = Telemetry()
    #if DEBUG
    static var ownerQABridge: URL? {
        guard ProcessInfo.processInfo.environment["FENNEC_TELEMETRY_TEST"] == "1",
              let raw = ProcessInfo.processInfo.environment["FENNEC_OWNER_QA_BRIDGE"],
              let url = URL(string: raw), url.scheme == "http", url.host == "127.0.0.1", url.port == 18746 else { return nil }
        return url
    }
    #endif
    static let schemaVersion: Int? = {
        guard let url = Bundle.main.url(forResource: "telemetry-schema", withExtension: "json"),
              let data = try? Data(contentsOf: url),
              let schema = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let version = schema["schema"] as? Int, version >= 2 else { return nil }
        return version
    }()
    private(set) var enabled: Bool
    private(set) var installID: String?
    private var userID: String?
    private var backendEnv: String
    private let defaults: UserDefaults
    private let endpoint: URL
    private let session: URLSession
    private let sessionID = UUID().uuidString.lowercased()
    private var generation = UUID()
    private var timingGeneration = UUID()
    private var timingActive = true
    private var pendingEvents: [[String: Any]] = []
    private var pending: Task<Void, Never>?
    private var request: URLSessionDataTask?
    private let permitted: Bool

    init(defaults: UserDefaults = .standard, endpoint: URL? = nil, session: URLSession? = nil, environment runtaEnv: RuntaEnvironment? = nil) {
        self.defaults = defaults
        self.backendEnv = (runtaEnv ?? RuntaEnvironment.saved).telemetryEnv
        let environment = ProcessInfo.processInfo.environment
        #if DEBUG
        let testingEndpoint = environment["FENNEC_TELEMETRY_TEST"] == "1"
        self.endpoint = endpoint ?? URL(string: testingEndpoint
            ? "https://fennec-website-test.runta-inc.workers.dev/api/telemetry"
            : "https://runfennec.com/api/telemetry")!
        permitted = endpoint != nil || testingEndpoint || (environment["XCTestConfigurationFilePath"] == nil && NSClassFromString("XCTestCase") == nil && !defaults.bool(forKey: "PreviewSignedIn") && !ReviewDemo.enabled)
        #else
        self.endpoint = endpoint ?? URL(string: "https://runfennec.com/api/telemetry")!
        #if PERF_BENCHMARK
        // FEN-1093: release-configuration benchmark builds never report as
        // the stable channel.
        permitted = endpoint != nil
        #else
        permitted = true
        #endif
        #endif
        let configuration = URLSessionConfiguration.ephemeral
        configuration.httpCookieStorage = nil
        configuration.httpShouldSetCookies = false
        configuration.urlCredentialStorage = nil
        configuration.urlCache = nil
        configuration.timeoutIntervalForRequest = 10
        configuration.timeoutIntervalForResource = 15
        self.session = session ?? URLSession(configuration: configuration, delegate: TelemetryRedirectPolicy(), delegateQueue: nil)
        enabled = defaults.object(forKey: "telemetry.enabled") as? Bool ?? true
        if enabled && permitted {
            installID = defaults.string(forKey: "telemetry.installID") ?? UUID().uuidString.lowercased()
            defaults.set(installID, forKey: "telemetry.installID")
        } else {
            defaults.removeObject(forKey: "telemetry.installID")
        }
    }

    func setEnabled(_ value: Bool) {
        guard enabled != value else { return }
        enabled = value
        defaults.set(value, forKey: "telemetry.enabled")
        Task { await syncCloud?() }
        generation = UUID()
        pending?.cancel()
        pending = nil
        request?.cancel()
        request = nil
        pendingEvents.removeAll()
        installID = value && permitted ? UUID().uuidString.lowercased() : nil
        if let installID { defaults.set(installID, forKey: "telemetry.installID") }
        else { defaults.removeObject(forKey: "telemetry.installID") }
    }

    func start() { record(event: "app_started", fields: [:], identity: userID) }

    func setEnvironment(_ environment: RuntaEnvironment) {
        let next = environment.telemetryEnv
        guard backendEnv != next else { return }
        backendEnv = next
        Task { await syncCloud?() }
    }

    func identify(_ id: String?) {
        userID = id.flatMap { UUID(uuidString: $0)?.uuidString.lowercased() }
        #if DEBUG
        if Self.ownerQABridge != nil { userID = "11111111-2222-4333-8444-555555555555" }
        #endif
        if let login = heldLogin {
            heldLogin = nil
            record(event: "operation_finished", fields: login, identity: userID)
        }
        Task { await syncCloud?() }
    }

    var diagnosticSummary: String {
        installID.map { "install_id=\($0)" } ?? "telemetry=off"
    }

    func begin(_ operation: Operation) -> Span? {
        guard enabled, permitted, timingActive else { return nil }
        return Span(operation: operation, generation: generation, timingGeneration: timingGeneration, userID: userID)
    }

    func setTimingActive(_ active: Bool) {
        timingActive = active
        if !active { timingGeneration = UUID() }
    }

    static func sessionFields(_ identity: String) -> [String: Any] {
        var digest = Array(SHA256.hash(data: Data(("fennec-terminal:" + identity).utf8)).prefix(16))
        digest[6] = (digest[6] & 0x0f) | 0x40
        digest[8] = (digest[8] & 0x3f) | 0x80
        let hex = digest.map { String(format: "%02x", $0) }
        let id = [hex[0..<4], hex[4..<6], hex[6..<8], hex[8..<10], hex[10..<16]].map { $0.joined() }.joined(separator: "-")
        return ["message_kind": "session", "run_id": id]
    }

    func finish(_ span: Span?, error: Error? = nil, extra: [String: Any] = [:]) {
        guard let span, span.generation == generation, span.timingGeneration == timingGeneration else { return }
        let duration = span.started.duration(to: .now).components
        var fields: [String: Any] = [
            "op": span.operation.rawValue,
            "duration_ms": Double(duration.seconds) * 1000 + Double(duration.attoseconds) / 1e15,
            "outcome": "ok"
        ]
        fields.merge(extra) { _, new in new }
        if let error {
            let category = Self.category(error)
            fields["error"] = category
            fields["outcome"] = category == "timeout" || category == "canceled" ? category : "failed"
        }
        if span.operation == .login, error == nil, userID == nil {
            heldLogin = fields
            return
        }
        record(event: "operation_finished", fields: fields, identity: span.operation == .login ? userID : span.userID)
    }

    struct LoginFailure: Error {
        let code: String
    }

    static func category(_ error: Error) -> String {
        if let failure = error as? LoginFailure {
            switch failure.code {
            case "canceled", "access_denied": return "canceled"
            case "authorization_expired": return "timeout"
            case "network_unavailable": return "network"
            case "credential_save_failed", "credentials_unavailable": return "disk"
            case "authorization_failed", "organization_unavailable", "account_deletion_pending",
                 "credential_creation_failed", "access_approval_required", "account_access_blocked",
                 "session_expired", "invalid_email_code", "apple_email_required", "apple_session_email_required": return "auth"
            default: return "unknown"
            }
        }
        if error is CancellationError { return "canceled" }
        let failure = error as NSError
        if failure.domain == NSURLErrorDomain {
            switch failure.code {
            case NSURLErrorCancelled: return "canceled"
            case NSURLErrorTimedOut: return "timeout"
            case NSURLErrorUserAuthenticationRequired, NSURLErrorUserCancelledAuthentication: return "auth"
            default: return "network"
            }
        }
        if error is DecodingError { return "decode" }
        // FEN-1028: errors from the Go core arrive as text only; the same
        // words internal/telemetry/errors.go reads.
        let text = failure.localizedDescription.lowercased()
        if text.contains("deadline exceeded") || text.contains("timeout") || text.contains("timed out") { return "timeout" }
        if text.contains("connection") || text.contains("disconnected") || text.contains("eof") || text.contains("network") { return "network" }
        return "unknown"
    }

    private func record(event: String, fields: [String: Any], identity: String? = nil) {
        guard enabled, permitted, let installID, let schemaVersion = Self.schemaVersion, pendingEvents.count < 64 else { return }
        #if arch(arm64)
        let architecture = "arm64"
        #else
        let architecture = "amd64"
        #endif
        #if DEBUG
        let channel = "dev"
        #else
        let channel = "stable"
        #endif
        var payload: [String: Any] = [
            "event": event, "schema": schemaVersion, "client": "ios", "os": "ios", "env": backendEnv,
            "version": Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0",
            "channel": channel, "arch": architecture, "install_id": installID, "session_id": sessionID,
            "occurred_at_ms": Int64(Date().timeIntervalSince1970 * 1000), "instrumentation": 1
        ]
        payload.merge(fields) { _, new in new }
        if let identity { payload["user_id"] = identity }
        pendingEvents.append(payload)
        guard pending == nil else { return }
        pending = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
            self?.pending = nil
            self?.flush()
        }
    }

    func flush() {
        guard enabled, permitted, request == nil, !pendingEvents.isEmpty else { return }
        let batch = Array(pendingEvents.prefix(16))
        pendingEvents.removeFirst(batch.count)
        guard let data = try? JSONSerialization.data(withJSONObject: ["events": batch]) else { return }
        var outgoing = URLRequest(url: endpoint)
        outgoing.httpMethod = "POST"
        outgoing.setValue("application/json", forHTTPHeaderField: "Content-Type")
        outgoing.httpBody = data
        let current = generation
        request = session.dataTask(with: outgoing) { [weak self] _, _, _ in
            Task { @MainActor in
                guard let self, current == self.generation else { return }
                self.request = nil
                if !self.pendingEvents.isEmpty { self.flush() }
            }
        }
        request?.resume()
    }
}

private final class TelemetryRedirectPolicy: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}
