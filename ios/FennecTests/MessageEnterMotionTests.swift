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
}
