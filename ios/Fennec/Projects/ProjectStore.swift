import CryptoKit
import FennecCore
import Foundation
import Observation
import SwiftUI
import UIKit

/// Projects on the iPhone (THI-124): the same board the desktop shows, read
/// and changed through `fennec-terminal board-call` on the cloud computer
/// (mobile/board.go). Only used while Show Projects is on in Account.
@MainActor
@Observable
final class ProjectStore {
    /// Nil in demo mode.
    let core: FennecmobileSessions?
    var projects: [BoardProject] = []
    var requests: [String: [BoardRequest]] = [:]
    /// Total resolved count reported by the server when requests are paginated (FEN-853).
    var doneTotal: [String: Int] = [:]
    /// Offset for the next page of resolved threads (FEN-853).
    var doneNext: [String: Int] = [:]
    /// Whether older resolved threads remain on the server (FEN-853).
    var hasMoreDone: [String: Bool] = [:]
    /// Projects currently loading an older page of resolved threads (FEN-853).
    var loadingMoreDone: Set<String> = []
    /// Full threads (messages, links), by "project/number".
    var threads: [String: BoardRequest] = [:]
    /// Threads whose first reads have failed for `LoadFailure.after` (FEN-398,
    /// FEN-764): their page says so instead of showing its skeleton until a
    /// read succeeds. Shorter failures keep the skeleton.
    var threadLoadFailed: Set<String> = []
    @ObservationIgnored private var threadFailingSince: [String: Date] = [:]
    var knowledge: [String: [KnowledgeConcept]] = [:]
    var knowledgeNext: [String: Int] = [:]
    var knowledgeLoading: Set<String> = []
    var knowledgeFailed: Set<String> = []
    var knowledgeRetryMore: Set<String> = []
    var knowledgeNotes: [String: KnowledgeConcept] = [:]
    var knowledgeNoteLoading: Set<String> = []
    var knowledgeNoteFailed: Set<String> = []
    @ObservationIgnored var knowledgeReader: ((String) async throws -> Data)?
    @ObservationIgnored var agendaWriter: ((String) async throws -> Data)?
    @ObservationIgnored var boardCaller: ((String, String, Any?) async throws -> Data)?
    var agendaArchiving: Set<String> = []
    private var agendaGeneration: [String: Int] = [:]
    var loaded = false
    /// The last read failed; the list shows what it had (38, 38b).
    var unavailable = false
    var lastSync: Date?
    /// What the last change failed with, shown as an alert.
    var actionError: String?
    @ObservationIgnored private let defaults = UserDefaults.standard
    /// Images added in the demo, kept on the phone by ID.
    @ObservationIgnored fileprivate var demoImages: [String: Data] = [:]
    /// Who requests and replies were from before the account's name was
    /// known: the name most of this board's requests carry.
    var me = ""
    /// FEN-631: the signed-in account's name. New writes are signed with it,
    /// and the person's own messages show it, whichever device sent them.
    var accountName: String?

    var selectedID: String? {
        didSet {
            if selectedID != oldValue {
                Telemetry.shared.finish(projectSwitchSpan, error: CancellationError())
                projectSwitchSpan = Telemetry.shared.begin(.projectSwitch)
            }
            if let selectedID { defaults.set(selectedID, forKey: "projects.selected") }
            sendFollow()
        }
    }

    private var projectSwitchSpan: Telemetry.Span?

    /// FEN-879: settings saved under the old "queue" names move to their
    /// project names once, so an update keeps the open project, the reported
    /// time zone and the per-project agent picks.
    static func migrateLegacyDefaults(_ defaults: UserDefaults) {
        for (old, new) in [("queues.selected", "projects.selected"), ("queues.timeZone", "projects.timeZone"),
                           ("newRequestAgentByQueue", "newRequestAgentByProject")] {
            if let value = defaults.object(forKey: old) {
                if defaults.object(forKey: new) == nil { defaults.set(value, forKey: new) }
                defaults.removeObject(forKey: old)
            }
        }
    }

    init(core: FennecmobileSessions?) {
        self.core = core
        Self.migrateLegacyDefaults(defaults)
        selectedID = defaults.string(forKey: "projects.selected")
        Telemetry.shared.syncCloud = { [weak self] in await self?.syncTelemetry() }
    }

    @ObservationIgnored private var telemetryPreferences: Data?
    @ObservationIgnored private var telemetrySynced = Date.distantPast
    private func syncTelemetry() async {
        guard hasBackend else { return }
        let preferences = Telemetry.shared.cloudPreferences
        guard let data = try? JSONSerialization.data(withJSONObject: preferences, options: .sortedKeys),
              data != telemetryPreferences || Date().timeIntervalSince(telemetrySynced) > 60 else { return }
        do {
            _ = try await performCall("POST", "/v1/telemetry/preferences", preferences)
            telemetryPreferences = data
            telemetrySynced = Date()
        } catch { }
    }

    var selected: BoardProject? {
        projects.first { $0.id == selectedID } ?? projects.first
    }
    enum HomeState { case loading, failed, empty, ready }
    var homeState: HomeState {
        if !projects.isEmpty { return .ready }
        if unavailable { return .failed }
        return loaded ? .empty : .loading
    }
    func project(_ id: String) -> BoardProject? { projects.first { $0.id == id } }
    private func applyProjects(_ list: [BoardProject]) {
        let previous = selected?.id
        projects = list.filter { !$0.isArchived }
        if selected?.id != previous { sendFollow() }
    }
    func list(_ project: String) -> [BoardRequest] { requests[project] ?? [] }
    static let initialDoneLimit = 20
    static let moreDonePageSize = 30
    func doneCount(_ project: String) -> Int {
        max(doneTotal[project] ?? 0, list(project).filter { $0.status_ == .resolved }.count)
    }
    func hasMoreDoneRequests(_ project: String) -> Bool {
        hasMoreDone[project] == true
    }
    func thread(_ project: String, _ number: Int) -> BoardRequest? {
        let number = boardNumber(project, number)
        return threads["\(project)/\(number)"] ?? list(project).first { $0.number == number }
    }
    /// Requests that need you across all projects: the Projects tab badge.
    var needsYouCount: Int {
        projects.reduce(0) { total, p in
            total + (requests[p.id].map { $0.filter { $0.status_.needsYou }.count } ?? p.needs_you ?? 0)
        }
    }

    // MARK: Reading

    /// True when the store has either a live Go core or an injected board caller.
    private var hasBackend: Bool { core != nil || boardCaller != nil }

    /// FEN-830: where this phone's notifications go (PushNotifications).
    func registerPushDevice(device: String, handle: String, name: String) async throws {
        _ = try await call("POST", "/v1/push/devices", ["device": device, "handle": handle, "name": name])
    }

    /// FEN-849: stop this phone's notifications from this board (sign-out).
    func removePushDevice(device: String) async throws {
        let path = device.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? device
        _ = try await call("DELETE", "/v1/push/devices/\(path)")
    }

    private func call(_ method: String, _ path: String, _ body: Any? = nil) async throws -> Data {
        await syncTelemetry()
        let sending = method == "POST" && (path.hasSuffix("/messages") || path.hasSuffix("/continue") || path.hasSuffix("/requests"))
        let span = sending ? Telemetry.shared.begin(.messageSend) : nil
        var extra: [String: Any] = sending ? ["message_kind": path.contains("/main/") ? "channel" : path.hasSuffix("/requests") ? "request" : "followup"] : [:]
        do {
            let value = try await performCall(method, path, body)
            if sending, let result = try? JSONSerialization.jsonObject(with: value) as? [String: Any],
               let raw = result["trace"], let data = try? JSONSerialization.data(withJSONObject: raw),
               let trace = try? JSONDecoder().decode(Telemetry.Trace.self, from: data) {
                Telemetry.shared.sent(trace)
                extra.merge(trace.fields) { _, new in new }
            }
            Telemetry.shared.finish(span, extra: extra)
            return value
        } catch {
            Telemetry.shared.finish(span, error: error, extra: extra)
            throw error
        }
    }

    private func performCall(_ method: String, _ path: String, _ body: Any?) async throws -> Data {
        if let boardCaller { return try await boardCaller(method, path, body) }
        guard let core else { throw ProjectError.demo }
        var text = ""
        if let body { text = String(decoding: try JSONSerialization.data(withJSONObject: body), as: UTF8.self) }
        let result = try await Task.detached { try goCall { core.board(method, path: path, body: text, error: $0) } }.value
        return Data(result.utf8)
    }

    private func get<T: Decodable>(_ path: String, as type: T.Type) async throws -> T {
        let operation: Telemetry.Operation?
        if path == "/v1/projects" { operation = .projectsLoad }
        else if path.contains("/requests?") { operation = .threadsLoad }
        else if path.contains("/main/bare") || path.contains("/requests/") { operation = .messagesLoad }
        else { operation = nil }
        let span = operation.flatMap { Telemetry.shared.begin($0) }
        do {
            let value = try JSONDecoder().decode(T.self, from: try await call("GET", path))
            Telemetry.shared.finish(span)
            return value
        } catch {
            Telemetry.shared.finish(span, error: error)
            throw error
        }
    }

    /// FEN-650: the models Fennec replies on, in the order set in Settings
    /// (one setting for every project, kept on the cloud computer).
    func modelOrder() async throws -> ModelOrderList {
        if core == nil && boardCaller == nil { return ModelOrderList.demo }
        return try await get("/v1/model_order", as: ModelOrderList.self)
    }

    func saveModelOrder(_ providers: [String]) async throws -> ModelOrderList {
        if core == nil && boardCaller == nil { return ModelOrderList.demo.ordered(providers) }
        return try JSONDecoder().decode(ModelOrderList.self, from: try await call("POST", "/v1/model_order", ["providers": providers]))
    }

    func routines(_ project: String) async throws -> RoutineFeed {
        if !hasBackend { return RoutineDemo.feed }
        return try await get("/v1/projects/\(project)/ingestions?include_retired=1&view=summary", as: RoutineFeed.self)
    }

    func routine(_ project: String, name: String, before: Int? = nil) async throws -> RoutineDetail {
        if !hasBackend, let status = RoutineDemo.feed.ingestions?.first(where: { $0.name == name }) {
            return RoutineDetail(status: status, events: [], more: false)
        }
        let query = before.map { "?before=\($0)" } ?? ""
        return try await get("/v1/projects/\(project)/ingestions/\(name)\(query)", as: RoutineDetail.self)
    }

    /// FEN-689: the person tapped a routine's connection status; Fennec
    /// posts that service's login screen or authorization link in the channel.
    func requestRoutineLogin(_ project: String, name: String) async throws {
        _ = try await call("POST", "/v1/projects/\(project)/ingestions/\(name)/login", [String: String]())
    }

    func stopRoutine(_ project: String, name: String) async throws {
        _ = try await call("POST", "/v1/projects/\(project)/ingestions/\(name)/stop", ["author": author])
    }

    func routineChannel(_ project: String, before: Int? = nil) async throws -> RoutineChannel {
        if !hasBackend { return RoutineChannel(messages: [], working: false) }
        let page = before.map { "/before/\($0)/last/80" } ?? "/last/80"
        let channel = try await get("/v1/projects/\(project)/main/bare\(page)", as: RoutineChannel.self)
        for message in channel.messages ?? [] { Telemetry.shared.reply("client_reply_received", traces: message.traces ?? []) }
        return channel
    }

    func sendRoutineMessage(_ project: String, text: String, quote: Int? = nil, quoteText: String? = nil) async throws {
        var payload: [String: Any] = ["author": author, "body": text]
        if let quote {
            payload["quote"] = quote
        } else if let quoteText = quoteText?.trimmingCharacters(in: .whitespacesAndNewlines), !quoteText.isEmpty {
            payload["quote_text"] = quoteText
        }
        _ = try await call("POST", "/v1/projects/\(project)/main/messages", payload)
    }

    func channelThumbnails(_ project: String, message: Int) async throws -> [String: String] {
        struct Response: Decodable { var thumbnails: [String: String] }
        return try await get("/v1/projects/\(project)/main/thumbnails/\(message)", as: Response.self).thumbnails
    }

    func decideRoutine(_ project: String, message: Int, decision: String) async throws {
        _ = try await call("POST", "/v1/projects/\(project)/main/forms/\(message)", ["author": author, "action": decision == "reject" ? "decline" : decision])
    }

    func submitForm(_ project: String, message: Int, form: MessageForm, values: [String: FormValue], secrets: [String: String], action: String) async throws -> MessageForm {
        let encoded = try JSONEncoder().encode(values)
        let fields = try JSONSerialization.jsonObject(with: encoded)
        var payload: [String: Any] = ["author": author, "values": fields, "secrets": secrets, "action": action]
        if secrets.values.contains(where: { !$0.isEmpty }) {
            let formJSON = String(decoding: try JSONEncoder().encode(form), as: UTF8.self)
            let submissionJSON = String(decoding: try JSONSerialization.data(withJSONObject: payload), as: UTF8.self)
            var error: NSError?
            let sealed = FennecmobileSealFormSubmission(project, message, formJSON, submissionJSON, &error)
            if let error { throw error }
            guard let result = try JSONSerialization.jsonObject(with: Data(sealed.utf8)) as? [String: Any] else { throw URLError(.cannotParseResponse) }
            payload = result
        }
        struct Response: Decodable { var form: MessageForm }
        return try JSONDecoder().decode(Response.self, from: try await call("POST", "/v1/projects/\(project)/main/forms/\(message)", payload)).form
    }

    /// One refresh of the open project: the project list and its requests, read at
    /// the same time (FEN-60). A refresh asked for while one is running
    /// waits for that one instead of starting a second.
    func refresh() async {
        guard hasBackend else { return }
        if let running = refreshing {
            await running.value
            // It read the project that was open then; another was picked since.
            if refreshingFor == selected?.id { return }
        }
        let task = Task { await readBoard() }
        refreshing = task
        refreshingFor = selected?.id ?? selectedID
        await task.value
        if refreshing == task { refreshing = nil }
    }

    @ObservationIgnored private var refreshing: Task<Void, Never>?
    @ObservationIgnored private var refreshingFor: String?
    @ObservationIgnored private var reportingTimeZone = false

    private struct RequestPageResult {
        var items: [BoardRequest]
        var doneTotal: Int?
        var doneNext: Int
        var hasMoreDone: Bool
    }

    private func decodeRequestPage(_ data: Data) throws -> RequestPageResult {
        let decoder = JSONDecoder()
        if let page = try? decoder.decode(BoardRequestPage.self, from: data) {
            return RequestPageResult(
                items: page.items,
                doneTotal: page.done_total,
                doneNext: page.done_next ?? 0,
                hasMoreDone: page.has_more_done ?? false
            )
        }
        // Compatibility with older servers that ignore paged=1 and return a JSON array.
        let items = try decoder.decode([BoardRequest].self, from: data)
        return RequestPageResult(items: items, doneTotal: nil, doneNext: 0, hasMoreDone: false)
    }

    private func readRequests(_ project: String?) async throws -> RequestPageResult? {
        guard let project else { return nil }
        let data = try await call("GET", "/v1/projects/\(project)/requests?view=mobile&paged=1&done_limit=\(Self.initialDoneLimit)")
        return try decodeRequestPage(data)
    }

    private func readBoard() async {
        let switchStarted = projectSwitchSpan?.started
        do {
            // The open project is known from the last read (or the saved
            // choice), so its requests needn't wait for the project list.
            let guess = selected?.id ?? selectedID
            async let projectList = get("/v1/projects", as: [BoardProject].self)
            async let early = readRequests(guess)
            applyProjects(try await projectList)
            loaded = true
            let page = try await early
            if let id = selected?.id {
                if id == guess, let page { applyRequestPage(id, page) } else { try await loadRequests(id) }
            }
            unavailable = false
            lastSync = .now
            saveCache()
            if selected?.id == guess, projectSwitchSpan?.started == switchStarted {
                Telemetry.shared.finish(projectSwitchSpan)
                projectSwitchSpan = nil
            }
            Task { await reportTimeZone() }
        } catch {
            if projectSwitchSpan?.started == switchStarted {
                Telemetry.shared.finish(projectSwitchSpan, error: error)
                projectSwitchSpan = nil
            }
            unavailable = true
        }
        loaded = true
    }

    /// Tells the board the phone's time zone, so the agent on the cloud
    /// computer writes times in the person's own (FEN-469). Sent only when it
    /// differs from what this phone sent last: a Mac at home and the phone
    /// abroad don't take turns overwriting each other's.
    private func reportTimeZone() async {
        let zone = TimeZone.autoupdatingCurrent.identifier
        let key = "projects.timeZone"
        guard !reportingTimeZone, !zone.isEmpty, defaults.string(forKey: key) != zone else { return }
        reportingTimeZone = true
        defer { reportingTimeZone = false }
        if (try? await call("POST", "/v1/time_zone", ["time_zone": zone])) != nil {
            defaults.set(zone, forKey: key)
        }
    }

    func loadRequests(_ project: String) async throws {
        let data = try await call("GET", "/v1/projects/\(project)/requests?view=mobile&paged=1&done_limit=\(Self.initialDoneLimit)")
        applyRequestPage(project, try decodeRequestPage(data))
    }

    private func applyRequestPage(_ project: String, _ page: RequestPageResult) {
        let freshNumbers = Set(page.items.map(\.number))
        var merged = page.items
        if let doneTotalValue = page.doneTotal {
            // Preserve older resolved rows already paginated into memory so a
            // refresh does not collapse DoneView back to the first page.
            if let existing = boardRows[project] {
                let olderDone = existing.filter { $0.status_ == .resolved && !freshNumbers.contains($0.number) }
                merged.append(contentsOf: olderDone)
            }
            let loadedDoneCount = merged.filter { $0.status_ == .resolved }.count
            doneTotal[project] = max(doneTotalValue, loadedDoneCount)
            let more = page.hasMoreDone && loadedDoneCount < doneTotalValue
            doneNext[project] = more ? max(page.doneNext, loadedDoneCount) : 0
            hasMoreDone[project] = more
        } else {
            doneTotal[project] = merged.filter { $0.status_ == .resolved }.count
            doneNext[project] = 0
            hasMoreDone[project] = false
        }
        applyRequests(project, merged)
    }

    /// Loads the next page of older resolved threads for `project` (FEN-853).
    func loadMoreDone(_ project: String) async {
        guard hasBackend, !loadingMoreDone.contains(project), hasMoreDone[project] == true else { return }
        let loadedDone = (boardRows[project] ?? list(project)).filter { $0.status_ == .resolved }.count
        let offset = max(doneNext[project] ?? 0, loadedDone)
        loadingMoreDone.insert(project)
        defer { loadingMoreDone.remove(project) }
        do {
            let data = try await call("GET", "/v1/projects/\(project)/requests?view=mobile&paged=1&status=resolved&offset=\(offset)&limit=\(Self.moreDonePageSize)")
            let page = try decodeRequestPage(data)
            var existing = boardRows[project] ?? list(project)
            var byNumber = Dictionary(existing.enumerated().map { ($0.element.number, $0.offset) }, uniquingKeysWith: { first, _ in first })
            for item in page.items {
                if let index = byNumber[item.number] {
                    existing[index] = item
                } else {
                    byNumber[item.number] = existing.count
                    existing.append(item)
                }
            }
            let newLoadedDone = existing.filter { $0.status_ == .resolved }.count
            if let doneTotalValue = page.doneTotal {
                doneTotal[project] = max(doneTotalValue, newLoadedDone)
                let more = page.hasMoreDone && !page.items.isEmpty && newLoadedDone < doneTotalValue
                doneNext[project] = more ? page.doneNext : 0
                hasMoreDone[project] = more
            } else {
                doneTotal[project] = newLoadedDone
                doneNext[project] = 0
                hasMoreDone[project] = false
            }
            applyRequests(project, existing)
            saveCache()
        } catch {
            // Keep existing rows; scrolling again retries.
        }
    }

    private func applyRequests(_ project: String, _ read: [BoardRequest]) {
        boardRows[project] = read
        var list = read
        for i in list.indices where pendingStatus.contains("\(project)/\(list[i].number)") {
            if let local = requests[project]?.first(where: { $0.number == list[i].number }) { list[i].status = local.status }
        }
        for i in list.indices {
            guard let pending = pendingReplies["\(project)/\(list[i].number)"]?.filter({ !$0.sent }), !pending.isEmpty else { continue }
            list[i].status = "working"
            list[i].failure = nil
            if let last = pending.last?.message { list[i].latest = last }
        }
        // New requests still on their way, or posted after this list was
        // read, stay in it until the board lists them (FEN-58).
        for (key, local) in localRequests.sorted(by: { $0.key < $1.key }) where key == "\(project)/\(local.number)" {
            if list.contains(where: { $0.number == local.number }) { localRequests[key] = nil } else { list.append(local) }
        }
        requests[project] = list
        if me.isEmpty { me = Self.person(in: list) }
    }

    // MARK: Pushed changes (FEN-60)

    /// The board pushes changes over one `fennec-terminal board-watch`
    /// stream while the Projects tab is open and the app is in front; polling
    /// is only a fallback then (an older cloud computer, a dropped link).
    @ObservationIgnored private var watch: FennecmobileBoardWatch?
    @ObservationIgnored private var watchStarting = false
    @ObservationIgnored private var watchWanted = false
    @ObservationIgnored private var watchRetry: Task<Void, Never>?
    /// The board's own rows of the open project, before the phone's pending
    /// changes are laid over them: what a pushed change applies to.
    @ObservationIgnored private var boardRows: [String: [BoardRequest]] = [:]
    /// The thread on screen, followed by the stream.
    @ObservationIgnored private var followedThread = 0
    /// When the stream last said anything (it pings every 20 s); nil until
    /// its first event, so a stream that fails at once never counts as live.
    @ObservationIgnored private(set) var lastPush: Date?
    @ObservationIgnored private var watchOpened = Date.distantPast
    /// The current stream's receiver; events from an older one are dropped.
    @ObservationIgnored private var sink: BoardSink?
    /// True while changes arrive by push; the views then poll rarely.
    var live: Bool { !projects.isEmpty && loaded && !unavailable && watch != nil && lastPush.map { Date.now.timeIntervalSince($0) < 45 } == true }
    /// A stream is opening and hasn't said anything yet. Its first events
    /// are the projects and the whole list, so reading them as well would
    /// fetch the list twice over the same slow link (FEN-248).
    var watchPending: Bool {
        watchStarting || (watch != nil && (lastPush == nil || selected.map({ requests[$0.id] == nil }) == true))
    }

    /// Opens the stream if it isn't open. Safe to call often.
    func startWatching() {
        // Not from the background (a refresh iOS woke the app for, the
        // home list's loop finishing a sleep): the stream is for the screen.
        guard let core, UIApplication.shared.applicationState != .background else { return }
        watchWanted = true
        if let watch, Date.now.timeIntervalSince(lastPush ?? watchOpened) > 45 {
            // Nothing, not even a ping: the link died under it (sleep, network change).
            self.watch = nil
            Task.detached { watch.close() }
        }
        guard watch == nil, !watchStarting else { return }
        watchStarting = true
        let sink = BoardSink(store: self)
        self.sink = sink
        lastPush = nil
        watchOpened = .now
        Task {
            let opened = await Task.detached { try? core.watchBoard(sink) }.value
            watchStarting = false
            guard let opened else { retryWatching(after: 10); return }
            guard watchWanted, self.sink === sink else { Task.detached { opened.close() }; return }
            watch = opened
            sendFollow()
        }
    }

    /// Closes the stream (the app went to the background).
    func stopWatching() {
        AttachmentAudio.shared.stop()
        watchWanted = false
        watchRetry?.cancel()
        if let watch { Task.detached { watch.close() } }
        watch = nil
        sink = nil
        lastPush = nil
    }

    /// The thread on screen, or 0 when none: pushed too while it is open.
    func follow(thread number: Int, in project: String) {
        guard project == selected?.id || project == selectedID else { return }
        let number = max(number > 0 ? boardNumber(project, number) : 0, 0)
        guard number != followedThread else { return }
        followedThread = number
        sendFollow()
    }

    /// Whether the stream is pushing this thread (else its page polls it).
    func pushes(thread number: Int, in project: String) -> Bool {
        live && followedThread > 0 && followedThread == boardNumber(project, number) && project == (selected?.id ?? selectedID)
    }

    func unfollow(thread number: Int, in project: String) {
        if followedThread > 0, followedThread == boardNumber(project, number) { follow(thread: 0, in: project) }
    }

    private func sendFollow() {
        guard let watch, let project = selected?.id ?? selectedID else { return }
        let thread = followedThread
        Task.detached { try? watch.follow(project, thread: thread) }
    }

    private func retryWatching(after seconds: Double) {
        watchRetry?.cancel()
        watchRetry = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled, let self, self.watchWanted else { return }
            self.startWatching()
        }
    }

    fileprivate func watchClosed(_ message: String, from sink: BoardSink) {
        guard sink === self.sink else { return }
        self.sink = nil
        watch = nil
        lastPush = nil
        // An older cloud computer has no board-watch: it fails at once.
        // Poll meanwhile and look again now and then.
        if watchWanted { retryWatching(after: message.isEmpty ? 2 : 30) }
    }

    fileprivate func pushed(_ text: String, from sink: BoardSink) {
        guard sink === self.sink else { return }
        let data = Data(text.utf8)
        let decoder = JSONDecoder()
        guard let kind = try? decoder.decode(PushKind.self, from: data) else { return }
        switch kind.type {
        case "projects":
            guard let event = try? decoder.decode(ProjectsPush.self, from: data) else { return }
            applyProjects(event.projects)
            markSynced()
        case "requests":
            guard let event = try? decoder.decode(RequestsPush.self, from: data) else { return }
            let rows: [BoardRequest]
            if event.reset == true, let all = event.requests {
                rows = all
            } else if let order = event.order, let changed = event.changed, let base = boardRows[event.project] {
                var byNumber = Dictionary(base.map { ($0.number, $0) }, uniquingKeysWith: { $1 })
                for row in changed { byNumber[row.number] = row }
                rows = order.compactMap { byNumber[$0] }
            } else { return }
            doneTotal[event.project] = rows.filter { $0.status_ == .resolved }.count
            doneNext[event.project] = 0
            hasMoreDone[event.project] = false
            withAnimation(.smooth(duration: 0.25)) { applyRequests(event.project, rows) }
            markSynced()
        case "thread":
            guard let event = try? decoder.decode(ThreadPush.self, from: data), let thread = event.thread else { return }
            applyThread(event.project, event.number, thread)
        default: break // ping
        }
        lastPush = .now
    }

    private func markSynced() {
        if selected.map({ requests[$0.id] != nil }) ?? true { unavailable = false }
        lastSync = .now
        loaded = true
        saveCache()
    }

    // MARK: Last list on disk (FEN-60)

    /// Where the last list read is kept, so the Projects tab opens on it at
    /// once (like the session list) while the fresh one is read.
    @ObservationIgnored var cache: URL?

    @ObservationIgnored private var saved: Cached?

    private struct Cached: Codable, Equatable {
        var projects: [BoardProject]
        var project: String
        var requests: [BoardRequest]
        var doneTotal: Int?
        var doneNext: Int?
        var hasMoreDone: Bool?
    }

    static func cacheURL(_ environment: RuntaEnvironment) -> URL {
        URL.cachesDirectory.appending(path: "projects-\(environment.rawValue).json")
    }

    /// The cached list belongs to the account that signed out.
    static func clearCache(_ environment: RuntaEnvironment) {
        try? FileManager.default.removeItem(at: cacheURL(environment))
        // Legacy cache file name from before FEN-879.
        try? FileManager.default.removeItem(at: URL.cachesDirectory.appending(path: "queues-\(environment.rawValue).json"))
    }

    fileprivate func loadCache() {
        guard let cache, let data = try? Data(contentsOf: cache),
              let saved = try? JSONDecoder().decode(Cached.self, from: data), !saved.projects.isEmpty else { return }
        projects = saved.projects.filter { !$0.isArchived }
        requests[saved.project] = saved.requests
        if let savedDoneTotal = saved.doneTotal { doneTotal[saved.project] = savedDoneTotal }
        if let savedDoneNext = saved.doneNext { doneNext[saved.project] = savedDoneNext }
        if let savedHasMore = saved.hasMoreDone { hasMoreDone[saved.project] = savedHasMore }
        self.saved = saved
        loaded = true
    }

    private func saveCache() {
        guard let cache, let id = selected?.id, let rows = requests[id] else { return }
        // Only what the board said: no stand-ins for requests still being sent.
        let current = Cached(
            projects: projects,
            project: id,
            requests: rows.filter { $0.number > 0 },
            doneTotal: doneTotal[id],
            doneNext: doneNext[id],
            hasMoreDone: hasMoreDone[id]
        )
        guard current != saved, let data = try? JSONEncoder().encode(current) else { return }
        saved = current
        Task.detached(priority: .utility) { try? data.write(to: cache, options: .atomic) }
    }

    @ObservationIgnored private var threadLoads: [String: Task<BoardRequest, Error>] = [:]

    func loadThread(_ project: String, _ number: Int) async {
        let number = boardNumber(project, number)
        guard hasBackend, number > 0 else { return }
        let key = "\(project)/\(number)"
        let pending = threadLoads[key]
        let task = pending ?? Task { try await self.get("/v1/projects/\(project)/requests/\(number)?view=mobile", as: BoardRequest.self) }
        if pending == nil { threadLoads[key] = task }
        defer { if pending == nil { threadLoads[key] = nil } }
        if let request = try? await task.value {
            threadFailingSince[key] = nil
            threadLoadFailed.remove(key)
            applyThread(project, number, request)
        } else if threads[key] == nil {
            let since = threadFailingSince[key] ?? .now
            threadFailingSince[key] = since
            if Date.now.timeIntervalSince(since) >= LoadFailure.after, !threadLoadFailed.contains(key) {
                threadLoadFailed.insert(key)
            }
        }
    }

    private func applyThread(_ project: String, _ number: Int, _ read: BoardRequest) {
        var request = read
        if pendingStatus.contains("\(project)/\(number)"), let local = thread(project, number) { request.status = local.status }
        mergePendingReplies(project, number, into: &request)
        guard threads["\(project)/\(number)"] != request else { return }
        threads["\(project)/\(number)"] = request
        if var list = requests[project], let i = list.firstIndex(where: { $0.number == number }) {
            list[i].status = request.status
            list[i].title = request.title
            requests[project] = list
        }
    }

    func loadKnowledge(_ project: String, more: Bool = false) async {
        guard hasBackend || knowledgeReader != nil, !knowledgeLoading.contains(project) else { return }
        let offset = more ? knowledgeNext[project] ?? 0 : 0
        if more && offset == 0 { return }
        knowledgeLoading.insert(project)
        knowledgeFailed.remove(project)
        defer { knowledgeLoading.remove(project) }
        do {
            let suffix = offset == 0 ? "" : "/\(offset)"
            let page: KnowledgePage = try await readKnowledge("/v1/projects/\(project)/knowledge/index\(suffix)")
            let next = page.next ?? 0
            guard next == 0 || next > offset else { throw ProjectError.demo }
            var items = offset == 0 ? [] : knowledge[project] ?? []
            for item in page.items {
                if let index = items.firstIndex(where: { $0.id == item.id }) {
                    items[index] = item
                } else {
                    items.append(item)
                }
            }
            knowledge[project] = items
            knowledgeNext[project] = next
        } catch {
            knowledgeFailed.insert(project)
            if more { knowledgeRetryMore.insert(project) } else { knowledgeRetryMore.remove(project) }
        }
    }

    func knowledgeNote(_ project: String, _ id: String) -> KnowledgeConcept? {
        knowledgeNotes["\(project)/\(id)"] ?? knowledge[project]?.first { $0.id == id && $0.body != nil }
    }

    func loadKnowledgeNote(_ project: String, _ id: String) async {
        guard hasBackend || knowledgeReader != nil else { return }
        let key = "\(project)/\(id)"
        let generation = agendaGeneration[project, default: 0]
        guard !knowledgeNoteLoading.contains(key) else { return }
        knowledgeNoteLoading.insert(key)
        knowledgeNoteFailed.remove(key)
        defer { knowledgeNoteLoading.remove(key) }
        do {
            let endpoint = id == "AGENDA" ? "/v1/projects/\(project)/agenda" : "/v1/projects/\(project)/knowledge/doc/\(id)"
            let note: KnowledgeConcept = try await readKnowledge(endpoint)
            if id == "AGENDA" && (agendaArchiving.contains(project) || agendaGeneration[project, default: 0] != generation) { return }
            knowledgeNotes[key] = note
        } catch {
            knowledgeNoteFailed.insert(key)
        }
    }

    func archiveAgenda(_ project: String, reduceMotion: Bool = false) async throws {
        guard !agendaArchiving.contains(project) else { return }
        agendaArchiving.insert(project)
        agendaGeneration[project, default: 0] += 1
        defer { agendaArchiving.remove(project) }
        let endpoint = "/v1/projects/\(project)/agenda/archive"
        let data: Data
        if let agendaWriter { data = try await agendaWriter(endpoint) }
        else { data = try await call("POST", endpoint, [:]) }
        let note = try JSONDecoder().decode(KnowledgeConcept.self, from: data)
        withAnimation(reduceMotion ? nil : .timingCurve(0.23, 1, 0.32, 1, duration: 0.24)) {
            knowledgeNotes["\(project)/AGENDA"] = note
        }
    }

    func reorderAgendaObjectives(_ project: String, order: [String], reduceMotion: Bool = false) async throws {
        agendaGeneration[project, default: 0] += 1
        let endpoint = "/v1/projects/\(project)/agenda/objectives/order"
        let data: Data
        if let agendaWriter { data = try await agendaWriter(endpoint) }
        else { data = try await call("POST", endpoint, ["order": order]) }
        let note = try JSONDecoder().decode(KnowledgeConcept.self, from: data)
        withAnimation(reduceMotion ? nil : .timingCurve(0.23, 1, 0.32, 1, duration: 0.24)) {
            knowledgeNotes["\(project)/AGENDA"] = note
        }
    }

    private func readKnowledge<T: Decodable>(_ path: String) async throws -> T {
        if let knowledgeReader {
            return try JSONDecoder().decode(T.self, from: try await knowledgeReader(path))
        }
        return try await get(path, as: T.self)
    }

    static func person(in list: [BoardRequest]) -> String {
        var counts: [String: Int] = [:]
        for r in list { if let a = r.author, !a.isEmpty { counts[a, default: 0] += 1 } }
        return counts.max { $0.value < $1.value }?.key ?? ""
    }

    // MARK: Changing

    /// Runs a change, then reloads what it touched. False if it failed.
    @discardableResult
    private func change(_ project: String, number: Int? = nil, _ work: () async throws -> Void) async -> Bool {
        if !hasBackend { return true }
        do {
            try await work()
            try? await loadRequests(project)
            if let number { await loadThread(project, number) }
            return true
        } catch {
            actionError = error.localizedDescription
            return false
        }
    }

    // MARK: New requests (FEN-58)

    /// New requests shown before the board has them, by "project/number":
    /// stand-ins with a negative number while the POST is on its way, then
    /// the board's request until a list read includes it.
    private var localRequests: [String: BoardRequest] = [:]
    /// The board's number for each stand-in it accepted: "project/-1" → 58.
    /// A thread opened on a stand-in keeps working after the POST answers.
    private var postedNumbers: [String: Int] = [:]
    @ObservationIgnored private var nextLocalNumber = -1
    /// A new request the board refused: the New request sheet opens again
    /// with it, so the text isn't lost.
    var unsent: UnsentRequest?

    /// The board's number for `number`, which may be a stand-in.
    func boardNumber(_ project: String, _ number: Int) -> Int {
        number < 0 ? postedNumbers["\(project)/\(number)"] ?? number : number
    }

    /// Waits for a stand-in to reach the board; nil if it was refused.
    private func onBoard(_ project: String, _ number: Int) async -> Int? {
        guard number < 0 else { return number }
        let key = "\(project)/\(number)"
        while localRequests[key] != nil { try? await Task.sleep(for: .milliseconds(100)) }
        return postedNumbers[key]
    }

    /// Sends a new request without waiting for the board, like Mark done
    /// (FEN-22): it shows as Running in the list and its thread at once,
    /// with a success tap, and the board's number takes over when the POST
    /// answers. Returns the number to open its thread with. A refused
    /// request is removed again and comes back in `unsent`.
    /// `agent` is the agent picked in the + menu; the board runs the request
    /// with it (FEN-110).
    func send(_ project: String, text: String, images: [BoardAttachment], agent: AgentKind? = nil) -> Int {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let first = trimmed.split(separator: "\n", omittingEmptySubsequences: true).first.map(String.init) ?? ""
        let title = first.isEmpty ? L10n.text("desktop.image_request") : String(first.prefix(200))
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        if !hasBackend { return demoPost(project, title: title, text: trimmed, agent: agent).number }

        let number = nextLocalNumber
        nextLocalNumber -= 1
        let key = "\(project)/\(number)"
        let at = ISO8601DateFormatter().string(from: .now)
        var local = BoardRequest(number: number, title: title, status: "working", author: author, created: at, updated: at)
        local.agent = agent?.launcherID
        local.messages = [BoardMessage(id: 1, author: author, body: trimmed, at: at, attachments: images.isEmpty ? nil : images)]
        local.latest = local.messages?.first
        localRequests[key] = local
        withAnimation(.smooth(duration: 0.3)) { requests[project, default: []].append(local) }

        var body: [String: Any] = ["title": title, "body": trimmed, "author": author, "attachments": attachmentsJSON(images)]
        if let agent { body["agent"] = agent.launcherID }
        Task {
            do {
                let request = try JSONDecoder().decode(BoardRequest.self, from: try await call("POST", "/v1/projects/\(project)/requests", body))
                postedNumbers[key] = request.number
                localRequests[key] = nil
                localRequests["\(project)/\(request.number)"] = request
                withAnimation(.smooth(duration: 0.3)) {
                    var rows = self.list(project).filter { $0.number != number }
                    if !rows.contains(where: { $0.number == request.number }) { rows.append(request) }
                    requests[project] = rows
                }
                try? await loadRequests(project)
            } catch {
                localRequests[key] = nil
                withAnimation(.smooth(duration: 0.3)) { requests[project]?.removeAll { $0.number == number } }
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                unsent = UnsentRequest(project: project, number: number, text: text, images: images, agent: agent, error: error.localizedDescription)
            }
        }
        return number
    }

    // MARK: Replies (FEN-58)

    /// A reply on its way to the board, shown in the thread at once.
    struct PendingReply {
        var message: BoardMessage
        /// The board's message count that means it has this reply.
        var arrivedAt: Int
        var sent = false
    }
    /// By "project/number", oldest first.
    private var pendingReplies: [String: [PendingReply]] = [:]
    @ObservationIgnored private var nextLocalMessage = -1

    /// Puts replies the board doesn't list yet at the end of `request`, and
    /// forgets the ones it has. Unsent ones keep the thread Running.
    private func mergePendingReplies(_ project: String, _ number: Int, into request: inout BoardRequest) {
        let key = "\(project)/\(number)"
        guard var pending = pendingReplies[key] else { return }
        let count = request.messages?.count ?? 0
        pending.removeAll { $0.sent && count >= $0.arrivedAt }
        pendingReplies[key] = pending.isEmpty ? nil : pending
        let waiting = pending.filter { !$0.sent || count < $0.arrivedAt }
        if !waiting.isEmpty {
            request.messages = (request.messages ?? []) + waiting.map(\.message)
            request.latest = waiting.last?.message
        }
        if pending.contains(where: { !$0.sent }) {
            request.status = "working"
            request.running_since = waiting.last?.message.at ?? request.running_since
            request.failure = nil
        }
    }

    /// A reply; it sends the request back to work at once (the desktop's
    /// continue_request; there is no Queued status, FEN-332). An empty reply
    /// is Retry.
    ///
    /// Like Mark done (FEN-22), it doesn't wait for the board (FEN-58): the
    /// message shows in the thread at once and the request turns Running.
    /// Replies to one thread reach the board in order. A failed one is
    /// taken out again, with an error tap; the thread puts its text back.
    func reply(_ project: String, _ number: Int, text: String, images: [BoardAttachment] = []) async -> Bool {
        if !hasBackend { demoReply(project, number, text: text, images: images); return true }
        // A new request still being posted gets its board number first.
        guard let shown = await onBoard(project, boardNumber(project, number)) else { return false }
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = "\(project)/\(shown)"
        let previous = thread(project, shown)
        let id = nextLocalMessage
        nextLocalMessage -= 1
        let at = ISO8601DateFormatter().string(from: .now)
        let message = BoardMessage(id: id, author: author, body: body, at: at, attachments: images.isEmpty ? nil : images)
        let hasMessage = !body.isEmpty || !images.isEmpty
        let serverCount = (previous?.messages ?? []).filter { $0.id >= 0 }.count
        let ahead = pendingReplies[key]?.count ?? 0
        if hasMessage {
            pendingReplies[key, default: []].append(PendingReply(message: message, arrivedAt: serverCount + ahead + 1))
        }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        withAnimation(.smooth(duration: 0.3)) {
            demoUpdate(project, shown) { r in
                if hasMessage {
                    r.messages = (r.messages ?? []) + [message]
                    r.latest = message
                }
                r.status = "working"
                r.running_since = at
                r.failure = nil
            }
        }

        // Earlier replies to this thread go first.
        while let list = pendingReplies[key], let first = list.firstIndex(where: { !$0.sent }), list[first].message.id != id, hasMessage {
            try? await Task.sleep(for: .milliseconds(100))
        }
        let ok = await change(project) {
                _ = try await call("POST", "/v1/projects/\(project)/requests/\(shown)/continue",
                                   ["body": body, "author": author, "attachments": attachmentsJSON(images)])
                if let i = pendingReplies[key]?.firstIndex(where: { $0.message.id == id }) { pendingReplies[key]?[i].sent = true }
        }
        if ok {
            await loadThread(project, shown)
            return true
        }
        pendingReplies[key]?.removeAll { $0.message.id == id }
        if pendingReplies[key]?.isEmpty == true { pendingReplies[key] = nil }
        withAnimation(.smooth(duration: 0.3)) {
            demoUpdate(project, shown) { r in
                r.messages?.removeAll { $0.id == id }
                if pendingReplies[key]?.contains(where: { !$0.sent }) != true, let previous {
                    r.status = previous.status
                    r.failure = previous.failure
                }
                r.latest = r.messages?.last
            }
        }
        UINotificationFeedbackGenerator().notificationOccurred(.error)
        return false
    }

    /// Mark done (FEN-22): the row and thread show Resolved at once, with a
    /// success tap; a failed change puts the old status back.
    func markDone(_ project: String, _ number: Int) async {
        await setStatus(project, number, "resolved")
    }

    /// Reopen: back to Needs you, as on the desktop.
    func reopen(_ project: String, _ number: Int) async {
        await setStatus(project, number, "you")
    }

    /// Requests whose status change is on its way to the board, by
    /// "project/number". Refreshes keep the local status meanwhile, and
    /// repeated taps do nothing.
    private(set) var pendingStatus: Set<String> = []

    /// The request just marked done, "project/number": its thread shows a
    /// Marked done banner with Undo for a few seconds.
    var justResolved: String?

    private func setStatus(_ project: String, _ number: Int, _ status: String) async {
        guard let number = await onBoard(project, number) else { return }
        let key = "\(project)/\(number)"
        // A change already showing (a second tap) does nothing; another
        // one (Undo) waits for the change in flight.
        guard thread(project, number)?.status != status else { return }
        while pendingStatus.contains(key) { try? await Task.sleep(for: .milliseconds(100)) }
        guard let previous = thread(project, number)?.status, previous != status else { return }
        let wasResolved = previous == "resolved"
        let willResolve = status == "resolved"
        if wasResolved != willResolve, let currentDone = doneTotal[project] {
            doneTotal[project] = max(0, currentDone + (willResolve ? 1 : -1))
        }
        withAnimation(.smooth(duration: 0.3)) { demoUpdate(project, number) { $0.status = status } }
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        justResolved = status == "resolved" ? key : nil
        if justResolved != nil {
            Task { try? await Task.sleep(for: .seconds(4)); if justResolved == key { justResolved = nil } }
        }
        if !hasBackend { return }
        pendingStatus.insert(key)
        do {
            let data: Data
            if status == "resolved" {
                data = try await call("POST", "/v1/projects/\(project)/requests/\(number)/actions?receipt=1", ["action": "done", "author": author])
            } else {
                data = try await call("PATCH", "/v1/projects/\(project)/requests/\(number)?receipt=1", ["status": status])
            }
            let receipt = try JSONDecoder().decode(BoardRequest.self, from: data)
            guard receipt.number == number else { throw URLError(.badServerResponse) }
            pendingStatus.remove(key)
            demoUpdate(project, number) {
                $0.status = receipt.status
                $0.updated = receipt.updated
                $0.running_since = receipt.running_since
                $0.failure = receipt.failure
                $0.closed = receipt.closed
            }
            saveCache()
        } catch {
            pendingStatus.remove(key)
            actionError = error.localizedDescription
            if justResolved == key { justResolved = nil }
            if wasResolved != willResolve, let currentDone = doneTotal[project] {
                doneTotal[project] = max(0, currentDone + (wasResolved ? 1 : -1))
            }
            withAnimation(.smooth(duration: 0.3)) { demoUpdate(project, number) { $0.status = previous } }
            UINotificationFeedbackGenerator().notificationOccurred(.error)
        }
    }

    /// Links `number` to `to` as "related" or "duplicate"; "" removes the link.
    func link(_ project: String, _ number: Int, to: Int, kind: String) async {
        if !hasBackend { demoLink(project, number, to: to, kind: kind); return }
        guard let number = await onBoard(project, number) else { return }
        await change(project, number: number) {
            _ = try await call("POST", "/v1/projects/\(project)/requests/\(number)/links", ["number": to, "kind": kind, "author": author])
        }
    }

    func update(_ project: String, _ change: [String: Any]) async -> Bool {
        if !hasBackend { return true }
        do {
            let updated = try JSONDecoder().decode(BoardProject.self, from: try await call("PATCH", "/v1/projects/\(project)", change))
            if let i = projects.firstIndex(where: { $0.id == project }) { projects[i] = updated }
            return true
        } catch {
            actionError = error.localizedDescription
            return false
        }
    }

    func setWorkers(_ project: String, _ workers: [BoardWorker]) async {
        let previous = self.project(project)?.workers
        if let i = projects.firstIndex(where: { $0.id == project }) { projects[i].workers = workers }
        let body = workers.map { ["agent": $0.agent, "model": $0.model, "on": $0.on] as [String: Any] }
        if !(await update(project, ["workers": body])), let previous, let i = projects.firstIndex(where: { $0.id == project }) {
            projects[i].workers = previous
        }
    }

    /// FEN-622: the agents ready on the cloud computer (`GET /v1/agents`, the
    /// same source Desktop and the starter project use, FEN-603). Empty when
    /// the list cannot be read; new projects then fall back to Claude Code.
    func readyAgents() async -> [String] {
        struct Response: Decodable {
            struct Item: Decodable { var agent: String }
            var agents: [Item]?
        }
        guard let response = try? await get("/v1/agents", as: Response.self) else { return [] }
        return (response.agents ?? []).map(\.agent)
    }

    /// FEN-622: a new project uses every agent ready on the cloud computer as
    /// its Multiple-agents set and workers, matching Desktop (FEN-603). When
    /// none are known, fall back to Claude Code alone (no `agents` field).
    static func newProjectBody(name: String, key: String, repository: String, org: String, readyAgents: [String]) -> [String: Any] {
        var body: [String: Any] = [
            "name": name,
            "org": org,
            "description": "",
            "repository": repository,
            "color": "#f38d25",
        ]
        if !key.isEmpty { body["key"] = key }
        var picked: [String] = []
        for agent in readyAgents where !agent.isEmpty && !picked.contains(agent) {
            picked.append(agent)
        }
        if picked.isEmpty {
            body["workers"] = [["agent": "claude", "model": "", "on": true]]
        } else {
            body["workers"] = picked.map { ["agent": $0, "model": "", "on": true] as [String: Any] }
            body["agents"] = picked
        }
        return body
    }

    func create(name: String, key: String, repository: String, org: String) async -> BoardProject? {
        if core == nil && boardCaller == nil { return nil }
        let ready = await readyAgents()
        let body = Self.newProjectBody(name: name, key: key, repository: repository, org: org, readyAgents: ready)
        do {
            let project = try JSONDecoder().decode(BoardProject.self, from: try await call("POST", "/v1/projects", body))
            projects.append(project)
            selectedID = project.id
            try? await loadRequests(project.id)
            return project
        } catch {
            actionError = L10n.text("desktop.check_repository")
            return nil
        }
    }

    // MARK: Images

    func upload(_ data: Data) async throws -> BoardAttachment {
        guard let core else { return try demoUpload(data) }
        let json = try await Task.detached { try goCall { core.uploadImage(data, error: $0) } }.value
        return try JSONDecoder().decode(BoardAttachment.self, from: Data(json.utf8))
    }

    func imageData(_ attachment: BoardAttachment) async throws -> Data {
        guard let core else {
            guard let data = demoImages[attachment.id] else { throw ProjectError.demo }
            return data
        }
        let url = try await cachedAttachment(attachment)
        return try await Task.detached { try Data(contentsOf: url) }.value
    }

    func cachedAttachment(_ attachment: BoardAttachment) async throws -> URL {
        let root = URL.cachesDirectory.appending(path: "Fennec/Attachments", directoryHint: .isDirectory)
        guard let core else {
            guard let data = demoImages[attachment.id] else { throw ProjectError.demo }
            try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
            let url = root.appending(path: attachment.id + "." + URL(fileURLWithPath: attachment.name ?? "file.bin").pathExtension)
            try data.write(to: url, options: .atomic)
            return url
        }
        let path = try await Task.detached {
            try goCall { core.cachedAttachment(attachment.id, name: attachment.name ?? "file.bin", size: attachment.size, root: root.path, error: $0) }
        }.value
        return URL(fileURLWithPath: path)
    }

    var author: String { accountName ?? (me.isEmpty ? "me" : me) }

    /// FEN-631: the name shown for a person's message on this board. The
    /// board belongs to one account, so a message from neither an agent nor
    /// someone outside the project is that account's own and shows its name;
    /// older records keep the Mac login name they were written with, and it
    /// is shown only when no account name is known.
    static func shownAuthor(_ author: String?, account: String?) -> String {
        let author = author ?? ""
        guard let account = account?.trimmingCharacters(in: .whitespacesAndNewlines), !account.isEmpty,
              !["system", "agenda", "owner"].contains(author) else { return author }
        return account
    }

    func shownAuthor(_ author: String?) -> String { Self.shownAuthor(author, account: accountName) }

    private func attachmentsJSON(_ images: [BoardAttachment]) -> [[String: Any]] {
        images.compactMap { image in
            (try? JSONEncoder().encode(image)).flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
        }
    }
}

/// A new request the board refused (FEN-58), for the New request sheet.
struct UnsentRequest: Equatable {
    var project: String
    var number: Int
    var text: String
    var images: [BoardAttachment]
    var agent: AgentKind?
    var error: String
}

enum ProjectError: LocalizedError {
    case demo
    var errorDescription: String? { L10n.text("ios.project_demo_only") }
}

// MARK: Demo (App Review demo and -PreviewSignedIn)

extension ProjectStore {
    /// The project store for a session store: live with its connection, or
    /// example projects in demo mode.
    static func matching(_ sessions: SessionStore, environment: RuntaEnvironment) -> ProjectStore {
        guard let core = sessions.core else { return demo() }
        let store = ProjectStore(core: core)
        store.cache = cacheURL(environment)
        store.loadCache()
        return store
    }

    static func demo() -> ProjectStore {
        let store = ProjectStore(core: nil)
        store.projects = [
            BoardProject(id: "fennec", key: "THI", name: "Fennec",
                         workers: [BoardWorker(agent: "claude"), BoardWorker(agent: "codex")]),
            BoardProject(id: "errand", key: "ERR", name: "Errand", workers: [BoardWorker(agent: "codex")]),
        ]
        store.selectedID = store.selectedID.flatMap { id in store.projects.contains { $0.id == id } ? id : nil } ?? "fennec"
        func request(_ n: Int, _ title: String, _ status: String, agent: String? = nil, minutes: Double, latest: String) -> BoardRequest {
            let at = ISO8601DateFormatter().string(from: .now.addingTimeInterval(-minutes * 60))
            var r = BoardRequest(number: n, title: title, status: status, author: "you", created: at, updated: at)
            r.agent = agent
            r.latest = BoardMessage(id: 1, author: agent == nil ? "you" : nil, agent: agent, body: latest, at: at)
            r.messages = [BoardMessage(id: 1, author: "you", body: title, at: at)]
            if let agent, status != "working" {
                r.messages?.append(BoardMessage(id: 2, agent: agent, body: latest, at: at))
            }
            return r
        }
        store.requests["fennec"] = [
            { () -> BoardRequest in
              var r = request(117, "Recognize linked requests", "review", agent: "claude", minutes: 12, latest: "References now show by title.")
              r.runs = [BoardRun(id: "r117", model: "claude-opus-5-5")]  // FEN-757: the model it ran on
              return r }(),
            { () -> BoardRequest in
              var r = request(121, "Reopen the last project and keep drafts", "working", agent: "claude", minutes: 16, latest: "Reopening the last project on launch…")
              r.session = "s3"  // the sample session that is working: its live card
              return r }(),
            request(119, "Show times in the local time zone", "working", agent: "claude", minutes: 18, latest: "Running go test ./internal/board…"),
            { () -> BoardRequest in
              var r = request(125, "Menu bar session count", "working", agent: "kimi", minutes: 20, latest: "Reading Panel.swift…")
              r.model = "magpie/kimi-code/k3.1-pro"  // asked for, not started yet
              return r }(),
            request(115, "Open session in a modal", "resolved", agent: "claude", minutes: 600, latest: "Session opens in a modal over the thread."),
        ]
        store.requests["errand"] = []
        store.knowledge["fennec"] = [
            KnowledgeConcept(id: "decisions/ios-tabs-at-bottom", type: "decision", title: "iPhone tabs go in a bottom tab bar",
                             description: "Top-level sections use the iOS bottom tab bar.", status: "draft", generated_by: "claude",
                             body: "Top-level sections (Sessions, Projects) live in a bottom tab bar."),
        ]
        store.knowledgeNotes["fennec/AGENDA"] = KnowledgeConcept(
            id: "AGENDA", type: "Agenda", title: "AGENDA.md", fixed: true,
            sections: [
                AgendaSection(title: "OKR (12-04 → 12-17)", role: "now", body: "", objectives: [
                    AgendaObjective(id: "O1", title: "Trust agents to finish the work", results: [
                        AgendaKeyResult(id: "O1·KR1", title: "Human rescues per week", line: "KR1 Human rescues per week: 3 → 1 (baseline: 5)", current: "3", target: "1", progress: 0.5, done: false),
                        AgendaKeyResult(id: "O1·KR2", title: "Recovery after disconnect verified", line: "KR2 Recovery after disconnect verified", progress: 1, done: true),
                        AgendaKeyResult(id: "O1·KR3", title: "Time to review", line: "KR3 Time to review: 8 h → 4 h (baseline: 16 h)", current: "8 h", target: "4 h", progress: 2.0 / 3.0, done: false),
                    ]),
                ]),
                AgendaSection(title: "Working", role: "working", body: "- [ ] [O1·KR1] Recover interrupted work\n  - [ ] Retry stalled dispatch (THI-121)"),
                AgendaSection(title: "Next", role: "next", body: "- [ ] [O1·KR3] Shorten the review loop"),
                AgendaSection(title: "Backlog", role: "later", body: "- [ ] [O1·KR1] Tune recovery under load"),
                AgendaSection(title: "Shipped", role: "done", body: "- [x] [O1·KR2] Recovery verified on mobile\n  - [x] Reconnect after sleep (THI-115)"),
            ]
        )
        store.me = "you"
        store.loaded = true
        store.lastSync = .now
#if DEBUG
        if let state = UserDefaults.standard.string(forKey: "PreviewKnowledgeState") {
            store.knowledge = [:]
            var failedList = false
            var failedNote = false
            store.knowledgeReader = { path in
                if state == "failed" && !failedList {
                    failedList = true
                    throw URLError(.timedOut)
                }
                if path.contains("/doc/") {
                    if state == "failed" && !failedNote {
                        failedNote = true
                        throw URLError(.cannotDecodeContentData)
                    }
                    return try JSONEncoder().encode(KnowledgeConcept(id: "note-0", type: "decision", title: "Note 0", body: "The complete note is read only when opened."))
                }
                let offset = path.hasSuffix("/40") ? 40 : 0
                let items = (offset..<offset + 40).map {
                    KnowledgeConcept(id: "note-\($0)", type: "decision", title: "Note \($0)", description: String(repeating: "A short description. ", count: 6))
                }
                let data = try JSONSerialization.data(withJSONObject: ["items": try JSONSerialization.jsonObject(with: JSONEncoder().encode(items)), "next": offset == 0 ? 40 : 0])
                try await Task.sleep(for: .seconds(0.5 + Double(data.count) / 30_000))
                return data
            }
        }
        if let state = UserDefaults.standard.string(forKey: "PreviewProjectsState") {
            store.projects = []
            store.requests = [:]
            store.loaded = state != "loading"
            store.unavailable = state == "failed"
        }
        if let raw = UserDefaults.standard.string(forKey: "PreviewReadyAgents") {
            let readyList = raw == "failed" ? nil : raw.split(separator: ",").map(String.init).filter { !$0.isEmpty }
            store.boardCaller = { method, path, body in
                if method == "GET", path == "/v1/agents" {
                    guard let readyList else { throw URLError(.timedOut) }
                    return try JSONSerialization.data(withJSONObject: ["agents": readyList.map { ["agent": $0] }])
                }
                if method == "POST", path == "/v1/projects", let dict = body as? [String: Any] {
                    let name = dict["name"] as? String ?? "New Project"
                    let key = dict["key"] as? String ?? "NEW"
                    let id = name.lowercased().filter { $0.isLetter || $0.isNumber }
                    var project: [String: Any] = [
                        "id": id.isEmpty ? "project" : id,
                        "key": key,
                        "name": name,
                        "workers": dict["workers"] ?? [],
                    ]
                    if let agents = dict["agents"] { project["agents"] = agents }
                    return try JSONSerialization.data(withJSONObject: project)
                }
                if method == "GET", path.hasSuffix("/requests") {
                    return Data("[]".utf8)
                }
                throw ProjectError.demo
            }
        }
#endif
        return store
    }

    fileprivate func demoPost(_ project: String, title: String, text: String, agent: AgentKind? = nil) -> BoardRequest {
        let n = (list(project).map(\.number).max() ?? 0) + 1
        let at = ISO8601DateFormatter().string(from: .now)
        var r = BoardRequest(number: n, title: title, status: "working", author: author, created: at, updated: at)
        r.agent = agent?.launcherID
        r.messages = [BoardMessage(id: 1, author: author, body: text, at: at)]
        requests[project, default: []].append(r)
        return r
    }

    /// Changes a request in the list and in its open thread, on the phone
    /// only: the demo, and optimistic updates (FEN-22).
    fileprivate func demoUpdate(_ project: String, _ number: Int, _ change: (inout BoardRequest) -> Void) {
        let at = ISO8601DateFormatter().string(from: .now)
        if var thread = threads["\(project)/\(number)"] {
            change(&thread)
            thread.updated = at
            threads["\(project)/\(number)"] = thread
        }
        if var list = requests[project], let i = list.firstIndex(where: { $0.number == number }) {
            change(&list[i])
            list[i].updated = at
            requests[project] = list
        }
    }

    /// A reply in the demo goes straight back to work, as on the board; then
    /// the agent answers, like the sample sessions do.
    fileprivate func demoReply(_ project: String, _ number: Int, text: String, images: [BoardAttachment]) {
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let agent = self.project(project)?.workers.first(where: \.on)?.agent ?? "claude"
        func append(_ message: (Int) -> BoardMessage) {
            demoUpdate(project, number) { r in
                var messages = r.messages ?? []
                messages.append(message((messages.map(\.id).max() ?? 0) + 1))
                r.messages = messages
                r.latest = messages.last
            }
        }
        let at = { ISO8601DateFormatter().string(from: .now) }
        if !body.isEmpty || !images.isEmpty {
            append { BoardMessage(id: $0, author: author, body: body, at: at(), attachments: images.isEmpty ? nil : images) }
        }
        demoUpdate(project, number) { $0.status = "working"; $0.running_since = at(); $0.failure = nil; $0.agent = agent }
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(4.5))
            guard let self, self.thread(project, number)?.status == "working" else { return }
            append { BoardMessage(id: $0, agent: agent, body: "Done. I made the change you asked for and ran the tests; they pass. Ready for your review.", at: at()) }
            self.demoUpdate(project, number) { $0.status = "review" }
        }
    }

    fileprivate func demoLink(_ project: String, _ number: Int, to other: Int, kind: String) {
        guard let from = thread(project, number), let target = thread(project, other) else { return }
        demoUpdate(project, number) { r in
            r.related = (r.related ?? []).filter { $0.number != other || $0.incoming == true }
            if !kind.isEmpty { r.related?.append(BoardRelated(number: other, title: target.title, status: target.status, kind: kind)) }
        }
        demoUpdate(project, other) { r in
            r.related = (r.related ?? []).filter { $0.number != number || $0.incoming != true }
            if !kind.isEmpty { r.related?.append(BoardRelated(number: number, title: from.title, status: from.status, kind: kind, incoming: true)) }
        }
    }

    /// An image added in the demo stays on the phone; its thumbnail is made
    /// here, as board.NewAttachment does before an upload.
    fileprivate func demoUpload(_ data: Data) throws -> BoardAttachment {
        guard let image = UIImage(data: data) else { throw ProjectError.demo }
        let id = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
        let side: CGFloat = 160
        let scale = side / max(image.size.width, image.size.height, 1)
        let size = CGSize(width: image.size.width * min(scale, 1), height: image.size.height * min(scale, 1))
        let thumb = UIGraphicsImageRenderer(size: size).jpegData(withCompressionQuality: 0.7) { _ in
            image.draw(in: CGRect(origin: .zero, size: size))
        }
        demoImages[id] = data
        return BoardAttachment(id: id, name: "image", media_type: Self.isPNG(data) ? "image/png" : "image/jpeg",
                               size: Int64(data.count), width: Int(image.size.width), height: Int(image.size.height),
                               thumbnail: "data:image/jpeg;base64," + thumb.base64EncodedString())
    }

    private static func isPNG(_ data: Data) -> Bool { data.starts(with: [0x89, 0x50, 0x4E, 0x47]) }
}

// MARK: Pushed events (FEN-60; internal/board/watch.go)

private struct PushKind: Decodable { var type: String }
private struct ProjectsPush: Decodable { var projects: [BoardProject] }
private struct RequestsPush: Decodable {
    var project: String
    var reset: Bool?
    var requests: [BoardRequest]?
    var order: [Int]?
    var changed: [BoardRequest]?
}
private struct ThreadPush: Decodable {
    var project: String
    var number: Int
    var thread: BoardRequest?
}

/// Receives the stream on Go's goroutines and hops to the main actor.
private final class BoardSink: NSObject, FennecmobileBoardEventsProtocol, @unchecked Sendable {
    weak var store: ProjectStore?
    init(store: ProjectStore) { self.store = store }

    func event(_ json: String?) {
        guard let json else { return }
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.store?.pushed(json, from: self)
        }
    }

    func closed(_ message: String?) {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.store?.watchClosed(message ?? "", from: self)
        }
    }
}
