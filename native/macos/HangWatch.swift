import Foundation

// HangWatch notices when the main thread stops responding for at least a
// second and reports it as the anonymous ui_hang telemetry event (FEN-785,
// docs/telemetry.md). Only the length of the hang is sent, at most once a
// minute; the daemon drops it while telemetry is off. DispatchTime is uptime,
// so time the Mac spends asleep is not counted as a hang.
final class HangWatch {
    private let queue = DispatchQueue(label: "com.runta.fennec.hangwatch", qos: .utility)
    private let report: (Int) -> Void
    private var lastReport: UInt64 = 0
    private static let threshold: UInt64 = 1_000_000_000
    private static let quiet: UInt64 = 60_000_000_000

    init(report: @escaping (Int) -> Void) { self.report = report }

    func start() { probe() }

    private func probe() {
        queue.asyncAfter(deadline: .now() + 0.5) { [self] in
            let sent = DispatchTime.now().uptimeNanoseconds
            DispatchQueue.main.async { [self] in
                let now = DispatchTime.now().uptimeNanoseconds
                let waited = now - sent
                if waited >= HangWatch.threshold && now - lastReport >= HangWatch.quiet {
                    lastReport = now
                    report(Int(waited / 1_000_000))
                }
                probe()
            }
        }
    }
}
