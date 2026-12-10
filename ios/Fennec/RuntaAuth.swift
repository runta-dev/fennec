import AuthenticationServices
import FennecCore
import Foundation
import Observation
import OSLog
import Security

/// Runta sign-in through the Fennec client's own account package
/// (internal/account via gomobile): the same device flow, token handling, and
/// expiry rules as the Mac app. OAuth uses the system authentication window;
/// email OTP stays in native fields. The Go client creates the Runta API key.
@MainActor
@Observable
final class RuntaAuth {
    enum Status: Equatable {
        case restoring
        case signedOut
        case authorizing(URL?)
        case signedIn
        case failed(String)
    }

    private(set) var status: Status = .restoring {
        didSet {
            guard !closed else { return }
            switch status {
            case .authorizing:
                if loginSpan == nil {
                    loginError = nil
                    qrLogin = false
                    loginSpan = Telemetry.shared.begin(.login)
                }
            case .signedIn: break
            case .failed:
                Telemetry.shared.finish(loginSpan, error: loginError ?? Telemetry.LoginFailure(code: "authorization_failed"), extra: loginFields(failed: true))
                loginSpan = nil
                Telemetry.shared.identify(nil)
            case .signedOut:
                Telemetry.shared.finish(loginSpan, error: CancellationError(), extra: loginFields(failed: false))
                loginSpan = nil
                Telemetry.shared.identify(nil)
            case .restoring:
                Telemetry.shared.identify(nil)
            }
        }
    }
    private var loginSpan: Telemetry.Span?
    private var loginError: Error?
    private var closed = false
    private var profileGeneration = UUID()
    private(set) var profile: Profile?

    let core: FennecmobileAuth
    private var watchTask: Task<Void, Never>?
    private var appliedRevision: UInt64?
    private(set) var epoch: Int64 = 0
    private(set) var emailCode = false
    private(set) var emailVerifying = false
    private(set) var emailError = false
    /// What the sign-in provider said about the last failure, shown on tap.
    private(set) var failureDetail: String?
    private var appleDiagnostic: String?

    let environment: RuntaEnvironment
    private static let logger = Logger(subsystem: "com.runta.fennec.ios", category: "AppleSignIn")

    init(environment: RuntaEnvironment) {
        self.environment = environment
        var error: NSError?
        // Each environment keeps its own token, like the Mac's per-environment credentials.
        core = FennecmobileNewAuth(environment.rawValue, KeychainTokenStore(account: environment.keychainAccount), &error)!
        // Sign-in replaces this device's own API key ("Fennec iPhone (ssxd)").
        core.setDeviceKeyName(DeviceIdentity.keyName)
        #if DEBUG
        if UserDefaults.standard.bool(forKey: "PreviewLoginFailure") {
            let snapshot = try! JSONDecoder().decode(AccountSnapshot.self, from: Data(#"{"status":"signed_out","error":"authorization_failed","detail":"stage=id_token http=400 code=audience_mismatch time=2026-12-02T22:24:00+08:00"}"#.utf8))
            status = Self.status(for: snapshot)
            failureDetail = Self.loginFailureDetail(snapshot, environment: environment.rawValue)
            return
        }
        #endif
        let core = self.core
        Task.detached {
            try? core.restore()
            let snapshot = core.snapshot()
            await MainActor.run { self.apply(snapshot) }
        }
        watch()
    }

    /// Stops watching the account; used when switching environments.
    func close() {
        closed = true
        Telemetry.shared.finish(loginSpan, error: CancellationError())
        loginSpan = nil
        Telemetry.shared.identify(nil)
        watchTask?.cancel()
        core.close()
    }

    var isAuthorizing: Bool {
        if case .authorizing = status { return true }
        return false
    }

    var verificationURL: URL? {
        if case .authorizing(let url) = status { return url }
        return nil
    }

    /// True while redeeming a QR code from Fennec on the Mac (no browser sheet).
    private(set) var pairing = false
    /// redeem was called and its own snapshot has not been applied yet. An
    /// older snapshot from the watcher (a restore still finishing, common
    /// right after the QR code switched environments) must not end the
    /// pairing: the sign-in page then showed a bare spinner instead of the
    /// waiting panel (FEN-1282).
    private var redeemStarting = false

    /// Why Runta is not answering while the QR sign-in waits ("network" or
    /// "server"), nil while it answers (account.Snapshot.PollError).
    private(set) var pollError: String?
    /// The login being timed is a QR sign-in, and what stopped its polls last.
    private var qrLogin = false
    private var lastPollError: String?
    /// The QR code ran out before the Mac approved it; kept while the manager
    /// reports that expiry, so the message names the code and the next step.
    private var pairingExpired = false

    /// Telemetry for a QR sign-in (FEN-1282): method qr, and for a code that
    /// expired whether Runta was answering (docs/telemetry.md, login step).
    private func loginFields(failed: Bool) -> [String: Any] {
        guard qrLogin else { return [:] }
        var fields: [String: Any] = ["method": "qr"]
        if failed, (loginError as? Telemetry.LoginFailure)?.code == "authorization_expired" {
            fields["step"] = lastPollError == "network" ? "poll_network" : lastPollError == "server" ? "other" : "code_expired"
        }
        return fields
    }

    /// Signs in with a QR code from Fennec on the Mac; the user approves it in
    /// the Mac's browser, and account.Manager.Redeem polls until then.
    func redeem(_ pairingURL: String) {
        loginError = nil
        loginSpan = Telemetry.shared.begin(.login)
        qrLogin = true
        lastPollError = nil
        pairing = true
        redeemStarting = true
        let core = self.core
        Task.detached {
            do {
                let snapshot = try goCall { core.redeem(pairingURL, error: $0) }
                await MainActor.run {
                    self.redeemStarting = false
                    self.apply(snapshot)
                }
            } catch {
                await MainActor.run {
                    self.redeemStarting = false
                    self.pairing = false
                    self.status = .failed("That isn't a Fennec sign-in code.")
                }
            }
        }
    }

    func signIn(method: String) {
        guard !isAuthorizing else { return }
        appleDiagnostic = nil
        pairing = false
        status = .authorizing(nil)
        // These Go entry points create the attempt synchronously and run all
        // network work in a goroutine, so Cancel cannot overtake its creation.
        do {
            let snapshot = try goCall {
                return core.nativeLogin(method, error: $0)
            }
            apply(snapshot)
        } catch {
            status = .failed("Couldn't start sign-in. Try again.")
        }
    }

    func prepareApple(_ request: ASAuthorizationAppleIDRequest) -> Int64 {
        guard !isAuthorizing else { return 0 }
        signIn(method: "apple")
        let nonce = core.appleNonce(epoch)
        guard isAuthorizing, !nonce.isEmpty else { return 0 }
        Self.configureAppleRequest(request, nonce: nonce, epoch: epoch)
        return epoch
    }

    static func configureAppleRequest(_ request: ASAuthorizationAppleIDRequest, nonce: String, epoch: Int64) {
        request.requestedScopes = [.email, .fullName]
        request.nonce = nonce
        request.state = String(epoch)
    }

    func completeApple(_ result: Result<ASAuthorization, Error>, epoch: Int64) {
        guard epoch > 0, epoch == self.epoch, isAuthorizing else { return }
        switch result {
        case .success(let authorization):
            guard let credential = authorization.credential as? ASAuthorizationAppleIDCredential,
                  credential.state == String(epoch),
                  let data = credential.identityToken,
                  let token = String(data: data, encoding: .utf8) else {
                failSignIn("Apple authorization could not be verified")
                return
            }
            let facts = FennecmobileAppleTokenDiagnostics(token, core.appleNonce(epoch))
            let hasEmail = credential.email?.isEmpty == false
            let emailScope = credential.authorizedScopes.contains(.email)
            let detail = "stage=native_response credential_email_present=\(hasEmail) email_scope_authorized=\(emailScope) \(facts)"
            appleDiagnostic = detail
            Self.logger.notice("environment=\(self.environment.rawValue, privacy: .public) \(detail, privacy: .public)")
            if !core.completeAppleLogin(token, epoch: epoch) {
                failSignIn("Apple authorization could not be verified")
            }
        case .failure(let error):
            let detail = Self.appleAuthorizationFailure(error)
            Self.logger.error("stage=native_authorization environment=\(self.environment.rawValue, privacy: .public) \(detail, privacy: .public)")
            if (error as? ASAuthorizationError)?.code == .canceled {
                cancelSignIn()
            } else {
                failSignIn(detail)
            }
        }
    }

    nonisolated static func appleAuthorizationFailure(_ error: Error) -> String {
        func code(_ error: NSError) -> String {
            let allowed = [ASAuthorizationErrorDomain, "AKAuthenticationError", NSOSStatusErrorDomain, NSCocoaErrorDomain]
            let domain = allowed.contains(error.domain) ? error.domain : "other"
            return "\(domain) code=\(error.code)"
        }
        let native = error as NSError
        var detail = "Apple authorization could not be completed: \(code(native))"
        if let underlying = native.userInfo[NSUnderlyingErrorKey] as? NSError {
            detail += "; underlying \(code(underlying))"
        }
        return detail
    }

    /// The browser came back with something that isn't a sign-in callback:
    /// end the attempt and say so, rather than looking cancelled.
    func rejectCallback(_ url: URL) {
        // Parameter names only, never their values (a code or a token).
        func names(_ part: String?) -> String {
            (part ?? "").split(separator: "&").map { String($0.split(separator: "=", maxSplits: 1).first ?? "") }.joined(separator: ",")
        }
        let shape = "?\(names(url.query))#\(names(url.fragment))"
        failSignIn(url.scheme.map { "unexpected return: \($0)://\(url.host() ?? "")\(url.path())\(shape)" } ?? "unexpected return")
    }

    func cancelSignIn() {
        let core = self.core
        Task.detached { try? core.cancelLogin() }
    }

    func handleCallback(_ url: URL, epoch: Int64) {
        guard isAuthorizing, self.epoch == epoch else {
            failSignIn("callback for an older attempt (\(epoch) ≠ \(self.epoch), \(status))")
            return
        }
        if !core.completeNativeLogin(url.absoluteString, epoch: epoch) {
            failSignIn("callback not accepted (\(url.query?.split(separator: "&").map { $0.split(separator: "=").first ?? "" }.joined(separator: ",") ?? "no query"))")
        }
    }

    /// The sign-in window ended without a callback for a reason other than
    /// the person closing it; say so instead of looking cancelled.
    func windowFailed(_ error: Error) {
        loginError = Telemetry.category(error) == "unknown" ? Telemetry.LoginFailure(code: "authorization_failed") : error
        let ns = error as NSError
        failSignIn("sign-in window: \(ns.domain) \(ns.code)")
    }

    /// Ends the attempt with "Couldn't finish sign-in" and a detail for the Details view.
    /// Recorded in the Go account manager, not only here: its next snapshot
    /// would otherwise replace this with a plain sign-out (that was the
    /// silence in 0.1.4 and 0.1.5).
    private func failSignIn(_ detail: String) {
        core.failLogin(detail)
        status = .failed(Self.message(for: "authorization_failed"))
        failureDetail = detail
    }

    private let turnstile = TurnstileTokenProvider()

    /// Runta sends the code through its own /v1/auth/login, which requires the
    /// Dashboard's Turnstile token; the provider obtains it without a page.
    func signInEmail(_ email: String) {
        guard !isAuthorizing else { return }
        pairing = false
        status = .authorizing(nil)
        Task {
            let token: String
            do {
                token = try await turnstile.token(siteKey: environment.turnstileSiteKey, origin: environment.dashboard, action: "login_magic_link")
            } catch {
                loginError = Telemetry.category(error) == "unknown" ? Telemetry.LoginFailure(code: "authorization_failed") : error
                status = .failed(L10n.text("ios.verification_failed"))
                return
            }
            do { apply(try goCall { core.emailLogin(email, turnstileToken: token, error: $0) }) }
            catch {
                loginError = Telemetry.LoginFailure(code: "authorization_failed")
                status = .failed(L10n.text("ios.invalid_email"))
            }
        }
    }

    func verifyEmail(_ code: String) {
        _ = core.verifyEmail(code, epoch: epoch)
    }

    func restartEmail(_ email: String) {
        guard emailCode, !emailVerifying else { return }
        try? core.cancelLogin()
        apply(core.snapshot())
        signInEmail(email)
    }

    func signOut() {
        profileGeneration = UUID()
        Telemetry.shared.identify(nil)
        let core = self.core
        profile = nil
        // The board drops this phone first: that call still needs the sign-in.
        Task {
            await PushNotifications.shared.signOut()
            await Task.detached { try? core.logout() }.value
        }
    }

    /// The App Review demo's account, shown without signing in to Runta.
    func showDemoProfile(_ shown: Bool) {
        profile = shown ? ReviewDemo.profile : nil
    }

    func loadProfile() async {
        let core = self.core
        let requestedEpoch = epoch
        let requestedGeneration = profileGeneration
        let json: String? = await Task.detached { try? goCall { core.profile($0) } }.value
        guard !closed, status == .signedIn, requestedEpoch == epoch, requestedGeneration == profileGeneration else { return }
        applyProfile(json)
        Telemetry.shared.finish(loginSpan, extra: loginFields(failed: false))
        loginSpan = nil
    }

    /// Reads `/v2/me` without reusing the 5-minute cache (e.g. after returning
    /// from the browser account deletion confirmation page).
    func refreshProfile() async {
        let core = self.core
        let requestedEpoch = epoch
        let requestedGeneration = profileGeneration
        let json: String? = await Task.detached { try? goCall { core.refreshProfile($0) } }.value
        guard !closed, status == .signedIn, requestedEpoch == epoch, requestedGeneration == profileGeneration else { return }
        applyProfile(json)
    }

    private func applyProfile(_ json: String?) {
        guard let json, let data = json.data(using: .utf8),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return }
        profile = Profile(object: object)
        Telemetry.shared.identify(object["user_id"] as? String)
    }

    /// Follows account.Manager's change notifications for the app's lifetime.
    private func watch() {
        let core = self.core
        watchTask = Task.detached { [weak self] in
            while !Task.isCancelled {
                let snapshot = core.wait(forChange: 30_000)
                guard let self else { return }
                await MainActor.run { self.apply(snapshot) }
            }
        }
    }

    private func apply(_ json: String) {
        guard !closed else { return }
        guard let data = json.data(using: .utf8),
              let snapshot = try? JSONDecoder().decode(AccountSnapshot.self, from: data) else { return }
        if let revision = snapshot.revision {
            if let appliedRevision, revision < appliedRevision { return }
            appliedRevision = revision
        }
        let previous = status
        if epoch != (snapshot.epoch ?? 0) { appleDiagnostic = nil }
        epoch = snapshot.epoch ?? 0
        emailCode = snapshot.email_code ?? false
        emailVerifying = snapshot.email_verifying ?? false
        emailError = snapshot.error == "invalid_email_code"
        if let failure = snapshot.error {
            loginError = Telemetry.LoginFailure(code: failure)
        }
        failureDetail = Self.loginFailureDetail(snapshot, environment: environment.rawValue)
        if let detail = failureDetail, let appleDiagnostic {
            failureDetail = "\(detail)\n\(appleDiagnostic)"
        }
        pollError = snapshot.status == "authorizing" ? snapshot.poll_error : nil
        if pairing, snapshot.status == "authorizing" { lastPollError = snapshot.poll_error }
        if snapshot.error != "authorization_expired" { pairingExpired = false } else if pairing { pairingExpired = true }
        status = pairingExpired ? .failed(L10n.text("ios.pairing_expired")) : Self.status(for: snapshot)
        if case .failed = status, status != previous, let failureDetail {
            Self.logger.error("\(failureDetail, privacy: .public)")
        }
        if !isAuthorizing, !redeemStarting { pairing = false }
        if status == .signedIn, previous != .signedIn { Task { await loadProfile() } }
        // Signed out (or the key was rejected): the cached list was this account's.
        if previous == .signedIn, status != .signedIn, status != .restoring { SessionStore.clearListCache(environment); WorkspaceStore.clearCache(environment) }
    }

    nonisolated static func loginFailureDetail(_ snapshot: AccountSnapshot, environment: String, date: Date = .now) -> String? {
        guard snapshot.error != nil else { return nil }
        let exchangePattern = #"^stage=(oauth_start|id_token|session|organizations|device_key|keychain) http=[0-9]{1,3} code=(request_failed|incomplete_response|request_rejected|validation_failed|bad_jwt|provider_disabled|invalid_credentials|over_request_rate_limit|user_banned|unexpected_failure|identity_already_exists|signup_disabled|audience_mismatch|nonce_mismatch|nonce_missing|invalid_id_token|email_required|access_approval_required|account_access_blocked) time=[0-9TZ:+.-]+$"#
        let domainPattern = #"(com\.apple\.AuthenticationServices\.AuthorizationError|AKAuthenticationError|NSOSStatusErrorDomain|NSCocoaErrorDomain|other) code=-?[0-9]+"#
        let nativePattern = "^Apple authorization could not be completed: \(domainPattern)(; underlying \(domainPattern))?$"
        let candidate = snapshot.detail ?? ""
        let safe = [exchangePattern, nativePattern].contains { candidate.range(of: $0, options: .regularExpression) != nil }
        let detail = safe ? candidate : "code=sign_in_failed"
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "yyyy-MM-dd'T'HH:mm:ssXXX"
        return "\(detail)\nenvironment=\(environment) time=\(formatter.string(from: date))"
    }

    nonisolated static func status(for snapshot: AccountSnapshot) -> Status {
        switch snapshot.status {
        case "authorized": return .signedIn
        case "restoring": return .restoring
        case "authorizing": return .authorizing(snapshot.verification_url.flatMap(URL.init(string:)))
        default:
            if let error = snapshot.error { return .failed(message(for: error)) }
            return .signedOut
        }
    }

    /// Same error codes as the Mac app's account manager.
    nonisolated static func message(for code: String) -> String {
        switch code {
        case "access_denied": "Sign-in was declined."
        case "authorization_expired": "The sign-in link expired. Try again."
        case "session_expired": "Your session expired. Sign in again."
        case "network_unavailable": "Can't reach Runta. Check your internet connection."
        case "credential_save_failed", "credentials_unavailable": "Couldn't save your sign-in on this iPhone. Try again."
        case "account_deletion_pending": L10n.text("ios.account_deletion_pending")
        case "access_approval_required", "approved_access_required":
            L10n.text("desktop.runta_admission_waiting_title") + "\n\n" + L10n.text("desktop.runta_admission_waiting_body")
        case "account_access_blocked":
            L10n.text("desktop.runta_admission_blocked_title") + "\n\n" + L10n.text("desktop.runta_admission_blocked_body")
        case "apple_email_required": L10n.text("ios.apple_email_required")
        case "apple_session_email_required": L10n.text("ios.apple_session_email_required")
        default: "Couldn't finish sign-in. Try again."
        }
    }
}

/// Calls a gomobile method that reports failure through an NSError pointer.
func goCall(_ body: (NSErrorPointer) -> String) throws -> String {
    var error: NSError?
    let result = body(&error)
    if let error { throw error }
    return result
}

/// account.Snapshot as JSON. Tokens never appear in it.
struct AccountSnapshot: Decodable {
    var status: String
    var revision: UInt64?
    var verification_url: String?
    var error: String?
    var epoch: Int64?
    var email_code: Bool?
    var email_verifying: Bool?
    var detail: String?
    var poll_error: String?
}

/// The Runta session token lives only in the iPhone Keychain.
final class KeychainTokenStore: NSObject, FennecmobileTokenStoreProtocol, @unchecked Sendable {
    private let query: [String: Any]

    init(account: String) {
        query = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "com.runta.fennec.ios",
            kSecAttrAccount as String: account,
        ]
    }

    func loadToken(_ error: NSErrorPointer) -> String {
        var q = query
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        if status == errSecItemNotFound { return "" }
        guard status == errSecSuccess, let data = out as? Data, let token = String(data: data, encoding: .utf8) else {
            error?.pointee = NSError(domain: NSOSStatusErrorDomain, code: Int(status))
            return ""
        }
        return token
    }

    func saveToken(_ token: String?) throws {
        SecItemDelete(query as CFDictionary)
        var q = query
        q[kSecValueData as String] = Data((token ?? "").utf8)
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(q as CFDictionary, nil)
        guard status == errSecSuccess else { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) }
    }

    func clearToken() throws {
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw NSError(domain: NSOSStatusErrorDomain, code: Int(status))
        }
    }
}
