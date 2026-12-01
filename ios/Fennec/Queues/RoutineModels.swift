import Foundation

struct RoutineFeed: Decodable {
    var ingestions: [RoutineStatus]?
    var faces: [String: RoutineFace]?
}

struct RoutineFace: Decodable {
    var what: String?
    var icon: String?
    var state: String?
    var script: String?
}

struct RoutineStatus: Decodable, Identifiable {
    var name: String
    var title: String?
    var health: String?
    var reason: String?
    var cadence: Double?
    var running: String?
    var next: String?
    var logs: [String]?
    var output: String?
    var runs: [RoutineRun]?
    var id: String { name }

    var displayTitle: String {
        let keys = ["board-patrol": "board_patrol", "watcher-review": "watcher_review", "demand-review": "demand_review", "agenda": "agenda", "agenda-align": "agenda_align"]
        if let key = keys[name] { return L10n.text("desktop.ingestion_title_\(key)") }
        return title?.isEmpty == false ? title! : name
    }

    func purpose(_ face: RoutineFace?) -> String {
        if let what = face?.what, !what.isEmpty { return what }
        let keys = ["board-patrol": "board_patrol", "watcher-review": "watcher_review", "demand-review": "demand_review", "agenda": "agenda", "agenda-align": "agenda_align"]
        if let key = keys[name] { return L10n.text("desktop.ingestion_about_\(key)", values: ["every": RoutineTime.span((cadence ?? 0) / 1_000_000_000)]) }
        return displayTitle
    }

    func schedule(_ face: RoutineFace?) -> String {
        if face?.state == "retired" { return L10n.text("desktop.ingestion_stopped") }
        let seconds = (cadence ?? 0) / 1_000_000_000
        var text = seconds > 0
            ? L10n.text("desktop.routine_every", values: ["every": RoutineTime.span(seconds)])
            : L10n.text(RoutineTime.date(running) == nil ? "desktop.routine_condition" : "desktop.routine_continuous")
        if let next = RoutineTime.date(next), next.timeIntervalSinceNow >= 60 {
            text += "\n" + L10n.text("desktop.routine_next", values: ["when": RoutineTime.span(next.timeIntervalSinceNow)])
        }
        return text
    }
}

struct RoutineDetail: Decodable {
    var status: RoutineStatus
    var events: [RoutineEvent]?
    var more: Bool?

    var results: [RoutineResult] {
        let events = (events ?? []).map { event in
            RoutineResult(id: "event-\(event.id)", at: event.at, text: event.text ?? event.detail ?? "", detail: event.detail == event.text ? nil : event.detail)
        }
        let runs = (status.runs ?? []).enumerated().map { index, run in
            RoutineResult(id: "run-\(run.at ?? String(index))", at: run.at, text: L10n.text(run.ok == true ? "desktop.routine_checked" : "desktop.routine_check_failed"), detail: nil)
        }
        return (events + runs).sorted { (RoutineTime.date($0.at) ?? .distantPast) > (RoutineTime.date($1.at) ?? .distantPast) }
    }
}

struct RoutineResult: Identifiable {
    var id: String
    var at: String?
    var text: String
    var detail: String?
}

struct RoutineEvent: Decodable, Identifiable {
    var id: Int
    var at: String?
    var text: String?
    var detail: String?
    var kind: String?
    var ref: String?
}

struct RoutineRun: Decodable {
    var at: String?
    var ok: Bool?
    var error: String?
}

struct RoutineChannel: Decodable {
    var messages: [RoutineMessage]?
    var working: Bool?
}

struct RoutineMessage: Decodable, Identifiable {
    var id: Int
    var body: String?
    var author: String?
    var agent: Bool?
    var system: Bool?
    var at: String?
    var proposal: RoutineProposal?
}

struct RoutineProposal: Decodable {
    var action: String?
    var state: String?
    var watcher: RoutineReference?
    var isRoutine: Bool { ["create", "update", "retire", "logic"].contains(action ?? "") }
}

struct RoutineReference: Decodable {
    var name: String?
    var title: String?
    var displayTitle: String { title?.isEmpty == false ? title! : (name ?? "") }
}

enum RoutineTime {
    static func date(_ value: String?) -> Date? {
        guard let value, !value.hasPrefix("0001-") else { return nil }
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.date(from: value) ?? ISO8601DateFormatter().date(from: value)
    }

    static func relative(_ value: String?) -> String {
        guard let date = date(value) else { return "" }
        let formatter = RelativeDateTimeFormatter()
        formatter.locale = Locale(identifier: L10n.language)
        formatter.unitsStyle = .short
        return formatter.localizedString(for: date, relativeTo: Date())
    }

    static func span(_ seconds: Double) -> String {
        let formatter = DateComponentsFormatter()
        var calendar = Calendar.current
        calendar.locale = Locale(identifier: L10n.language)
        formatter.calendar = calendar
        formatter.allowedUnits = seconds >= 86400 ? [.day, .hour] : seconds >= 3600 ? [.hour, .minute] : [.minute, .second]
        formatter.maximumUnitCount = 1
        formatter.unitsStyle = .short
        return formatter.string(from: max(0, seconds)) ?? ""
    }
}
