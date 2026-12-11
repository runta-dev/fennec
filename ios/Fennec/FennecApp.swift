import SwiftUI
import FennecCore

@main
struct FennecApp: App {
    /// APNs tokens and notification taps (FEN-830, PushNotifications).
    @UIApplicationDelegateAdaptor(FennecAppDelegate.self) private var delegate
    @State private var app: AppModel
    /// Keeps the board stream open for a moment after leaving the app (FEN-234).
    @State private var grace = BackgroundGrace()
    @Environment(\.scenePhase) private var scenePhase

    init() {
        #if DEBUG || PERF_BENCHMARK
        PerfBuild.markAppInit()
        #endif
        Task.detached(priority: .userInitiated) { _ = L10n.messages }
        LegacyProjectState.migrate()
        let app = AppModel()
        #if DEBUG
        UITestIdleProbe.startIfRequested()
        #endif
        _app = State(initialValue: app)
        BackgroundRefresh.app = app
        Telemetry.shared.start()
    }
    @AppStorage("appearance") private var appearance = "system"

    var body: some Scene {
        WindowGroup {
            Group {
                if let form = previewForm {
                    #if DEBUG
                    MessageFormPreview(form: form).environment(app.workspaceStore)
                    #endif
                } else if isRestoring {
                    Theme.bg.ignoresSafeArea()
                } else if app.auth.status == .signedIn || app.preview {
                    #if DEBUG
                    if app.preview, let session = UserDefaults.standard.string(forKey: "PreviewWorkspaceSession") {
                        NavigationStack { ChatView(sessionID: session) }
                    } else if PerfLaunchConfig.keyboardEnabled {
                        NavigationStack { ChatView(sessionID: PerfKeyboardFixture.sessionID) }
                    } else {
                        MainView()
                    }
                    #else
                    MainView()
                    #endif
                } else {
                    ScanSignInView()
                }
            }
            .dismissesKeyboardOnOutsideTap()
            #if DEBUG
            .overlay(alignment: .bottom) {
                if PushNotifications.selfTest {
                    Text(PushNotifications.shared.selfTestState)
                        .font(.caption).padding(8)
                        .accessibilityIdentifier("push-self-test")
                }
            }
            #endif
            // FEN-1251: signing in or out replaces the window's content in
            // one step. Sign out also swaps the board, so an animation from
            // inside the old page (Activities animates its thread rows when
            // they change) used to animate the swap: the old navigation
            // stack, still on Account, stayed behind as a second window, and
            // after the next sign-in the app showed Account, not home.
            .transaction(value: app.auth.status == .signedIn || app.preview) { transaction in
                transaction.disablesAnimations = true
                transaction.animation = nil
            }
            .id(app.environment)
            .environment(app)
            .environment(app.auth)
            .environment(app.store)
            .environment(app.workspaceStore)
            .tint(Theme.fg)
            .environment(\.locale, Locale(identifier: L10n.language))
            .onChange(of: scenePhase) { _, phase in
                if phase == .active {
                    Telemetry.shared.setTimingActive(true)
                    L10n.preferences.systemLanguages = Locale.preferredLanguages
                    // Back within the grace period: the stream is still open.
                    grace.cancel()
                    // Back in the foreground: check the connection now, not at the next list.
                    if let core = app.store.core { Task.detached { core.warm() } }
                }
                if phase == .background {
                    Telemetry.shared.setTimingActive(false)
                    Telemetry.shared.flush()
                    // FEN-234: keep the board stream for a short while, so a
                    // quick return finds the list live, and have iOS refresh
                    // the cached list now and then while the app is away.
                    BackgroundRefresh.schedule()
                    grace.begin {
                        app.workspaceStore.stopWatching()
                        // FEN-68: the connection may die while the app is
                        // suspended. Say so now, so the first read back in the
                        // foreground checks it (and dials a new one alongside)
                        // instead of hanging on it.
                        app.store.core?.suspend()
                    }
                }
            }
            .onChange(of: app.auth.status == .signedIn) { _, signedIn in
                // Signed in (or restored at launch): connect while the home
                // screen appears, and time the first list from here.
                guard signedIn, let core = app.store.core else { return }
                PushNotifications.shared.start(app)
                app.store.startedAt = .now
                app.store.firstListSeconds = nil
                Task.detached { core.warm() }
            }
            .preferredColorScheme(appearance == "dark" ? .dark : appearance == "light" ? .light : nil)
            // QR codes scanned with the system Camera open fennec://pair links.
            .onOpenURL { url in
                switch FennecmobileDeepLinkRoute(url.absoluteString) {
                case "auth/callback": app.auth.handleCallback(url, epoch: app.auth.epoch)
                case "pair":
                    // Not in the demo: it stays on the phone until Sign out.
                    if app.auth.status != .signedIn && !app.auth.isAuthorizing && !app.preview { app.signIn(pairing: url.absoluteString) }
                default: break
                }
            }
        }
        // FEN-234: iOS wakes the app now and then to read the home list.
        .backgroundTask(.appRefresh(BackgroundRefresh.identifier)) { await BackgroundRefresh.run() }
    }

    private var isRestoring: Bool {
        #if DEBUG || PERF_BENCHMARK
        if PerfLaunchConfig.startSignedOut { return false }
        #endif
        return app.auth.status == .restoring && !app.preview
    }

    private var previewForm: MessageForm? {
        #if DEBUG
        return MessageForm.preview(UserDefaults.standard.string(forKey: "PreviewMessageForm"))
        #else
        return nil
        #endif
    }
}
