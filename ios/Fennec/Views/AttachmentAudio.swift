import AVFoundation
import Observation

@MainActor @Observable
final class AttachmentAudio {
    static let shared = AttachmentAudio()
    private(set) var id: String?
    private(set) var playing = false
    private(set) var loading = false
    private(set) var failed = false
    private(set) var elapsed: TimeInterval = 0
    private(set) var duration: TimeInterval = 0
    private var player: AVAudioPlayer?
    private var generation = UUID()
    private var monitor: Task<Void, Never>?

    func stop() {
        generation = UUID()
        monitor?.cancel()
        player?.stop()
        player = nil
        id = nil
        playing = false
        loading = false
        failed = false
        elapsed = 0
        duration = 0
    }

    func toggle(_ attachment: String, load: @escaping () async throws -> URL) async {
        if id == attachment, let player {
            if player.isPlaying { player.pause(); playing = false }
            else { playing = player.play(); observe() }
            return
        }
        stop()
        id = attachment
        loading = true
        let token = generation
        do {
            let url = try await load()
            guard token == generation else { return }
            try AVAudioSession.sharedInstance().setCategory(.playback)
            try AVAudioSession.sharedInstance().setActive(true)
            let player = try AVAudioPlayer(contentsOf: url)
            self.player = player
            duration = player.duration
            playing = player.play()
            failed = !playing
            loading = false
            observe()
        } catch {
            guard token == generation else { return }
            failed = true
            loading = false
        }
    }

    private func observe() {
        monitor?.cancel()
        monitor = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, let player = self.player else { return }
                self.playing = player.isPlaying
                self.elapsed = player.currentTime
                if !player.isPlaying { return }
                try? await Task.sleep(for: .milliseconds(200))
            }
        }
    }
}
