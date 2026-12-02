import Foundation

struct IntegrationFeed: Decodable {
    var integrations: [IntegrationItem]
}

struct IntegrationRoutineRef: Decodable, Hashable {
    var project: String
    var name: String
}

struct IntegrationRoutineSummary: Decodable, Identifiable, Hashable {
    var project: String
    var name: String
    var title: String?
    var summary: String?
    var icon: String?
    var state: String?
    var health: String?

    var id: String { "\(project)/\(name)" }
    var displayTitle: String {
        guard let title, !title.isEmpty else { return name }
        return title
    }

    func routineStatus() -> RoutineStatus {
        RoutineStatus(name: name, builtin: false, title: displayTitle, health: health, reason: summary, cadence: nil, running: nil, next: nil, logs: nil, output: nil, runs: nil)
    }
}

struct IntegrationItem: Decodable, Identifiable, Hashable {
    var id: String
    var title: String
    var description: String?
    var icon: String?
    var status: String
    var status_text: String?
    var routines: [IntegrationRoutineRef]?
    var routine_views: [IntegrationRoutineSummary]?
    var updated_at: Int64?

    var statusKey: String {
        switch status {
        case "connected": return "desktop.integration_status_connected"
        case "reauth": return "desktop.integration_status_reauth"
        case "error": return "desktop.integration_status_error"
        default: return "desktop.integration_status_disconnected"
        }
    }

    var statusText: String {
        L10n.text(statusKey)
    }
}

enum IntegrationDemo {
    static let feed = IntegrationFeed(integrations: [])
}
