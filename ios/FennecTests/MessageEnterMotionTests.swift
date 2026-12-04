import XCTest
@testable import Fennec

final class MessageEnterMotionTests: XCTestCase {
    func testEnterMotionMatchesGrokBotAndShowsFirstFrameAtFullOpacity() {
        XCTAssertEqual(MessageEnterMotion.riseOffset, 12)
        XCTAssertEqual(MessageEnterMotion.duration, 0.24, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.controlPoint1.x, 0.23, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.controlPoint1.y, 1.0, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.controlPoint2.x, 0.32, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.controlPoint2.y, 1.0, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.initialOpacity, 1.0, accuracy: 0.0001)
        XCTAssertEqual(MessageEnterMotion.initialOffset(reduceMotion: false), 12)
        XCTAssertEqual(MessageEnterMotion.initialOffset(reduceMotion: true), 0)
    }

    func testPlainTextSkipsInlineMarkdownParsingWhileMarkdownSyntaxDoesNot() {
        XCTAssertFalse(MarkdownBlock.needsInlineMarkdownParsing("16.7 ms"))
        XCTAssertFalse(MarkdownBlock.needsInlineMarkdownParsing("OK"))
        XCTAssertTrue(MarkdownBlock.needsInlineMarkdownParsing("**bold**"))
        XCTAssertTrue(MarkdownBlock.needsInlineMarkdownParsing("`code`"))
        XCTAssertTrue(MarkdownBlock.needsInlineMarkdownParsing("https://runfennec.com"))
        XCTAssertTrue(MarkdownBlock.needsInlineMarkdownParsing("prefix \u{E200}cite\u{E201}"))
    }

    @MainActor
    func testNotificationSoundAsyncPrewarmCompletes() async {
        let sound = NotificationSound.shared
        sound.reset()
        sound.prewarmAsync()
        let deadline = Date().addingTimeInterval(5)
        while !sound.isPrewarmed && Date() < deadline {
            try? await Task.sleep(for: .milliseconds(10))
        }
        XCTAssertTrue(sound.isPrewarmed)
    }

    @MainActor
    func testLazyPerfFixtureBoardPreservesResponsesChannelPagesAndDigest() async throws {
        let payload: [String: Any] = [
            "perf_guard": [
                "project": "fennec-test",
                "other_project": "other-test",
                "projects": 2,
                "threads": [10, 20],
            ],
            "responses": [
                "/v1/projects": [
                    ["id": "fennec-test", "key": "FEN", "name": "Fennec"],
                ],
                "/v1/projects/fennec-test/requests": [
                    ["number": 10, "title": "First", "status": "working", "runs": [["input_uids": ["a", "b"]]]],
                    ["number": 20, "title": "Second", "status": "resolved"],
                ],
                "/v1/projects/fennec-test/requests/10": [
                    "number": 10, "title": "First", "status": "working",
                    "messages": [["id": 1, "body": "short"]],
                ],
                "/v1/projects/fennec-test/requests/20": [
                    "number": 20, "title": "Second", "status": "resolved",
                    "messages": [["id": 1, "body": String(repeating: "x", count: 200)]],
                ],
                "/v1/projects/fennec-test/main/bare/last/80": [
                    "messages": [
                        ["id": 2, "author": "Jordan", "body": "Second message", "agent": false],
                        ["id": 1, "author": "Fennec", "body": "First message", "agent": true],
                    ],
                ],
            ],
            "prefixes": [
                "/v1/projects/fennec-test/main/thumbnails/": ["thumbnails": [:]],
            ],
        ]
        let raw = try JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys])
        let fileURL = FileManager.default.temporaryDirectory.appendingPathComponent("fen679-fixture-\(UUID().uuidString).json")
        try raw.write(to: fileURL)
        defer { try? FileManager.default.removeItem(at: fileURL) }

        let board = try XCTUnwrap(PerfFixtureBoard.load(fromFile: fileURL.path))
        XCTAssertEqual(board.primaryProject, "fennec-test")
        XCTAssertEqual(board.projectCount, 2)
        XCTAssertEqual(board.threadCount, 2)
        XCTAssertEqual(board.largestThreadNumber, 20)
        XCTAssertEqual(board.channelMessageCount, 2)
        XCTAssertEqual(board.keyboardMessages().count, 2)
        XCTAssertEqual(board.fixtureSHA256.count, 64)

        let mobileReqs = try await board.handle(method: "GET", path: "/v1/projects/fennec-test/requests?view=mobile", body: nil)
        let mobileJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: mobileReqs) as? [[String: Any]])
        XCTAssertEqual(mobileJSON.count, 2)
        let runs = try XCTUnwrap(mobileJSON[0]["runs"] as? [[String: Any]])
        XCTAssertNil(runs[0]["input_uids"])

        let pageData = try await board.handle(method: "GET", path: "/v1/projects/fennec-test/main/bare/last/80", body: nil)
        let pageJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: pageData) as? [String: Any])
        let msgs = try XCTUnwrap(pageJSON["messages"] as? [[String: Any]])
        XCTAssertEqual(msgs.map { $0["id"] as? Int }, [1, 2])
    }
}
