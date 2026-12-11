import Foundation

enum AgentKind: String, CaseIterable, Identifiable, Codable {
    /// Agent ids used by internal/launcher (launcher.Supported).
    init?(launcherID: String) {
        switch launcherID {
        case "claude": self = .claudeCode
        case "codex": self = .codex
        case "grok": self = .grokBuild
        case "kimi": self = .kimiCode
        case "zcode": self = .zcode
        case "pi": self = .pi
        case "cursor": self = .cursor
        case "opencode": self = .openCode
        case "agy": self = .antigravity
        default: return nil
        }
    }

    // Display order: Codex first (the default), then Claude Code, Antigravity CLI,
    // Pi, Grok Build and Cursor CLI.
    case codex, claudeCode, antigravity, pi, grokBuild, cursor, kimiCode, openCode, zcode

    /// The id internal/launcher uses.
    var launcherID: String {
        switch self {
        case .claudeCode: "claude"
        case .codex: "codex"
        case .grokBuild: "grok"
        case .kimiCode: "kimi"
        case .zcode: "zcode"
        case .pi: "pi"
        case .cursor: "cursor"
        case .openCode: "opencode"
        case .antigravity: "agy"
        }
    }

    var id: String { rawValue }

    var displayName: String {
        switch self {
        case .claudeCode: "Claude Code"
        case .codex: "Codex"
        case .grokBuild: "Grok Build"
        case .kimiCode: "Kimi Code"
        case .zcode: "ZCode"
        case .pi: "Pi"
        case .cursor: "Cursor CLI"
        case .openCode: "OpenCode"
        case .antigravity: "Antigravity CLI"
        }
    }

    /// Asset catalog image name. Monochrome marks are template images.
    var iconName: String {
        switch self {
        case .claudeCode: "agent-claudecode"
        case .codex: "agent-codex"
        case .grokBuild: "agent-xai"
        case .kimiCode: "agent-kimi"
        case .zcode: "agent-zcode"
        case .pi: "agent-pi"
        case .cursor: "agent-cursor"
        case .openCode: "agent-opencode"
        case .antigravity: "agent-antigravity"
        }
    }
}

/// Who wrote a note, closed a request or sent a reply, as the person reads it
/// (FEN-608): the agent that works for them is "Fennec" in every language,
/// however the board recorded it ("owner agent", "owner", "fennec"); a worker
/// agent is its product name, without the request it ran for ("claude (DEE-2)").
enum ActorName {
    static func display(_ raw: String) -> String {
        let value = raw.trimmingCharacters(in: .whitespaces)
        if ["owner agent", "owner", "fennec"].contains(value.lowercased()) { return "Fennec" }
        if value.hasPrefix("human:") { return String(value.dropFirst("human:".count)) }
        let agent = value.components(separatedBy: " (").first ?? value
        let id = agent.components(separatedBy: "/").first ?? agent
        return AgentKind(launcherID: id)?.displayName ?? value
    }
}

/// Same state words as the Mac panel and Herdr.
enum SessionState: String, Codable, CaseIterable {
    case needsInput, working, idle

    var label: String {
        switch self {
        case .needsInput: L10n.text("ui.needs_input")
        case .working: L10n.text("ui.working")
        case .idle: L10n.text("ui.idle")
        }
    }
}

enum Location: String, Codable {
    case cloud, mac
}

struct ChatMessage: Identifiable, Hashable {
    enum Kind: Hashable {
        case user(String)
        case agent(String)
        /// Collapsed tool calls or thinking, e.g. "Ran 3 commands".
        case step(String)
        case changes([FileChange])
        /// Consecutive tool calls from the session log, shown as one step.
        case tools([ToolUse])
        /// The agent summarized its context; shown as a hairline divider.
        case compacted
        case macOnline
        /// The agent recorded that it stopped: how long it says it worked,
        /// and whether the person stopped it. Not shown; it draws turns.
        case end(duration: TimeInterval?, stopped: Bool)
    }
    let id = UUID()
    var kind: Kind
    /// When it was written, from the session log (nil for example data).
    var time: Date? = nil
    /// Images pasted into a user message.
    var images: [Data] = []
    /// Pasted images still on the cloud computer (chatlog ImageRef): the
    /// chat loads without them and fetches each one when it shows it.
    var imageRefs: [String] = []
    /// A message the agent recorded as sent while it worked (Claude Code).
    var steer = false
}

extension ChatMessage {
    var isReply: Bool { if case .agent = kind { return true } else { return false } }
    var isUser: Bool { if case .user = kind { return true } else { return false } }
    var isCompaction: Bool { if case .compacted = kind { return true } else { return false } }
    var isTimelineNotice: Bool {
        if case .macOnline = kind { return true }
        return isCompaction
    }
    var isEnd: Bool { if case .end = kind { return true } else { return false } }
}

/// One user message and everything the agent did for it.
struct ChatTurn: Identifiable {
    var id: UUID
    var prompt: ChatMessage?
    var work: [ChatMessage]
    /// The agent's closing reply, shown when the turn is folded.
    var summary: ChatMessage?
    var finished: Bool
    /// From the agent's own records that it stopped (transcript "end").
    var ended = false
    var stopped = false
    var reportedDuration: TimeInterval = 0
    /// The reply the agent stopped on each time it stopped in this turn;
    /// replies like these never fold away.
    var closingReplies: Set<UUID> = []

    var duration: TimeInterval? {
        if reportedDuration > 0 { return reportedDuration }
        // A turn may begin before the part of the log that was read, or right
        // after a compaction, with no prompt: time it from its first step.
        let start = prompt?.time ?? work.compactMap(\.time).first
        let end = (summary ?? work.last(where: { $0.time != nil }))?.time
        guard let start, let end, end > start else { return nil }
        return end.timeIntervalSince(start)
    }

    /// Draws turns the way the agent recorded them, as ctx does.
    /// - Claude Code (byPrompt) records a message sent while it works apart
    ///   from one that starts a turn, so every other message starts a turn,
    ///   whether or not it recorded the previous stop (it often doesn't).
    /// - Codex, Pi and Kimi record every stop: a message starts a turn once
    ///   the agent stopped, and before that steers the running turn.
    /// - Logs with neither fall back to: a turn has stopped once it ends on a reply.
    /// Every turn but the last is finished; the last when the agent stopped
    /// or is no longer working.
    static func turns(_ messages: [ChatMessage], working: Bool, byPrompt: Bool = false) -> [ChatTurn] {
        let recordsStops = messages.contains(where: \.isEnd)
        var turns: [ChatTurn] = []
        var afterCompaction = false
        func start(_ message: ChatMessage, prompt: Bool) {
            turns.append(ChatTurn(id: message.id, prompt: prompt ? message : nil, work: prompt ? [] : [message], summary: nil, finished: true))
        }
        for message in messages {
            switch message.kind {
            case .end(let duration, let stopped):
                guard let index = turns.indices.last, turns[index].prompt?.isTimelineNotice != true else { continue }
                turns[index].ended = true
                turns[index].stopped = stopped
                turns[index].reportedDuration += duration ?? 0
                if let reply = turns[index].work.last, reply.isReply { turns[index].closingReplies.insert(reply.id) }
            case .compacted, .macOnline:
                // Its own row between turns; what the agent does next forms the next turn.
                start(message, prompt: true)
                turns[turns.count - 1].ended = true
                afterCompaction = true
            case .user:
                afterCompaction = false
                guard let last = turns.last, last.prompt?.isTimelineNotice != true else { start(message, prompt: true); continue }
                let running = message.steer || (!byPrompt && (recordsStops ? !last.ended : !(last.work.last?.isReply ?? true)))
                if running {
                    turns[turns.count - 1].work.append(message)
                } else {
                    start(message, prompt: true)
                }
            default:
                if turns.isEmpty || afterCompaction {
                    start(message, prompt: false)
                    afterCompaction = false
                } else {
                    // Work after a stop with no new message (a background task
                    // woke the agent) continues the turn until it stops again.
                    turns[turns.count - 1].work.append(message)
                    turns[turns.count - 1].ended = false
                }
            }
        }
        for index in turns.indices {
            let last = index == turns.count - 1
            turns[index].finished = !last || turns[index].ended || !working
            if turns[index].finished, let reply = turns[index].work.last, reply.isReply {
                turns[index].summary = turns[index].work.removeLast()
            }
        }
        return turns
    }
}

/// One step from internal/transcript: a verb (ran, read, edited, created,
/// searched, viewed, fetched, waited, typed, delegated, called) and its target.
struct ToolUse: Hashable {
    var name: String
    var summary: String

    var verb: String { name.prefix(1).uppercased() + name.dropFirst() }

    /// SF Symbol for the verb, in the expanded step list.
    var symbol: String {
        switch name {
        case "ran": "terminal"
        case "read": "doc.text"
        case "viewed": "photo"
        case "created": "doc.badge.plus"
        case "edited": "pencil"
        case "searched": "magnifyingglass"
        case "fetched": "globe"
        case "waited": "hourglass"
        case "typed": "keyboard"
        case "delegated": "person.2"
        default: "wrench.and.screwdriver"
        }
    }

    /// Codex-style header for a run of steps: "Explored 3 files, 1 search, ran 2 commands".
    static func headline(_ uses: [ToolUse]) -> String {
        func count(_ verbs: Set<String>) -> Int { uses.filter { verbs.contains($0.name) }.count }
        func plural(_ n: Int, _ one: String, _ many: String) -> String { n == 1 ? "1 \(one)" : "\(n) \(many)" }
        var parts: [String] = []
        let files = count(["read", "viewed"]), searches = count(["searched", "fetched"])
        var explored: [String] = []
        if files > 0 { explored.append(plural(files, "file", "files")) }
        if searches > 0 { explored.append(plural(searches, "search", "searches")) }
        if !explored.isEmpty { parts.append("explored " + explored.joined(separator: ", ")) }
        let ran = count(["ran"])
        if ran > 0 { parts.append(uses.count == 1 ? "ran " + uses[0].summary : "ran " + plural(ran, "command", "commands")) }
        let edited = count(["edited", "created"])
        if edited > 0 { parts.append("edited " + plural(edited, "file", "files")) }
        let other = uses.count - files - searches - ran - edited
        if other > 0 { parts.append("used " + plural(other, "tool", "tools")) }
        let text = parts.joined(separator: ", ")
        return text.prefix(1).uppercased() + text.dropFirst()
    }
}

struct FileChange: Hashable {
    var path: String
    var added: Int
    var removed: Int
}

struct ApprovalRequest: Hashable {
    var command: String
    var directory: String
    var location: Location
}

struct AgentQuestion: Hashable {
    struct Option: Hashable, Identifiable {
        var id: Int
        var title: String
        var detail: String
    }
    var prompt: String
    var options: [Option]
}

struct Session: Identifiable, Hashable {
    let id: String
    var title: String
    var agent: AgentKind
    var model: String
    var workspace: String
    var location: Location
    var state: SessionState
    var updatedAt: Date
    /// When the session was started; new sessions list first within their group.
    var createdAt: Date? = nil
    var pinned = false
    var messages: [ChatMessage]
    var approval: ApprovalRequest?
    var question: AgentQuestion?
    /// Herdr terminal address for live sessions from the cloud computer.
    var address: String?
    /// Herdr's line about what the agent is doing now, and when it changed.
    var activity: String?
    var statusSince: Date?
    /// When the current turn began: the last message the user sent.
    var turnStarted: Date?
    /// Read position in the agent's session log; -1 before the first read.
    var transcriptOffset: Int64 = -1
    /// Which log the offset belongs to, and the items read from it (for the cache).
    var transcriptPath: String?
    var transcriptVersion: Int?
    var transcriptItems: [TranscriptItem] = []
    var transcriptLoaded = false
    var transcriptError: String?
    /// The board workspace and request number this session works on, from its
    /// labels; nil for a session started on its own.
    var boardWorkspace: String?
    var boardRequest: Int?

    var preview: String {
        if address != nil {
            // Herdr reports a line only while the agent works; otherwise the
            // latest update is the end of the agent's own session log.
            if state == .working, let activity, !activity.isEmpty { return activity }
            for message in messages.reversed() {
                if case .agent(let text) = message.kind { return Self.plainLine(text) }
            }
            for message in messages.reversed() {
                if case .user(let text) = message.kind { return text }
            }
            return ""
        }
        if let approval { return "Approve: \(approval.command)" }
        if let question { return question.prompt }
        for message in messages.reversed() {
            switch message.kind {
            case .agent(let text), .user(let text): return text
            default: continue
            }
        }
        return ""
    }
}

extension Session {
    /// A reply's first line as plain text for the list: Markdown marks
    /// (bold, code, headings, bullets, table pipes) dropped.
    static func plainLine(_ markdown: String) -> String {
        let line = markdown.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty } ?? ""
        var text = line.replacingOccurrences(of: #"^(#{1,6}|[-*+]|>)\s+"#, with: "", options: .regularExpression)
        text = text.replacingOccurrences(of: "|", with: " ").trimmingCharacters(in: .whitespaces)
        return String(MarkdownBlock.parseInline(text).characters)
    }
}

struct Profile: Equatable {
    var displayName: String
    var email: String
    /// FEN-447: Runta's `avatar_url` (the Google or GitHub picture from
    /// sign-in); nil for email sign-in, where the initials stay.
    var avatarURL: String? = nil
    /// FEN-539: Runta `/v2/me` reports `account_deletion_pending` after a
    /// deletion request is recorded.
    var accountStatus: String? = nil
    var deletionRequestedAt: String? = nil

    var isDeletionPending: Bool { accountStatus == "account_deletion_pending" }

    /// FEN-631: the account's name as the board signs and shows the person:
    /// the display name, else the email's local part (like the desktop).
    var name: String? {
        let display = displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        if !display.isEmpty { return display }
        let local = email.split(separator: "@").first.map(String.init) ?? ""
        return local.isEmpty ? nil : local
    }

    /// `account.profile` as the Go core returns it.
    init(displayName: String, email: String, avatarURL: String? = nil, accountStatus: String? = nil, deletionRequestedAt: String? = nil) {
        self.displayName = displayName
        self.email = email
        self.avatarURL = avatarURL
        self.accountStatus = accountStatus
        self.deletionRequestedAt = deletionRequestedAt
    }

    init(object: [String: Any]) {
        let avatar = (object["avatar_url"] as? String)?.trimmingCharacters(in: .whitespaces) ?? ""
        let url = URL(string: avatar)
        let status = (object["account_status"] as? String)?.trimmingCharacters(in: .whitespaces)
        let requestedAt = (object["deletion_requested_at"] as? String)?.trimmingCharacters(in: .whitespaces)
        self.init(
            displayName: object["display_name"] as? String ?? "",
            email: object["email"] as? String ?? "",
            avatarURL: url?.scheme == "https" && !(url?.host ?? "").isEmpty ? avatar : nil,
            accountStatus: status?.isEmpty == false ? status : nil,
            deletionRequestedAt: requestedAt?.isEmpty == false ? requestedAt : nil
        )
    }

    var initials: String {
        let source = displayName.isEmpty ? email : displayName
        let parts = source.split(whereSeparator: { $0 == " " || $0 == "@" || $0 == "." })
        return parts.prefix(2).compactMap { $0.first.map(String.init) }.joined().uppercased()
    }
}
