import CryptoKit
import FennecCore
import ImageIO
import Network
import SwiftUI
import UniformTypeIdentifiers

struct DraftAttachment: Identifiable, Hashable {
    var id = UUID()
    var url: URL
    var name: String
    var isImage: Bool
    var uploaded: UploadedAttachment?
}

struct WorkspaceFile: Decodable, Hashable, Identifiable {
    var ref: String
    var name: String
    var title: String
    var kind: String
    /// Missing from older cloud computers.
    var mime: String?
    var size: Int64? = nil
    var id: String { ref }
    /// An HTML page; older cloud computers call it "download".
    var isWebPage: Bool { kind == "web" || mime?.hasPrefix("text/html") == true }
}

struct UploadedAttachment: Decodable, Hashable {
    var path: String
    var preview: WorkspaceFile
}

struct PreviewPart: Decodable {
    var text: String?
    var ref: String?
    var session: String?

    @MainActor private static var parseCache: [String: [PreviewPart]] = [:]

    @MainActor static func parse(_ text: String) -> [PreviewPart] {
        guard !text.isEmpty else { return [] }
        // internal/preview.Parse only recognizes standalone references carrying a `pv_` ref.
        if !text.contains("pv_") {
            return [PreviewPart(text: text)]
        }
        if let cached = parseCache[text] { return cached }
        let json = FennecmobilePreviewParts(text)
        let parsed = (try? JSONDecoder().decode([Self].self, from: Data(json.utf8))) ?? []
        if parseCache.count >= 512 { parseCache.removeAll(keepingCapacity: true) }
        parseCache[text] = parsed
        return parsed
    }
}

/// Picker/clipboard data is copied into an app-owned draft before provider access ends.
enum AttachmentImport {
    static let maximumBytes = 64 * 1024 * 1024

    static func discard(_ attachments: [DraftAttachment]) {
        for attachment in attachments {
            try? FileManager.default.removeItem(at: attachment.url.deletingLastPathComponent())
        }
    }

    static func files(_ urls: [URL]) throws -> [DraftAttachment] {
        var attachments: [DraftAttachment] = []
        do {
            for url in urls { attachments.append(try file(url)) }
            return attachments
        } catch {
            discard(attachments)
            throw error
        }
    }

    static func file(_ url: URL) throws -> DraftAttachment {
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        var coordinationError: NSError?
        var result: Result<DraftAttachment, Error>?
        NSFileCoordinator().coordinate(readingItemAt: url, options: [], error: &coordinationError) { source in
            result = Result {
                let size = try source.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
                guard size <= maximumBytes else { throw AttachmentError.tooLarge }
                if UTType(filenameExtension: source.pathExtension)?.conforms(to: .image) == true {
                    return try image(Data(contentsOf: source), name: source.deletingPathExtension().lastPathComponent)
                }
                let destination = try directory().appending(path: source.lastPathComponent)
                try FileManager.default.copyItem(at: source, to: destination)
                return DraftAttachment(url: destination, name: source.lastPathComponent, isImage: false)
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw AttachmentError.unavailable }
        return try result.get()
    }

    static func image(_ data: Data, name: String = "Image") throws -> DraftAttachment {
        guard data.count <= maximumBytes else { throw AttachmentError.tooLarge }
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: 2048
              ] as CFDictionary), let png = UIImage(cgImage: image).pngData() else { throw AttachmentError.unavailable }
        guard png.count <= 20 * 1024 * 1024 else { throw AttachmentError.tooLarge }
        let filename = URL(fileURLWithPath: name).lastPathComponent + ".png"
        let destination = try directory().appending(path: filename)
        try png.write(to: destination, options: .atomic)
        return DraftAttachment(url: destination, name: filename, isImage: true)
    }

    private static func directory() throws -> URL {
        let directory = URL.cachesDirectory.appending(path: "attachment-drafts/" + UUID().uuidString, directoryHint: .isDirectory)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        return directory
    }
}

enum AttachmentError: LocalizedError {
    case tooLarge, unavailable, tooMany
    var errorDescription: String? {
        switch self {
        case .tooLarge: L10n.text("ios.attachment_too_large")
        case .unavailable: L10n.text("ios.attachment_unavailable")
        case .tooMany: L10n.text("ios.attachment_too_many")
        }
    }
}

extension SessionStore {
    func addAttachments(_ attachments: [DraftAttachment], to id: String) throws {
        guard (attachmentDrafts[id]?.count ?? 0) + attachments.count <= 8 else {
            AttachmentImport.discard(attachments)
            throw AttachmentError.tooMany
        }
        attachmentDrafts[id, default: []] += attachments
    }

    func removeAttachment(_ attachment: DraftAttachment, from id: String) {
        attachmentDrafts[id]?.removeAll { $0.id == attachment.id }
        try? FileManager.default.removeItem(at: attachment.url.deletingLastPathComponent())
    }

    func preview(_ file: WorkspaceFile, sessionID: String, foreground: Bool = true, progress: @escaping (Double) -> Void = { _ in }) async throws -> URL {
        guard let core else { return try DemoPreviews.file(file.ref) }
        while !Task.isCancelled {
            let state = try await cachedPreview(core, session: sessionID, ref: file.ref, foreground: foreground)
            if state.failed { throw AttachmentError.unavailable }
            let size = state.metadata.size ?? 0
            progress(size > 0 ? Double(state.received) / Double(size) : 0)
            if state.ready, let path = state.path { return URL(fileURLWithPath: path) }
            try await Task.sleep(for: .milliseconds(100))
        }
        throw CancellationError()
    }

    func previewMetadata(_ ref: String, sessionID: String, foreground: Bool = false) async throws -> WorkspaceFile {
        guard let core else { return try DemoPreviews.metadata(ref) }
        while !Task.isCancelled {
            let state = try await cachedPreview(core, session: sessionID, ref: ref, foreground: foreground)
            if state.failed { throw AttachmentError.unavailable }
            if !state.metadata.ref.isEmpty { return state.metadata }
            try await Task.sleep(for: .milliseconds(150))
        }
        throw CancellationError()
    }

    private func cachedPreview(_ core: FennecmobileSessions, session: String, ref: String, foreground: Bool) async throws -> CachedPreviewState {
        let root = URL.cachesDirectory.appending(path: "workspace-previews-v2").path
        let json = try await Task.detached {
            try goCall { core.cachedPreview(session, ref: ref, root: root, foreground: foreground, error: $0) }
        }.value
        return try JSONDecoder().decode(CachedPreviewState.self, from: Data(json.utf8))
    }

    /// The composer is already empty when this runs (FEN-24); `onUnsent`
    /// gets the text back when nothing reached the agent.
    func sendAttachments(_ text: String, to id: String, onUnsent: @escaping () -> Void) {
        if core == nil {
            sendDemoAttachments(text, to: id)
            return
        }
        guard let core, let session = session(id), let address = session.address,
              pendingSends[id] == nil, let attachments = attachmentDrafts[id], !attachments.isEmpty else { onUnsent(); return }
        let images = attachments.filter(\.isImage).compactMap { try? Data(contentsOf: $0.url) }
        pendingSends[id] = PendingSend(message: .init(kind: .user(text), time: .now, images: images), session: session)
        let messageID = pendingSends[id]?.message.id
        Task {
            var submitted = false
            do {
                var paths: [String] = []
                for attachment in attachments where !attachment.isImage {
                    let uploaded: UploadedAttachment
                    if let existing = attachment.uploaded { uploaded = existing }
                    else {
                        let json = try await Task.detached {
                            try goCall { core.uploadFile(address, sessionID: id, uploadID: attachment.id.uuidString.replacingOccurrences(of: "-", with: "").lowercased(), localPath: attachment.url.path, name: attachment.name, error: $0) }
                        }.value
                        uploaded = try JSONDecoder().decode(UploadedAttachment.self, from: Data(json.utf8))
                        if let index = attachmentDrafts[id]?.firstIndex(where: { $0.id == attachment.id }) {
                            attachmentDrafts[id]?[index].uploaded = uploaded
                        }
                    }
                    paths.append(uploaded.path)
                    paths.append(FennecmobilePreviewAttachment(id, uploaded.preview.ref, uploaded.preview.title.isEmpty ? uploaded.preview.name : uploaded.preview.title))
                }
                let prompt = ([text].filter { !$0.isEmpty } + paths).joined(separator: "\n")
                pendingSends[id]?.message.kind = .user(prompt)
                if let current = self.session(id) { pendingSends[id]?.rebase(on: current) }
                let imagePaths = attachments.filter(\.isImage).map { $0.url.path }
                let json = String(data: try JSONEncoder().encode(imagePaths), encoding: .utf8)!
                submitted = true
                _ = try await Task.detached {
                    try goCall {
                        imagePaths.isEmpty ? core.send(address, sessionID: id, text: prompt, error: $0)
                        : core.sendImages(address, sessionID: id, text: prompt, imagePathsJSON: json, error: $0)
                    }
                }.value
                if pendingSends[id]?.message.id == messageID { pendingSends[id]?.delivery = .sent }
                awaitingWork[id] = .now
                attachmentDrafts[id] = []
                for attachment in attachments { try? FileManager.default.removeItem(at: attachment.url.deletingLastPathComponent()) }
            } catch {
                if submitted {
                    if pendingSends[id]?.message.id == messageID { pendingSends[id]?.delivery = .unconfirmed }
                } else {
                    pendingSends[id] = nil
                    onUnsent()
                }
                attachmentErrors[id] = (error as NSError).localizedDescription
            }
            await loadTranscript(id)
        }
    }

    /// Demo sessions keep attachments on the phone: images show in the
    /// message, other files by name, and the agent replies as usual.
    private func sendDemoAttachments(_ text: String, to id: String) {
        guard session(id) != nil, let attachments = attachmentDrafts[id], !attachments.isEmpty else { return }
        let images = attachments.filter(\.isImage).compactMap { try? Data(contentsOf: $0.url) }
        let prompt = ([text] + attachments.filter { !$0.isImage }.map(\.name)).filter { !$0.isEmpty }.joined(separator: "\n")
        update(id) {
            $0.messages.append(.init(kind: .user(prompt), time: .now, images: images))
            if $0.title == "Untitled session", !text.isEmpty { $0.title = Self.demoTitle(text) }
        }
        attachmentDrafts[id] = []
        for attachment in attachments { try? FileManager.default.removeItem(at: attachment.url.deletingLastPathComponent()) }
        playDemoReply(id)
    }
}

private struct CachedPreviewState: Decodable {
    var metadata: WorkspaceFile
    var path: String?
    var received: Int64
    var ready: Bool
    var failed: Bool
}

@MainActor @Observable
final class PreviewNetwork {
    static let shared = PreviewNetwork()
    private(set) var allowsPrefetch = false
    private let monitor = NWPathMonitor()

    private init() {
        monitor.pathUpdateHandler = { [weak self] path in
            let allowed = path.status == .satisfied && !path.isExpensive && !path.isConstrained
            Task { @MainActor in self?.allowsPrefetch = allowed }
        }
        monitor.start(queue: DispatchQueue(label: "fennec.preview-network"))
    }
}

private struct WorkspaceSessionKey: EnvironmentKey { static let defaultValue = "" }
extension EnvironmentValues {
    var workspaceSessionID: String {
        get { self[WorkspaceSessionKey.self] }
        set { self[WorkspaceSessionKey.self] = newValue }
    }
}
