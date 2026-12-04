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
    var detail: String?
    var kind: String?
    var highlight: Bool?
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

private enum RoutineGroupKind {
    case accepted, filed, updated
}

private enum TimelineNode: Identifiable {
    case highlight(WakeRecord)
    case aggregate(key: String, kind: RoutineGroupKind, items: [WakeRecord])

    var id: String {
        switch self {
        case .highlight(let ev): return "h-\(ev.id)"
        case .aggregate(let key, _, _): return "a-\(key)"
        }
    }

    var systemImage: String {
        switch self {
        case .highlight(let ev):
            switch ev.kind {
            case "decision": return "exclamationmark.circle"
            case "fix": return "checkmark"
            default: return "bubble.left"
            }
        case .aggregate(_, let kind, _):
            switch kind {
            case .accepted: return "checkmark"
            case .filed: return "plus"
            case .updated: return "doc.text"
            }
        }
    }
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
    @State private var expandedGroups: Set<String> = []

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let feed {
                    heatmapSection(feed)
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
            feed = try await projectStore.wakeups(projectID, limit: 50)
        } catch {
            loadError = error.localizedDescription
        }
    }

    private func loadMore() async {
        guard !loadingMore, let current = feed, current.hasMore == true,
              let cursor = current.nextBefore, !cursor.isEmpty else { return }
        loadingMore = true
        defer { loadingMore = false }
        if let page = try? await projectStore.wakeups(projectID, before: cursor, limit: 50) {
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
        let days = feed.heatmap ?? []
        let mergedBuckets: [[WakeHeatmapHour]] = days.map { day in
            (0..<12).map { slot in
                mergeTwoHours(
                    slot * 2 < day.hours.count ? day.hours[slot * 2] : nil,
                    slot * 2 + 1 < day.hours.count ? day.hours[slot * 2 + 1] : nil
                )
            }
        }
        let maxBucket = max(mergedBuckets.flatMap { $0 }.compactMap(\.count).max() ?? 0, 1)
        let totalLabel = total == 1
            ? L10n.text("desktop.wakeups_total_one")
            : L10n.text("desktop.wakeups_total", values: ["n": String(total)])

        let axisIndices: [Int] = days.count >= 4
            ? [0, days.count / 3, (days.count * 2) / 3, days.count - 1]
            : (days.isEmpty ? [] : [0, days.count - 1])

        VStack(alignment: .leading, spacing: 6) {
            Text(totalLabel)
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(Theme.fg)

            // X-axis: 30 day columns (oldest → Today), evenly spaced labels.
            HStack(spacing: 6) {
                Color.clear.frame(width: 20, height: 1)
                HStack {
                    ForEach(Array(axisIndices.enumerated()), id: \.offset) { idx, col in
                        if idx > 0 { Spacer() }
                        let day = days[col]
                        let isToday = isTodayDate(day.date)
                        let label = isToday ? L10n.text("desktop.wakeups_today_short") : shortMonthDay(day.date)
                        Text(label)
                            .font(.system(size: 10, weight: isToday ? .medium : .regular))
                            .foregroundStyle(isToday ? Theme.fg : Theme.fg3)
                            .lineLimit(1)
                    }
                }
            }

            // Y-axis: 12 two-hour rows (0–2, 2–4, …, 22–24) × 30 day columns.
            VStack(spacing: 2) {
                ForEach(0..<12, id: \.self) { slot in
                    let startHour = slot * 2
                    let hourLabel: String = {
                        switch slot {
                        case 0: return "0"
                        case 3: return "6"
                        case 6: return "12"
                        case 9: return "18"
                        case 11: return "22"
                        default: return ""
                        }
                    }()
                    HStack(spacing: 6) {
                        Text(hourLabel)
                            .font(.system(size: 9.5))
                            .monospacedDigit()
                            .foregroundStyle(Theme.fg3)
                            .frame(width: 20, alignment: .trailing)

                        HStack(spacing: 2) {
                            ForEach(Array(days.enumerated()), id: \.offset) { dayIdx, day in
                                let cell = mergedBuckets[dayIdx][slot]
                                let count = cell.count ?? 0
                                let selected = selectedCell?.dayIndex == dayIdx && selectedCell?.hour == startHour
                                let dateHeading = shortMonthDay(day.date)
                                RoundedRectangle(cornerRadius: 2, style: .continuous)
                                    .fill(heatColor(level: heatLevel(count: count, maxHour: maxBucket)))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                                            .strokeBorder(selected ? Theme.fg.opacity(0.6) : .clear, lineWidth: 1)
                                    )
                                    .frame(height: 9)
                                    .onTapGesture {
                                        toggleCell(dayIdx: dayIdx, hour: startHour, dateLabel: dateHeading, cell: cell)
                                    }
                                    .onLongPressGesture(minimumDuration: 0.25) {
                                        selectedCell = SelectedWakeCell(dayIndex: dayIdx, hour: startHour, dateLabel: dateHeading, cell: cell)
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
        let endHour = sel.hour + 2
        let range = String(format: "%@, %02d:00–%02d:00", sel.dateLabel, sel.hour, endHour)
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
            let months = groupByMonth(events)
            VStack(alignment: .leading, spacing: 14) {
                Text(L10n.text("desktop.wakeups_activity"))
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(Theme.fg)

                ForEach(Array(months.enumerated()), id: \.offset) { monthIdx, month in
                    let nodes = buildMonthNodes(monthIdx: monthIdx, events: month.events)
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 8) {
                            Text(month.label)
                                .font(.system(size: 12, weight: .medium))
                                .foregroundStyle(Theme.fg)
                            Rectangle()
                                .fill(Theme.line)
                                .frame(height: 1)
                        }
                        .padding(.bottom, 10)

                        ForEach(Array(nodes.enumerated()), id: \.element.id) { idx, node in
                            timelineRow(node: node, isLast: idx + 1 == nodes.count)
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
    private func timelineRow(node: TimelineNode, isLast: Bool) -> some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(spacing: 0) {
                ZStack {
                    Circle()
                        .fill(Theme.surface)
                        .frame(width: 24, height: 24)
                        .overlay(Circle().strokeBorder(Theme.line, lineWidth: 1))
                    Image(systemName: node.systemImage)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundStyle(Theme.fg2)
                }
                if !isLast {
                    Rectangle()
                        .fill(Theme.line)
                        .frame(width: 1)
                        .frame(maxHeight: .infinity)
                        .padding(.vertical, 2)
                }
            }
            .frame(width: 24)

            VStack(alignment: .leading, spacing: 6) {
                switch node {
                case .highlight(let ev):
                    highlightBody(ev)
                case .aggregate(let key, let kind, let items):
                    aggregateBody(key: key, kind: kind, items: items)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.bottom, isLast ? 4 : 16)
        }
    }

    @ViewBuilder
    private func highlightBody(_ ev: WakeRecord) -> some View {
        let primaryThread = ev.threads?.first
        let showCard = ev.highlight == true
            || !(ev.detail ?? "").isEmpty
            || !(primaryThread?.title ?? "").isEmpty

        HStack(alignment: .top, spacing: 8) {
            Text(ev.summary)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(Theme.fg)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(formatShortDate(ev.at))
                .font(.system(size: 11.5))
                .foregroundStyle(Theme.fg3)
        }
        .padding(.top, 2)

        if showCard {
            VStack(alignment: .leading, spacing: 4) {
                if let tr = primaryThread {
                    Button { openThread(tr.number) } label: {
                        Text((tr.title ?? "").isEmpty ? tr.ref : "\(tr.ref) · \(tr.title ?? "")")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(Theme.fg)
                            .multilineTextAlignment(.leading)
                    }
                    .buttonStyle(.plain)
                }
                if let detail = ev.detail, !detail.isEmpty {
                    Text(detail)
                        .font(.system(size: 12))
                        .foregroundStyle(Theme.fg2)
                }
                if let extra = ev.threads?.dropFirst(), !extra.isEmpty {
                    HStack(spacing: 8) {
                        ForEach(Array(extra), id: \.ref) { tr in
                            Button { openThread(tr.number) } label: {
                                Text(tr.ref)
                                    .font(.system(size: 11.5, weight: .medium))
                                    .foregroundStyle(Theme.fg2)
                                    .underline()
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.top, 2)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .strokeBorder(Theme.line, lineWidth: 1)
            )
        } else if let threads = ev.threads, !threads.isEmpty {
            HStack(spacing: 8) {
                ForEach(threads, id: \.ref) { tr in
                    Button { openThread(tr.number) } label: {
                        Text(tr.ref)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .underline()
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    @ViewBuilder
    private func aggregateBody(key: String, kind: RoutineGroupKind, items: [WakeRecord]) -> some View {
        let count = items.count
        let expanded = expandedGroups.contains(key)
        let headline: String = {
            if count == 1 { return items[0].summary }
            switch kind {
            case .accepted: return L10n.text("desktop.wakeups_agg_accepted", values: ["n": String(count)])
            case .filed: return L10n.text("desktop.wakeups_agg_filed", values: ["n": String(count)])
            case .updated: return L10n.text("desktop.wakeups_agg_updated", values: ["n": String(count)])
            }
        }()

        Button {
            if expanded { expandedGroups.remove(key) } else { expandedGroups.insert(key) }
        } label: {
            HStack(spacing: 6) {
                Text(headline)
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(Theme.fg)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let first = items.first {
                    Text(formatShortDate(first.at))
                        .font(.system(size: 11.5))
                        .foregroundStyle(Theme.fg3)
                }
                if count > 1 {
                    Image(systemName: expanded ? "chevron.up" : "chevron.down")
                        .font(.system(size: 10, weight: .medium))
                        .foregroundStyle(Theme.fg3)
                }
            }
            .padding(.top, 2)
        }
        .buttonStyle(.plain)

        if expanded && count > 1 {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(items) { ev in
                    HStack(alignment: .top, spacing: 6) {
                        Text(ev.summary)
                            .font(.system(size: 12))
                            .foregroundStyle(Theme.fg2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        if let tr = ev.threads?.first {
                            Button { openThread(tr.number) } label: {
                                Text(tr.ref)
                                    .font(.system(size: 11.5, weight: .medium))
                                    .foregroundStyle(Theme.fg2)
                                    .underline()
                            }
                            .buttonStyle(.plain)
                        }
                        Text(formatShortDate(ev.at))
                            .font(.system(size: 11))
                            .foregroundStyle(Theme.fg3)
                    }
                }
            }
            .padding(.top, 2)
        } else if count == 1, let threads = items[0].threads, !threads.isEmpty {
            HStack(spacing: 8) {
                ForEach(threads, id: \.ref) { tr in
                    Button { openThread(tr.number) } label: {
                        Text(tr.ref)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .underline()
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func classifyRecord(_ ev: WakeRecord) -> RoutineGroupKind? {
        if ev.highlight == true || !(ev.detail ?? "").isEmpty { return nil }
        switch ev.kind {
        case "accepted": return .accepted
        case "filed": return .filed
        case "update": return .updated
        default: return nil
        }
    }

    private func buildMonthNodes(monthIdx: Int, events: [WakeRecord]) -> [TimelineNode] {
        var accepted: [WakeRecord] = []
        var filed: [WakeRecord] = []
        var updated: [WakeRecord] = []
        var highlights: [WakeRecord] = []
        for ev in events {
            switch classifyRecord(ev) {
            case .accepted: accepted.append(ev)
            case .filed: filed.append(ev)
            case .updated: updated.append(ev)
            case nil: highlights.append(ev)
            }
        }
        var nodes: [TimelineNode] = []
        if !filed.isEmpty { nodes.append(.aggregate(key: "m\(monthIdx)-filed", kind: .filed, items: filed)) }
        for ev in highlights { nodes.append(.highlight(ev)) }
        if !accepted.isEmpty { nodes.append(.aggregate(key: "m\(monthIdx)-accepted", kind: .accepted, items: accepted)) }
        if !updated.isEmpty { nodes.append(.aggregate(key: "m\(monthIdx)-updated", kind: .updated, items: updated)) }
        return nodes
    }

    private var skeletonView: some View {
        VStack(alignment: .leading, spacing: 12) {
            RoundedRectangle(cornerRadius: 4).fill(Theme.surface2).frame(width: 170, height: 14)
            RoundedRectangle(cornerRadius: 6).fill(Theme.surface2).frame(height: 230)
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

    private func groupByMonth(_ events: [WakeRecord]) -> [(label: String, events: [WakeRecord])] {
        var groups: [(label: String, events: [WakeRecord])] = []
        let f = DateFormatter()
        f.dateFormat = "MMMM yyyy"
        for ev in events {
            let label = parseRFC3339(ev.at).map { f.string(from: $0) } ?? ""
            if let last = groups.last, last.label == label {
                groups[groups.count - 1].events.append(ev)
            } else {
                groups.append((label: label, events: [ev]))
            }
        }
        return groups
    }

    private func mergeTwoHours(_ a: WakeHeatmapHour?, _ b: WakeHeatmapHour?) -> WakeHeatmapHour {
        var total = 0
        var causes: [String: Int] = [:]
        for item in [a, b].compactMap({ $0 }) {
            total += item.count ?? 0
            for (k, v) in item.causes ?? [:] {
                causes[k, default: 0] += v
            }
        }
        return WakeHeatmapHour(count: total, causes: causes.isEmpty ? nil : causes)
    }

    private func formatShortDate(_ raw: String) -> String {
        guard let d = parseRFC3339(raw) else { return "" }
        let secs = Int(Date().timeIntervalSince(d))
        if secs < 60 {
            return L10n.text("desktop.ago_now")
        }
        if secs < 3600 {
            return L10n.text("desktop.ago_minutes", values: ["n": String(secs / 60)])
        }
        if secs < 48 * 3600 {
            return L10n.text("desktop.ago_hours", values: ["n": String(secs / 3600)])
        }
        if secs < 14 * 86400 {
            return L10n.text("desktop.ago_days", values: ["n": String(secs / 86400)])
        }
        let f = DateFormatter()
        f.dateFormat = "MMM d"
        return f.string(from: d)
    }
}
