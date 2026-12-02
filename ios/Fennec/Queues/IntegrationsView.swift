import SwiftUI

struct IntegrationsView: View {
    var projectID: String
    @Environment(QueueStore.self) private var queues
    @State private var feed: IntegrationFeed?
    @State private var failed = false
    @State private var adding = false

    var body: some View {
        Group {
            if let feed {
                if feed.integrations.isEmpty {
                    // FEN-555: minimal empty state — no subtitle, no examples, only the add button.
                    VStack(alignment: .leading) {
                        Button(L10n.text("desktop.integration_add")) { adding = true }
                            .buttonStyle(.bordered)
                            .accessibilityIdentifier("integration-add")
                        Spacer()
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                } else {
                    List {
                        ForEach(feed.integrations) { item in
                            NavigationLink {
                                IntegrationDetailView(projectID: projectID, item: item)
                            } label: {
                                HStack(spacing: 10) {
                                    RoutineIcon(source: item.icon, fallback: "link").frame(width: 20)
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(item.title)
                                            .font(.system(size: 15, weight: .medium))
                                            .lineLimit(1)
                                        if let desc = item.description, !desc.isEmpty {
                                            Text(desc)
                                                .font(.system(size: 13))
                                                .foregroundStyle(.secondary)
                                                .lineLimit(1)
                                        }
                                    }
                                }.padding(.vertical, 4)
                            }
                            .accessibilityIdentifier("integration-row-\(item.id)")
                        }
                        Button(L10n.text("desktop.integration_add")) { adding = true }
                            .font(.system(size: 14, weight: .medium))
                            .accessibilityIdentifier("integration-add")
                    }.listStyle(.plain)
                }
            } else if failed {
                VStack(spacing: 12) {
                    Text(L10n.text("desktop.integration_failed"))
                    Button(L10n.text("desktop.k_retry")) { Task { await load() } }
                }
            } else {
                ListSkeleton()
            }
        }
        .navigationTitle(L10n.text("desktop.integrations"))
        .sheet(isPresented: $adding, onDismiss: { Task { await load() } }) {
            RoutineChannelView(projectID: projectID, draft: L10n.text("desktop.integration_add_prompt"))
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        do { feed = try await queues.integrations(); failed = false }
        catch { failed = true }
    }
}

struct IntegrationDetailView: View {
    var projectID: String
    var item: IntegrationItem
    @State private var editing = false

    var body: some View {
        List {
            if let desc = item.description, !desc.isEmpty {
                Section {
                    Text(desc).foregroundStyle(.secondary)
                }
            }
            Section(L10n.text("desktop.integration_status")) {
                Text(item.statusText)
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(statusColor)
                    .accessibilityIdentifier("integration-detail-status")
                if let note = item.status_text, !note.isEmpty {
                    Text(note).font(.system(size: 13)).foregroundStyle(.secondary)
                }
            }
            Section(L10n.text("desktop.integration_routines")) {
                let routines = item.routine_views ?? []
                if routines.isEmpty {
                    Text(L10n.text("desktop.integration_routines_none")).foregroundStyle(.secondary)
                }
                ForEach(routines) { routine in
                    NavigationLink {
                        RoutineDetailView(projectID: routine.project, routine: routine.routineStatus(), face: nil)
                    } label: {
                        HStack(spacing: 10) {
                            RoutineIcon(source: routine.icon).frame(width: 20)
                            VStack(alignment: .leading, spacing: 3) {
                                Text(routine.displayTitle)
                                    .font(.system(size: 15, weight: .medium))
                                    .lineLimit(1)
                                    .foregroundStyle(routine.state == "retired" ? .secondary : .primary)
                                if let summary = routine.summary, !summary.isEmpty {
                                    Text(summary)
                                        .font(.system(size: 13))
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                        }.padding(.vertical, 2)
                    }
                    .accessibilityIdentifier("integration-routine-\(routine.name)")
                }
            }
            Section {
                Button(L10n.text("desktop.integration_edit")) { editing = true }
                    .accessibilityIdentifier("integration-edit")
            }
        }
        .listStyle(.plain)
        .navigationTitle(item.title)
        .navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $editing) {
            RoutineChannelView(projectID: projectID, draft: L10n.text("desktop.integration_edit_prompt", values: ["name": item.title]))
        }
    }

    private var statusColor: Color {
        switch item.status {
        case "connected": return .green
        case "reauth": return .orange
        case "error": return .red
        default: return .secondary
        }
    }
}
