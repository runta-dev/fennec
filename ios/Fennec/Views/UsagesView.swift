import SwiftUI
import FennecCore

struct UsageWindow: Decodable, Equatable, Hashable {
    var name: String
    var used: Double?
    var left: Double
    var resets_at: String?
    var span_secs: Int64?
    var aside: Bool?
}

struct UsageResets: Decodable, Equatable, Hashable {
    var count: Int
    var five_hour: Int?
    var credit: String?
}

struct ProviderUsage: Decodable, Equatable, Hashable {
    var provider: String
    var name: String
    var plan: String?
    var account: String?
    var windows: [UsageWindow]?
    var resets: UsageResets?
    var error: String?
}

struct SubscriptionUsage: Decodable, Equatable {
    var providers: [ProviderUsage]?
    var read_at: String?
    var error: String?
    var accounts: String?

    struct Account: Equatable, Identifiable {
        var id: String
        var provider: String
        var name: String
        var plan: String
        var readable: Bool
        var windows: [Window]
        var account: String
        var resets: UsageResets?
    }

    struct Window: Equatable, Identifiable {
        var id: String
        var name: String
        var left: Double
        var resetsAt: String
    }

    static let lowThreshold: Double = 15.0

    /// Readable accounts with their glanceable windows, followed by unreadable
    /// accounts deduplicated by name and plan, matching Desktop's Usages tab.
    func displayAccounts() -> [Account] {
        var out: [Account] = []
        for (index, p) in (providers ?? []).enumerated() {
            let err = p.error ?? ""
            let rawWindows = p.windows ?? []
            let readable = err.isEmpty
            if readable && rawWindows.isEmpty && p.provider != "agy" { continue }
            let plan = Self.planLabel(p.plan ?? "")
            let windows = readable ? Self.glance(rawWindows) : []
            let resets = (readable && (p.provider == "codex" || p.provider == "zai")) ? p.resets : nil
            let item = Account(
                id: "\(index)-\(p.provider)-\(p.account ?? p.name)",
                provider: p.provider,
                name: p.name,
                plan: plan,
                readable: readable,
                windows: windows,
                account: p.account ?? "",
                resets: resets
            )
            if !readable && out.contains(where: { !$0.readable && $0.name == item.name && $0.plan == item.plan }) {
                continue
            }
            out.append(item)
        }
        let priority = ["codex", "claude", "gemini", "google", "agy"]
        return out.sorted { lhs, rhs in
            if lhs.readable != rhs.readable { return lhs.readable }
            let left = priority.firstIndex(of: lhs.provider) ?? priority.count
            let right = priority.firstIndex(of: rhs.provider) ?? priority.count
            return left < right
        }
    }

    /// At most two windows: shortest timed windows first (e.g. 5 hours then 7 days),
    /// otherwise the first two non-aside windows.
    static func glance(_ windows: [UsageWindow]) -> [Window] {
        let active = windows.filter { $0.aside != true }
        let timed = active.enumerated()
            .filter { ($0.element.span_secs ?? 0) > 0 }
            .sorted { lhs, rhs in
                let ls = lhs.element.span_secs ?? 0
                let rs = rhs.element.span_secs ?? 0
                return ls == rs ? lhs.offset < rhs.offset : ls < rs
            }
            .map(\.element)
        let picked = timed.isEmpty ? Array(active.prefix(2)) : Array(timed.prefix(2))
        return picked.enumerated().map { idx, w in
            Window(
                id: "\(idx)-\(w.name)",
                name: w.name,
                left: min(max(w.left, 0), 100),
                resetsAt: w.resets_at ?? ""
            )
        }
    }

    static func planLabel(_ plan: String) -> String {
        let trimmed = plan.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        let parts = trimmed.lowercased().split(separator: "_")
        for (word, label) in [("business", "Business"), ("enterprise", "Enterprise"), ("edu", "Edu")] {
            if parts.contains(where: { $0 == word }) { return label }
        }
        let word = trimmed.split(separator: "_").last.map(String.init) ?? trimmed
        guard let first = word.first else { return "" }
        return first.uppercased() + word.dropFirst()
    }

    /// Whole percent: never "100%" if anything is used, never "0%" if anything is left.
    static func percent(_ left: Double) -> String {
        let clamped = min(max(left, 0), 100)
        let p: Double
        if clamped > 0 && clamped < 1 {
            p = 1
        } else if clamped > 99 && clamped < 100 {
            p = 99
        } else {
            p = clamped.rounded()
        }
        return "\(Int(p))%"
    }

    static func windowLabel(_ name: String) -> String {
        func period(_ part: String) -> String? {
            switch part {
            case "Day": return L10n.text("desktop.usage_period_day")
            case "Week": return L10n.text("desktop.usage_period_week")
            case "Month": return L10n.text("desktop.usage_period_month")
            default: return nil
            }
        }
        let head: String
        let tail: String
        if let range = name.range(of: " · ") {
            head = String(name[..<range.lowerBound])
            let rawTail = String(name[range.upperBound...])
            tail = " · " + (period(rawTail) ?? rawTail)
        } else {
            head = name
            tail = ""
        }
        let localizedHead: String
        let parts = head.split(separator: " ", maxSplits: 1)
        if parts.count == 2, Int(parts[0]) != nil {
            let n = String(parts[0])
            let unit = String(parts[1])
            let single = n == "1"
            switch unit {
            case "minute", "minutes":
                localizedHead = L10n.text(single ? "desktop.usage_minute" : "desktop.usage_minutes", values: ["n": n])
            case "hour", "hours":
                localizedHead = L10n.text(single ? "desktop.usage_hour" : "desktop.usage_hours", values: ["n": n])
            case "day", "days":
                localizedHead = L10n.text(single ? "desktop.usage_day" : "desktop.usage_days", values: ["n": n])
            case "week", "weeks":
                localizedHead = L10n.text(single ? "desktop.usage_week" : "desktop.usage_weeks", values: ["n": n])
            case "month", "months":
                localizedHead = L10n.text(single ? "desktop.usage_month" : "desktop.usage_months", values: ["n": n])
            default:
                localizedHead = head
            }
        } else {
            switch head {
            case "Total": localizedHead = L10n.text("desktop.usage_total")
            case "Cursor Models": localizedHead = L10n.text("desktop.usage_cursor_models")
            case "Other Models": localizedHead = L10n.text("desktop.usage_other_models")
            default: localizedHead = period(head) ?? head
            }
        }
        return localizedHead + tail
    }

    static func resetLabel(_ at: String, now: Date = .now) -> String {
        guard !at.isEmpty, let date = usageDate(at) else { return "" }
        let minutes = Int(date.timeIntervalSince(now) / 60)
        if minutes <= 0 {
            return L10n.text("desktop.usage_resets_soon")
        }
        if minutes < 60 {
            return L10n.text("desktop.usage_resets_in_m", values: ["m": String(minutes)])
        }
        if minutes < 1440 {
            let h = minutes / 60
            let m = minutes % 60
            if m == 0 {
                return L10n.text("desktop.usage_resets_in_h", values: ["h": String(h)])
            }
            return L10n.text("desktop.usage_resets_in_hm", values: ["h": String(h), "m": String(m)])
        }
        let d = minutes / 1440
        let h = (minutes % 1440) / 60
        if h == 0 {
            return L10n.text("desktop.usage_resets_in_d", values: ["d": String(d)])
        }
        return L10n.text("desktop.usage_resets_in_dh", values: ["d": String(d), "h": String(h)])
    }

    static func resetCountLabel(_ count: Int) -> String {
        L10n.text(count == 1 ? "desktop.usage_reset_one" : "desktop.usage_reset_count", values: ["n": String(count)])
    }

    static func demo(now: Date = .now) -> SubscriptionUsage {
        let iso = ISO8601DateFormatter()
        iso.formatOptions = [.withInternetDateTime]
        return SubscriptionUsage(
            providers: [
                ProviderUsage(
                    provider: "codex",
                    name: "Codex",
                    plan: "business",
                    account: "demo-codex",
                    windows: [
                        UsageWindow(name: "5 hours", used: 18, left: 82, resets_at: iso.string(from: now.addingTimeInterval(3 * 3600 + 25 * 60)), span_secs: 18_000, aside: false),
                        UsageWindow(name: "7 days", used: 42, left: 58, resets_at: iso.string(from: now.addingTimeInterval(4 * 86_400 + 6 * 3600)), span_secs: 604_800, aside: false),
                    ],
                    resets: UsageResets(count: 2, five_hour: 0, credit: "demo-credit"),
                    error: nil
                ),
                ProviderUsage(
                    provider: "claude",
                    name: "Claude Code",
                    plan: "team",
                    account: "demo-claude",
                    windows: [
                        UsageWindow(name: "5 hours", used: 6, left: 94, resets_at: iso.string(from: now.addingTimeInterval(4 * 3600 + 10 * 60)), span_secs: 18_000, aside: false),
                        UsageWindow(name: "7 days", used: 89, left: 11, resets_at: iso.string(from: now.addingTimeInterval(1 * 86_400 + 14 * 3600)), span_secs: 604_800, aside: false),
                    ],
                    resets: nil,
                    error: nil
                ),
                ProviderUsage(
                    provider: "cursor",
                    name: "Cursor",
                    plan: "pro",
                    account: "demo-cursor",
                    windows: [
                        UsageWindow(name: "Cursor Models", used: 22, left: 78, resets_at: iso.string(from: now.addingTimeInterval(12 * 86_400)), span_secs: 0, aside: false),
                        UsageWindow(name: "Total", used: 31, left: 69, resets_at: iso.string(from: now.addingTimeInterval(12 * 86_400)), span_secs: 0, aside: false),
                    ],
                    resets: nil,
                    error: nil
                ),
            ],
            read_at: iso.string(from: now),
            error: nil,
            accounts: nil
        )
    }
}

struct UsageResetResult: Decodable, Equatable {
    var code: String
    var usage: SubscriptionUsage?
}

/// Subscription usages for connected agents (Codex, Claude Code, Cursor, …),
/// matching the Desktop right-sidebar Usages tab.
struct UsagesView: View {
    @Environment(SessionStore.self) private var store
    @State private var usage: SubscriptionUsage?
    @State private var failedLong = false
    @State private var confirmingReset: ResetTarget?
    @State private var resetPending = false
    @State private var resetGeneration = 0
    @State private var resetNote: (account: String, key: String)?
    @State private var clockTick = Date.now

    private struct ResetTarget: Equatable {
        var account: String
        var credit: String
    }

    var body: some View {
        ScrollView {
            if let usage {
                let accounts = usage.displayAccounts()
                if accounts.isEmpty {
                    Text(L10n.text("desktop.no_usage"))
                        .font(.rowBody)
                        .foregroundStyle(Theme.fg2)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 40)
                        .padding(.horizontal, 16)
                        .accessibilityIdentifier("usages-empty")
                } else {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(Array(accounts.enumerated()), id: \.element.id) { index, account in
                            accountRow(index: index, account: account)
                            if index + 1 < accounts.count {
                                Divider()
                                    .overlay(Theme.line)
                                    .padding(.horizontal, 16)
                            }
                        }
                    }
                    .padding(.vertical, 4)
                    .accessibilityIdentifier("usages-list")
                }
            } else if failedLong {
                LoadFailedView()
            } else {
                UsagesSkeleton()
            }
        }
        .pageBackground()
        .navigationTitle(L10n.text("desktop.usages"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await reloadOnce() }
        .task { await watchUsage() }
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                if !Task.isCancelled { clockTick = .now }
            }
        }
        .accessibilityIdentifier("usages-view")
    }

    private func reloadOnce() async {
        let gen = resetGeneration
        if let fetched = try? await store.subscriptionUsage() {
            if !resetPending && gen == resetGeneration {
                usage = fetched
                failedLong = false
                clockTick = .now
            }
        }
    }

    private func watchUsage() async {
        // First read with skeleton + silent retry until data arrives or LoadFailure.after elapses.
        await LoadFailure.keepReading({
            do {
                let fetched = try await store.subscriptionUsage()
                if !resetPending {
                    usage = fetched
                    clockTick = .now
                }
                return true
            } catch {
                return usage != nil
            }
        }, long: { failedLong = $0 })

        // Keep usage current while this page is visible.
        var tries = 0
        while !Task.isCancelled {
            if tries == 0 { try? await Task.sleep(for: .seconds(30)) }
            guard !Task.isCancelled else { return }
            let gen = resetGeneration
            do {
                let updated = try await store.subscriptionUsage()
                tries = 0
                if !resetPending && gen == resetGeneration && updated != usage {
                    usage = updated
                    clockTick = .now
                }
            } catch {
                if Task.isCancelled { return }
                let delay = min(1 << min(tries, 4), 15)
                tries += 1
                try? await Task.sleep(for: .seconds(delay))
            }
        }
    }

    @ViewBuilder
    private func accountRow(index: Int, account: SubscriptionUsage.Account) -> some View {
        let muted = !account.readable
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                ProviderIcon(provider: account.provider, size: 16)
                    .opacity(muted ? 0.5 : 1)
                Text(account.name)
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(muted ? Theme.fg2 : Theme.fg)
                    .lineLimit(1)
                if !account.plan.isEmpty {
                    Text(account.plan)
                        .font(.system(size: 13))
                        .foregroundStyle(Theme.fg3)
                        .lineLimit(1)
                }
                Spacer(minLength: 8)
                if muted || (account.provider == "agy" && account.windows.isEmpty) {
                    Text(L10n.text(muted ? "desktop.usage_unreadable" : "desktop.usage_signed_in"))
                        .font(.system(size: 13))
                        .foregroundStyle(Theme.fg3)
                        .lineLimit(1)
                        .accessibilityIdentifier(muted ? "usage-unavailable-\(index)" : "usage-signed-in-\(index)")
                }
            }

            ForEach(Array(account.windows.enumerated()), id: \.element.id) { winIdx, window in
                windowRow(index: index, winIdx: winIdx, account: account, window: window)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
        .accessibilityIdentifier("usage-row-\(index)")
    }

    @ViewBuilder
    private func windowRow(index: Int, winIdx: Int, account: SubscriptionUsage.Account, window: SubscriptionUsage.Window) -> some View {
        let low = window.left < SubscriptionUsage.lowThreshold
        let fillColor = low ? Theme.danger : Theme.accent
        let renewal = SubscriptionUsage.resetLabel(window.resetsAt, now: clockTick)
        let fraction = CGFloat(min(max(window.left / 100.0, 0), 1))

        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(SubscriptionUsage.windowLabel(window.name))
                    .font(.system(size: 13))
                    .foregroundStyle(Theme.fg2)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(L10n.text("desktop.usage_left", values: ["percent": SubscriptionUsage.percent(window.left)]))
                    .font(.system(size: 13.5, weight: .medium))
                    .monospacedDigit()
                    .foregroundStyle(low ? Theme.danger : Theme.fg)
                    .lineLimit(1)
                    .fixedSize()
            }

            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Theme.surface2)
                    Capsule().fill(fillColor).frame(width: geo.size.width * fraction)
                }
            }
            .frame(height: 3)

            HStack(alignment: .top, spacing: 8) {
                Text(renewal.isEmpty ? L10n.text("desktop.usage_not_started") : renewal)
                    .font(.system(size: 12))
                    .foregroundStyle(Theme.fg3)
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)

                resetControls(index: index, account: account, window: window)
            }
        }
        .accessibilityIdentifier("usage-window-\(index)-\(winIdx)")
    }

    @ViewBuilder
    private func resetControls(index: Int, account: SubscriptionUsage.Account, window: SubscriptionUsage.Window) -> some View {
        if window.name == "7 days", let resets = account.resets,
           resets.count > 0 || account.provider == "codex" {
            let credit = resets.credit ?? ""
            let target = ResetTarget(account: account.account, credit: credit)
            let available = account.provider == "codex" && resets.count > 0 && !credit.isEmpty && !account.account.isEmpty
            let confirming = confirmingReset == target

            VStack(alignment: .trailing, spacing: 6) {
                HStack(spacing: 8) {
                    Text(SubscriptionUsage.resetCountLabel(resets.count))
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg3)
                        .lineLimit(1)
                        .fixedSize()
                    if available && !resetPending {
                        Button {
                            confirmingReset = target
                            resetNote = nil
                        } label: {
                            Text(L10n.text("desktop.usage_reset"))
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(Theme.fg2)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("usage-use-reset-\(index)")
                    }
                }

                if confirming && !resetPending {
                    Text(L10n.text("desktop.usage_reset_confirm"))
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg3)
                    HStack(spacing: 10) {
                        Button {
                            confirmingReset = nil
                        } label: {
                            Text(L10n.text("desktop.cancel"))
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(Theme.fg2)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("usage-reset-cancel-\(index)")

                        Button {
                            performReset(target)
                        } label: {
                            Text(L10n.text("desktop.usage_reset"))
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(Theme.fg)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 4)
                                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                                        .strokeBorder(Theme.line, lineWidth: 1)
                                )
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("usage-reset-confirm-\(index)")
                    }
                }

                if let note = resetNote, note.account == account.account {
                    Text(L10n.text(note.key))
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg3)
                        .multilineTextAlignment(.trailing)
                }
            }
        } else if window.name == "5 hours", let fiveHour = account.resets?.five_hour, fiveHour > 0 {
            Text(SubscriptionUsage.resetCountLabel(fiveHour))
                .font(.system(size: 12))
                .foregroundStyle(Theme.fg3)
                .lineLimit(1)
                .fixedSize()
        }
    }

    private func performReset(_ target: ResetTarget) {
        guard !resetPending, confirmingReset == target else { return }
        resetPending = true
        confirmingReset = nil
        resetGeneration += 1
        resetNote = (target.account, "desktop.usage_reset_pending")
        Task {
            let result = try? await store.resetSubscriptionUsage(account: target.account, credit: target.credit)
            resetPending = false
            resetGeneration += 1
            var messageKey = "desktop.usage_reset_unknown"
            if let result {
                switch result.code {
                case "reset": messageKey = "desktop.usage_reset_done"
                case "nothing_to_reset": messageKey = "desktop.usage_reset_unused"
                case "no_credit", "already_redeemed", "unavailable": messageKey = "desktop.usage_reset_unavailable"
                case "busy": messageKey = "desktop.usage_reset_busy"
                default: messageKey = "desktop.usage_reset_unknown"
                }
                if let updated = result.usage {
                    if messageKey == "desktop.usage_reset_done" && !(updated.error ?? "").isEmpty {
                        messageKey = "desktop.usage_reset_refreshing"
                    }
                    usage = updated
                    clockTick = .now
                }
            }
            resetNote = (target.account, messageKey)
        }
    }
}

private struct UsagesSkeleton: View {
    private let nameWidths: [CGFloat] = [92, 68, 76]

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(0..<3, id: \.self) { index in
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 8) {
                        Circle().fill(Theme.surface2).frame(width: 16, height: 16)
                        SkeletonBar(width: nameWidths[index], height: 13)
                    }
                    ForEach(0..<2, id: \.self) { _ in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                SkeletonBar(width: 56, height: 11)
                                Spacer()
                                SkeletonBar(width: 64, height: 11)
                            }
                            RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                                .fill(Theme.surface2)
                                .frame(height: 3)
                            SkeletonBar(width: 110, height: 10)
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 14)
                if index < 2 {
                    Divider()
                        .overlay(Theme.line)
                        .padding(.horizontal, 16)
                }
            }
        }
        .shimmer()
        .accessibilityElement()
        .accessibilityLabel(L10n.text("desktop.loading"))
    }
}


extension SessionStore {
    func subscriptionUsage() async throws -> SubscriptionUsage {
        guard let core else { return .demo() }
        let json = try await Task.detached { try goCall { core.subscriptionUsage($0) } }.value
        return try JSONDecoder().decode(SubscriptionUsage.self, from: Data(json.utf8))
    }

    func resetSubscriptionUsage(account: String, credit: String) async throws -> UsageResetResult {
        guard let core else { return UsageResetResult(code: "reset", usage: .demo()) }
        let json = try await Task.detached { try goCall { core.resetSubscriptionUsage(account, credit: credit, error: $0) } }.value
        return try JSONDecoder().decode(UsageResetResult.self, from: Data(json.utf8))
    }
}

private func usageDate(_ text: String) -> Date? {
    (try? Date(text, strategy: .iso8601)) ??
        (try? Date(text, strategy: .iso8601.time(includingFractionalSeconds: true)))
}
