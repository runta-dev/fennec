import UIKit
import XCTest
@testable import Fennec

final class UsageTests: XCTestCase {
    func testNativeAccountWithoutQuotaRemainsVisible() throws {
        let json = #"{"providers":[{"provider":"agy","name":"Antigravity CLI","plan":"Agent Platform","windows":[]},{"provider":"google","name":"Google","windows":[]}]}"#
        let usage = try JSONDecoder().decode(SubscriptionUsage.self, from: Data(json.utf8))
        XCTAssertEqual(usage.displayAccounts().count, 1)
        let row = try XCTUnwrap(usage.displayAccounts().first)
        XCTAssertEqual(row.provider, "agy")
        XCTAssertEqual(row.plan, "Agent Platform")
        XCTAssertTrue(row.readable)
        XCTAssertTrue(row.windows.isEmpty)
    }

    func testNativeZeroQuotaAndAccountErrorStayDistinct() throws {
        let json = #"{"providers":[{"provider":"agy","name":"Antigravity CLI","windows":[{"name":"Daily","used":100,"left":0}]},{"provider":"agy","name":"Antigravity CLI","windows":[],"error":"invalid_account"}]}"#
        let usage = try JSONDecoder().decode(SubscriptionUsage.self, from: Data(json.utf8))
        let rows = usage.displayAccounts()
        XCTAssertEqual(rows.count, 2)
        XCTAssertEqual(try XCTUnwrap(rows.first).windows.first?.left, 0)
        XCTAssertFalse(try XCTUnwrap(rows.last).readable)
    }

    func testDisplayAccountsMatchesDesktopFilteringAndGlanceSelection() {
        let usage = SubscriptionUsage(
            providers: [
                ProviderUsage(
                    provider: "claude",
                    name: "Claude Code",
                    plan: "team",
                    account: "a1",
                    windows: [
                        UsageWindow(name: "7 days", used: 83, left: 17, resets_at: "b", span_secs: 604_800, aside: false),
                        UsageWindow(name: "7 days · Fable", used: 0, left: 100, resets_at: "b", span_secs: 604_800, aside: false),
                        UsageWindow(name: "5 hours", used: 3, left: 97, resets_at: "a", span_secs: 18_000, aside: false),
                    ],
                    resets: nil,
                    error: nil
                ),
                ProviderUsage(
                    provider: "cursor",
                    name: "Cursor",
                    plan: nil,
                    account: nil,
                    windows: [
                        UsageWindow(name: "Cursor Models", used: 8, left: 92, resets_at: "c", span_secs: 0, aside: false),
                        UsageWindow(name: "Other Models", used: 100, left: 0, resets_at: "c", span_secs: 0, aside: true),
                        UsageWindow(name: "Grok Bot", used: 1, left: 99, resets_at: "c", span_secs: 0, aside: true),
                        UsageWindow(name: "Total", used: 22, left: 78, resets_at: "c", span_secs: 0, aside: false),
                    ],
                    resets: nil,
                    error: nil
                ),
                ProviderUsage(provider: "grok", name: "Grok", plan: nil, account: nil, windows: nil, resets: nil, error: "signed out"),
                ProviderUsage(provider: "grok", name: "Grok", plan: nil, account: nil, windows: nil, resets: nil, error: "signed out"),
                ProviderUsage(provider: "codex", name: "Codex", plan: "self_serve_business_prolite", account: nil, windows: nil, resets: nil, error: "revoked"),
            ],
            read_at: nil,
            error: nil,
            accounts: nil
        )

        let accounts = usage.displayAccounts()
        XCTAssertEqual(accounts.count, 4)

        XCTAssertEqual(accounts[0].provider, "claude")
        XCTAssertEqual(accounts[0].plan, "Team")
        XCTAssertTrue(accounts[0].readable)
        XCTAssertEqual(accounts[0].windows.map(\.name), ["5 hours", "7 days"])
        XCTAssertEqual(accounts[0].windows.map(\.left), [97, 17])

        XCTAssertEqual(accounts[1].provider, "cursor")
        XCTAssertEqual(accounts[1].windows.map(\.name), ["Cursor Models", "Total"])

        XCTAssertEqual(accounts[2].provider, "codex")
        XCTAssertEqual(accounts[2].plan, "Business")
        XCTAssertFalse(accounts[2].readable)
        XCTAssertTrue(accounts[2].windows.isEmpty)

        XCTAssertEqual(accounts[3].provider, "grok")
        XCTAssertFalse(accounts[3].readable)
    }

    func testProviderOrderPreservesSeparateChatGPTPlans() {
        func reading(_ provider: String, _ plan: String, _ left: Double) -> ProviderUsage {
            ProviderUsage(provider: provider, name: provider, plan: plan,
                          windows: [UsageWindow(name: "7 days", left: left)])
        }
        let usage = SubscriptionUsage(providers: [
            reading("claude", "team", 0),
            reading("copilot", "pro", 99),
            reading("codex", "pro", 65),
            reading("gemini", "pro", 80),
            reading("codex", "team", 100),
            reading("cursor", "pro", 75),
            reading("agy", "personal", 60),
        ])
        let rows = usage.displayAccounts()
        XCTAssertEqual(rows.map(\.provider), ["codex", "codex", "claude", "gemini", "agy", "copilot", "cursor"])
        XCTAssertEqual(rows.prefix(2).map(\.plan), ["Pro", "Team"])
        XCTAssertEqual(rows.prefix(2).compactMap { $0.windows.first?.left }, [65, 100])
    }

    @MainActor
    func testCopilotProviderIconsAreBundled() throws {
        for provider in ["copilot", "github-copilot"] {
            let asset = try XCTUnwrap(ProviderIcon.asset(provider))
            XCTAssertEqual(asset, "provider-copilot")
            XCTAssertNotNil(UIImage(named: asset))
        }
    }

    func testPlanLabelFormatting() {
        XCTAssertEqual(SubscriptionUsage.planLabel("self_serve_business_prolite"), "Business")
        XCTAssertEqual(SubscriptionUsage.planLabel("enterprise_seat"), "Enterprise")
        XCTAssertEqual(SubscriptionUsage.planLabel("edu_plus"), "Edu")
        XCTAssertEqual(SubscriptionUsage.planLabel("pro"), "Pro")
        XCTAssertEqual(SubscriptionUsage.planLabel("team"), "Team")
        XCTAssertEqual(SubscriptionUsage.planLabel(""), "")
    }

    func testPercentBoundaries() {
        XCTAssertEqual(SubscriptionUsage.percent(0), "0%")
        XCTAssertEqual(SubscriptionUsage.percent(0.2), "1%")
        XCTAssertEqual(SubscriptionUsage.percent(99.6), "99%")
        XCTAssertEqual(SubscriptionUsage.percent(100), "100%")
        XCTAssertEqual(SubscriptionUsage.percent(42.4), "42%")
    }

    func testResetLabelRelativeFormatting() {
        let now = Date(timeIntervalSince1970: 1_700_000_000)
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]

        let saved = L10n.preferences.selection
        L10n.preferences.selection = "en-US"
        defer { L10n.preferences.selection = saved }

        XCTAssertEqual(SubscriptionUsage.resetLabel("", now: now), "")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(-60)), now: now), "Resets soon")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(25 * 60)), now: now), "Resets in 25m")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(3 * 3600)), now: now), "Resets in 3h")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(3 * 3600 + 40 * 60)), now: now), "Resets in 3h 40m")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(2 * 86_400)), now: now), "Resets in 2d")
        XCTAssertEqual(SubscriptionUsage.resetLabel(iso.string(from: now.addingTimeInterval(1 * 86_400 + 20 * 3600)), now: now), "Resets in 1d 20h")
    }
}
