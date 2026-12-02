import SwiftUI

/// 34 Queue settings: the desktop's settings as a grouped list.
struct QueueSettingsView: View {
    @Environment(QueueStore.self) private var queues
    @Environment(SessionStore.self) private var sessions
    @Environment(\.dismiss) private var dismiss
    var projectID: String
    @Binding var path: [QueueRoute]
    @State private var name = ""
    @State private var summary = ""
    @State private var repository = ""
    @State private var confirmDelete = false

    var body: some View {
        if let project = queues.project(projectID) {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    GroupHeader(title: L10n.text("desktop.general")).padding(.horizontal, -18)
                    ListCard {
                        field(L10n.text("desktop.name"), $name) { save(project, ["name": name.trimmingCharacters(in: .whitespaces)]) }
                        ListRow(title: L10n.text("desktop.key")) {
                            Text(project.key).font(.system(size: 15, design: .monospaced)).foregroundStyle(Theme.fg3)
                        }
                        field(L10n.text("desktop.description"), $summary) { save(project, ["description": summary]) }
                        field(L10n.text("desktop.repository"), $repository, last: true, placeholder: "owner/repo") {
                            save(project, ["repository": repository.trimmingCharacters(in: .whitespaces)])
                        }
                    }
                    GroupHeader(title: L10n.text("desktop.queue")).padding(.horizontal, -18)
                    ListCard {
                        Button { path.append(.workers(project.id)) } label: {
                            ListRow(title: L10n.text("desktop.agents")) { trailing(project.workers.filter(\.on).compactMap { $0.kind?.displayName }.joined(separator: ", ")) }
                        }.buttonStyle(.plain)
                        dispatchRows(project)
                    }
                    ListCard {
                        Button { path.append(.knowledge(project.id)) } label: {
                            ListRow(icon: "book", title: L10n.text("desktop.knowledge"), showDivider: false) { trailing("") }
                        }.buttonStyle(.plain)
                    }
                    // FEN-231: the last project can't be deleted.
                    if queues.projects.count > 1 { ListCard {
                        Button { confirmDelete = true } label: {
                            ListRow(icon: "trash", iconColor: Theme.danger, title: L10n.text("desktop.delete_queue"), titleColor: Theme.danger, showDivider: false)
                        }.buttonStyle(.plain)
                        .accessibilityIdentifier("delete-queue")
                    } }
                }
                .padding(16)
            }
            .pageBackground()
            .navigationTitle(L10n.text("desktop.project_settings"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar(.hidden, for: .tabBar)
            .onAppear { name = project.name; summary = project.description ?? ""; repository = project.repository ?? "" }
            .task { await sessions.loadCloudAgentsIfStale() }
            .alert(L10n.text("desktop.delete_queue_title", values: ["name": project.name]), isPresented: $confirmDelete) {
                Button(L10n.text("desktop.delete_queue"), role: .destructive) {
                    Task { if await queues.delete(project.id) { path.removeAll() } }
                }
                Button(L10n.text("desktop.cancel"), role: .cancel) {}
            } message: { Text(L10n.text("desktop.delete_queue_detail")) }
            .queueActionAlert()
        }
    }

    /// FEN-491: one agent for every thread, or several picked by what is
    /// left of each plan among the ones turned on here (#896). The choices
    /// are every agent that can start on the cloud computer.
    @ViewBuilder private func dispatchRows(_ project: BoardProject) -> some View {
        let single = project.singleAgent
        let pool = project.pool
        let agents = sessions.readyAgents + (pool + [single].compactMap { $0 }).filter { !sessions.readyAgents.contains($0) }
        ListRow(title: L10n.text("desktop.dispatch")) {
            Picker("", selection: Binding(
                get: { single != nil },
                set: { one in save(project, ["dispatch": one ? "single" : "multiple"]) }
            )) {
                Text(L10n.text("desktop.dispatch_single")).tag(true)
                Text(L10n.text("desktop.dispatch_multiple")).tag(false)
            }.labelsHidden().tint(Theme.fg2)
        }
        if let single {
            ListRow(title: L10n.text("desktop.agent"), showDivider: false) {
                Picker("", selection: Binding(
                    get: { single },
                    set: { kind in save(project, ["dispatch": "single", "agent": kind.launcherID]) }
                )) {
                    ForEach(agents) { Text($0.displayName).tag($0) }
                }.labelsHidden().tint(Theme.fg2)
            }
        } else {
            ForEach(Array(agents.enumerated()), id: \.element) { index, kind in
                let on = pool.contains(kind)
                ListRow(title: kind.displayName, showDivider: index < agents.count - 1) {
                    Toggle("", isOn: Binding(
                        get: { on },
                        set: { now in
                            let next = now ? pool + [kind] : pool.filter { $0 != kind }
                            guard !next.isEmpty else { return }
                            save(project, ["dispatch": "multiple", "agents": next.map(\.launcherID)])
                        }
                    )).labelsHidden().tint(Theme.accent)
                    // #896: never none; the last one stays on.
                    .disabled(on && pool.count == 1)
                }
            }
        }
    }

    private func trailing(_ text: String) -> some View {
        HStack(spacing: 4) {
            Text(text).lineLimit(1).foregroundStyle(Theme.fg3)
            Image(systemName: "chevron.right").regularIconWeight().font(.system(size: 12)).foregroundStyle(Theme.fg3)
        }
        .font(.system(size: 14))
    }

    private func field(_ title: String, _ value: Binding<String>, last: Bool = false, placeholder: String = "", commit: @escaping () -> Void) -> some View {
        ListRow(title: title, showDivider: !last) {
            TextField(placeholder, text: value)
                .multilineTextAlignment(.trailing)
                .foregroundStyle(Theme.fg2)
                .submitLabel(.done)
                .onSubmit(commit)
                .textInputAutocapitalization(.never)
        }
    }

    private func save(_ project: BoardProject, _ change: [String: Any]) {
        Task {
            if !(await queues.update(project.id, change)) {
                name = project.name; summary = project.description ?? ""; repository = project.repository ?? ""
            }
        }
    }
}

/// 35 The queue's agents, in order; the first enabled one takes new requests.
struct QueueWorkersView: View {
    @Environment(QueueStore.self) private var queues
    var projectID: String

    var body: some View {
        if let project = queues.project(projectID) {
            List {
                Section {
                    ForEach(Array(project.workers.enumerated()), id: \.offset) { index, worker in
                        HStack(spacing: 12) {
                            if let kind = worker.kind { AgentIcon(agent: kind, size: 24) }
                            VStack(alignment: .leading, spacing: 1) {
                                Text(worker.kind?.displayName ?? worker.agent).font(.system(size: 15.5))
                                Text(worker.model.isEmpty ? L10n.text("desktop.default_model") : worker.model)
                                    .font(.caption2Muted).foregroundStyle(Theme.fg3)
                            }
                            Spacer()
                            Toggle("", isOn: Binding(get: { worker.on }, set: { on in
                                var workers = project.workers
                                workers[index].on = on
                                guard workers.contains(where: \.on) else { return }
                                Task { await queues.setWorkers(project.id, workers) }
                            }))
                            .labelsHidden().tint(Theme.accent)
                        }
                        .listRowBackground(Theme.surface)
                    }
                    .onMove { from, to in
                        var workers = project.workers
                        workers.move(fromOffsets: from, toOffset: to)
                        Task { await queues.setWorkers(project.id, workers) }
                    }
                    .onDelete { offsets in
                        var workers = project.workers
                        workers.remove(atOffsets: offsets)
                        guard workers.contains(where: \.on) else { return }
                        Task { await queues.setWorkers(project.id, workers) }
                    }
                } footer: {
                    Text(L10n.text("desktop.agents_hint")).font(.system(size: 12.5)).foregroundStyle(Theme.fg3)
                }
                Section {
                    Menu {
                        ForEach(AgentKind.allCases.filter { kind in !project.workers.contains { $0.agent == kind.launcherID } }) { kind in
                            Button { Task { await queues.setWorkers(project.id, project.workers + [BoardWorker(agent: kind.launcherID)]) } } label: {
                                Label { Text(kind.displayName) } icon: { AgentIcon(agent: kind, size: 20) }
                            }
                        }
                    } label: { Label { Text(L10n.text("desktop.add_worker")) } icon: { Image(systemName: "plus").regularIconWeight() }.foregroundStyle(Theme.accent) }
                    .disabled(project.workers.count >= 12)
                    .listRowBackground(Theme.surface)
                }
            }
            .scrollContentBackground(.hidden)
            .pageBackground()
            .environment(\.editMode, .constant(.active))
            .navigationTitle(L10n.text("desktop.agents"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar(.hidden, for: .tabBar)
            .queueActionAlert()
        }
    }
}

/// 36 New queue.
struct NewQueueSheet: View {
    @Environment(QueueStore.self) private var queues
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var key = ""
    @State private var keyEdited = false
    @State private var repository = ""
    @State private var org = ""
    @State private var agent = AgentKind.claudeCode
    @State private var creating = false

    var body: some View {
        let orgs = Array(Set(queues.projects.compactMap(\.org).filter { !$0.isEmpty })).sorted()
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    ListCard {
                        ListRow(title: L10n.text("desktop.name")) {
                            TextField("", text: $name).multilineTextAlignment(.trailing)
                                .onChange(of: name) { _, v in if !keyEdited { key = Self.suggestKey(v) } }
                                .accessibilityIdentifier("new-queue-name")
                        }
                        ListRow(title: L10n.text("desktop.key")) {
                            TextField("", text: Binding(get: { key }, set: { key = String($0.uppercased().filter { $0.isASCII && ($0.isLetter || $0.isNumber) }.prefix(6)); keyEdited = true }))
                                .multilineTextAlignment(.trailing).font(.system(size: 15, design: .monospaced))
                                .textInputAutocapitalization(.characters)
                        }
                        ListRow(title: L10n.text("desktop.repository"), showDivider: !orgs.isEmpty || true) {
                            TextField(L10n.text("ios.repository_optional"), text: $repository).multilineTextAlignment(.trailing)
                                .textInputAutocapitalization(.never).autocorrectionDisabled()
                        }
                        if orgs.count > 0 {
                            ListRow(title: L10n.text("desktop.organization")) {
                                Picker("", selection: $org) {
                                    Text("—").tag("")
                                    ForEach(orgs, id: \.self) { Text($0).tag($0) }
                                }.labelsHidden().tint(Theme.fg2)
                            }
                        }
                        ListRow(title: L10n.text("desktop.default_agent"), showDivider: false) {
                            Picker("", selection: $agent) {
                                ForEach(AgentKind.allCases) { Text($0.displayName).tag($0) }
                            }.labelsHidden().tint(Theme.fg2)
                        }
                    }
                    if !key.isEmpty {
                        Text(L10n.text("desktop.key_hint", values: ["key": key])).font(.system(size: 12.5)).foregroundStyle(Theme.fg3).padding(.horizontal, 4)
                    }
                }
                .padding(16)
            }
            .pageBackground()
            .navigationTitle(L10n.text("desktop.new_project"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(L10n.text("desktop.cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(L10n.text("desktop.create")) {
                        creating = true
                        Task {
                            defer { creating = false }
                            if await queues.create(name: name.trimmingCharacters(in: .whitespaces), key: key,
                                                   repository: repository.trimmingCharacters(in: .whitespaces), org: org, agent: agent.launcherID) != nil {
                                dismiss()
                            }
                        }
                    }
                    .disabled(creating || name.trimmingCharacters(in: .whitespaces).isEmpty)
                    .accessibilityIdentifier("create-queue")
                }
            }
            .queueActionAlert()
        }
        .onAppear { org = queues.selected?.org ?? "" }
    }

    /// Initials of the words, or the first letters: "Errand" → "ERR".
    static func suggestKey(_ name: String) -> String {
        let words = name.uppercased().split { !($0.isASCII && ($0.isLetter || $0.isNumber)) }
        if words.count > 1 { return String(words.compactMap(\.first).prefix(6)) }
        return String((words.first ?? "").prefix(3))
    }
}

/// 37 Knowledge: what agents learned working on the queue.
struct KnowledgeView: View {
    @Environment(QueueStore.self) private var queues
    var projectID: String
    @Binding var path: [QueueRoute]
    @State private var query = ""
    @State private var requested = false

    private static let order = ["decision", "architecture", "glossary", "runbook"]

    var body: some View {
        let concepts = (queues.knowledge[projectID] ?? []).filter {
            query.isEmpty || $0.title.localizedCaseInsensitiveContains(query) || ($0.description ?? "").localizedCaseInsensitiveContains(query)
        }
        // FEN-449: TASTE and GOAL first, in the board's order, under their own header.
        // FEN-454: the taste shared by all projects above them, under its own header.
        let global = concepts.filter { $0.global == true }
        let fixed = concepts.filter { $0.fixed == true && $0.global != true }
        let groups = Dictionary(grouping: concepts.filter { $0.fixed != true }) { ($0.type ?? "").lowercased() }
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 10) {
                if queues.knowledge[projectID] == nil && !queues.knowledgeFailed.contains(projectID) {
                    ListSkeleton().padding(.horizontal, -16)
                } else if concepts.isEmpty && !queues.knowledgeFailed.contains(projectID) && (queues.knowledgeNext[projectID] ?? 0) == 0 {
                    Text(L10n.text("desktop.nothing_here")).font(.rowBody).foregroundStyle(Theme.fg2).padding(.top, 30)
                }
                if !global.isEmpty {
                    GroupHeader(title: L10n.text("desktop.k_global"), count: global.count).padding(.horizontal, -18)
                    ListCard {
                        ForEach(Array(global.enumerated()), id: \.element.id) { index, concept in
                            Button { path.append(.concept(projectID, concept.id)) } label: {
                                ListRow(title: concept.title, subtitle: L10n.text("desktop.k_global_note"), showDivider: index < global.count - 1)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                if !fixed.isEmpty {
                    GroupHeader(title: L10n.text(global.isEmpty ? "desktop.k_fixed" : "desktop.k_project_fixed"), count: fixed.count).padding(.horizontal, -18)
                    ListCard {
                        ForEach(Array(fixed.enumerated()), id: \.element.id) { index, concept in
                            Button { path.append(.concept(projectID, concept.id)) } label: {
                                ListRow(title: concept.title, subtitle: concept.description, showDivider: index < fixed.count - 1)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                ForEach(groups.keys.sorted { (Self.order.firstIndex(of: $0) ?? 9, $0) < (Self.order.firstIndex(of: $1) ?? 9, $1) }, id: \.self) { type in
                    let items = (groups[type] ?? []).sorted { ($0.status == "deprecated" ? 1 : 0, $0.title) < ($1.status == "deprecated" ? 1 : 0, $1.title) }
                    GroupHeader(title: Self.typeLabel(type), count: items.count).padding(.horizontal, -18)
                    ListCard {
                        ForEach(Array(items.enumerated()), id: \.element.id) { index, concept in
                            Button { path.append(.concept(projectID, concept.id)) } label: {
                                ListRow(title: concept.title, subtitle: concept.description, showDivider: index < items.count - 1)
                                    .opacity(concept.status == "deprecated" ? 0.5 : 1)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                if queues.knowledgeFailed.contains(projectID) {
                    KnowledgeFailure(message: "desktop.k_list_failed") {
                        await queues.loadKnowledge(projectID, more: queues.knowledgeRetryMore.contains(projectID))
                    }
                } else if let next = queues.knowledgeNext[projectID], next > 0 {
                    ListSkeleton().padding(.horizontal, -16)
                        .task(id: next) { await queues.loadKnowledge(projectID, more: true) }
                }
            }
            .padding(16)
        }
        .pageBackground()
        .searchable(text: $query)
        .navigationTitle(L10n.text("desktop.knowledge"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.hidden, for: .tabBar)
        .task {
            guard !requested else { return }
            requested = true
            await queues.loadKnowledge(projectID)
        }
    }

    static func typeLabel(_ type: String) -> String {
        switch type.lowercased() {
        case "decision": L10n.text("desktop.section_decisions")
        case "architecture": L10n.text("desktop.section_architecture")
        case "glossary": L10n.text("desktop.section_glossary")
        case "runbook": L10n.text("desktop.section_runbooks")
        default: type.capitalized
        }
    }
}

/// 37b One knowledge entry.
struct ConceptView: View {
    @Environment(QueueStore.self) private var queues
    var projectID: String
    var conceptID: String
    @Binding var path: [QueueRoute]

    var body: some View {
        let concept = queues.knowledgeNote(projectID, conceptID)
        ScrollView {
            if queues.knowledgeNoteFailed.contains("\(projectID)/\(conceptID)") {
                KnowledgeFailure(message: "desktop.k_open_failed") {
                    await queues.loadKnowledgeNote(projectID, conceptID)
                }.padding(16)
            } else if let concept {
                VStack(alignment: .leading, spacing: 12) {
                    Text(concept.title).font(.system(size: 22, weight: .semibold))
                    HStack(spacing: 6) {
                        pill(KnowledgeView.typeLabel(concept.type ?? ""))
                        if let status = concept.status, !status.isEmpty { pill(status.capitalized) }
                    }
                    if let by = concept.generated_by, !by.isEmpty {
                        Text("\(L10n.text("desktop.written_by")) \(ActorName.display(by))" + ((concept.sources ?? []).isEmpty ? "" : " · " + (concept.sources ?? []).joined(separator: ", ")))
                            .font(.system(size: 12.5)).foregroundStyle(Theme.fg3)
                    }
                    MarkdownText(text: Self.linked(concept.body ?? ""))
                        .environment(\.openURL, OpenURLAction { url in
                            guard url.scheme == "fennec-concept" else { return .systemAction }
                            let name = (url.host() ?? "") + url.path
                            let target = queues.knowledge[projectID]?.first(where: { $0.id.hasSuffix("/" + name) || $0.id == name })
                            path.append(.concept(projectID, target?.id ?? name))
                            return .handled
                        })
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                ListSkeleton().padding(.top, 16)
            }
        }
        .pageBackground()
        .task(id: conceptID) { await queues.loadKnowledgeNote(projectID, conceptID) }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.hidden, for: .tabBar)
        .toolbar {
            if let concept {
                ToolbarItem(placement: .topBarTrailing) {
                    ShareLink(item: "# \(concept.title)\n\n\(concept.body ?? "")") { Image(systemName: "square.and.arrow.up").regularIconWeight() }
                }
            }
        }
    }

    private func pill(_ text: String) -> some View {
        Text(text).font(.system(size: 11)).foregroundStyle(Theme.fg2)
            .padding(.horizontal, 7).padding(.vertical, 2)
            .background(Theme.surface2, in: Capsule())
    }

    /// [[name]] links between entries become tappable links.
    static func linked(_ body: String) -> String {
        guard let regex = try? NSRegularExpression(pattern: #"\[\[([A-Za-z0-9_./-]+)\]\]"#) else { return body }
        let range = NSRange(body.startIndex..., in: body)
        return regex.stringByReplacingMatches(in: body, range: range, withTemplate: "[$1](fennec-concept://$1)")
    }
}

private struct KnowledgeFailure: View {
    var message: String
    var retry: () async -> Void

    var body: some View {
        VStack(spacing: 12) {
            Text(L10n.text(message)).font(.rowBody).foregroundStyle(Theme.fg2)
            Button(L10n.text("desktop.k_retry")) { Task { await retry() } }
                .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}
