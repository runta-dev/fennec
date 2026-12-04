import SwiftUI

struct WakeThreadRef: Decodable, Hashable {
    var ref: String
    var number: Int
    var title: String?
}

struct WakeRecord: Decodable, Identifiable, Hashable {
    var id: String
    var at: String
    var finished: String?
    var causes: [String]?
    var summary: String
    var threads: [WakeThreadRef]?
    var messages: [Int]?
    var tokens: Int?
    var outcome: String?
}

struct WakeHeatmapHour: Decodable, Hashable {
    var count: Int?
    var causes: [String: Int]?
}

struct WakeHeatmapDay: Decodable, Hashable {
    var date: String
    var hours: [WakeHeatmapHour]
}

struct WakeupsFeed: Decodable {
    var days: Int?
    var total: Int?
    var maxHour: Int?
    var tzOffset: Int?
    var heatmap: [WakeHeatmapDay]?
    var events: [WakeRecord]?
    var nextBefore: String?
    var hasMore: Bool?

    enum CodingKeys: String, CodingKey {
        case days, total, heatmap, events
        case maxHour = "max_hour"
        case tzOffset = "tz_offset"
        case nextBefore = "next_before"
        case hasMore = "has_more"
    }
}

private struct SelectedWakeCell: Equatable {
    var dayIndex: Int
    var hour: Int
    var dateLabel: String
    var cell: WakeHeatmapHour
}

struct WakeupsView: View {
    let projectID: String
    let openThread: (Int) -> Void

    @Environment(ProjectStore.self) private var projectStore
    @Environment(\.colorScheme) private var colorScheme

    @State private var feed: WakeupsFeed?
    @State private var loading = false
    @State private var loadError: String?
    @State private var loadingMore = false
    @State private var selectedCell: SelectedWakeCell?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let feed {
                    heatmapSection(feed)
                    Divider()
                    timelineSection(feed)
                } else if let loadError {
                    VStack(spacing: 8) {
                        Text(L10n.text("desktop.load_failed"))
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(Theme.fg)
                        if !loadError.isEmpty {
                            Text(loadError)
                                .font(.system(size: 11.5))
                                .foregroundStyle(Theme.fg3)
                                .multilineTextAlignment(.center)
                        }
                        Button {
                            Task { await reload() }
                        } label: {
                            Text(L10n.text("desktop.k_retry"))
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(Theme.fg)
                                .padding(.horizontal, 14)
                                .padding(.vertical, 6)
                                .background(Theme.surface, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                                        .strokeBorder(Theme.line, lineWidth: 1)
                                )
                        }
                        .buttonStyle(.plain)
                        .padding(.top, 4)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 36)
                } else {
                    skeletonView
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
        }
        .background(Theme.bg)
        .navigationTitle(L10n.text("desktop.wakeups"))
        .navigationBarTitleDisplayMode(.inline)
        .task(id: projectID) { await reload() }
        .refreshable { await reload() }
    }

    private func reload() async {
        loading = true
        loadError = nil
        defer { loading = false }
        do {
            feed = try await projectStore.wakeups(projectID)
        } catch {
            loadError = error.localizedDescription
        }
    }

    private func loadMore() async {
        guard !loadingMore, let current = feed, current.hasMore == true,
              let cursor = current.nextBefore, !cursor.isEmpty else { return }
        loadingMore = true
        defer { loadingMore = false }
        if let page = try? await projectStore.wakeups(projectID, before: cursor) {
            var updated = current
            var existing = Set((updated.events ?? []).map(\.id))
            var merged = updated.events ?? []
            for ev in page.events ?? [] where existing.insert(ev.id).inserted {
                merged.append(ev)
            }
            updated.events = merged
            updated.nextBefore = page.nextBefore
            updated.hasMore = page.hasMore
            feed = updated
        }
    }

    @ViewBuilder
    private func heatmapSection(_ feed: WakeupsFeed) -> some View {
        let total = feed.total ?? 0
        let maxHour = max(feed.maxHour ?? 0, 1)
        let days = feed.heatmap ?? []
        let totalLabel = total == 1
            ? L10n.text("desktop.wakeups_total_one")
            : L10n.text("desktop.wakeups_total", values: ["n": String(total)])

        VStack(alignment: .leading, spacing: 6) {
            Text(totalLabel)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(Theme.fg)

            // X-axis: 7 day columns (oldest → Today).
            HStack(spacing: 6) {
                Color.clear.frame(width: 22, height: 1)
                HStack(spacing: 3) {
                    ForEach(Array(days.enumerated()), id: \.offset) { _, day in
                        let isToday = isTodayDate(day.date)
                        let label = isToday ? L10n.text("desktop.wakeups_today_short") : shortWeekday(day.date)
                        Text(label)
                            .font(.system(size: 10, weight: isToday ? .medium : .regular))
                            .foregroundStyle(isToday ? Theme.fg : Theme.fg3)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity)
                    }
                }
            }

            // Y-axis: 24 hour rows (0–23) × 7 day columns.
            VStack(spacing: 2) {
                ForEach(0..<24, id: \.self) { hour in
                    let hourLabel: String = {
                        switch hour {
                        case 0, 6, 12, 18, 23: return String(hour)
                        default: return ""
                        }
                    }()
                    HStack(spacing: 6) {
                        Text(hourLabel)
                            .font(.system(size: 9.5))
                            .monospacedDigit()
                            .foregroundStyle(Theme.fg3)
                            .frame(width: 22, alignment: .trailing)

                        HStack(spacing: 3) {
                            ForEach(Array(days.enumerated()), id: \.offset) { dayIdx, day in
                                let cell = hour < day.hours.count ? day.hours[hour] : WakeHeatmapHour(count: 0, causes: nil)
                                let count = cell.count ?? 0
                                let selected = selectedCell?.dayIndex == dayIdx && selectedCell?.hour == hour
                                let dateHeading = shortMonthDay(day.date)
                                RoundedRectangle(cornerRadius: 2, style: .continuous)
                                    .fill(heatColor(level: heatLevel(count: count, maxHour: maxHour)))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                                            .strokeBorder(selected ? Theme.fg.opacity(0.6) : .clear, lineWidth: 1)
                                    )
                                    .frame(height: 9)
                                    .onTapGesture {
                                        toggleCell(dayIdx: dayIdx, hour: hour, dateLabel: dateHeading, cell: cell)
                                    }
                                    .onLongPressGesture(minimumDuration: 0.25) {
                                        selectedCell = SelectedWakeCell(dayIndex: dayIdx, hour: hour, dateLabel: dateHeading, cell: cell)
                                    }
                            }
                        }
                    }
                }
            }

            HStack(spacing: 4) {
                Spacer()
                Text(L10n.text("desktop.wakeups_less"))
                    .font(.system(size: 10))
                    .foregroundStyle(Theme.fg3)
                ForEach(0...4, id: \.self) { lvl in
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .fill(heatColor(level: lvl))
                        .frame(width: 10, height: 10)
                }
                Text(L10n.text("desktop.wakeups_more"))
                    .font(.system(size: 10))
                    .foregroundStyle(Theme.fg3)
            }
            .padding(.top, 2)

            if let sel = selectedCell {
                cellBreakdown(sel)
                    .padding(.top, 4)
            }
        }
    }

    @ViewBuilder
    private func cellBreakdown(_ sel: SelectedWakeCell) -> some View {
        let count = sel.cell.count ?? 0
        let nextHour = (sel.hour + 1) % 24
        let range = String(format: "%@, %02d:00–%02d:00", sel.dateLabel, sel.hour, nextHour)
        let countText: String = {
            if count == 0 { return L10n.text("desktop.wakeups_cell_zero") }
            if count == 1 { return L10n.text("desktop.wakeups_cell_one") }
            return L10n.text("desktop.wakeups_cell_many", values: ["n": String(count)])
        }()
        let breakdown = (sel.cell.causes ?? [:])
            .filter { $0.value > 0 }
            .sorted { $0.value == $1.value ? $0.key < $1.key : $0.value > $1.value }

        VStack(alignment: .leading, spacing: 4) {
            Text("\(range) · \(countText)")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(Theme.fg)
            ForEach(breakdown, id: \.key) { cause, n in
                HStack {
                    Text(causeLabel(cause))
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg2)
                    Spacer()
                    Text(String(n))
                        .font(.system(size: 12, weight: .medium))
                        .monospacedDigit()
                        .foregroundStyle(Theme.fg)
                }
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(Theme.surface, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .strokeBorder(Theme.line, lineWidth: 1)
        )
    }

    @ViewBuilder
    private func timelineSection(_ feed: WakeupsFeed) -> some View {
        let events = feed.events ?? []
        if events.isEmpty {
            Text(L10n.text("desktop.wakeups_none"))
                .font(.system(size: 13))
                .foregroundStyle(Theme.fg3)
                .frame(maxWidth: .infinity, alignment: .center)
                .padding(.vertical, 24)
        } else {
            let grouped = groupByLocalDay(events)
            VStack(alignment: .leading, spacing: 14) {
                Text(L10n.text("desktop.wakeups_activity"))
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(Theme.fg3)

                ForEach(grouped, id: \.label) { group in
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 8) {
                            Text(group.label)
                                .font(.system(size: 11.5, weight: .medium))
                                .foregroundStyle(Theme.fg3)
                            Rectangle()
                                .fill(Theme.line)
                                .frame(height: 1)
                        }
                        .padding(.bottom, 4)

                        ForEach(Array(group.events.enumerated()), id: \.element.id) { idx, ev in
                            wakeRow(ev)
                            if idx + 1 < group.events.count {
                                Divider()
                            }
                        }
                    }
                }

                if feed.hasMore == true {
                    Button {
                        Task { await loadMore() }
                    } label: {
                        Text(loadingMore ? L10n.text("desktop.ingestions_loading") : L10n.text("desktop.wakeups_load_more"))
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 8)
                    }
                    .buttonStyle(.plain)
                    .disabled(loadingMore)
                }
            }
        }
    }

    @ViewBuilder
    private func wakeRow(_ ev: WakeRecord) -> some View {
        let causes = (ev.causes ?? []).map(causeLabel).joined(separator: " · ")
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .top, spacing: 8) {
                Text(ev.summary)
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(Theme.fg)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(formatLocalTime(ev.at))
                    .font(.system(size: 11.5))
                    .monospacedDigit()
                    .foregroundStyle(Theme.fg3)
            }
            HStack(spacing: 8) {
                if !causes.isEmpty {
                    Text(causes)
                        .font(.system(size: 11.5))
                        .foregroundStyle(Theme.fg3)
                }
                ForEach(ev.threads ?? [], id: \.ref) { tr in
                    Button {
                        openThread(tr.number)
                    } label: {
                        Text(tr.ref)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .underline()
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .padding(.vertical, 9)
    }

    private var skeletonView: some View {
        VStack(alignment: .leading, spacing: 12) {
            RoundedRectangle(cornerRadius: 4).fill(Theme.surface2).frame(width: 160, height: 14)
            RoundedRectangle(cornerRadius: 6).fill(Theme.surface2).frame(height: 108)
            Divider()
            ForEach(0..<4, id: \.self) { _ in
                VStack(alignment: .leading, spacing: 6) {
                    RoundedRectangle(cornerRadius: 4).fill(Theme.surface2).frame(width: 220, height: 13)
                    RoundedRectangle(cornerRadius: 4).fill(Theme.surface2).frame(width: 120, height: 11)
                }
                .padding(.vertical, 6)
            }
        }
    }

    private func toggleCell(dayIdx: Int, hour: Int, dateLabel: String, cell: WakeHeatmapHour) {
        if selectedCell?.dayIndex == dayIdx && selectedCell?.hour == hour {
            selectedCell = nil
        } else {
            selectedCell = SelectedWakeCell(dayIndex: dayIdx, hour: hour, dateLabel: dateLabel, cell: cell)
        }
    }

    private func heatLevel(count: Int, maxHour: Int) -> Int {
        if count <= 0 { return 0 }
        let ratio = Double(count) / Double(max(maxHour, 1))
        if ratio <= 0.25 { return 1 }
        if ratio <= 0.50 { return 2 }
        if ratio <= 0.75 { return 3 }
        return 4
    }

    private func heatColor(level: Int) -> Color {
        let dark = colorScheme == .dark
        switch (level, dark) {
        case (0, _): return Theme.surface2
        case (1, true): return Color(red: 0.055, green: 0.267, blue: 0.161)
        case (2, true): return Color(red: 0.000, green: 0.427, blue: 0.196)
        case (3, true): return Color(red: 0.149, green: 0.651, blue: 0.255)
        case (_, true): return Color(red: 0.224, green: 0.827, blue: 0.325)
        case (1, false): return Color(red: 0.608, green: 0.914, blue: 0.659)
        case (2, false): return Color(red: 0.251, green: 0.769, blue: 0.388)
        case (3, false): return Color(red: 0.188, green: 0.631, blue: 0.306)
        case (_, false): return Color(red: 0.129, green: 0.431, blue: 0.224)
        }
    }

    private func causeLabel(_ cause: String) -> String {
        switch cause {
        case "person": return L10n.text("desktop.wakeup_cause_person")
        case "thread": return L10n.text("desktop.wakeup_cause_thread")
        case "monitor": return L10n.text("desktop.wakeup_cause_monitor")
        case "external": return L10n.text("desktop.wakeup_cause_external")
        case "work_session": return L10n.text("desktop.wakeup_cause_work_session")
        default: return L10n.text("desktop.wakeup_cause_scheduled")
        }
    }

    private func parseDay(_ ymd: String) -> Date? {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd"
        f.locale = Locale(identifier: "en_US_POSIX")
        return f.date(from: ymd)
    }

    private func isTodayDate(_ ymd: String) -> Bool {
        guard let d = parseDay(ymd) else { return false }
        return Calendar.current.isDateInToday(d)
    }

    private func shortWeekday(_ ymd: String) -> String {
        guard let d = parseDay(ymd) else { return ymd }
        let f = DateFormatter()
        f.dateFormat = "EEE"
        return f.string(from: d)
    }

    private func shortMonthDay(_ ymd: String) -> String {
        guard let d = parseDay(ymd) else { return ymd }
        let f = DateFormatter()
        f.dateFormat = "MMM d"
        return f.string(from: d)
    }

    private func parseRFC3339(_ raw: String) -> Date? {
        let f1 = ISO8601DateFormatter()
        f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f1.date(from: raw) { return d }
        let f2 = ISO8601DateFormatter()
        f2.formatOptions = [.withInternetDateTime]
        return f2.date(from: raw)
    }

    private func groupByLocalDay(_ events: [WakeRecord]) -> [(label: String, events: [WakeRecord])] {
        var groups: [(label: String, events: [WakeRecord])] = []
        let cal = Calendar.current
        let f = DateFormatter()
        f.dateFormat = "MMM d"
        for ev in events {
            let label: String
            if let d = parseRFC3339(ev.at) {
                if cal.isDateInToday(d) {
                    label = L10n.text("desktop.wakeups_today")
                } else if cal.isDateInYesterday(d) {
                    label = L10n.text("desktop.wakeups_yesterday")
                } else {
                    label = f.string(from: d)
                }
            } else {
                label = ""
            }
            if let last = groups.last, last.label == label {
                groups[groups.count - 1].events.append(ev)
            } else {
                groups.append((label: label, events: [ev]))
            }
        }
        return groups
    }

    private func formatLocalTime(_ raw: String) -> String {
        guard let d = parseRFC3339(raw) else { return "" }
        let secs = Int(Date().timeIntervalSince(d))
        if secs >= 0 && secs < 60 {
            return L10n.text("desktop.wakeups_just_now")
        }
        if secs >= 60 && secs < 3600 {
            return L10n.text("desktop.wakeups_min_ago", values: ["n": String(secs / 60)])
        }
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        return f.string(from: d)
    }
}
