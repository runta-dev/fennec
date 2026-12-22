import XCTest
import AVFoundation
import SwiftUI
import ImageIO
import UniformTypeIdentifiers
import UIKit
import WebKit
@testable import Fennec

@MainActor
final class AttachmentTests: XCTestCase {
    func testUploadPreviewsStayOutOfAgentInputAndSurviveReplay() throws {
        let uploads = [
            MessageUpload(path: "/cloud/uploads/first/My  file.txt", ref: "pv_" + String(repeating: "a", count: 32)),
            MessageUpload(path: "/cloud/uploads/second/data.csv", ref: "pv_" + String(repeating: "b", count: 32))
        ]
        let body = "Review these files"
        let message = ChatMessage(kind: .user(body), time: .now, uploads: uploads)
        let input = try XCTUnwrap(message.agentInput)
        XCTAssertEqual(input, body + "\n" + uploads[0].path + "\n" + uploads[1].path)
        let filesOnly = try XCTUnwrap(ChatMessage(kind: .user(""), uploads: uploads).agentInput)
        XCTAssertEqual(filesOnly, uploads.map(\.path).joined(separator: "\n"))
        XCTAssertEqual(TranscriptItem(kind: "user", text: filesOnly, uploads: uploads).userContent.text, "")
        XCTAssertEqual(TranscriptItem(kind: "user", text: filesOnly).userContent.text, filesOnly)
        XCTAssertEqual(ChatMessage(kind: .user("  verbatim\n")).agentInput, "  verbatim\n")

        let store = SessionStore.demo()
        var session = store.sessions[0]
        session.messages = []
        let item = TranscriptItem(kind: "user", text: SessionStore.promptKey(input), time: Int64(Date.now.timeIntervalSince1970 * 1000), uploads: uploads)
        let replayed = try JSONDecoder().decode(TranscriptItem.self, from: JSONEncoder().encode(item))
        store.pendingSends[session.id] = .init(message: message, previousMatches: 0)
        store.reconcilePendingSend(session.id, items: [replayed])
        XCTAssertNil(store.pendingSends[session.id])
        SessionStore.append(replayed, to: &session)
        SessionStore.append(replayed, to: &session)
        XCTAssertEqual(session.messages.count, 1)
        XCTAssertEqual(session.messages.first?.kind, .user(body))
        XCTAssertEqual(session.messages.first?.uploads, uploads)
        let mismatched = TranscriptItem(kind: "user", text: "keep\nthese lines", uploads: uploads)
        XCTAssertEqual(mismatched.userContent.text, mismatched.text)
        XCTAssertTrue(mismatched.userContent.uploads.isEmpty)
    }

    func testFEN796AudioDecodesAndOnlyOneAttachmentPlays() async throws {
        let bundle = Bundle(for: AttachmentTests.self)
        let names = ["01-ear-perk", "02-amber-bell", "03-fox-call", "04-sand-step", "05-dune-glow", "06-tail-flick"]
        for name in names {
            let url = try XCTUnwrap(bundle.url(forResource: name, withExtension: "wav"))
            let player = try AVAudioPlayer(contentsOf: url)
            XCTAssertGreaterThan(player.duration, 0.3)
            XCTAssertLessThan(player.duration, 1)
        }
        let first = try XCTUnwrap(bundle.url(forResource: names[0], withExtension: "wav"))
        let second = try XCTUnwrap(bundle.url(forResource: names[1], withExtension: "wav"))
        let audio = AttachmentAudio.shared
        defer { audio.stop() }
        await audio.toggle("first") { first }
        XCTAssertEqual(audio.id, "first")
        XCTAssertTrue(audio.playing)
        await audio.toggle("first") { first }
        XCTAssertFalse(audio.playing)
        await audio.toggle("second") { second }
        XCTAssertEqual(audio.id, "second")
        XCTAssertTrue(audio.playing)
        XCTAssertFalse(audio.loading)
    }

    func testHEICFileAndPhotoPickerBecomeImagesAboveFileLimit() throws {
        let image = UIGraphicsImageRenderer(size: CGSize(width: 32, height: 24)).image { context in
            UIColor.orange.setFill()
            context.fill(CGRect(x: 0, y: 0, width: 32, height: 24))
        }
        let data = NSMutableData()
        let destination = try XCTUnwrap(CGImageDestinationCreateWithData(data, UTType.heic.identifier as CFString, 1, nil))
        CGImageDestinationAddImage(destination, try XCTUnwrap(image.cgImage), nil)
        XCTAssertTrue(CGImageDestinationFinalize(destination))
        var large = data as Data
        large.append(Data(count: 8 << 20))
        let source = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString + ".HEIC")
        try large.write(to: source)
        defer { try? FileManager.default.removeItem(at: source) }
        let draft = try AttachmentImport.file(source)
        defer { AttachmentImport.discard([draft]) }
        XCTAssertTrue(draft.isImage)
        XCTAssertEqual(draft.url.pathExtension, "png")
        XCTAssertNotNil(UIImage(contentsOfFile: draft.url.path))
    }

    func testExplicitPreviewPreservesSurroundingTextAndCodeExamples() {
        let ref = "pv_" + String(repeating: "a", count: 32)
        let marker = "![Chart](fennec-preview:\(ref))"
        let parts = PreviewPart.parse("Before\n\(marker)\nAfter")
        XCTAssertEqual(parts.count, 3)
        XCTAssertEqual(parts[0].text, "Before\n")
        XCTAssertEqual(parts[1].ref, ref)
        XCTAssertEqual(parts[2].text, "After")
        XCTAssertTrue(PreviewPart.parse("```md\n\(marker)\n```").allSatisfy { $0.ref == nil })
        XCTAssertTrue(PreviewPart.parse("/root/.fen/dreamy-meadow/chart.png").allSatisfy { $0.ref == nil })
    }

    func testFailedBatchImportRemovesEarlierDrafts() throws {
        let input = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: input, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: input) }
        let good = input.appending(path: "report.txt")
        try Data("Report".utf8).write(to: good)
        let drafts = URL.cachesDirectory.appending(path: "attachment-drafts")
        let before = Set((try? FileManager.default.contentsOfDirectory(atPath: drafts.path)) ?? [])
        XCTAssertThrowsError(try AttachmentImport.files([good, input.appending(path: "missing.txt")]))
        let after = Set((try? FileManager.default.contentsOfDirectory(atPath: drafts.path)) ?? [])
        XCTAssertEqual(after, before)
    }

    func testScopedPreviewReferencesRetainTheSourceSession() {
        let ref = "pv_" + String(repeating: "b", count: 32)
        for prefix in ["fennec-preview://", "http://localhost:47823/p/", "http://127.0.0.1:47823/p/"] {
            let parts = PreviewPart.parse("[Report](\(prefix)source-session/\(ref))")
            XCTAssertEqual(parts.first?.ref, ref)
            XCTAssertEqual(parts.first?.session, "source-session")
        }
    }

    func testOfflineWebViewerLoadsTheDocumentBody() async throws {
        let url = try DemoPreviews.file(DemoPreviews.pageRef)
        let navigation = WebPageNavigation(page: url)
        let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 390, height: 560), configuration: WebPageNavigation.configuration())
        view.navigationDelegate = navigation
        let ready = expectation(description: "Local HTML loaded")
        navigation.finished = { ready.fulfill() }
        WebPageNavigation.load(view, url: url)
        await fulfillment(of: [ready], timeout: 15)
        let text = try await view.evaluateJavaScript("document.body.innerText") as? String
        XCTAssertTrue(text?.contains("200 round trips") == true)
    }
}
