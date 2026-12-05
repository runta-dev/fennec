import XCTest
@testable import Fennec

@MainActor
final class FormResponseTextTests: XCTestCase {
    func testActionsAndWrappedResponses() {
        for (action, key) in [("done", "form_done"), ("cannot", "form_ignored"), ("ignored", "form_ignored"), ("approve", "form_submitted"), ("reject", "form_submitted")] {
            let response = "{\"action\":\"\(action)\",\"by\":\"person\"}"
            for payload in [response, "{\"message\":3,\"response\":\(response)}"] {
                XCTAssertEqual(FormResponseText.readable("Form response: " + payload + "\nAgent guidance"), L10n.text("desktop." + key))
            }
        }
    }

    func testAnswersAndFallbacks() {
        XCTAssertEqual(FormResponseText.readable(#"Form response: {"values":{"why":{"text":" Use Codex ","other":"Both"}}}"#), "Use Codex\nBoth")
        for payload in [#"{"values":{"pick":{"picks":["b"]}}}"#, #"{"values":{"token":{"secret_ref":"private-ref"}}}"#, "not json", "[]"] {
            XCTAssertEqual(FormResponseText.readable("Form response:" + payload), L10n.text("desktop.form_submitted"))
        }
        XCTAssertEqual(FormResponseText.readable("Please ship it"), "Please ship it")
        let picked = #"Form response: {"fields":[{"id":"checks","kind":"multi","options":[{"id":"picker","label":"File picker"},{"id":"drop","label":"Drag and drop"}]},{"id":"note","kind":"text"}],"values":{"checks":{"picks":["picker","drop"]},"note":{"text":"paste needs a real keyboard"}}}"#
        XCTAssertEqual(FormResponseText.readable(picked), "File picker, Drag and drop\npaste needs a real keyboard")
    }

    func testSecretsWithAndWithoutFieldMetadata() {
        for payload in [
            #"{"values":{"code":{"text":"123456"}}}"#,
            #"{"values":{"answer":{"other":"123456"}}}"#,
            #"{"fields":[{"id":"answer","label":"Verification code"}],"response":{"values":{"answer":{"text":"123456"}}}}"#
        ] {
            XCTAssertEqual(FormResponseText.readable("Form response: " + payload), "1" + FormAnswer.mask + "6")
        }
        XCTAssertEqual(FormResponseText.readable(#"Form response: {"values":{"api_token":{"text":"abc"}}}"#), FormAnswer.mask)
        XCTAssertEqual(FormResponseText.readable(#"Form response: {"values":{"why":{"text":"abcd1234567890123456wxyz"}}}"#), "abcd" + FormAnswer.mask + "wxyz")
        XCTAssertEqual(FormResponseText.readable(#"Form response: {"fields":[{"id":"postal","label":"Postal code"}],"values":{"postal":{"text":"018956"}}}"#), "018956")
        XCTAssertEqual(FormResponseText.readable(#"Form response: {"fields":[{"id":"answer","kind":"password"}],"values":{"answer":{"text":"private"}}}"#), FormAnswer.mask)
    }

    func testDisplayDoesNotMutateStoredMessage() throws {
        let raw = #"Form response: {"action":"done"}"#
        let message = BoardMessage(id: 1, body: raw)
        XCTAssertEqual(message.displayBody, L10n.text("desktop.form_done"))
        XCTAssertEqual(message.body, raw)
        XCTAssertEqual(try JSONDecoder().decode(BoardMessage.self, from: JSONEncoder().encode(message)).body, raw)
    }
}
