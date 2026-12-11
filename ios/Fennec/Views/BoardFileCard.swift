import AVFoundation
import Observation
import QuickLook
import SwiftUI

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

struct BoardFileCard: View {
    @Environment(WorkspaceStore.self) private var workspaceStore
    var attachment: BoardAttachment
    @State private var audio = AttachmentAudio.shared
    @State private var previewURL: URL?
    @State private var webURL: URL?
    @State private var loading = false
    @State private var failed = false

    private var selected: Bool { audio.id == attachment.id }
    private var name: String { attachment.name ?? L10n.text("ios.attachments") }

    var body: some View {
        Button {
            Task {
                if attachment.isAudio {
                    await audio.toggle(attachment.id) { try await workspaceStore.cachedAttachment(attachment) }
                } else {
                    loading = true
                    defer { loading = false }
                    do {
                        let url = try await workspaceStore.cachedAttachment(attachment)
                        failed = false
                        if TextPreview.isWebOrTextFile(url: url, mime: attachment.media_type) { webURL = url }
                        else { previewURL = url }
                    } catch { failed = true }
                }
            }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: attachment.isAudio ? "waveform" : "doc")
                    .font(.system(size: 22)).foregroundStyle(Theme.fg2)
                VStack(alignment: .leading, spacing: 3) {
                    Text(name).font(.system(size: 13, weight: .medium)).lineLimit(1).truncationMode(.middle)
                    if selected && audio.duration > 0 {
                        Text("\(time(audio.elapsed)) / \(time(audio.duration))")
                            .font(.system(size: 11.5)).foregroundStyle(Theme.fg3)
                    } else if attachment.size > 0 {
                        Text(ByteCountFormatter.string(fromByteCount: attachment.size, countStyle: .file))
                            .font(.system(size: 11.5)).foregroundStyle(Theme.fg3)
                    }
                    if failed || (selected && audio.failed) {
                        Text(L10n.text("ios.preview_retry")).font(.caption).foregroundStyle(Theme.fg2)
                    }
                }
                Spacer(minLength: 4)
                if loading || (selected && audio.loading) { ProgressView().controlSize(.small) }
                else if attachment.isAudio {
                    Image(systemName: selected && audio.playing ? "pause.fill" : "play.fill")
                        .font(.system(size: 17)).frame(width: 30, height: 30)
                }
            }
            .padding(10).frame(maxWidth: 280, minHeight: 56)
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: 14))
            .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Theme.line))
            .contentShape(RoundedRectangle(cornerRadius: 14))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(attachment.isAudio ? L10n.text(selected && audio.playing ? "ui.pause" : "ui.play") + " " + name : name)
        .accessibilityIdentifier("board-file-" + attachment.id)
        .quickLookPreview($previewURL)
        .fullScreenCover(isPresented: Binding(get: { webURL != nil }, set: { if !$0 { webURL = nil } })) {
            if let webURL { WebPagePreview(url: webURL, title: name) { self.webURL = nil } }
        }
    }

    private func time(_ seconds: TimeInterval) -> String {
        if selected && audio.duration < 10 { return String(format: "%.1f s", max(0, seconds)) }
        let whole = Int(max(0, seconds))
        return String(format: "%d:%02d", whole / 60, whole % 60)
    }
}
