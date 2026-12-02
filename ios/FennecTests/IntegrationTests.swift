import XCTest
@testable import Fennec

final class IntegrationTests: XCTestCase {
    func testDecodesIntegrationFeedAndStatusKeys() throws {
        let json = """
        {
          "integrations": [
            {
              "id": "discord",
              "title": "Discord",
              "description": "Server channels and DMs",
              "icon": "<svg viewBox=\\"0 0 24 24\\"><circle cx=\\"12\\" cy=\\"12\\" r=\\"9\\"/></svg>",
              "status": "reauth",
              "status_text": "Session expired",
              "routine_views": [
                {
                  "project": "fennec",
                  "name": "discord-watch",
                  "title": "Discord listener",
                  "summary": "Server channels and DMs",
                  "state": "active"
                }
              ]
            }
          ]
        }
        """
        let feed = try JSONDecoder().decode(IntegrationFeed.self, from: Data(json.utf8))
        XCTAssertEqual(feed.integrations.count, 1)
        let item = feed.integrations[0]
        XCTAssertEqual(item.id, "discord")
        XCTAssertEqual(item.statusKey, "desktop.integration_status_reauth")
        XCTAssertEqual(item.routine_views?.first?.displayTitle, "Discord listener")
    }

    func testAddPromptFollowsSystemLanguage() {
        let en = L10n.text("desktop.integration_add_prompt", language: "en-US")
        let zh = L10n.text("desktop.integration_add_prompt", language: "zh-CN")
        XCTAssertFalse(en.isEmpty)
        XCTAssertFalse(zh.isEmpty)
        XCTAssertNotEqual(en, zh)
        XCTAssertNotEqual(en, "desktop.integration_add_prompt")
        XCTAssertNotEqual(zh, "desktop.integration_add_prompt")
    }
}
