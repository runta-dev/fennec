import SwiftUI

enum ProjectRoute: Hashable {
    case thread(String, Int)
    case done(String)
    case settings(String)
    case workers(String)
    case wakeups(String)
    case agenda(String)
    case usages
    case chat(String)
    /// The blank page of a new request for an agent (FEN-110).
    case newRequest(String, AgentKind)
    case account
    case agents
}

/// Destinations of the home screen's navigation stack.
struct ProjectDestinations: ViewModifier {
    @Binding var path: [ProjectRoute]
    func body(content: Content) -> some View {
        content.navigationDestination(for: ProjectRoute.self) { route in
            switch route {
            case let .thread(project, number): RequestThreadView(projectID: project, number: number, path: $path)
            case .done(let project): DoneView(projectID: project, path: $path)
            case .settings(let project): ProjectSettingsView(projectID: project, path: $path)
            case .workers(let project): ProjectWorkersView(projectID: project)
            case .wakeups(let project): WakeupsView(projectID: project, openThread: { path.append(.thread(project, $0)) })
            case .agenda(let project): AgendaView(projectID: project, openThread: { path.append(.thread(project, $0)) })
            case .usages: UsagesView()
            case .chat(let id): ChatView(sessionID: id)
            case let .newRequest(project, agent): NewRequestView(projectID: project, agent: agent, path: $path)
            case .account: AccountView(openAgents: { path.append(.agents) })
            case .agents: AgentsView()
            }
        }
    }
}

/// 18 Home: the cloud computer's live sessions, or (homeMode "tasks") a
/// project's requests grouped like the desktop board.
struct ProjectsView: View {
    @Environment(ProjectStore.self) private var projectStore
    @Environment(SessionStore.self) private var store
    @Environment(RuntaAuth.self) private var auth
    @State private var path: [ProjectRoute] = []
    @State private var searching = false
    /// The agent home's + started a request with before FEN-285, one for
    /// every project. Now only the fallback for a project with no pick of its own.
    @AppStorage("newRequestAgent") private var newRequestAgent = ""
    /// FEN-285: the agent picked for each project, as JSON `{project id: agent}`.
    /// Picking one in a project leaves the other projects' picks alone.
    @AppStorage("newRequestAgentByProject") private var newRequestAgentByProject = ""
    @State private var creatingProject = false
    /// What home shows: "sessions" (every live session, the default, with a
    /// plain title) or "tasks" (the selected project's requests, with the
    /// project menu). Only a launch argument picks tasks: UI tests pass
    /// -homeMode tasks.
    @AppStorage("homeMode") private var homeMode = "sessions"
    private var showingSessions: Bool { homeMode != "tasks" }
    @State private var linking: BoardRequest?
    @State private var refreshTick = 0
    /// FEN-764: the board has been unreachable for `LoadFailure.after`.
    @State private var unavailableLong = false
    @Environment(\.scenePhase) private var scenePhase

    #if DEBUG
    private var homeReadyForPerformance: Bool {
        projectStore.loaded && projectStore.selected.flatMap { projectStore.requests[$0.id] } != nil
    }
    #endif

    var body: some View {
        NavigationStack(path: $path) {
            Group {
                if showingSessions {
                    if store.loaded { SessionsList(path: $path) } else { ListSkeleton() }
                } else {
                    // FEN-764: reads that fail keep the skeleton while they are
                    // tried again; only after `LoadFailure.after` does the page
                    // say so.
                    switch projectStore.homeState {
                    case .empty: loadFailure
                    case .failed: if unavailableLong { LoadFailedView() } else { ListSkeleton() }
                    case .loading: ListSkeleton()
                    case .ready:
                        if let project = projectStore.selected {
                            if projectStore.requests[project.id] != nil { list(project) }
                            else if projectStore.unavailable && unavailableLong { LoadFailedView() }
                            else { ListSkeleton() }
                        }
                    }
                }
            }
            .pageBackground()
            .refreshable { if showingSessions { await store.refresh() } else { await projectStore.refresh() } }
            .task(id: "\(showingSessions)/\(path.isEmpty)/\(scenePhase == .active)") {
                // The sessions home reads the list, and each changed session's
                // latest line, every 4 seconds while it is on screen.
                guard showingSessions, path.isEmpty, scenePhase == .active else { return }
                while !Task.isCancelled {
                    await store.refresh()
                    try? await Task.sleep(for: .seconds(4))
                }
            }
            .task(id: "\(refreshTick)/\(projectStore.selected?.id ?? "")") {
                do { try await Task.sleep(for: .seconds(10)) } catch { return }
                if projectStore.homeState == .loading || projectStore.selected.map({ projectStore.requests[$0.id] == nil }) == true {
                    projectStore.unavailable = true
                }
            }
            .task(id: projectStore.unavailable) {
                // FEN-764: how long the board has been unreachable; the list
                // keeps reading meanwhile (the loop below).
                guard projectStore.unavailable else { unavailableLong = false; return }
                guard !unavailableLong else { return }
                try? await Task.sleep(for: .seconds(LoadFailure.after))
                if !Task.isCancelled { unavailableLong = projectStore.unavailable }
            }
            .task(id: refreshTick) {
                // FEN-60: the board pushes changes over one stream while the
                // app is in front (ProjectStore.startWatching). Polling is only
                // the fallback: rarely while pushes arrive, otherwise every
                // 2 s on the list and 5 s under a thread. Back from the
                // background, or back on the list, restarts this, so nothing
                // waits for the next tick.
                guard scenePhase == .active else { return }
                projectStore.startWatching()
                while !Task.isCancelled {
                    // FEN-248: an opening stream sends the whole list first.
                    // Reading it as well downloaded it twice at the moment the
                    // link is slowest (a new connection), so wait for the
                    // stream and read only if it doesn't answer. While it is
                    // live, it keeps the list current: no reads.
                    let deadline = Date.now.addingTimeInterval(6)
                    while projectStore.watchPending, Date.now < deadline, !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(100))
                    }
                    if !projectStore.live || projectStore.selected.map({ projectStore.requests[$0.id] == nil }) == true { await projectStore.refresh() }
                    // The board can't be read: ask the cloud client why
                    // (signed out, computer stopped, no network), for the banner.
                    if projectStore.unavailable { await store.refresh(transcripts: false) }
                    // Which agents the + menu offers (FEN-110, as FEN-73 did
                    // for new sessions): at most once a minute.
                    Task { await store.loadCloudAgentsIfStale() }
                    try? await Task.sleep(for: .seconds(projectStore.live ? 30 : path.isEmpty ? 2 : 5))
                    projectStore.startWatching() // reopens a stream that went quiet
                }
            }
            // FEN-830: a tapped notification opens its thread.
            .onChange(of: PushNotifications.shared.openThread, initial: true) { _, thread in
                guard let thread else { return }
                PushNotifications.shared.openThread = nil
                projectStore.selectedID = thread.project
                path = [.thread(thread.project, thread.number)]
            }
            .onChange(of: scenePhase) { _, phase in
                // The stream closes a little after the app leaves the screen
                // (BackgroundGrace in FennecApp, FEN-234), not here.
                if phase == .active { refreshTick += 1 }
                #if DEBUG
                if phase == .background {
                    PerfWarmReadyProbe.shared.didEnterBackground()
                } else if phase == .active {
                    PerfWarmReadyProbe.shared.didBecomeActive(homeReady: homeReadyForPerformance)
                }
                #endif
            }
            .onChange(of: path.isEmpty) { _, onList in if onList { refreshTick += 1 } }
            // FEN-631: sign new writes and show the person's messages with the account's name.
            .onChange(of: auth.profile, initial: true) { _, profile in projectStore.accountName = profile?.name }
            .navigationBarTitleDisplayMode(.inline)
            .safeAreaInset(edge: .top, spacing: 0) { banners }
            .safeAreaInset(edge: .bottom, spacing: 0) { if !projectStore.projects.isEmpty { bottomBar } }
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button { path.append(.account) } label: {
                        AccountAvatar(core: auth.core, url: auth.profile?.avatarURL, size: 28) {
                            Text(auth.profile?.initials.isEmpty == false ? auth.profile!.initials : L10n.text("ios.me"))
                                .font(.system(size: 13, weight: .medium))
                        }
                    }
                    .accessibilityLabel(L10n.text("ui.account"))
                }
                ToolbarItem(placement: .principal) { if showingSessions { sessionsTitle } else { projectMenu } }
                ToolbarItem(placement: .topBarTrailing) {
                    HStack(spacing: 16) {
                        Button { searching = true } label: { Image(systemName: "magnifyingglass").regularIconWeight() }
                            .disabled(projectStore.projects.isEmpty)
                            .accessibilityLabel(L10n.text("ios.search_requests"))
                            .accessibilityIdentifier("search-requests")
                            #if DEBUG
                            .task(id: homeReadyForPerformance) {
                                if homeReadyForPerformance {
                                    PerfHomeReadyProbe.shared.start()
                                    if scenePhase == .active {
                                        PerfWarmReadyProbe.shared.didBecomeActive(homeReady: true)
                                    }
                                }
                            }
                            #endif
                    }
                }
            }
            .modifier(ProjectDestinations(path: $path))
            .onChange(of: projectStore.unsent) { _, unsent in
                // A new request the board refused (FEN-58): leave its thread
                // and open its blank page again with it.
                guard let unsent else { return }
                path.removeAll { $0 == .thread(unsent.project, unsent.number) }
                let agent = unsent.agent ?? projectStore.project(unsent.project)?.firstAgent ?? .codex
                path.append(.newRequest(unsent.project, agent))
            }
            .sheet(isPresented: $creatingProject) { NewProjectSheet() }
            .sheet(isPresented: $searching) {
                RequestSearchSheet { route in
                    searching = false
                    path.append(route)
                }
            }
            .sheet(item: $linking) { request in
                if let project = projectStore.selected { LinkSheet(project: project, request: request) }
            }
            .projectActionAlert()
        }
        .tint(Theme.fg)
    }

    // MARK: New request (33)

    /// The agent a new request in the open project runs with: the one last
    /// picked in this project at the bottom left (FEN-285), while it's still
    /// offered, else the first offered (FEN-184).
    private var currentAgent: AgentKind? {
        let agents = store.newSessionAgents
        let picked = projectStore.selected.flatMap { agentPicks[$0.id] } ?? newRequestAgent
        return agents.first { $0.rawValue == picked } ?? agents.first
    }

    private var agentPicks: [String: String] {
        (try? JSONDecoder().decode([String: String].self, from: Data(newRequestAgentByProject.utf8))) ?? [:]
    }

    /// Remember `agent` for the open project only (FEN-285).
    private func pickAgent(_ agent: AgentKind) {
        guard let project = projectStore.selected?.id else { return }
        var picks = agentPicks
        picks[project] = agent.rawValue
        if let data = try? JSONEncoder().encode(picks) {
            newRequestAgentByProject = String(decoding: data, as: UTF8.self)
        }
    }

    /// Bottom bar within thumb reach (FEN-184): the agent picker on the left
    /// (switching agents is rare), + on the right opens the picked agent's
    /// blank page in one tap. Search moved to the top right.
    private var bottomBar: some View {
        HStack(spacing: 12) {
            agentPicker
            Spacer(minLength: 0)
            Button {
                if let project = projectStore.selected, let agent = currentAgent { path.append(.newRequest(project.id, agent)) }
            } label: {
                Image(systemName: "plus").font(.system(size: 22, weight: .medium))
                    .foregroundStyle(Theme.fg)
                    .frame(width: 50, height: 50)
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .glassEffect(.regular.interactive(), in: Circle())
            .disabled(projectStore.selected == nil || currentAgent == nil)
            .accessibilityLabel(L10n.text("desktop.new_request"))
            .accessibilityIdentifier("new-request")
        }
        .padding(.horizontal, 16)
        .padding(.bottom, 4)
    }

    /// Tapping it pops up the agents ready on the cloud computer (FEN-110,
    /// FEN-73); the pick is remembered for the next + in this project.
    private var agentPicker: some View {
        Menu {
            let agents = store.newSessionAgents
            ForEach(agents) { agent in
                Button { pickAgent(agent) } label: {
                    if agent == currentAgent { Label(agent.displayName, systemImage: "checkmark") }
                    else { Label { Text(agent.displayName) } icon: { AgentIcon(agent: agent, size: 20) } }
                }
                .accessibilityIdentifier("new-request-agent-\(agent.rawValue)")
            }
            if agents.isEmpty {
                Text(L10n.text("ios.no_cloud_agents"))
            }
        } label: {
            HStack(spacing: 8) {
                if let agent = currentAgent {
                    AgentIcon(agent: agent, size: 22)
                    Text(agent.displayName).lineLimit(1)
                } else {
                    Text(L10n.text("ios.no_cloud_agents")).lineLimit(1)
                }
                Image(systemName: "chevron.up.chevron.down").regularIconWeight().font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(Theme.fg3)
            }
            .font(.system(size: 16, weight: .medium))
            .foregroundStyle(Theme.fg)
            .padding(.horizontal, 16)
            .frame(height: 50)
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .glassEffect(.regular.interactive(), in: Capsule())
        .accessibilityIdentifier("agent-picker")
    }

    /// The sessions home's title: no menu, since projects, New project and
    /// Usages are not offered on the phone's sessions home.
    private var sessionsTitle: some View {
        VStack(spacing: 0) {
            Text(L10n.text("ui.sessions")).font(.system(size: 15, weight: .semibold))
            Text(sessionsSummary).font(.system(size: 11)).foregroundStyle(Theme.fg3).monospacedDigit()
        }
        .foregroundStyle(Theme.fg)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("home-title")
    }

    // MARK: Project menu (19)

    private var projectMenu: some View {
        Menu {
            Section {
                Button { homeMode = "sessions" } label: {
                    if showingSessions { Label(L10n.text("ui.sessions"), systemImage: "checkmark") }
                    else { Text(L10n.text("ui.sessions")) }
                    Text(sessionsSummary)
                }
                .accessibilityIdentifier("home-sessions")
            }
            Section {
                ForEach(projectStore.projects) { project in
                    Button {
                        homeMode = "tasks"
                        projectStore.selectedID = project.id
                        Task { await projectStore.refresh() }
                    } label: {
                        if !showingSessions, project.id == projectStore.selected?.id { Label(project.name, systemImage: "checkmark") }
                        else { Text(project.name) }
                        Text(projectSummary(project))
                    }
                }
                Button(L10n.text("desktop.new_project"), systemImage: "plus") { creatingProject = true }
            }
            Section {
                Button(L10n.text("desktop.usages"), systemImage: "gauge.with.needle") { path.append(.usages) }
            }
        } label: {
            VStack(spacing: 0) {
                HStack(spacing: 3) {
                    Text(showingSessions ? L10n.text("ui.sessions") : projectStore.selected?.name ?? L10n.text("ios.projects"))
                        .font(.system(size: 15, weight: .semibold))
                    Image(systemName: "chevron.down").regularIconWeight().font(.system(size: 10, weight: .semibold))
                }
                if showingSessions {
                    Text(sessionsSummary)
                        .font(.system(size: 11)).foregroundStyle(Theme.fg3).monospacedDigit()
                } else if let project = projectStore.selected {
                    Text(projectSummary(project))
                        .font(.system(size: 11)).foregroundStyle(Theme.fg3).monospacedDigit()
                }
            }
            .foregroundStyle(Theme.fg)
        }
        .accessibilityIdentifier("project-menu")
    }

    /// "2 in progress": the live sessions working now.
    private var sessionsSummary: String {
        L10n.text("desktop.in_progress", values: ["n": String(store.sessions.filter { $0.state == .working }.count)])
    }

    private func projectSummary(_ project: BoardProject) -> String {
        let list = projectStore.list(project.id)
        let working = list.filter { $0.status_.running }.count
        return L10n.text("desktop.in_progress", values: ["n": String(working)])
    }

    // MARK: List (18, 21)

    private func list(_ project: BoardProject) -> some View {
        let all = projectStore.list(project.id)
        let needs = all.filter { $0.status_.needsYou }.sorted { $0.updatedDate > $1.updatedDate }
        let running = all.filter { $0.status_.running }.sorted { ($0.createdDate, $0.number) > ($1.createdDate, $1.number) }
        let doneCount = projectStore.doneCount(project.id)
        return List {
            if needs.isEmpty && running.isEmpty {
                Text(L10n.text("desktop.threads_empty")).font(.rowBody).foregroundStyle(Theme.fg2)
                    .frame(maxWidth: .infinity).padding(.vertical, 40)
                    .listRowSeparator(.hidden).listRowBackground(Theme.bg)
            }
            section(L10n.text("desktop.needs_you"), needs, project) { r in r.latestLine }
            section(L10n.text("desktop.working"), running, project) { r in r.latestLine }
            Button { path.append(.done(project.id)) } label: {
                HStack(spacing: 6) {
                    Text(L10n.text("desktop.done")).foregroundStyle(Theme.fg2)
                    Text("\(doneCount)").foregroundStyle(Theme.fg3).monospacedDigit()
                    Spacer()
                    Image(systemName: "chevron.right").regularIconWeight().font(.system(size: 13)).foregroundStyle(Theme.fg3)
                }
                .font(.system(size: 14.5))
                .padding(.horizontal, 18).padding(.vertical, 12)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Theme.bg)
            .accessibilityIdentifier("project-done")
        }
        .listStyle(.plain)
        .listSectionSpacing(0)
        .contentMargins(.top, 0, for: .scrollContent)
        .environment(\.defaultMinListHeaderHeight, 0)
        .environment(\.defaultMinListRowHeight, 0)
        .scrollContentBackground(.hidden)
        .animation(.snappy, value: all.map(\.number))
    }

    @ViewBuilder
    private func section(_ title: String, _ rows: [BoardRequest], _ project: BoardProject, line: @escaping (BoardRequest) -> String) -> some View {
        if !rows.isEmpty {
            Section {
                ForEach(rows) { r in
                    Button { path.append(.thread(project.id, r.number)) } label: {
                        RequestRow(request: r, project: project, line: line(r))
                    }
                    .buttonStyle(.plain)
                    .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Theme.bg)
                    .requestActions(r, project: project, link: { linking = r })
                }
            } header: {
                GroupHeader(title: title, count: rows.count).padding(.horizontal, -18).textCase(nil)
            }
        }
    }

    // MARK: Banners (38)

    @ViewBuilder
    private var banners: some View {
        if projectStore.unavailable, !projectStore.projects.isEmpty, let issue = store.issue {
            ConnectionIssueBanner(issue: issue, onSignIn: { auth.signOut() })
                .padding(.horizontal, 16).padding(.bottom, 4)
        } else if projectStore.unavailable, unavailableLong, let project = projectStore.selected, projectStore.requests[project.id] != nil {
            // FEN-764: a list on screen stays as it is while reads are
            // retried; the banner only for a long outage.
            HStack {
                ProjectBanner(icon: projectStore.lastSync == nil ? "icloud.slash" : "arrow.triangle.2.circlepath",
                        text: projectStore.lastSync.map { L10n.text("ios.projects_stale", values: ["age": age($0)]) }
                            ?? L10n.text("desktop.board_unavailable"))
                Button(L10n.text("desktop.k_retry")) { Task { await projectStore.refresh() } }
                    .padding(.trailing, 16)
            }
        }
    }

    private var loadFailure: some View {
        VStack(spacing: 12) {
            Text(L10n.text("ios.list_load_failed")).foregroundStyle(Theme.fg2)
            Button(L10n.text("desktop.k_retry")) { Task { await projectStore.refresh() } }
                .accessibilityIdentifier("projects-retry")
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func age(_ date: Date) -> String {
        let minutes = Int(Date.now.timeIntervalSince(date) / 60)
        if minutes < 60 { return L10n.text("desktop.minutes", values: ["n": String(max(minutes, 1))]) }
        return L10n.text("desktop.hours", values: ["n": String(minutes / 60)])
    }
}

struct ProjectBanner: View {
    var icon: String
    var text: String
    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: icon).regularIconWeight().foregroundStyle(Theme.fg3)
            Text(text).font(.system(size: 13.5)).foregroundStyle(Theme.fg2)
            Spacer(minLength: 0)
        }
        .padding(12)
        .background(Theme.surface, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .padding(.horizontal, 16).padding(.bottom, 4)
    }
}

extension BoardRequest {
    /// The second line of a row: who said what last.
    var latestLine: String {
        if status_ == .failed, !(failure_code ?? "").isEmpty || !(failure ?? "").isEmpty {
            return "\(status_.label) · \(BoardFailure.text(code: failure_code, failure: failure))"
        }
        // FEN-545: a request that needs you says what it is waiting on.
        if status_ == .you, let waiting, !waiting.isEmpty {
            return "\(status_.label) · \(waiting)"
        }
        let text = (latest?.displayBody ?? "").replacingOccurrences(of: "\n", with: " ")
        return status_.needsYou ? "\(status_.label) · \(text)" : text
    }
}

/// One request: agent icon (no status dot once done), title and time, then reference and latest line.
struct RequestRow: View {
    var request: BoardRequest
    var project: BoardProject
    var line: String

    var body: some View {
        HStack(spacing: 13) {
            RequestIcon(request: request, project: project)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 7) {
                    Text(request.title).font(.rowTitle).lineLimit(1)
                    Spacer(minLength: 4)
                    Group {
                        if request.status_ == .working {
                            TimelineView(.everyMinute) { context in
                                Text(request.runningTime(at: context.date))
                            }
                        } else {
                            Text(shortTime(request.updatedDate))
                        }
                    }.font(.system(size: 12.5)).foregroundStyle(Theme.fg3).monospacedDigit()
                }
                // The reference leads the second line so the title gets the full
                // width of the first one on a phone (FEN-54).
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(request.reference(project.key)).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(Theme.fg3)
                        .fixedSize()
                    Text(line).font(.rowBody).foregroundStyle(Theme.fg2).lineLimit(1)
                }
            }
        }
        .padding(.horizontal, 18)
        .padding(.vertical, 9)
        .contentShape(Rectangle())
        .accessibilityIdentifier("request-\(request.number)")
    }
}

struct RequestIcon: View {
    var request: BoardRequest
    var project: BoardProject
    var size: CGFloat = 30

    var body: some View {
        if let agent = request.agentKind ?? project.firstAgent {
            // Status dot at the bottom-right, like the session list's StatusDot (FEN-66).
            // A done request shows the plain agent icon: the Done page already
            // says it is done, so a checkmark on every row repeats it (FEN-116).
            AgentIcon(agent: agent, size: size)
                .overlay(alignment: .bottomTrailing) {
                    if request.status_ != .resolved {
                        Circle().fill(request.status_.color).frame(width: 7, height: 7)
                            .background(Circle().stroke(Theme.bg, lineWidth: 4))
                    }
                }
        } else if request.status_ == .resolved {
            tile(Image(systemName: "checkmark"), Theme.working)
        } else {
            tile(Image(systemName: "circle.fill"), request.status_.color)
        }
    }

    private func tile(_ image: Image, _ color: Color) -> some View {
        image.font(.system(size: size * 0.45, weight: .medium)).regularIconWeight().foregroundStyle(color)
            .frame(width: size, height: size)
            .background(Theme.surface, in: RoundedRectangle(cornerRadius: size * 0.3, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: size * 0.3, style: .continuous).strokeBorder(Theme.line))
    }
}

/// Swipes and the long-press menu of a request row (21).
private struct RequestActions: ViewModifier {
    @Environment(ProjectStore.self) private var projectStore
    var request: BoardRequest
    var project: BoardProject
    var link: () -> Void

    func body(content: Content) -> some View {
        content
            .swipeActions(edge: .trailing) {
                if request.status_.canMarkDone {
                    Button { Task { await projectStore.markDone(project.id, request.number) } } label: {
                        Label(L10n.text("desktop.resolve"), systemImage: "checkmark")
                    }.tint(Theme.working)
                } else if request.status_ == .resolved {
                    Button { Task { await projectStore.reopen(project.id, request.number) } } label: {
                        Label(L10n.text("desktop.reopen"), systemImage: "arrow.uturn.backward")
                    }.tint(Theme.accent)
                }
            }
            .contextMenu {
                RequestMenuItems(request: request, project: project, link: link)
            }
    }
}

/// The actions a request offers, by status (21, 30).
struct RequestMenuItems: View {
    @Environment(ProjectStore.self) private var projectStore
    var request: BoardRequest
    var project: BoardProject
    var link: () -> Void

    var body: some View {
        Button(L10n.text("ios.link_to_request"), systemImage: "link") { link() }
        Button(L10n.text("ios.copy_reference", values: ["ref": request.reference(project.key)]), systemImage: "doc.on.doc") {
            UIPasteboard.general.string = request.reference(project.key)
        }
        if request.status_.canMarkDone {
            Divider()
            Button(L10n.text("desktop.resolve"), systemImage: "checkmark") { Task { await projectStore.markDone(project.id, request.number) } }
        } else if request.status_ == .resolved {
            Divider()
            Button(L10n.text("desktop.reopen"), systemImage: "arrow.uturn.backward") { Task { await projectStore.reopen(project.id, request.number) } }
        }
    }
}

extension View {
    func requestActions(_ request: BoardRequest, project: BoardProject, link: @escaping () -> Void) -> some View {
        modifier(RequestActions(request: request, project: project, link: link))
    }

    /// Shows what the last project change failed with.
    func projectActionAlert() -> some View { modifier(ProjectActionAlert()) }
}

private struct ProjectActionAlert: ViewModifier {
    @Environment(ProjectStore.self) private var projectStore
    func body(content: Content) -> some View {
        content.alert(L10n.text("desktop.action_failed"), isPresented: Binding(
            get: { projectStore.actionError != nil }, set: { if !$0 { projectStore.actionError = nil } })) {
            Button(L10n.text("ui.ok"), role: .cancel) {}
        } message: { Text(projectStore.actionError ?? "") }
    }
}

// MARK: Done (23)

struct DoneView: View {
    @Environment(ProjectStore.self) private var projectStore
    var projectID: String
    @Binding var path: [ProjectRoute]
    @State private var linking: BoardRequest?

    var body: some View {
        let project = projectStore.project(projectID)
        let done = projectStore.list(projectID).filter { $0.status_ == .resolved }
            .sorted { $0.updatedDate > $1.updatedDate }
        List {
            if let project {
                if done.isEmpty && !projectStore.hasMoreDoneRequests(projectID) && !projectStore.loadingMoreDone.contains(projectID) {
                    Text(L10n.text("desktop.nothing_resolved")).font(.rowBody).foregroundStyle(Theme.fg2)
                        .frame(maxWidth: .infinity).padding(.vertical, 40)
                        .listRowSeparator(.hidden).listRowBackground(Theme.bg)
                }
                let tailNumbers = Set(done.suffix(3).map(\.number))
                ForEach(done) { r in
                    Button { path.append(.thread(projectID, r.number)) } label: {
                        RequestRow(request: r, project: project, line: (r.latest?.displayBody ?? "").replacingOccurrences(of: "\n", with: " "))
                    }
                    .buttonStyle(.plain)
                    .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Theme.bg)
                    .requestActions(r, project: project, link: { linking = r })
                    .onAppear {
                        if tailNumbers.contains(r.number), projectStore.hasMoreDoneRequests(projectID) {
                            Task { await projectStore.loadMoreDone(projectID) }
                        }
                    }
                }
                if projectStore.loadingMoreDone.contains(projectID) {
                    HStack {
                        Spacer()
                        ProgressView()
                        Spacer()
                    }
                    .padding(.vertical, 12)
                    .listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Theme.bg)
                }
            }
        }
        .task(id: projectID) {
            if done.isEmpty && projectStore.hasMoreDoneRequests(projectID) {
                await projectStore.loadMoreDone(projectID)
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .pageBackground()
        .navigationTitle(L10n.text("desktop.done"))
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: $linking) { r in if let project { LinkSheet(project: project, request: r) } }
    }
}

// MARK: Search (24)

/// Requests and thread messages in every project, from home's search bar.
struct RequestSearchSheet: View {
    var open: (ProjectRoute) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    RequestSearchResults(query: query, open: open)
                }
            }
            .pageBackground()
            .navigationTitle(L10n.text("ios.search"))
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: L10n.text("ios.search_requests"))
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n.text("desktop.cancel")) { dismiss() } }
            }
        }
    }
}

struct RequestSearchResults: View {
    @Environment(ProjectStore.self) private var projectStore
    var query: String
    var open: (ProjectRoute) -> Void

    var body: some View {
        let q = query.trimmingCharacters(in: .whitespaces)
        let hits = results(q)
        if !hits.requests.isEmpty {
            GroupHeader(title: L10n.text("ios.requests"), count: hits.requests.count)
            ForEach(hits.requests, id: \.1.number) { project, r in
                Button { open(.thread(project.id, r.number)) } label: {
                    RequestRow(request: r, project: project, line: "\(project.name) · \(r.status_.label)")
                }
                .buttonStyle(.plain)
            }
        }
        if !hits.messages.isEmpty {
            GroupHeader(title: L10n.text("ios.in_threads"), count: hits.messages.count)
            ForEach(Array(hits.messages.enumerated()), id: \.offset) { _, hit in
                Button { open(.thread(hit.0.id, hit.1.number)) } label: {
                    HStack(alignment: .top, spacing: 13) {
                        Text(hit.1.reference(hit.0.key)).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(Theme.fg3)
                            .frame(width: 58, alignment: .leading).padding(.top, 2)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(hit.2).font(.system(size: 14)).foregroundStyle(Theme.fg).lineLimit(3)
                            Text(hit.1.title).font(.system(size: 12)).foregroundStyle(Theme.fg3).lineLimit(1)
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 18).padding(.vertical, 8).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
    }

    private func results(_ q: String) -> (requests: [(BoardProject, BoardRequest)], messages: [(BoardProject, BoardRequest, String)]) {
        guard !q.isEmpty else { return ([], []) }
        let digits = q.uppercased().split(separator: "-").last.map(String.init) ?? q
        var requests: [(BoardProject, BoardRequest)] = []
        var messages: [(BoardProject, BoardRequest, String)] = []
        for project in projectStore.projects {
            for r in projectStore.list(project.id) {
                if r.title.localizedCaseInsensitiveContains(q) || String(r.number) == digits
                    || r.reference(project.key).localizedCaseInsensitiveContains(q) {
                    requests.append((project, r))
                }
                let thread = projectStore.thread(project.id, r.number)
                for message in thread?.messages ?? [r.latest].compactMap({ $0 }) where message.displayBody.localizedCaseInsensitiveContains(q) {
                    messages.append((project, r, snippet(message.displayBody, q)))
                }
            }
        }
        return (Array(requests.prefix(30)), Array(messages.prefix(30)))
    }

    private func snippet(_ body: String, _ q: String) -> String {
        let flat = body.replacingOccurrences(of: "\n", with: " ")
        guard let range = flat.range(of: q, options: .caseInsensitive) else { return flat }
        let start = flat.index(range.lowerBound, offsetBy: -40, limitedBy: flat.startIndex) ?? flat.startIndex
        return (start == flat.startIndex ? "" : "…") + flat[start...]
    }
}
