import SwiftUI

/// FEN-650: the board's answer to `GET /v1/model_order`.
struct ModelOrderList: Decodable, Equatable {
    struct Option: Decodable, Identifiable, Equatable {
        var provider: String
        var provider_name: String
        var model: String
        var model_name: String
        var id: String { provider }
    }
    struct InUse: Decodable, Equatable {
        var model: String?
    }
    var models: [Option]
    var in_use: InUse?

    /// The models with `providers` first, in that order.
    func ordered(_ providers: [String]) -> ModelOrderList {
        // Stable: the providers not named keep their order, after the others.
        var copy = self
        copy.models = models.enumerated().sorted {
            let a = (providers.firstIndex(of: $0.element.provider) ?? .max, $0.offset)
            let b = (providers.firstIndex(of: $1.element.provider) ?? .max, $1.offset)
            return a < b
        }.map(\.element)
        return copy
    }

    static let demo = ModelOrderList(models: [
        Option(provider: "claude", provider_name: "Claude Code", model: "claude/claude-opus-5-5", model_name: "Claude Opus 5.5"),
        Option(provider: "codex", provider_name: "Codex", model: "codex/gpt-6-astra", model_name: "GPT-6-Astra"),
        Option(provider: "cursor", provider_name: "Cursor", model: "cursor/auto-smart", model_name: "Auto"),
    ], in_use: InUse(model: "claude/claude-opus-5-5"))
}

/// Settings → the models Fennec replies on (FEN-650). Fennec takes the first
/// one that has usage left; dragging a row by its handle changes the order,
/// which is saved on the cloud computer for every project. The model the
/// last reply ran on is marked "In use".
struct ModelOrderSection: View {
    @Environment(ProjectStore.self) private var projectStore
    @State private var list: ModelOrderList?
    @State private var failed = false
    private let rowHeight: CGFloat = 56

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            GroupHeader(title: L10n.text("desktop.model_order")).padding(.horizontal, -18)
                .accessibilityIdentifier("model-order-heading")
            Text(L10n.text("desktop.model_order_detail"))
                .font(.caption2Muted).foregroundStyle(Theme.fg2)
                .padding(.horizontal, 2)
            if let list, !list.models.isEmpty {
                // A List gives the system's drag handles and lift on press.
                List {
                    ForEach(Array(list.models.enumerated()), id: \.element.id) { index, option in
                        row(option, place: index + 1, inUse: option.model == list.in_use?.model)
                            .listRowBackground(Theme.surface)
                            .listRowSeparatorTint(Theme.line)
                            .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 8))
                    }
                    .onMove(perform: move)
                }
                .listStyle(.plain)
                .scrollDisabled(true)
                .scrollContentBackground(.hidden)
                .environment(\.editMode, .constant(.active))
                .frame(height: rowHeight * CGFloat(list.models.count))
                .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(Theme.line))
                .accessibilityIdentifier("model-order-list")
            } else {
                ListCard {
                    ListRow(title: L10n.text(list == nil && !failed ? "desktop.loading" : "desktop.model_order_unavailable"),
                            titleColor: Theme.fg2, showDivider: false)
                }
            }
        }
        .task { await load() }
    }

    private func row(_ option: ModelOrderList.Option, place: Int, inUse: Bool) -> some View {
        HStack(spacing: 10) {
            Text("\(place)").font(.system(size: 13)).foregroundStyle(Theme.fg3).monospacedDigit().frame(width: 14)
            if let kind = AgentKind(launcherID: option.provider) { AgentIcon(agent: kind, size: 20) }
            VStack(alignment: .leading, spacing: 1) {
                Text(option.provider_name).font(.system(size: 15.5)).foregroundStyle(Theme.fg)
                Text(option.model_name).font(.caption2Muted).foregroundStyle(Theme.fg3).lineLimit(1)
            }
            Spacer(minLength: 8)
            if inUse {
                HStack(spacing: 5) {
                    Circle().fill(Theme.working).frame(width: 6, height: 6)
                    Text(L10n.text("desktop.model_in_use")).font(.system(size: 12)).foregroundStyle(Theme.working)
                }
                .padding(.horizontal, 8).padding(.vertical, 3)
                .background(Theme.working.opacity(0.12), in: Capsule())
                .accessibilityIdentifier("model-in-use")
            }
        }
        .frame(height: rowHeight)
    }

    private func load() async {
        do {
            list = try await projectStore.modelOrder()
            failed = false
        } catch {
            failed = list == nil
        }
    }

    private func move(from source: IndexSet, to destination: Int) {
        guard var shown = list else { return }
        shown.models.move(fromOffsets: source, toOffset: destination)
        let previous = list
        list = shown
        let order = shown.models.map(\.provider)
        Task {
            do {
                let saved = try await projectStore.saveModelOrder(order)
                if list?.models.map(\.provider) == order { list = saved }
            } catch {
                if list?.models.map(\.provider) == order { list = previous }
            }
        }
    }
}
