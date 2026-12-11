import FennecCore
import SwiftUI
import UIKit
import UserNotifications

/// FEN-830: Lock Screen notifications through Apple's push service.
///
/// The phone registers with APNs and trades its device token at the Fennec
/// Worker (`website/deploy/push.js`) for a sealed handle, then gives the
/// handle to its cloud computer's board (`POST /v1/push/devices`). The board
/// asks the Worker to notify it, for example when a request is waiting for
/// the person's Mac. The token itself goes only to Apple and the Worker.
struct PushThread: Equatable {
    let workspace: String
    let number: Int
}

@MainActor
@Observable
final class PushNotifications {
    static let shared = PushNotifications()

    /// The thread of a tapped notification, for the workspace list to open.
    var openThread: PushThread?
    #if DEBUG
    /// `-PushSelfTest YES` (simulator acceptance, scripts/qa/ios-push.sh):
    /// register without signing in and save the handle to
    /// Documents/push-handle.txt instead of giving it to a board.
    nonisolated static var selfTest: Bool { UserDefaults.standard.bool(forKey: "PushSelfTest") }
    var selfTestState = "push: waiting"

    func startSelfTest() {
        selfTestState = "push: asking"
        NSLog("Fennec push self-test: requesting authorization")
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) { granted, _ in
            Task { @MainActor in
                PushNotifications.shared.selfTestState = granted ? "push: allowed" : "push: denied"
                if granted { UIApplication.shared.registerForRemoteNotifications() }
            }
        }
    }
    #endif
    @ObservationIgnored private weak var app: AppModel?
    @ObservationIgnored private let defaults = UserDefaults.standard

    /// Where the phone trades its token for a handle; the board sends through
    /// the same Worker. Debug builds can point at the test Worker.
    nonisolated static var registerURL: URL {
        #if DEBUG
        if let custom = UserDefaults.standard.string(forKey: "PushWorkerURL"), let url = URL(string: custom) { return url }
        #endif
        return URL(string: "https://fennec.runta.com/api/push/register")!
    }

    /// Debug builds are signed for APNs' sandbox; TestFlight and App Store
    /// builds for production.
    nonisolated static var apnsEnvironment: String {
        #if DEBUG
        return "sandbox"
        #else
        return "production"
        #endif
    }

    /// This phone on the board: stable across launches and reinstalls.
    nonisolated static var deviceID: String { "ios-\(DeviceIdentity.suffix)" }

    /// Signed in: ask for permission if it was never asked, then register.
    func start(_ app: AppModel) {
        self.app = app
        guard !app.preview, app.auth.status == .signedIn else { return }
        let center = UNUserNotificationCenter.current()
        center.getNotificationSettings { settings in
            let status = settings.authorizationStatus
            Task { @MainActor in
                switch status {
                case .authorized, .provisional, .ephemeral:
                    UIApplication.shared.registerForRemoteNotifications()
                case .notDetermined:
                    center.requestAuthorization(options: [.alert, .sound, .badge]) { granted, _ in
                        guard granted else { return }
                        Task { @MainActor in UIApplication.shared.registerForRemoteNotifications() }
                    }
                default:
                    break
                }
            }
        }
    }

    /// APNs gave this phone its token: register it unless this exact token
    /// already reached this board in the last day.
    func received(token: Data) async {
        let hex = Self.hex(token)
        #if DEBUG
        if Self.selfTest {
            do {
                let handle = try await Self.handle(for: hex)
                let file = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0].appendingPathComponent("push-handle.txt")
                try handle.write(to: file, atomically: true, encoding: .utf8)
                selfTestState = "push: registered"
            } catch {
                selfTestState = "push: worker failed"
            }
            return
        }
        #endif
        guard let app, !app.preview else { return }
        let stamp = "\(hex)|\(Self.registerURL.absoluteString)|\(app.environment)"
        if defaults.string(forKey: "push.registered") == stamp,
           let at = defaults.object(forKey: "push.registeredAt") as? Date, at.timeIntervalSinceNow > -86_400 {
            return
        }
        do {
            let handle = try await Self.handle(for: hex)
            try await app.workspaceStore.registerPushDevice(device: Self.deviceID, handle: handle, name: UIDevice.current.name)
            defaults.set(stamp, forKey: "push.registered")
            defaults.set(Date(), forKey: "push.registeredAt")
        } catch {
            NSLog("Fennec push registration failed: %@", String(describing: error))
        }
    }

    func failed(_ error: Error) {
        #if DEBUG
        if Self.selfTest { selfTestState = "push: apns failed" }
        #endif
        NSLog("Fennec APNs registration failed: %@", String(describing: error))
    }

    /// Signed out: the next sign-in registers again, on whichever board.
    func forget() {
        defaults.removeObject(forKey: "push.registered")
        defaults.removeObject(forKey: "push.registeredAt")
    }

    /// How long sign-out waits for the board to drop this phone.
    nonisolated static let signOutDeadline: Duration = .seconds(3)

    /// FEN-849: signing out takes this phone off the board it registered
    /// with, so a signed-out phone stops getting that account's
    /// notifications, then forgets the local stamp. Runs before the Runta
    /// sign-in is dropped, because the board call goes through it, and gives
    /// up after `deadline` so an offline cloud computer never holds up
    /// signing out (the board then keeps the phone until the next sign-in
    /// on it replaces or removes it).
    func signOut(deadline: Duration = signOutDeadline) async {
        let registered = defaults.string(forKey: "push.registered") != nil
        forget()
        guard registered, let app, !app.preview else { return }
        await Self.unregister(from: app.workspaceStore, deadline: deadline)
    }

    /// Asks the board to drop this phone, returning when it answered or the
    /// deadline passed, whichever comes first.
    static func unregister(from workspaceStore: WorkspaceStore, deadline: Duration) async {
        let device = deviceID
        await Self.finish(within: deadline) {
            do { try await workspaceStore.removePushDevice(device: device) }
            catch { NSLog("Fennec push unregister failed: %@", String(describing: error)) }
        }
    }

    /// Runs `work` and returns when it finishes or after `deadline`; work
    /// still running then finishes on its own.
    static func finish(within deadline: Duration, _ work: @escaping @MainActor () async -> Void) async {
        let (done, signal) = AsyncStream<Void>.makeStream()
        Task { @MainActor in
            await work()
            signal.yield()
        }
        Task {
            try? await Task.sleep(for: deadline)
            signal.yield()
        }
        for await _ in done { break }
        signal.finish()
    }

    func open(_ thread: PushThread) { openThread = thread }

    nonisolated static func hex(_ token: Data) -> String {
        token.map { String(format: "%02x", $0) }.joined()
    }

    /// The thread a notification names, from its `fennec` payload. The cloud
    /// names the workspace "project" there (the APNs payload is a fixed
    /// contract, FEN-1133); "workspace" is read first for one that names it so.
    nonisolated static func thread(from userInfo: [AnyHashable: Any]) -> PushThread? {
        guard let fennec = userInfo["fennec"] as? [String: Any],
              let workspace = [fennec["workspace"], fennec["project"]].lazy.compactMap({ $0 as? String }).first(where: { !$0.isEmpty }),
              let number = (fennec["number"] as? NSNumber)?.intValue, number > 0 else { return nil }
        return PushThread(workspace: workspace, number: number)
    }

    private static func handle(for token: String) async throws -> String {
        var request = URLRequest(url: registerURL, timeoutInterval: 20)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONSerialization.data(withJSONObject: ["token": token, "env": apnsEnvironment])
        let (data, response) = try await URLSession.shared.data(for: request)
        guard (response as? HTTPURLResponse)?.statusCode == 200,
              let object = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let handle = object["handle"] as? String else {
            throw URLError(.badServerResponse)
        }
        return handle
    }
}

/// Receives the APNs token and notification taps for SwiftUI's app.
final class FennecAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        #if DEBUG
        if PushNotifications.selfTest {
            Task { @MainActor in PushNotifications.shared.startSelfTest() }
        }
        #endif
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in await PushNotifications.shared.received(token: deviceToken) }
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Task { @MainActor in PushNotifications.shared.failed(error) }
    }

    /// In the app, still show it: the thread may not be the one on screen.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification) async -> UNNotificationPresentationOptions {
        [.banner, .list, .sound]
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        guard let thread = PushNotifications.thread(from: response.notification.request.content.userInfo) else { return }
        await MainActor.run { PushNotifications.shared.open(thread) }
    }
}
