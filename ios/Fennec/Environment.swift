import FennecCore
import Foundation
import Observation
import StoreKit
import SwiftUI

/// The privacy policy on the Fennec website (website/app/privacy), linked from
/// sign-in and Account, and given to App Store Connect.
enum PrivacyPolicy {
    static let url = URL(string: "https://runfennec.com/privacy/")!
}

/// Runta deployment zones, named as in internal/runta (ResolveEnvironment).
enum RuntaEnvironment: String, CaseIterable, Identifiable {
    case production, integration

    var id: String { rawValue }
    var label: String { self == .production ? "Production" : "Integration" }
    /// Telemetry routing environment (FEN-886): "prod" or "integration".
    var telemetryEnv: String { self == .integration ? "integration" : "prod" }
    /// Short badge, as in the Mac panel header. Production shows none.
    var badge: String? { self == .production ? nil : "INT" }
    var keychainAccount: String { self == .production ? "runta" : "runta-\(rawValue)" }
    /// The Dashboard whose Turnstile widget Runta's email sign-in verifies.
    var dashboard: URL { URL(string: self == .production ? "https://dashboard.runta.com/" : "https://dashboard.runta.xyz/")! }
    /// That widget's public site key (VITE_TURNSTILE_SITE_KEY).
    var turnstileSiteKey: String { self == .production ? "0x4AAAAAAD1uwxBm4YvgaEXY" : "0x4AAAAAAEDMOTzdJjisWYrZ" }

    /// The environment of a Runta API origin carried in a pairing QR code.
    init?(api: String) {
        switch api.trimmingCharacters(in: CharacterSet(charactersIn: "/")) {
        case "https://api.runta.com": self = .production
        case "https://api.runta.xyz": self = .integration
        default: return nil
        }
    }

    /// Saved choice; `-RuntaEnvironment integration` in the scheme overrides it.
    static var saved: RuntaEnvironment {
        get { UserDefaults.standard.string(forKey: "RuntaEnvironment").flatMap { RuntaEnvironment(rawValue: $0) } ?? .production }
        set { UserDefaults.standard.set(newValue.rawValue, forKey: "RuntaEnvironment") }
    }

    /// Environment switching is available in Debug and TestFlight builds, never
    /// in App Store builds (FEN-912).
    static func allowsEnvironmentSwitch() async -> Bool {
        #if DEBUG
        return true
        #else
        if let result = try? await AppTransaction.shared,
           case .verified(let transaction) = result {
            return transaction.environment == .sandbox
        }
        return false
        #endif
    }
}

/// Owns the account and session store for the selected environment and
/// rebuilds both when the developer switch changes it.
@MainActor
@Observable
final class AppModel {
    private(set) var environment: RuntaEnvironment
    private(set) var auth: RuntaAuth
    private(set) var store: SessionStore {
        didSet {
            if !suppressStoreProjectSync {
                projectStore = ProjectStore.matching(store, environment: environment)
            }
        }
    }
    @ObservationIgnored private var suppressStoreProjectSync = false
    /// Projects (THI-124); read only while Show Projects is on.
    private(set) var projectStore: ProjectStore
    /// Example sessions instead of the cloud computer: the App Review demo
    /// (ReviewDemo), or `-PreviewSignedIn YES` in Debug builds.
    private(set) var preview: Bool
    #if DEBUG || PERF_BENCHMARK
    @ObservationIgnored private var perfBoard: PerfFixtureBoard?
    #endif

    init() {
        #if DEBUG || PERF_BENCHMARK
        let perfEnabled = PerfLaunchConfig.enabled
        let perfSignedOut = perfEnabled && PerfLaunchConfig.startSignedOut
        let previewArgument = UserDefaults.standard.bool(forKey: "PreviewSignedIn") || (perfEnabled && !perfSignedOut)
        let preview = perfSignedOut ? false : (previewArgument || ReviewDemo.enabled)
        #else
        let previewArgument = false
        let preview = previewArgument || ReviewDemo.enabled
        #endif
        self.preview = preview
        let environment = RuntaEnvironment.saved
        #if DEBUG || PERF_BENCHMARK
        PerfLaunchMarks.mark("auth_start")
        #endif
        let auth = RuntaAuth(environment: environment)
        self.environment = environment
        Telemetry.shared.setEnvironment(environment)
        self.auth = auth
        #if DEBUG || PERF_BENCHMARK
        PerfLaunchMarks.mark("session_store_start")
        #endif
        let store = preview ? SessionStore.demo() : SessionStore.live(auth: auth)
        self.store = store
        #if DEBUG || PERF_BENCHMARK
        PerfLaunchMarks.mark("session_store_done")
        if perfEnabled {
            let board = PerfLaunchConfig.makeBoard()
            self.perfBoard = board
            if PerfLaunchConfig.keyboardEnabled { PerfKeyboardFixture.install(board: board, store: store) }
            let q = ProjectStore(core: nil)
            board.attach(to: q)
            q.selectedID = board.primaryProject
            self.projectStore = q
            if !perfSignedOut && !PerfLaunchConfig.keyboardEnabled {
                Task { await q.refresh() }
            }
        } else {
            self.projectStore = ProjectStore.matching(store, environment: environment)
        }
        #else
        self.projectStore = ProjectStore.matching(store, environment: environment)
        #endif
        if ReviewDemo.enabled { auth.showDemoProfile(true) }
        #if DEBUG || PERF_BENCHMARK
        PerfLaunchMarks.mark("app_model_done")
        #endif
        #if DEBUG
        if let bridge = Telemetry.ownerQABridge {
            projectStore.boardCaller = { method, path, body in
                guard let url = URL(string: path, relativeTo: bridge) else { throw URLError(.badURL) }
                var request = URLRequest(url: url)
                request.httpMethod = method
                request.setValue("application/json", forHTTPHeaderField: "Content-Type")
                if let body { request.httpBody = try JSONSerialization.data(withJSONObject: body) }
                let (data, response) = try await URLSession.shared.data(for: request)
                guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw URLError(.badServerResponse) }
                return data
            }
        }
        #endif
    }

    #if DEBUG || PERF_BENCHMARK
    /// Transitions from sign-in to the real-scale benchmark fixture (FEN-649).
    func enterPerfFixture() {
        PerfLoginReadyProbe.shared.signInTapped()
        let board = perfBoard ?? PerfLaunchConfig.makeBoard()
        perfBoard = board
        if let oldCore = store.core { Task.detached { oldCore.close() } }
        let q = ProjectStore(core: nil)
        board.attach(to: q)
        q.selectedID = board.primaryProject
        suppressStoreProjectSync = true
        store = SessionStore.demo()
        suppressStoreProjectSync = false
        projectStore = q
        auth.showDemoProfile(true)
        preview = true
        Task { await q.refresh() }
    }
    #endif

    /// Opens the App Review demo; it stays on across launches until Sign out.
    func enterReviewDemo() {
        ReviewDemo.enabled = true
        if let oldCore = store.core { Task.detached { oldCore.close() } }
        store = SessionStore.demo()
        auth.showDemoProfile(true)
        preview = true
    }

    /// Sign out from the demo: back to the sign-in page.
    func exitReviewDemo() {
        ReviewDemo.enabled = false
        for task in store.demoReplies.values { task.cancel() }
        auth.showDemoProfile(false)
        store = SessionStore.live(auth: auth)
        preview = false
    }

    /// Signs in with a QR code from Fennec on the Mac, switching to the Mac's
    /// Runta environment first. Returns a message when the code isn't usable.
    @discardableResult
    func signIn(pairing url: String) -> String? {
        var error: NSError?
        let api = FennecmobilePairingAPI(url, &error)
        guard error == nil, let environment = RuntaEnvironment(api: api) else {
            return "That isn't a Fennec sign-in code."
        }
        switchEnvironment(to: environment)
        auth.redeem(url)
        return nil
    }

    func switchEnvironment(to environment: RuntaEnvironment) {
        guard environment != self.environment else { return }
        RuntaEnvironment.saved = environment
        store.core?.close()
        auth.close()
        let auth = RuntaAuth(environment: environment)
        self.environment = environment
        Telemetry.shared.setEnvironment(environment)
        self.auth = auth
        self.store = preview ? SessionStore.demo() : SessionStore.live(auth: auth)
        if ReviewDemo.enabled { auth.showDemoProfile(true) }
    }
}

/// Developer switch, same gesture as the Mac panel: five taps on the Fennec
/// mark within 1.8 seconds opens the environment picker (Debug and TestFlight only).
struct EnvironmentSwitchGesture: ViewModifier {
    @Environment(AppModel.self) private var app
    @State private var taps: [Date] = []
    @State private var showPicker = false
    @State private var allowed: Bool = {
        #if DEBUG
        true
        #else
        false
        #endif
    }()

    func body(content: Content) -> some View {
        content
            .contentShape(Rectangle())
            .task {
                if !allowed {
                    allowed = await RuntaEnvironment.allowsEnvironmentSwitch()
                }
            }
            .onTapGesture {
                guard allowed else { return }
                let now = Date()
                taps = (taps + [now]).filter { now.timeIntervalSince($0) < 1.8 }
                if taps.count >= 5 {
                    taps = []
                    showPicker = true
                }
            }
            .confirmationDialog("Runta environment", isPresented: $showPicker, titleVisibility: .visible) {
                ForEach(RuntaEnvironment.allCases) { environment in
                    Button(environment == app.environment ? "\(environment.label) ✓" : environment.label) {
                        app.switchEnvironment(to: environment)
                    }
                }
            } message: {
                Text("Switching signs you in to a different Runta account store. Each environment keeps its own sign-in.")
            }
    }
}

extension View {
    func environmentSwitchGesture() -> some View { modifier(EnvironmentSwitchGesture()) }
}

struct EnvironmentBadge: View {
    var environment: RuntaEnvironment
    var body: some View {
        if let badge = environment.badge {
            Text(badge)
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(Theme.accent)
                .padding(.horizontal, 7)
                .padding(.vertical, 2)
                .overlay(Capsule().strokeBorder(Theme.accent.opacity(0.6), lineWidth: 1))
                .accessibilityLabel("\(environment.label) environment")
        }
    }
}
