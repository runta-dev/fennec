import AVFoundation
import Foundation
import os

/// FEN-550: preloaded, prewarmed in-app notification chime for owner agent
/// messages so sound starts on the same main-actor frame that inserts the
/// message into the channel list.
@MainActor
final class NotificationSound: NSObject, AVAudioPlayerDelegate {
    static let shared = NotificationSound()

    /// Sand Step starts immediately, without the old MP3's leading padding.
    private static let defaultStartTime: TimeInterval = 0
    private static let logger = Logger(subsystem: "com.runta.fennec.ios", category: "sound")

    private var player: AVAudioPlayer?
    private var notified: [String: (id: Int, rev: Int)] = [:]
    private(set) var lastDelayMs: Double?
    private(set) var isPrewarmed = false

    /// Test hook: when set, intercepts playback instead of driving AVAudioPlayer.
    var onPlayForTesting: ((String, Int, Double) -> Void)?

    private var prewarmingTask: Task<Void, Never>?

    /// Preloads `message.wav` and prepares the audio player off the main actor so
    /// cold launch is not blocked by AVAudioSession/CoreAudio initialization.
    func prewarmAsync() {
        guard !isPrewarmed, prewarmingTask == nil else { return }
        prewarmingTask = Task.detached(priority: .utility) { [weak self] in
            let prepared = Self.prepareAudioPlayer()
            await MainActor.run {
                guard let self else { return }
                if self.player == nil, let prepared {
                    prepared.delegate = self
                    self.player = prepared
                }
                self.isPrewarmed = true
                self.prewarmingTask = nil
            }
        }
    }

    /// Preloads `message.wav` and prepares the audio player synchronously so the
    /// first notifying message plays without cold-start decode latency.
    func prewarm() {
        guard !isPrewarmed else { return }
        isPrewarmed = true
        if let prepared = Self.prepareAudioPlayer() {
            prepared.delegate = self
            player = prepared
        }
    }

    private nonisolated static func prepareAudioPlayer() -> AVAudioPlayer? {
        let start = DispatchTime.now()
        do {
            try AVAudioSession.sharedInstance().setCategory(.ambient, options: [.mixWithOthers])
        } catch {
            Self.logger.debug("audio session category setup failed: \(error.localizedDescription)")
        }
        guard let url = Bundle.main.url(forResource: "message", withExtension: "wav") else {
            Self.logger.debug("bundled message.wav not found")
            return nil
        }
        do {
            let p = try AVAudioPlayer(contentsOf: url)
            p.currentTime = Self.defaultStartTime
            p.prepareToPlay()
            let ms = Double(DispatchTime.now().uptimeNanoseconds - start.uptimeNanoseconds) / 1_000_000.0
            Self.logger.info("notification sound prewarmed in \(ms, format: .fixed(precision: 2)) ms")
            return p
        } catch {
            Self.logger.debug("AVAudioPlayer init failed: \(error.localizedDescription)")
            return nil
        }
    }

    /// Evaluates newly merged messages for `project` and plays the prewarmed
    /// chime synchronously if a new owner-agent message with `notify == true`
    /// arrived after the initial baseline. Returns the trigger-to-play interval
    /// in milliseconds when played.
    @discardableResult
    func playIfNeeded(
        project: String,
        messages: [RoutineMessage],
        isInitialLoad: Bool,
        enabled: Bool,
        triggeredAt: DispatchTime = .now()
    ) -> Double? {
        let newestNotify = messages.reversed().first { $0.agent == true && $0.notify == true }?.id ?? 0
        let newestRev = messages.compactMap(\.notifyRev).max() ?? 0
        let maxID = messages.map(\.id).max() ?? 0
        if isInitialLoad || notified[project] == nil {
            notified[project] = (max(newestNotify, maxID), newestRev)
            return nil
        }
        let prev = notified[project] ?? (0, 0)
        guard newestNotify > prev.id || newestRev > prev.rev else { return nil }
        notified[project] = (max(prev.id, newestNotify), max(prev.rev, newestRev))
        guard enabled else { return nil }
        return playNow(project: project, messageID: max(newestNotify, newestRev), triggeredAt: triggeredAt)
    }

    func reset() {
        notified.removeAll()
        lastDelayMs = nil
    }

    @discardableResult
    private func playNow(project: String, messageID: Int, triggeredAt: DispatchTime) -> Double? {
        if let hook = onPlayForTesting {
            let ms = Double(DispatchTime.now().uptimeNanoseconds - triggeredAt.uptimeNanoseconds) / 1_000_000.0
            lastDelayMs = ms
            hook(project, messageID, ms)
            return ms
        }
        if player == nil {
            isPrewarmed = false
            prewarm()
        }
        guard let player else { return nil }
        if player.isPlaying {
            player.stop()
        }
        player.currentTime = Self.defaultStartTime
        let started = player.play()
        let ms = Double(DispatchTime.now().uptimeNanoseconds - triggeredAt.uptimeNanoseconds) / 1_000_000.0
        if started {
            lastDelayMs = ms
            Self.logger.info("notification sound played project=\(project) message=\(messageID) delay_ms=\(ms, format: .fixed(precision: 2))")
            return ms
        }
        return nil
    }

    nonisolated func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        Task { @MainActor in
            if !player.isPlaying {
                player.currentTime = Self.defaultStartTime
                player.prepareToPlay()
            }
        }
    }
}
