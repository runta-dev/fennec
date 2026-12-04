import AppKit

// The desktop window (docs/desktop-app.md) is its own native program,
// Contents/MacOS/fennec-desktop (desktop/: GPUI with herdr-app's terminal core).
// It reads the board and sessions from the daemon itself; this class only starts
// it, brings it to the front, and stops it when Fennec quits.
final class DesktopWindow: NSObject {
    private let control: ControlClient
    private let fen: () -> URL
    var openPanel: () -> Void = {}
    var refreshSessions: () -> Void = {}
    private var process: Process?
    // The window's stdin: one JSON command per line (desktop/src/commands.rs).
    private var commands: FileHandle?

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
        process.environment = environment
        let input = Pipe()
        process.standardInput = input
        process.terminationHandler = { [weak self] ended in
            DispatchQueue.main.async { if self?.process === ended { self?.process = nil; self?.commands = nil } }
        }
        do {
            try process.run()
            self.process = process
            commands = input.fileHandleForWriting
            // A window that just quit must not take Fennec down with SIGPIPE.
            _ = fcntl(input.fileHandleForWriting.fileDescriptor, F_SETNOSIGPIPE, 1)
            refreshSessions()
        } catch {
            NSLog("Fennec: cannot open the desktop window: \(error.localizedDescription)")
        }
    }

    // Brings the window to the front with its New Request box focused, holding
    // the catalog's desktop.<starter> text unless the box already has a draft.
    // A window just started reads the command once it is up.
    func newRequest(starter: String) {
        show()
        send(["command": "new-request", "starter": starter])
    }

    private func send(_ command: [String: String]) {
        guard let commands, var line = try? JSONSerialization.data(withJSONObject: command) else { return }
        line.append(0x0A)
        do { try commands.write(contentsOf: line) } catch { NSLog("Fennec: cannot reach the desktop window: \(error.localizedDescription)") }
    }

    // The native window owns its preferences independently of menu bar state.
    func update(_ change: [String: Any]) {}

    // Stops the window's process (Settings › Fennec Desktop turned off).
    func close() {
        if let process, process.isRunning { process.terminate() }
        process = nil
    }

    @objc private func quit() {
        process?.terminate()
    }
}
