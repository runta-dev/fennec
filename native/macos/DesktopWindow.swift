import AppKit
import UserNotifications

// The desktop window (docs/desktop-app.md) is its own native program,
// Contents/MacOS/fennec-desktop (desktop/: GPUI with herdr-app's terminal core).
// It reads sessions from the daemon itself. The menu bar app manages its
// lifetime and forwards session links over the private notification pipe.
final class DesktopWindow: NSObject {
    private let control: ControlClient
    private let fen: () -> URL
    var openPanel: () -> Void = {}
    var refreshSessions: () -> Void = {}
    private var process: Process?
    private var bridge: DesktopBridge?

    init(control: ControlClient, fen: @escaping () -> URL) {
        self.control = control
        self.fen = fen
        super.init()
        NotificationCenter.default.addObserver(self, selector: #selector(quit), name: NSApplication.willTerminateNotification, object: nil)
    }

    var isVisible: Bool { process?.isRunning == true }

    func show(background: Bool = false) {
        if let process, process.isRunning {
            if !background {
                NSRunningApplication(processIdentifier: process.processIdentifier)?.activate()
            }
            return
        }
        let contents = fen().deletingLastPathComponent().deletingLastPathComponent()
        let process = Process()
        process.executableURL = contents.appendingPathComponent("MacOS/fennec-desktop")
        if background {
            process.arguments = ["--background"]
        }
        var environment = ProcessInfo.processInfo.environment
        // Markers of a launch by a dispatched agent or the cloud relay
        // (launcher.DispatchedEnv, launcher.RelayEnv) describe whatever started
        // Fennec, not the window's shells; inherited, they would make every
        // claude/codex shim in a shell tab run locally instead of in the cloud.
        environment["FENNEC_DISPATCHED"] = nil
        environment["FENNEC_MAC_RELAY"] = nil
        // herdr-core for the window's terminals: the cloud computer's, through `fen hc`.
        environment["FENNEC_CLI"] = contents.appendingPathComponent("MacOS/fen").path
        environment["FENNEC_HC"] = contents.appendingPathComponent("Resources/fennec-hc").path
        // This Mac's own herdr-core (bundled, an isolated instance) for local shell tabs.
        environment["FENNEC_LOCAL_HC"] = contents.appendingPathComponent("Resources/fennec-hc-local").path
        environment["FENNEC_LANGUAGE"] = Locale.preferredLanguages.first ?? "en-US"
        environment["FENNEC_DESKTOP_SOUND_BRIDGE"] = String(ProcessInfo.processInfo.processIdentifier)
        let bridge = DesktopBridge()
        process.standardInput = bridge.input
        process.standardOutput = bridge.output
        process.environment = environment
        process.terminationHandler = { [weak self] ended in
            DispatchQueue.main.async {
                bridge.close()
                if self?.process === ended {
                    self?.process = nil
                    self?.bridge = nil
                }
            }
        }
        do {
            try process.run()
            bridge.started()
            self.process = process
            self.bridge = bridge
            refreshSessions()
        } catch {
            bridge.close()
            NSLog("Fennec: cannot open the desktop window: \(error.localizedDescription)")
        }
    }

    // Filter OS URL events before activating Desktop. The window still has to
    // match the complete URL against a live session in the current account.
    static func sessionLink(_ url: URL) -> String? {
        let link = url.absoluteString
        guard link.range(of: #"^fennec://session/open\?id=[0-9a-f]{64}\z"#, options: .regularExpression) != nil else { return nil }
        return link
    }

    func openSessionLink(_ link: String) {
        bridge?.send(["command": "open-session", "link": link])
    }

    // Stops the window's process (Settings › Fennec Desktop turned off).
    func close() {
        if let process, process.isRunning { process.terminate() }
        bridge?.close()
        bridge = nil
        process = nil
    }

    @objc private func quit() {
        process?.terminate()
    }
}

/// FEN-1152: every sound Fennec plays on macOS is the bundled fennec-task-done,
/// or the file chosen in Desktop Settings › Custom sound file (copied by the
/// daemon to ~/.config/fennec/sounds/ and named in desktop-settings.json
/// `notification_sound_file`). The Settings "Message notification sound"
/// switch (`notification_sounds`, default on) or the legacy desktop-sounds.json
/// `enabled: false` silences all of them. Old desktop-sounds.json paths are
/// never a custom sound.
enum FennecNotificationSound {
    static let name = UNNotificationSoundName(rawValue: "fennec-task-done.wav")
    private static var config: URL {
        FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent(".config/fennec")
    }
    private static func setting(_ file: String, _ key: String) -> Any? {
        guard let data = try? Data(contentsOf: config.appendingPathComponent(file)),
              let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return nil }
        return object[key]
    }

    static var enabled: Bool {
        setting("desktop-settings.json", "notification_sounds") as? Bool != false
            && setting("desktop-sounds.json", "enabled") as? Bool != false
    }

    /// The chosen file's copy, when one is set and it exists.
    static var customFile: URL? {
        guard let file = setting("desktop-settings.json", "notification_sound_file") as? String,
              file.hasPrefix("custom-"), file == (file as NSString).lastPathComponent, !file.contains("..") else { return nil }
        let url = config.appendingPathComponent("sounds").appendingPathComponent(file)
        return FileManager.default.isReadableFile(atPath: url.path) ? url : nil
    }

    private static var playing: NSSound?

    /// For a Menubar notification: plays the chosen file itself (macOS only
    /// loads notification sounds from its own folders) and returns nil, or
    /// returns fennec-task-done; nil too when sounds are off.
    static func notificationSound() -> UNNotificationSound? {
        if playCustom() { return nil }
        return enabled ? UNNotificationSound(named: name) : nil
    }

    /// Plays the chosen file when sounds are on; returns false when there is
    /// none or it cannot be decoded, so the caller keeps the default sound.
    @discardableResult
    static func playCustom() -> Bool {
        guard enabled, let url = customFile, let sound = NSSound(contentsOf: url, byReference: false) else { return false }
        DispatchQueue.main.async {
            playing?.stop()
            playing = sound
            sound.play()
        }
        return true
    }
}

private final class DesktopBridge: NSObject, UNUserNotificationCenterDelegate {
    let input = Pipe()
    let output = Pipe()
    private var buffer = Data()
    private var closed = false

    func started() {
        try? input.fileHandleForReading.close()
        try? output.fileHandleForWriting.close()
        output.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let data = handle.availableData
            DispatchQueue.main.async { self?.receive(data) }
        }
    }

    func close() {
        guard !closed else { return }
        closed = true
        output.fileHandleForReading.readabilityHandler = nil
        try? output.fileHandleForReading.close()
        try? output.fileHandleForWriting.close()
        try? input.fileHandleForReading.close()
        try? input.fileHandleForWriting.close()
        buffer.removeAll()
    }

    private func receive(_ data: Data) {
        guard !closed else { return }
        guard !data.isEmpty else { close(); return }
        buffer.append(data)
        while let newline = buffer.firstIndex(of: 10) {
            let line = buffer.subdata(in: buffer.startIndex..<newline)
            buffer.removeSubrange(buffer.startIndex...newline)
            guard let request = try? JSONSerialization.jsonObject(with: line) as? [String: Any],
                  request["event"] as? String == "notification-sound",
                  let sound = request["sound"] as? String,
                  !sound.isEmpty, sound == (sound as NSString).lastPathComponent else { continue }
            play(sound)
        }
        if buffer.count > 65536 { buffer.removeAll() }
    }

    private var enabled: Bool { FennecNotificationSound.enabled }

    private func reply(_ delivered: Bool) {
        send(["command": "notification-sound-result", "delivered": delivered])
    }

    func send(_ command: [String: Any]) {
        guard !closed, var data = try? JSONSerialization.data(withJSONObject: command) else { return }
        data.append(10)
        do {
            try input.fileHandleForWriting.write(contentsOf: data)
        } catch {
            close()
        }
    }

    private func play(_ sound: String, authorizationAttempted: Bool = false) {
        guard !closed else { return }
        guard enabled else { reply(true); return }
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.getNotificationSettings { [weak self] settings in
            DispatchQueue.main.async {
                guard let self, !self.closed else { return }
                guard self.enabled else { self.reply(true); return }
                switch settings.authorizationStatus {
                case .notDetermined where !authorizationAttempted:
                    center.requestAuthorization(options: [.sound]) { [weak self] granted, error in
                        DispatchQueue.main.async {
                            NSLog("Fennec: notification sound authorization granted=%d error=%@", granted, error?.localizedDescription ?? "none")
                            if granted && error == nil {
                                self?.play(sound, authorizationAttempted: true)
                            } else {
                                self?.reply(false)
                            }
                        }
                    }
                case .authorized, .provisional:
                    guard settings.soundSetting == .enabled else { self.reply(false); return }
                    let content = UNMutableNotificationContent()
                    content.sound = UNNotificationSound(named: FennecNotificationSound.name)
                    let request = UNNotificationRequest(identifier: "fennec-sound-\(UUID().uuidString)", content: content, trigger: nil)
                    center.add(request) { [weak self] error in
                        DispatchQueue.main.async {
                            NSLog("Fennec: notification sound submitted bundle=%@ error=%@", Bundle.main.bundleIdentifier ?? "unknown", error?.localizedDescription ?? "none")
                            self?.reply(error == nil)
                        }
                    }
                default:
                    self.reply(false)
                }
            }
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler(notification.request.content.userInfo["fennec_action"] as? String == "billing-plans" ? [.banner, .list, .sound] : [.sound])
    }
    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        if response.notification.request.content.userInfo["fennec_action"] as? String == "billing-plans" {
            DistributedNotificationCenter.default().postNotificationName(NSNotification.Name("com.runta.fennec.open-panel"), object: "billing-plans", userInfo: nil, deliverImmediately: true)
        }
        completionHandler()
    }
}
