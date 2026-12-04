import SwiftUI

struct RoutinesView: View {
    var projectID: String
    var builtins = false
    @Environment(ProjectStore.self) private var projectStore
    @State private var feed: RoutineFeed?
    @State private var failedLong = false
    @State private var archivedExpanded = false

    var body: some View {
        Group {
            if let feed {
                let integrations = builtins ? [] : (feed.integrations ?? [])
                let members = Set(integrations.flatMap(\.members))
                let active = feed.activeRoutines(builtins: builtins).filter { !members.contains($0.name) }
                let archived = builtins ? [] : feed.archivedRoutines()
                List {
                    if active.isEmpty && archived.isEmpty {
                        Text(L10n.text("desktop.ingestions_none")).foregroundStyle(.secondary)
                    }
                    if !active.isEmpty {
                        Section {
                            ForEach(active) { routine in
                                routineRow(routine, feed: feed, archived: false)
                            }
                        } header: {
                            if !builtins { groupHeader("desktop.monitor_routines", count: active.count) }
                        }
                    }
                    if !builtins && !archived.isEmpty {
                        DisclosureGroup(isExpanded: $archivedExpanded) {
                            ForEach(archived) { routine in
                                routineRow(routine, feed: feed, archived: true)
                            }
                        } label: {
                            HStack {
                                Text(L10n.text("desktop.routine_archived"))
                                Spacer()
                                Text("\(archived.count)")
                                    .accessibilityIdentifier("routine-archived-count")
                            }
                            .font(.system(size: 13))
                            .foregroundStyle(.secondary)
                        }
                        .accessibilityIdentifier("routine-archived")
                    }
                    if !builtins {
                        NavigationLink {
                            RoutinesView(projectID: projectID, builtins: true)
                        } label: {
                            Text(L10n.text("desktop.routine_builtins"))
                                .font(.system(size: 13)).foregroundStyle(.secondary)
                        }.accessibilityIdentifier("routine-builtins")
                    }
                }.listStyle(.plain)
                    .listSectionSpacing(0)
                    .contentMargins(.top, 0, for: .scrollContent)
                    .environment(\.defaultMinListHeaderHeight, 0)
                    .environment(\.defaultMinListRowHeight, 0)
            } else if failedLong {
                LoadFailedView()
            } else {
                ListSkeleton()
            }
        }
        .navigationTitle(L10n.text(builtins ? "desktop.routine_builtins" : "desktop.ingestions"))
        // FEN-764: a failed first read is tried again by itself behind the skeleton.
        .task { await LoadFailure.keepReading({ await load(); return feed != nil }, long: { failedLong = $0 }) }
        .refreshable { await load() }
    }

    @ViewBuilder
    private func groupHeader(_ key: String, count: Int) -> some View {
        GroupHeader(title: L10n.text(key), count: count).padding(.horizontal, -18).textCase(nil)
    }

    @ViewBuilder
    private func routineRow(_ routine: RoutineStatus, feed: RoutineFeed, archived: Bool) -> some View {
        NavigationLink {
            RoutineDetailView(projectID: projectID, routine: routine, face: feed.faces?[routine.name])
        } label: {
            HStack(spacing: 10) {
                RoutineIcon(source: routine.icon(feed.faces?[routine.name])).frame(width: 20)
                    .opacity(archived ? 0.6 : 1)
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(routine.displayTitle).font(.system(size: 15, weight: .medium)).lineLimit(1)
                            .foregroundStyle(archived ? .secondary : .primary)
                            .layoutPriority(1)
                        if !archived, let badge = feed.faces?[routine.name]?.connectionBadge() {
                            Spacer(minLength: 4)
                            ConnectionStatusBadge(projectID: projectID, name: routine.name, badge: badge,
                                                  size: 11, identifier: "routine-connection-\(routine.name)")
                        }
                    }
                    Text(routine.summary(feed.faces?[routine.name])).font(.system(size: 13))
                        .foregroundStyle(.secondary).lineLimit(1)
                }
            }.padding(.vertical, 4)
        }
    }

    private func load() async {
        if let read = try? await projectStore.routines(projectID) { feed = read }
    }
}

struct IntegrationsView: View {
    var projectID: String
    @Environment(ProjectStore.self) private var projectStore
    @State private var feed: RoutineFeed?
    @State private var failedLong = false

    var body: some View {
        Group {
            if let feed {
                let integrations = feed.integrations ?? []
                List(integrations) { integration in
                    NavigationLink {
                        IntegrationDetailView(projectID: projectID, integration: integration, feed: feed)
                    } label: {
                        HStack(spacing: 10) {
                            RoutineIcon(source: integration.face.icon ?? "").frame(width: 20)
                            Text(integration.title).font(.system(size: 15, weight: .medium)).lineLimit(1)
                                .layoutPriority(1)
                            if let badge = integration.face.connectionBadge() {
                                Spacer(minLength: 4)
                                ConnectionStatusBadge(
                                    projectID: projectID,
                                    name: integration.loginTarget(in: feed),
                                    badge: badge,
                                    size: 11,
                                    identifier: "integration-connection-\(integration.id)"
                                )
                            }
                        }.padding(.vertical, 4)
                    }
                }
                .listStyle(.plain)
                .overlay {
                    if integrations.isEmpty {
                        Text(L10n.text("desktop.integrations_none")).foregroundStyle(.secondary)
                    }
                }
            } else if failedLong {
                LoadFailedView()
            } else {
                ListSkeleton()
            }
        }
        .navigationTitle(L10n.text("desktop.monitor_integrations"))
        .task { await LoadFailure.keepReading({ await load(); return feed != nil }, long: { failedLong = $0 }) }
        .refreshable { await load() }
    }

    private func load() async {
        if let read = try? await projectStore.routines(projectID) { feed = read }
    }
}

struct IntegrationDetailView: View {
    var projectID: String
    var integration: MonitorIntegration
    var feed: RoutineFeed

    var body: some View {
        let routines = (feed.ingestions ?? []).filter { integration.members.contains($0.name) }
        List {
            Section(L10n.text("desktop.integration_credentials")) {
                if let badge = integration.face.connectionBadge() {
                    ConnectionStatusBadge(projectID: projectID, name: integration.loginTarget(in: feed), badge: badge,
                                          size: 13, identifier: "integration-detail-credentials")
                }
                if let note = integration.face.connection_note, !note.isEmpty {
                    Text(note).font(.system(size: 13)).foregroundStyle(.secondary)
                }
                ForEach(routines) { routine in
                    IntegrationMemberView(projectID: projectID, routine: routine, face: feed.faces?[routine.name], showsResults: false)
                }
            }
            Section(L10n.text("desktop.integration_events")) {
                Text(L10n.text(integration.parts?.events.state == "connected" ? "desktop.integration_active" : "desktop.integration_unavailable"))
                    .font(.system(size: 13)).foregroundStyle(.secondary)
                ForEach(routines) { routine in
                    IntegrationMemberView(projectID: projectID, routine: routine, face: feed.faces?[routine.name], showsResults: true)
                }
            }
            if let tools = integration.parts?.tools {
                Section(L10n.text("desktop.integration_tools")) {
                    Text(L10n.text(tools.state == "connected" ? "desktop.integration_tools_available" : "desktop.integration_unavailable")).font(.system(size: 13)).foregroundStyle(.secondary)
                    ForEach(tools.items ?? [], id: \.self) { tool in
                        Text(tool).font(.system(size: 13, design: .monospaced))
                    }
                }
            }
        }.listStyle(.plain).navigationTitle(integration.title)
    }
}

private struct IntegrationMemberView: View {
    var projectID: String
    var routine: RoutineStatus
    var face: RoutineFace?
    var showsResults: Bool
    @Environment(ProjectStore.self) private var projectStore
    @State private var detail: RoutineDetail?
    @State private var failed = false

    var body: some View {
        Section {
            NavigationLink {
                RoutineDetailView(projectID: projectID, routine: routine, face: face)
            } label: {
                HStack(spacing: 10) {
                    RoutineIcon(source: routine.icon(face)).frame(width: 20)
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(routine.displayTitle).font(.system(size: 15, weight: .medium)).lineLimit(1)
                                .layoutPriority(1)
                            if let badge = face?.connectionBadge() {
                                Spacer(minLength: 4)
                                ConnectionStatusBadge(projectID: projectID, name: routine.name, badge: badge,
                                                      size: 11, identifier: "routine-connection-\(routine.name)")
                            }
                        }
                        Text(routine.summary(face))
                            .font(.system(size: 13)).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
            }
            if showsResults {
                if let detail {
                if detail.results.isEmpty {
                    Text(L10n.text("desktop.ingestion_woke_none")).foregroundStyle(.secondary)
                }
                ForEach(Array(detail.results.prefix(3))) { event in
                    VStack(alignment: .leading, spacing: 5) {
                        MarkdownText(text: event.text)
                        Text(RoutineTime.relative(event.at)).font(.caption).foregroundStyle(.secondary)
                    }
                }
            } else if failed {
                Button(L10n.text("desktop.k_retry")) { Task { await load() } }
            } else {
                ProgressView()
            }
            }
        }.task { if showsResults { await load() } }
    }

    private func load() async {
        do { detail = try await projectStore.routine(projectID, name: routine.name); failed = false }
        catch { failed = true }
    }
}

struct RoutineDetailView: View {
    var projectID: String
    var routine: RoutineStatus
    @State var face: RoutineFace?
    @Environment(ProjectStore.self) private var projectStore
    @State private var detail: RoutineDetail?
    @State private var failedLong = false
    @State private var actionFailed = false
    @State private var stopping = false
    @State private var confirmStop = false
    @State private var implementation = false
    @State private var channel = false
    @State private var loadingOlder = false
    @State private var showHistory = false

    var body: some View {
        Group {
            if let detail {
                List {
                    if let badge = face?.connectionBadge() {
                        Section(L10n.text("desktop.connection_label")) {
                            ConnectionStatusBadge(projectID: projectID, name: routine.name, badge: badge,
                                                  size: 13, identifier: "routine-detail-connection")
                            if let note = face?.connection_note, !note.isEmpty {
                                Text(note).font(.system(size: 13)).foregroundStyle(.secondary)
                            }
                        }
                    }
                    Section(L10n.text("desktop.ingestion_watches")) {
                        Text(detail.status.purpose(face))
                    }
                    Section(L10n.text("desktop.routine_when")) {
                        Text(detail.status.schedule(face))
                        if face?.state != "retired", let health = detail.status.health, ["down", "degraded", "suspicious"].contains(health) {
                            Text(L10n.text("desktop.ingestion_\(health)")).foregroundStyle(.secondary)
                        }
                    }
                    Section(L10n.text("desktop.ingestion_recent_catches")) {
                        if (detail.events ?? []).isEmpty && (detail.status.runs ?? []).isEmpty {
                            Text(L10n.text("desktop.ingestion_woke_none")).foregroundStyle(.secondary)
                        }
                        ForEach(Array(detail.results.prefix(showHistory ? detail.results.count : 5))) { event in
                            VStack(alignment: .leading, spacing: 5) {
                                MarkdownText(text: event.text)
                                if let more = event.detail, more != event.text, !more.isEmpty {
                                    DisclosureGroup(L10n.text("desktop.ingestion_tab_events")) { MarkdownText(text: more) }
                                }
                                Text(RoutineTime.relative(event.at)).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        if !showHistory && (detail.results.count > 5 || detail.more == true) {
                            Button(L10n.text("desktop.ingestion_see_all")) { showHistory = true }
                        }
                        if showHistory && detail.more == true {
                            Button(L10n.text("desktop.routine_older")) { Task { await older() } }.disabled(loadingOlder)
                        }
                    }
                    Section {
                        Button(L10n.text("desktop.routine_edit")) { channel = true }
                        if face?.state == "active" {
                            Button(L10n.text(stopping ? "desktop.routine_stopping" : "desktop.ingestion_stop"), role: .destructive) { confirmStop = true }
                                .disabled(stopping)
                        } else if face?.state == "retired" {
                            Text(L10n.text("desktop.ingestion_stopped")).foregroundStyle(.secondary)
                        }
                        if actionFailed { Text(L10n.text("desktop.routine_action_failed")).foregroundStyle(.secondary) }
                    }
                    Section {
                        DisclosureGroup(L10n.text("desktop.ingestion_implementation"), isExpanded: $implementation) {
                            if let script = face?.script, !script.isEmpty {
                                Text(script).font(.system(.caption, design: .monospaced)).textSelection(.enabled)
                            }
                            Text(([detail.status.output ?? ""] + (detail.status.logs ?? [])).joined(separator: "\n"))
                                .font(.system(.caption, design: .monospaced)).textSelection(.enabled)
                        }
                    }
                }.listStyle(.plain)
            } else if failedLong {
                LoadFailedView()
            } else { ThreadSkeleton() }
        }
        .navigationTitle(routine.displayTitle)
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(L10n.text("desktop.ingestion_stop_confirm"), isPresented: $confirmStop, titleVisibility: .visible) {
            Button(L10n.text("desktop.ingestion_stop_yes"), role: .destructive) { Task { await stop() } }
        }
        .sheet(isPresented: $channel, onDismiss: { Task { await load() } }) {
            RoutineChannelView(projectID: projectID, draft: L10n.text("desktop.routine_edit_prompt", values: ["name": routine.displayTitle]))
        }
        // FEN-764: a failed first read is tried again by itself behind the skeleton.
        .task { await LoadFailure.keepReading({ await load(); return detail != nil }, long: { failedLong = $0 }) }
        .refreshable { await load() }
    }

    private func load() async {
        do {
            let read = try await projectStore.routine(projectID, name: routine.name)
            detail = read
            if let loadedFace = read.face {
                face = loadedFace
            } else if face != nil {
                let legacy = try await projectStore.routines(projectID)
                face = legacy.faces?[routine.name] ?? face
            }
        } catch {}
    }

    private func stop() async {
        stopping = true; actionFailed = false
        defer { stopping = false }
        do { try await projectStore.stopRoutine(projectID, name: routine.name); await load() }
        catch { actionFailed = true }
    }

    private func older() async {
        guard let before = detail?.events?.map(\.id).min() else { return }
        loadingOlder = true
        defer { loadingOlder = false }
        do {
            let page = try await projectStore.routine(projectID, name: routine.name, before: before)
            let seen = Set(detail?.events?.map(\.id) ?? [])
            detail?.events = (detail?.events ?? []) + (page.events ?? []).filter { !seen.contains($0.id) }
            detail?.more = page.more
        } catch { actionFailed = true }
    }
}

struct ChannelReplyQuote: Equatable {
    var messageID: Int?
    var body: String

    init(message: RoutineMessage) {
        self.messageID = message.id
        self.body = FormResponseText.readable(message.body ?? "")
    }

    init(text: String) {
        self.messageID = nil
        self.body = text
    }
}

struct RoutineChannelView: View {
    @FocusState private var composerFocused: Bool
    var projectID: String
    @State var draft: String
    @Environment(ProjectStore.self) private var projectStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var channel: RoutineChannel?
    @State private var replying: ChannelReplyQuote?
    @State private var failed = false
    @State private var busy = false
    @State private var hasOlder = false
    @State private var loadingOlder = false
    @State private var expandedReopenMessages: Set<Int> = []
    @AppStorage(NotificationPrefs.notifyKey) private var notifyRequest = true
    @AppStorage(NotificationPrefs.messageSoundKey) private var messageSound = true

    init(projectID: String, draft: String = "", initialQuote: ChannelReplyQuote? = nil) {
        self.projectID = projectID
        _draft = State(initialValue: draft)
        _replying = State(initialValue: initialQuote)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 20) {
                    if hasOlder {
                        Button(L10n.text("desktop.routine_older")) { Task { await older() } }.disabled(loadingOlder)
                    }
                    ForEach(RoutineChannel.visibleMessages(channel?.messages ?? [])) { message in
                        VStack(alignment: .leading, spacing: 8) {
                            if let quote = message.quote {
                                Text(channelPlainText(quote.body ?? "")).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                            }
                            Text(message.agent == true ? "Fennec" : projectStore.shownAuthor(message.author))
                                .font(.caption).foregroundStyle(.secondary)
                            if let proposal = message.proposal, proposal.isRoutine, let routine = proposal.watcher {
                                Text(routine.displayTitle).fontWeight(.medium)
                            }
                            if let summary = message.reopenSummaryLayout(projectKey: projectKey) {
                                reopenSummaryView(message.id, summary)
                            } else if message.form?.fields?.count != 1 || message.form?.fields?.first?.label.trimmingCharacters(in: .whitespacesAndNewlines) != message.body?.trimmingCharacters(in: .whitespacesAndNewlines) {
                                MarkdownText(text: FormResponseText.readable(message.body ?? "")).textSelection(.enabled)
                            }
                            ChannelMessageImages(projectID: projectID, message: message)
                            if let form = message.form {
                                MessageFormView(projectID: projectID, messageID: message.id, form: form, refresh: { await load() }, returnFocus: { composerFocused = true }, screenEnded: message.screenEndedLabel)
                            }
                            if let proposal = message.proposal, proposal.isRoutine || proposal.isDecision {
                                proposalActions(message.id, proposal)
                            }
                            if let ended = message.screenEndedLabel, message.proposal == nil, message.form == nil || ["pending", "closed"].contains(message.form?.state) {
                                HStack {
                                    Spacer()
                                    Text(ended).font(.caption).foregroundStyle(.secondary)
                                }.accessibilityIdentifier("screen-ended-\(message.id)")
                            }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                            .onAppear { Telemetry.shared.reply("client_reply_displayed", traces: message.traces ?? []) }
                            .padding(message.form?.kind == "form" ? 16 : 0)
                            .background(message.form?.kind == "form" ? Theme.formSurface : .clear, in: RoundedRectangle(cornerRadius: 24))
                            .contentShape(Rectangle())
                            .contextMenu {
                                Button { replying = ChannelReplyQuote(message: message); composerFocused = true } label: {
                                    Label(L10n.text("desktop.main_quote_reply"), systemImage: "arrowshape.turn.up.left")
                                }
                                Button { UIPasteboard.general.string = channelPlainText(message.body ?? "") } label: {
                                    Label(L10n.text("desktop.context_copy_text"), systemImage: "doc.on.doc")
                                }
                                ForEach(channelLinks(FormResponseText.readable(message.body ?? "")), id: \.self) { link in
                                    Button { UIPasteboard.general.url = link } label: {
                                        Label(L10n.text("desktop.context_copy_link"), systemImage: "link")
                                    }
                                }
                                ForEach((message.attachments ?? []).filter { $0.media_type?.hasPrefix("image/") == true }) { image in
                                    Button {
                                        Task {
                                            do {
                                                let data = try await projectStore.imageData(image)
                                                guard let decoded = UIImage(data: data) else { failed = true; return }
                                                UIPasteboard.general.image = decoded
                                            } catch { failed = true }
                                        }
                                    } label: {
                                        Label(L10n.text("desktop.context_copy_image"), systemImage: "photo")
                                    }
                                }
                            }
                    }
                    if channel?.working == true { ProgressView() }
                    if failed {
                        Button(L10n.text("desktop.k_retry")) { Task { await load() } }
                        Text(L10n.text("desktop.routine_action_failed")).font(.caption).foregroundStyle(.secondary)
                    }
                }.padding()
            }
            .defaultScrollAnchor(.bottom)
            .safeAreaInset(edge: .bottom) {
                VStack(spacing: 6) {
                if let replying {
                    HStack {
                        Text(channelPlainText(replying.body)).font(.caption).lineLimit(2)
                        Spacer()
                        Button { self.replying = nil } label: { Image(systemName: "xmark") }
                            .accessibilityLabel(L10n.text("desktop.cancel"))
                    }.padding(.horizontal)
                }
                HStack(alignment: .bottom) {
                    TextField(L10n.text("desktop.routine_message"), text: $draft, axis: .vertical).lineLimit(1...6)
                        .accessibilityIdentifier("owner-channel-composer")
                        .focused($composerFocused).tint(.primary)
                    Button { Task { await send() } } label: { Image(systemName: "arrow.up") }
                        .buttonStyle(.bordered).disabled(busy || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        .accessibilityLabel(L10n.text("desktop.send"))
                        .accessibilityIdentifier("owner-channel-send")
                }.padding().background(.bar)
                }
            }
            .navigationTitle(L10n.text("desktop.routine_channel"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .topBarTrailing) { Button(L10n.text("desktop.routine_close")) { dismiss() } } }
            .onAppear {
                if replying != nil {
                    composerFocused = true
                }
            }
            .task(id: scenePhase) {
                guard scenePhase == .active else { return }
                repeat {
                    await load()
                    do { try await Task.sleep(for: .seconds(4)) } catch { return }
                } while !Task.isCancelled
            }
        }
    }

    private var projectKey: String {
        projectStore.projects.first(where: { $0.id == projectID })?.key ?? ""
    }

    @ViewBuilder private func reopenSummaryView(_ messageID: Int, _ summary: ReopenSummaryLayout) -> some View {
        let expanded = expandedReopenMessages.contains(messageID)
        let toggleLabel: String = if expanded {
            L10n.text("desktop.reopen_summary_less")
        } else if summary.rows.count == 1 {
            L10n.text("desktop.reopen_summary_one")
        } else {
            L10n.text("desktop.reopen_summary_more", values: ["n": "\(summary.rows.count)"])
        }

        if !summary.lead.isEmpty {
            MarkdownText(text: summary.lead).textSelection(.enabled)
        }
        VStack(alignment: .leading, spacing: 4) {
            if expanded {
                ForEach(summary.rows) { row in
                    let status = projectStore.requests[projectID]?.first(where: { $0.number == row.number })?.status
                    HStack(spacing: 8) {
                        HStack(spacing: 6) {
                            Text(row.reference)
                                .font(.subheadline.weight(.medium))
                                .underline()
                                .fixedSize(horizontal: true, vertical: false)
                            if !row.summary.isEmpty {
                                Text(row.summary)
                                    .font(.subheadline)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        if status == nil || status == "resolved" {
                            Button(L10n.text("desktop.reopen")) {
                                Task { await projectStore.reopen(projectID, row.number) }
                            }
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 3)
                            .contentShape(Capsule())
                            .buttonStyle(.plain)
                            .disabled(busy)
                        } else {
                            Text(L10n.text("desktop.ingestion_a_reopen"))
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.secondary)
                        }
                    }
                    .frame(minHeight: 24)
                }
            }
            HStack {
                Spacer()
                Button(toggleLabel) {
                    withAnimation(.easeInOut(duration: 0.15)) {
                        if expandedReopenMessages.contains(messageID) {
                            expandedReopenMessages.remove(messageID)
                        } else {
                            expandedReopenMessages.insert(messageID)
                        }
                    }
                }
                .font(.caption.weight(.medium))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .contentShape(Capsule())
                .buttonStyle(.plain)
            }
            .padding(.top, expanded ? 2 : 0)
        }
        if !summary.tail.isEmpty {
            MarkdownText(text: summary.tail).textSelection(.enabled)
        }
    }

    @ViewBuilder private func proposalActions(_ id: Int, _ proposal: RoutineProposal) -> some View {
        HStack {
            Spacer()
            if proposal.state == "pending" {
                Button(L10n.text(proposal.isActionDecision ? "desktop.decision_action_later" : proposal.isDecision ? "desktop.decision_decline" : proposal.action == "retire" ? "desktop.watcher_keep" : "desktop.watcher_reject")) {
                    Task { await decide(id, "reject") }
                }.buttonStyle(.plain).disabled(busy)
                Button {
                    Task { await decide(id, "approve") }
                } label: {
                    Label(L10n.text(proposal.isActionDecision ? "desktop.decision_action_done" : proposal.isDecision ? "desktop.decision_approve" : proposal.action == "retire" ? "desktop.watcher_retire" : "desktop.watcher_approve"), systemImage: "checkmark")
                        .font(.system(size: 14, weight: .medium)).padding(.horizontal, 16).frame(height: 36)
                }.buttonStyle(.plain).glassEffect(.regular.interactive(), in: Capsule()).disabled(busy)
            } else if proposal.isDecision && proposal.state == "approved" {
                // FEN-545 / FEN-571: "✓ Approved FEN-n" or "✓ Done FEN-n".
                let doneKey = proposal.isActionDecision ? "desktop.resolved" : "desktop.proposal_approved"
                Text("✓ " + L10n.text(doneKey) + ((proposal.decision?.ref).map { " " + $0 } ?? ""))
                    .font(.caption).foregroundStyle(.secondary)
            } else if proposal.state != "started" {
                Text(L10n.text(proposal.isDecision ? decisionKey(proposal) : stateKey(proposal.state))).font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func decisionKey(_ proposal: RoutineProposal) -> String {
        switch proposal.state {
        case "rejected": proposal.isActionDecision ? "desktop.decision_action_deferred" : "desktop.decision_declined"
        case "closed": proposal.isActionDecision ? "desktop.decision_action_closed" : "desktop.decision_closed"
        default: "desktop.watcher_superseded"
        }
    }

    private func stateKey(_ state: String?) -> String {
        switch state {
        case "approved", "auto": "desktop.proposal_approved"
        case "rejected": "desktop.proposal_rejected"
        case "stopped": "desktop.ingestion_stopped"
        default: "desktop.watcher_superseded"
        }
    }

    private func load() async {
        let span = channel == nil ? Telemetry.shared.begin(.channelOpen) : nil
        do {
            let page = try await projectStore.routineChannel(projectID)
            if channel == nil { hasOlder = page.older == true }
            merge(page)
            failed = false
            Telemetry.shared.finish(span)
        }
        catch {
            Telemetry.shared.finish(span, error: error)
            failed = true
        }
    }

    private func merge(_ page: RoutineChannel, isOlder: Bool = false) {
        let triggeredAt = DispatchTime.now()
        let isInitial = (channel == nil)
        var messages = Dictionary((channel?.messages ?? []).map { ($0.id, $0) }, uniquingKeysWith: { _, newer in newer })
        for message in page.messages ?? [] { messages[message.id] = message }
        let sorted = messages.values.sorted { $0.id < $1.id }
        channel = RoutineChannel(messages: sorted, working: page.working, older: hasOlder)
        if !isOlder {
            NotificationSound.shared.playIfNeeded(
                project: projectID,
                messages: sorted,
                isInitialLoad: isInitial,
                enabled: notifyRequest && messageSound,
                triggeredAt: triggeredAt
            )
        }
    }

    private func older() async {
        guard let before = channel?.messages?.map(\.id).min() else { return }
        loadingOlder = true
        defer { loadingOlder = false }
        do {
            let page = try await projectStore.routineChannel(projectID, before: before)
            hasOlder = page.older == true
            merge(page, isOlder: true)
        } catch { failed = true }
    }

    private func send() async {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !busy else { return }
        busy = true
        defer { busy = false }
        do {
            try await projectStore.sendRoutineMessage(
                projectID,
                text: text,
                quote: replying?.messageID,
                quoteText: replying?.messageID == nil ? replying?.body : nil
            )
            draft = ""
            replying = nil
            await load()
        }
        catch { failed = true }
    }

    private func decide(_ id: Int, _ decision: String) async {
        busy = true
        defer { busy = false }
        do { try await projectStore.decideRoutine(projectID, message: id, decision: decision); await load() }
        catch { failed = true }
    }
}

@MainActor func channelPlainText(_ source: String) -> String {
    MarkdownBlock.blocks(FormResponseText.readable(source)).map { block in
        switch block {
        case .paragraph(let text), .heading(_, let text), .quote(let text):
            return String(MarkdownBlock.inline(text).characters)
        case .code(let text), .mermaid(let text): return text
        case .list(let items): return items.map { String(MarkdownBlock.inline($0.text).characters) }.joined(separator: "\n")
        case .table(let header, _, let rows):
            return ([header] + rows).map { row in row.map { String(MarkdownBlock.inline($0).characters) }.joined(separator: "\t") }.joined(separator: "\n")
        case .rule: return ""
        }
    }.filter { !$0.isEmpty }.joined(separator: "\n")
}

/// Building an NSDataDetector costs far more than a scan, and menus call this
/// once per row; NSDataDetector is immutable and safe to share (FEN-835).
private let channelLinkDetector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue)

func channelLinks(_ source: String) -> [URL] {
    let links = channelLinkDetector?.matches(in: source, range: NSRange(source.startIndex..., in: source)).compactMap(\.url) ?? []
    var seen = Set<URL>()
    return links.filter { seen.insert($0).inserted }
}

private struct ChannelMessageImages: View {
    var projectID: String
    var message: RoutineMessage
    @Environment(ProjectStore.self) private var projectStore
    @State private var thumbnails: [String: String] = [:]

    private var images: [BoardAttachment] {
        (message.attachments ?? []).map { attachment in
            var image = attachment
            image.thumbnail = thumbnails[image.id] ?? image.thumbnail
            return image
        }
    }

    var body: some View {
        AttachmentThumbnails(attachments: images, trailing: message.agent != true)
            .task(id: "\(projectID)/\(message.id)") {
                guard images.contains(where: { $0.thumbnail?.isEmpty != false }) else { return }
                while !Task.isCancelled {
                    do {
                        thumbnails = try await projectStore.channelThumbnails(projectID, message: message.id)
                        return
                    } catch {
                        do { try await Task.sleep(for: .seconds(5)) } catch { return }
                    }
                }
            }
    }
}

/// FEN-689 / FEN-722: a service's connection status rendered as a right-aligned
/// badge. Actionable states (reauth, disconnected, error) ask Fennec for the
/// service's login screen or authorization link and open the channel; Connected
/// stays quiet so tapping the row opens detail.
private struct ConnectionStatusBadge: View {
    var projectID: String
    var name: String
    var badge: RoutineConnectionBadge
    var size: CGFloat
    var identifier: String
    @Environment(ProjectStore.self) private var projectStore
    @State private var requesting = false
    @State private var failed = false
    @State private var channel = false

    private var pill: some View {
        let style = badgeStyle(state: badge.state, failed: failed)
        // FEN-730: Connected is quiet secondary text with no fill, border or
        // padding; only states that need the person are drawn as a badge.
        return Text(failed ? L10n.text("desktop.connection_login_failed") : badge.text)
            .font(.system(size: size, weight: style.quiet ? .regular : .medium))
            .foregroundStyle(style.foreground)
            .lineLimit(size < 13 ? 1 : nil)
            .padding(.horizontal, style.quiet ? 0 : 7)
            .padding(.vertical, size < 13 ? 2.5 : 4)
            .background(style.background, in: RoundedRectangle(cornerRadius: 5, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 5, style: .continuous)
                    .strokeBorder(style.border, lineWidth: 1)
            )
            .opacity(requesting ? 0.6 : 1)
    }

    var body: some View {
        if badge.actionable {
            Button { Task { await request() } } label: {
                pill
            }
            .buttonStyle(.borderless)
            .disabled(requesting)
            .accessibilityIdentifier(identifier)
            .sheet(isPresented: $channel) {
                RoutineChannelView(projectID: projectID, draft: "")
            }
        } else {
            pill
                .accessibilityIdentifier(identifier)
        }
    }

    private func request() async {
        requesting = true; failed = false
        defer { requesting = false }
        do {
            try await projectStore.requestRoutineLogin(projectID, name: name)
            channel = true
        } catch { failed = true }
    }
}

func badgeStyle(state: String, failed: Bool) -> (foreground: Color, background: Color, border: Color, quiet: Bool) {
    if failed {
        return (.secondary, Color.secondary.opacity(0.12), Color.secondary.opacity(0.35), false)
    }
    switch state {
    case "connected":
        return (.secondary, .clear, .clear, true)
    case "error":
        return (.red, Color.red.opacity(0.10), Color.red.opacity(0.5), false)
    default:
        return (.orange, Color.orange.opacity(0.12), Color.orange.opacity(0.35), false)
    }
}
