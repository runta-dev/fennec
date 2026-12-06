import Foundation
import os
import SwiftUI

/// The project board as the cloud computer reports it (internal/board, read
/// through `fennec-terminal board-call`). Field names follow its JSON.
struct BoardWorker: Codable, Hashable {
    var agent: String
    var model: String = ""
    var on: Bool = true

    init(agent: String, model: String = "", on: Bool = true) {
        self.agent = agent; self.model = model; self.on = on
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agent = try c.decode(String.self, forKey: .agent)
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        on = try c.decodeIfPresent(Bool.self, forKey: .on) ?? false
    }
    var kind: AgentKind? { AgentKind(launcherID: agent) }
}

struct BoardProject: Codable, Hashable, Identifiable {
    var id: String
    var org: String?
    var key: String
    var name: String
    var description: String?
    var repository: String?
    var color: String?
    var workers: [BoardWorker]
    /// FEN-491: "single" sends every thread to `agent`; nil or "multiple"
    /// picks by what is left of each plan.
    var dispatch: String?
    var agent: String?
    /// #896: the agents "multiple" picks among; nil (projects from before)
    /// picks among the turned-on workers.
    var agents: [String]?
    var open: Int?
    var needs_you: Int?
    var sync_status: String?
    var synced_at: String?
    var archived: Bool?

    var isArchived: Bool { archived ?? false }

    enum CodingKeys: String, CodingKey {
        case id, org, key, name, description, repository, color, workers, dispatch, agent, agents, open, needs_you, sync_status, synced_at, archived
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        org = try c.decodeIfPresent(String.self, forKey: .org)
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        description = try c.decodeIfPresent(String.self, forKey: .description)
        repository = try c.decodeIfPresent(String.self, forKey: .repository)
        color = try c.decodeIfPresent(String.self, forKey: .color)
        workers = try c.decodeIfPresent([BoardWorker].self, forKey: .workers) ?? []
        dispatch = try c.decodeIfPresent(String.self, forKey: .dispatch)
        agent = try c.decodeIfPresent(String.self, forKey: .agent)
        agents = try c.decodeIfPresent([String].self, forKey: .agents)
        open = try c.decodeIfPresent(Int.self, forKey: .open)
        needs_you = try c.decodeIfPresent(Int.self, forKey: .needs_you)
        sync_status = try c.decodeIfPresent(String.self, forKey: .sync_status)
        synced_at = try c.decodeIfPresent(String.self, forKey: .synced_at)
        archived = try c.decodeIfPresent(Bool.self, forKey: .archived)
    }
    init(id: String, key: String, name: String, workers: [BoardWorker]) {
        self.id = id; self.key = key; self.name = name; self.workers = workers
    }

    /// The agent that takes new requests: the first enabled worker.
    var firstAgent: AgentKind? { workers.first(where: \.on)?.kind }

    /// The project's turned-on agents, in order, once each.
    var agentsOn: [AgentKind] {
        var out: [AgentKind] = []
        for kind in workers.filter(\.on).compactMap(\.kind) where !out.contains(kind) { out.append(kind) }
        return out
    }

    /// What "multiple" picks among: the chosen agents, else the turned-on ones.
    var pool: [AgentKind] {
        let chosen = (agents ?? []).compactMap { AgentKind(launcherID: $0) }
        return chosen.isEmpty ? agentsOn : chosen
    }

    /// The one agent every thread goes to (FEN-491), nil when it picks by usage.
    var singleAgent: AgentKind? {
        guard dispatch == "single" else { return nil }
        return agent.flatMap { AgentKind(launcherID: $0) } ?? firstAgent
    }
}

struct BoardAttachment: Codable, Hashable, Identifiable {
    var preview: BoardPreviewReference?
    var id: String
    var name: String?
    var media_type: String?
    var size: Int64
    var width: Int?
    var height: Int?
    var thumbnail: String?

    var isImage: Bool { (media_type ?? "").hasPrefix("image/") && (width ?? 0) > 0 }
    var isAudio: Bool {
        (media_type ?? "").hasPrefix("audio/") || ["wav", "mp3", "m4a", "aac", "ogg", "oga", "flac", "aif", "aiff"].contains(URL(fileURLWithPath: name ?? "").pathExtension.lowercased())
    }

    var displayName: String {
        let trimmed = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        switch media_type {
        case "image/png": return "image.png"
        case "image/jpeg": return "image.jpg"
        case "image/webp": return "image.webp"
        default: return isImage ? "image.png" : L10n.text("ios.attachments")
        }
    }

    private static let thumbnailCache: NSCache<NSString, UIImage> = {
        let cache = NSCache<NSString, UIImage>()
        cache.countLimit = 128
        return cache
    }()

    var thumbnailImage: UIImage? {
        guard let thumbnail else { return nil }
        let key = "\(id):\(thumbnail.count)" as NSString
        if let cached = Self.thumbnailCache.object(forKey: key) { return cached }
        guard let comma = thumbnail.firstIndex(of: ","),
              let data = Data(base64Encoded: String(thumbnail[thumbnail.index(after: comma)...])),
              let image = UIImage(data: data) else { return nil }
        Self.thumbnailCache.setObject(image, forKey: key)
        return image
    }
}

struct BoardPreviewReference: Codable, Hashable {
    var session: String
    var ref: String
    var title: String?
}

struct BoardMessage: Codable, Hashable, Identifiable {
    var id: Int
    var author: String?
    var agent: String?
    var body: String
    var displayBody: String { FormResponseText.readable(body) }
    var at: String?
    var attachments: [BoardAttachment]?
    var follow_up: Bool?
    /// Set on Feedback (FEN-222): someone outside the project wrote it.
    var external: BoardExternal?
    /// An agent's reply on a traced request (FEN-1028): reported as
    /// client_reply_received / client_reply_displayed like channel replies.
    var trace: Telemetry.Trace?

    var date: Date? { at.flatMap(boardDate) }
    var fromAgent: Bool { !(agent ?? "").isEmpty }
    /// Feedback from outside the project, not one of its people or agents.
    var fromOutside: Bool { !fromAgent && external != nil }
}

/// An agent closing its request with a reason (board.Closure, FEN-220).
struct BoardClosure: Codable, Hashable {
    var by: String
    var reason: String
    var at: String?

    var date: Date? { at.flatMap(boardDate) }
}

/// The author of Feedback. The board's `reply_ref` is for channel adapters,
/// so the app doesn't decode it.
struct BoardExternal: Codable, Hashable {
    var name: String
    /// discord, widget, slack or x.
    var channel: String
    var context: Context?

    struct Context: Codable, Hashable {
        var version: String?
        var device: String?
        var os: String?
    }

    var channelLabel: String {
        ["discord": "Discord", "widget": "Widget", "slack": "Slack", "x": "X"][channel] ?? channel
    }

    /// "iPhone 11 · iOS 18.2 · 1.4.1", or empty.
    var details: String {
        [context?.device, context?.os, context?.version].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

struct BoardRun: Codable, Hashable {
    var id: String?
    var session: String?
    var location: String?
    var state: String?
    var agent: String?
    /// FEN-743: what the run's agent started on, when the computer knew.
    var model: String?
}

struct BoardMention: Codable, Hashable {
    var message: Int?
    var author: String?
}

struct BoardRelated: Codable, Hashable, Identifiable {
    var number: Int
    var title: String
    var status: String
    var kind: String
    var incoming: Bool?
    var id: String { "\(kind)-\(incoming == true)-\(number)" }

    /// The desktop's labels (thread_links.rs link_label).
    var label: String {
        switch (kind, incoming == true) {
        case ("duplicate", false): L10n.text("desktop.link_duplicate_of")
        case ("duplicate", true): L10n.text("desktop.link_merged_here")
        case ("mention", false): L10n.text("desktop.link_mentions")
        case ("mention", true): L10n.text("desktop.link_mentioned_in")
        default: L10n.text("desktop.link_related")
        }
    }
}

/// FEN-938: the catalog key for a request's structured `failure_code`, matching
/// Desktop's `board::failure_key`. The board keeps English `failure` text for
/// agents and older clients; the person sees fixed, translated copy keyed by
/// `failure_code`, never the raw error text.
enum BoardFailure {
    static func key(code: String?, failure: String? = nil) -> String {
        switch code ?? "" {
        case "stalled": "desktop.stalled"
        case "stopped": "desktop.failure_stopped"
        case "session_ended": "desktop.failure_session_ended"
        case "could_not_start": "desktop.failure_could_not_start"
        case "unconfirmed": "desktop.failure_unconfirmed"
        case "not_submitted": "desktop.failure_not_submitted"
        case "no_agent": "desktop.failure_no_agent"
        case "images_missing": "desktop.failure_images_missing"
        case "messages_missing": "desktop.failure_messages_missing"
        case "agent_sign_in": "desktop.failure_agent_sign_in"
        default: "desktop.failure_other"
        }
    }

    static func text(code: String?, failure: String? = nil) -> String {
        L10n.text(key(code: code, failure: failure))
    }
}

struct BoardRequestPage: Codable, Hashable {
    var items: [BoardRequest]
    var done_total: Int
    var done_next: Int?
    var has_more_done: Bool?
}

struct BoardRequest: Codable, Hashable, Identifiable {
    var number: Int
    var title: String
    var status: String
    var author: String?
    var created: String?
    var updated: String?
    var running_since: String?
    var failure: String?
    var failure_code: String?
    var agent: String?
    /// The model the thread asked for with its agent (FEN-743); empty is
    /// the agent's own default.
    var model: String?
    var session: String?
    var run_location: String?
    var replies: Int?
    var latest: BoardMessage?
    var messages: [BoardMessage]?
    var runs: [BoardRun]?
    var related: [BoardRelated]?
    /// Set when the agent closed the request itself with a reason (FEN-220).
    var closed: BoardClosure?
    /// FEN-545: for a request that needs you, the one line it is waiting
    /// on (lists only).
    var waiting: String?

    var id: Int { number }
    var status_: RequestStatus { RequestStatus(board: status) }
    var updatedDate: Date { updated.flatMap(boardDate) ?? created.flatMap(boardDate) ?? .distantPast }
    var runningSinceDate: Date { running_since.flatMap(boardDate) ?? created.flatMap(boardDate) ?? .distantPast }
    func runningTime(at now: Date) -> String {
        let minutes = max(0, Int(floor(now.timeIntervalSince1970 / 60) - floor(runningSinceDate.timeIntervalSince1970 / 60)))
        let key: String
        let count: Int
        switch minutes {
        case 0: return L10n.text("desktop.now")
        case 1..<60: key = "desktop.minutes"; count = minutes
        case 60..<1440: key = "desktop.hours"; count = minutes / 60
        default: key = "desktop.days"; count = minutes / 1440
        }
        return L10n.text(key).replacingOccurrences(of: "{n}", with: String(count))
    }
    /// FEN-693: when the thread was filed. A running thread's `updated` moves
    /// with each bit of output, so Running is ordered by this and keeps still.
    var createdDate: Date { created.flatMap(boardDate) ?? updated.flatMap(boardDate) ?? .distantPast }
    var agentKind: AgentKind? { agent.flatMap(AgentKind.init(launcherID:)) }
    /// FEN-743, as Desktop's `Request::running_model`: the model the thread
    /// really runs, its latest run's, else the one it asked for; nil when
    /// neither is known or no agent has it.
    var runningModel: String? {
        guard let agent, !agent.isEmpty else { return nil }
        if let model = runs?.last?.model, !model.isEmpty { return model }
        return model.flatMap { $0.isEmpty ? nil : $0 }
    }
    /// The newest run's sessions first: the one to show live output from.
    var runSessions: [String] {
        var ids = (runs ?? []).reversed().compactMap(\.session).filter { !$0.isEmpty }
        if let session, !session.isEmpty, !ids.contains(session) { ids.insert(session, at: 0) }
        return ids
    }
    /// A new request still on its way has a negative stand-in number (FEN-58).
    func reference(_ key: String) -> String { number < 0 ? "\(key)-…" : "\(key)-\(number)" }
}

enum RequestStatus: String, CaseIterable {
    case working, unknown, you, review, failed, resolved

    /// The board's status word. There is no Queued status any more (FEN-332):
    /// a request is working from the moment it is created, so a legacy
    /// "queued" from an older board reads as working. Anything else unknown
    /// reads as unknown.
    init(board raw: String) {
        self = raw == "queued" ? .working : RequestStatus(rawValue: raw) ?? .unknown
    }

    var label: String {
        switch self {
        case .working: L10n.text("desktop.working")
        case .unknown: L10n.text("desktop.unknown")
        case .you: L10n.text("desktop.needs_you")
        case .review: L10n.text("desktop.review")
        case .failed: L10n.text("desktop.failed")
        case .resolved: L10n.text("desktop.resolved")
        }
    }
    var color: Color {
        switch self {
        case .resolved: Theme.fg3
        case .working, .unknown: Theme.working
        case .you, .review: Theme.accent
        case .failed: Theme.danger
        }
    }
    var needsYou: Bool { self == .you || self == .review || self == .failed }
    var running: Bool { self == .working || self == .unknown }
    var canMarkDone: Bool { needsYou }
}

/// What agents learned working on a project (an OKF concept).
struct KnowledgeConcept: Codable, Hashable, Identifiable {
    var id: String
    var type: String?
    var title: String
    var description: String?
    var tags: [String]?
    var sources: [String]?
    var status: String?
    var generated_by: String?
    var generated_at: String?
    var body: String?
    /// TASTE or GOAL, which every project has (FEN-449); listed first.
    var fixed: Bool?
    /// FEN-454: the person's TASTE shared by all projects, listed first.
    var global: Bool?
    var sections: [AgendaSection]?
    var line_times: [String: String]? = nil
}

struct AgendaSection: Codable, Hashable {
    var title: String
    var role: String
    var body: String

    var canonicalRole: String {
        let normalized = role.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch normalized {
        case "goal": return "goal"
        case "working", "now": return "working"
        case "next", "later": return "next"
        case "done": return "done"
        default: return ""
        }
    }

    var displayOrder: Int {
        switch canonicalRole {
        case "goal": 0
        case "working": 1
        case "next": 2
        case "done": 3
        default: 4
        }
    }

    var displayTitle: String {
        switch canonicalRole {
        case "goal": L10n.text("desktop.agenda_section_goal")
        case "working": L10n.text("desktop.agenda_section_working")
        case "next": L10n.text("desktop.agenda_section_next")
        default: title
        }
    }

    static func ordered(_ sections: [AgendaSection]) -> [AgendaSection] {
        sections.enumerated()
            .filter { $0.element.canonicalRole != "done" }
            .sorted { left, right in
                let leftRank = left.element.displayOrder, rightRank = right.element.displayOrder
                return leftRank != rightRank ? leftRank < rightRank : left.offset < right.offset
            }
            .map(\.element)
    }
}

private final class BoardDateParser: @unchecked Sendable {
    static let shared = BoardDateParser()

    private struct State {
        let plain: ISO8601DateFormatter
        let fractional: ISO8601DateFormatter
        var cache: [String: Date] = [:]

        init() {
            plain = ISO8601DateFormatter()
            fractional = ISO8601DateFormatter()
            fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        }
    }

    private let lock = OSAllocatedUnfairLock(initialState: State())

    func parse(_ text: String) -> Date? {
        guard !text.isEmpty else { return nil }
        return lock.withLock { state in
            if let cached = state.cache[text] { return cached }
            let parsed: Date?
            if let date = fastBoardDate(text) {
                parsed = date
            } else if let date = state.plain.date(from: text) {
                parsed = date
            } else if let dot = text.firstIndex(of: "."),
                      let end = text[dot...].firstIndex(where: { $0 == "Z" || $0 == "+" || $0 == "-" }) {
                let digits = text[text.index(after: dot)..<end].prefix(3)
                let trimmed = text[..<dot] + "." + digits.padding(toLength: 3, withPad: "0", startingAt: 0) + text[end...]
                parsed = state.fractional.date(from: String(trimmed))
            } else {
                parsed = nil
            }
            if let parsed {
                if state.cache.count >= 2048 { state.cache.removeAll(keepingCapacity: true) }
                state.cache[text] = parsed
            }
            return parsed
        }
    }
}

/// The board's own timestamps, `2026-12-07T01:59:00Z` or with a fraction and
/// a `+08:00` offset, read without ICU (FEN-1097). ICU's ISO 8601 parse took
/// about 0.1 ms per string on the main thread, around 90 ms of a cold start
/// that sorts a few hundred requests. The result is the same Date the ICU path
/// gives (fraction cut to milliseconds, as there); anything else returns nil
/// and goes to that path: other shapes, leap seconds, years before 1970.
private func fastBoardDate(_ text: String) -> Date? {
    var text = text
    return text.withUTF8 { b -> Date? in
        let n = b.count
        guard n >= 20, b[4] == 0x2D, b[7] == 0x2D, b[10] == 0x54, b[13] == 0x3A, b[16] == 0x3A else { return nil }
        func number(_ at: Int, _ length: Int) -> Int? {
            var value = 0
            for i in at..<(at + length) {
                let digit = Int(b[i]) - 0x30
                guard digit >= 0, digit <= 9 else { return nil }
                value = value * 10 + digit
            }
            return value
        }
        guard let year = number(0, 4), let month = number(5, 2), let day = number(8, 2),
              let hour = number(11, 2), let minute = number(14, 2), let second = number(17, 2),
              (1970...9999).contains(year), (1...12).contains(month), hour < 24, minute < 60, second < 60 else { return nil }
        let leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)
        let monthDays = [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1]
        guard day >= 1, day <= monthDays else { return nil }
        var i = 19
        var millis = 0
        if b[i] == 0x2E {
            i += 1
            let start = i
            while i < n, b[i] >= 0x30, b[i] <= 0x39 {
                if i - start < 3 { millis = millis * 10 + Int(b[i] - 0x30) }
                i += 1
            }
            guard i > start else { return nil }
            for _ in min(i - start, 3)..<3 { millis *= 10 }
        }
        guard i < n else { return nil }
        var offset = 0
        if b[i] == 0x5A {
            guard i + 1 == n else { return nil }
        } else if b[i] == 0x2B || b[i] == 0x2D {
            guard i + 6 == n, b[i + 3] == 0x3A, let hours = number(i + 1, 2), let minutes = number(i + 4, 2),
                  hours < 24, minutes < 60 else { return nil }
            offset = (hours * 60 + minutes) * 60 * (b[i] == 0x2D ? -1 : 1)
        } else {
            return nil
        }
        // Days since 1970-01-01 in the proleptic Gregorian calendar (H. Hinnant's days_from_civil).
        let y = month <= 2 ? year - 1 : year
        let era = y / 400
        let yearOfEra = y - era * 400
        let dayOfYear = (153 * (month > 2 ? month - 3 : month + 9) + 2) / 5 + day - 1
        let dayOfEra = yearOfEra * 365 + yearOfEra / 4 - yearOfEra / 100 + dayOfYear
        let days = era * 146_097 + dayOfEra - 719_468
        let ms = ((days * 86_400 + hour * 3_600 + minute * 60 + second - offset) * 1_000) + millis
        // As CFDateFormatter converts ICU's milliseconds.
        return Date(timeIntervalSinceReferenceDate: Double(ms) / 1_000.0 - 978_307_200.0)
    }
}

/// RFC 3339 with or without fractional seconds (the board writes nanoseconds).
func boardDate(_ text: String) -> Date? {
    BoardDateParser.shared.parse(text)
}
