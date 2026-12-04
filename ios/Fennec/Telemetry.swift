import Foundation
import Observation

@MainActor
@Observable
final class Telemetry {
    enum Operation: String, CaseIterable {
        case login, channelOpen = "channel_open", projectSwitch = "project_switch"
        case messageSend = "message_send", projectsLoad = "projects_load"
        case threadsLoad = "threads_load", messagesLoad = "messages_load"
    }

    struct Span {
        let operation: Operation
        let started = ContinuousClock.now
        let generation: UUID
        let userID: String?
    }

    static let shared = Telemetry()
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
    /// Whether events now carry the account ID (signed in, profile resolved).
    var identified: Bool { userID != nil }
    private let defaults: UserDefaults
    private let endpoint: URL
    private let session: URLSession
    private let sessionID = UUID().uuidString.lowercased()
    private var generation = UUID()
    private var queue: [[String: Any]] = []
    private var pending: Task<Void, Never>?
    private var request: URLSessionDataTask?
    private let permitted: Bool

    init(defaults: UserDefaults = .standard, endpoint: URL? = nil, session: URLSession? = nil) {
        self.defaults = defaults
        let environment = ProcessInfo.processInfo.environment
        #if DEBUG
        let testingEndpoint = environment["FENNEC_TELEMETRY_TEST"] == "1"
        self.endpoint = endpoint ?? URL(string: testingEndpoint
            ? "https://fennec-website-test.runta-inc.workers.dev/api/telemetry"
            : "https://runfennec.com/api/telemetry")!
        permitted = endpoint != nil || testingEndpoint || (environment["XCTestConfigurationFilePath"] == nil && NSClassFromString("XCTestCase") == nil && !defaults.bool(forKey: "PreviewSignedIn") && !ReviewDemo.enabled)
        #else
        self.endpoint = endpoint ?? URL(string: "https://runfennec.com/api/telemetry")!
        permitted = true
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
        generation = UUID()
        pending?.cancel()
        pending = nil
        request?.cancel()
        request = nil
        queue.removeAll()
        installID = value && permitted ? UUID().uuidString.lowercased() : nil
        if let installID { defaults.set(installID, forKey: "telemetry.installID") }
        else { defaults.removeObject(forKey: "telemetry.installID") }
    }

    func start() { record(event: "app_started", fields: [:], identity: userID) }

    func identify(_ id: String?) {
        userID = id.flatMap { UUID(uuidString: $0)?.uuidString.lowercased() }
    }

    var diagnosticSummary: String {
        installID.map { "install_id=\($0)" } ?? "telemetry=off"
    }

    func begin(_ operation: Operation) -> Span? {
        guard enabled, permitted else { return nil }
        return Span(operation: operation, generation: generation, userID: userID)
    }

    func finish(_ span: Span?, error: Error? = nil) {
        guard let span, span.generation == generation else { return }
        let duration = span.started.duration(to: .now).components
        var fields: [String: Any] = [
            "op": span.operation.rawValue,
            "duration_ms": Double(duration.seconds) * 1000 + Double(duration.attoseconds) / 1e15,
            "outcome": "ok"
        ]
        if let error {
            let category = Self.category(error)
            fields["error"] = category
            fields["outcome"] = category == "timeout" || category == "canceled" ? category : "failed"
        }
        record(event: "operation_finished", fields: fields, identity: span.operation == .login ? userID : span.userID)
    }

    static func category(_ error: Error) -> String {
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
        return "unknown"
    }

    private func record(event: String, fields: [String: Any], identity: String? = nil) {
        guard enabled, permitted, let installID, let schemaVersion = Self.schemaVersion, queue.count < 64 else { return }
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
            "event": event, "schema": schemaVersion, "client": "ios", "os": "ios",
            "version": Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0",
            "channel": channel, "arch": architecture, "install_id": installID, "session_id": sessionID
        ]
        payload.merge(fields) { _, new in new }
        if let identity { payload["user_id"] = identity }
        queue.append(payload)
        guard pending == nil else { return }
        pending = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
            self?.pending = nil
            self?.flush()
        }
    }

    func flush() {
        guard enabled, permitted, request == nil, !queue.isEmpty else { return }
        let batch = Array(queue.prefix(16))
        queue.removeFirst(batch.count)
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
                if !self.queue.isEmpty { self.flush() }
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
