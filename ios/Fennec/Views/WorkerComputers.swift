import FennecCore
import SwiftUI

/// The cloud computer's worker computers and the rest of its tailnet (the
/// Mac panel's Worker computers card), read-only: adding one, removing one
/// and choosing the primary stay on the Mac.
@MainActor
@Observable
final class WorkerComputers {
    /// fennecmobile.WorkerComputer. Every field but id, name and online is
    /// optional: Go leaves out empty ones (omitempty). A device that is not
    /// added (added nil) is the rest of the tailnet.
    struct Worker: Decodable, Identifiable, Equatable {
        var id: String
        var name: String
        var os: String?
        var online: Bool
        var added: Bool?
        var primary: Bool?
        var in_use: [String]?
        var error: String?
        var metrics: Metrics?
    }

    /// tailnet.Metrics: one sample read from the worker over SSH.
    struct Metrics: Decodable, Equatable {
        var os_name: String?
        var os_version: String?
        var cpu_count: Int?
        var cpu_percent: Double?
        var memory_total_bytes: Double?
        var memory_used_bytes: Double?
        var disk_total_bytes: Double?
        var disk_used_bytes: Double?
    }

    private struct State: Decodable {
        var running: Bool
        var workers: [Worker]?
    }

    private(set) var workers: [Worker] = []

    /// Reads the workers at once, then signs in to them for fresh metrics
    /// every 15 seconds until the page goes away (the task is cancelled).
    func watch(_ core: FennecmobileSessions) async {
        await load(core, probe: false)
        while !Task.isCancelled {
            await load(core, probe: true)
            try? await Task.sleep(for: .seconds(15))
        }
    }

    private func load(_ core: FennecmobileSessions, probe: Bool) async {
        let json = await Task.detached { try? goCall { core.workerComputers(probe, error: $0) } }.value
        guard let data = json?.data(using: .utf8), let state = try? JSONDecoder().decode(State.self, from: data) else { return }
        let next = state.running ? state.workers ?? [] : []
        // A quick read has no metrics yet; keep the last sample until a probed one replaces it.
        workers = next.map { worker in
            guard worker.metrics == nil, worker.online, worker.error == nil,
                  let last = workers.first(where: { $0.id == worker.id })?.metrics else { return worker }
            var kept = worker
            kept.metrics = last
            return kept
        }
    }

    /// Example workers for the demo (ReviewDemo) and previews.
    func showDemo() {
        let gib = 1_073_741_824.0
        workers = [
            Worker(id: "studio", name: "mac-studio", os: "macOS", online: true, added: true, primary: true, in_use: ["FEN-412"],
                   metrics: Metrics(os_name: "macOS", os_version: "26.2", cpu_count: 12, cpu_percent: 38.4,
                                    memory_total_bytes: 64 * gib, memory_used_bytes: 21.7 * gib,
                                    disk_total_bytes: 1000 * gib, disk_used_bytes: 412 * gib)),
            Worker(id: "linux", name: "build-linux", os: "linux", online: true, added: true,
                   metrics: Metrics(os_name: "Ubuntu", os_version: "24.04", cpu_count: 16, cpu_percent: 6.1,
                                    memory_total_bytes: 32 * gib, memory_used_bytes: 4.2 * gib,
                                    disk_total_bytes: 500 * gib, disk_used_bytes: 96 * gib)),
            Worker(id: "pc", name: "windows-pc", os: "windows", online: false, added: true),
            Worker(id: "laptop", name: "macbook-pro", os: "macOS", online: true),
            Worker(id: "phone", name: "iphone", os: "iOS", online: false),
        ]
    }
}

struct WorkerComputersCard: View {
    var workers: [WorkerComputers.Worker]

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 10) {
                Image(systemName: "server.rack").regularIconWeight().foregroundStyle(Theme.fg2)
                Text(L10n.text("ui.tailnet_title")).font(.system(size: 15.5, weight: .medium))
                Spacer(minLength: 8)
            }
            .padding(.bottom, 14)
            ForEach(workers) { worker in
                Divider().overlay(Theme.line)
                row(worker).padding(.vertical, 12)
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 16)
        .padding(.bottom, 4)
        .background(Theme.surface, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(Theme.line))
        .accessibilityIdentifier("worker-computers")
    }

    private func row(_ worker: WorkerComputers.Worker) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: icon(worker))
                .regularIconWeight()
                .font(.system(size: 15))
                .foregroundStyle(Theme.fg2)
                .frame(width: 22)
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(worker.name).font(.system(size: 14.5, weight: .medium)).lineLimit(1).truncationMode(.middle)
                    if worker.primary == true {
                        Text(L10n.text("ui.tailnet_primary"))
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(Theme.fg2)
                            .padding(.horizontal, 7).padding(.vertical, 2)
                            .overlay(Capsule().strokeBorder(Theme.line))
                    }
                    Spacer(minLength: 8)
                    HStack(spacing: 5) {
                        Circle().fill(worker.online ? Theme.working : Theme.fg3).frame(width: 6, height: 6)
                        Text(L10n.text(worker.online ? "ui.tailnet_online" : "ui.tailnet_offline"))
                    }
                    .font(.system(size: 12.5))
                    .foregroundStyle(Theme.fg2)
                }
                if let detail = detail(worker) {
                    Text(detail)
                        .font(.system(size: 12.5))
                        .foregroundStyle(worker.error == nil ? Theme.fg2 : Theme.danger)
                        .lineLimit(2)
                }
                if let metrics = worker.metrics {
                    HStack(spacing: 14) {
                        if let cpu = metrics.cpu_percent { stat("cpu", String(format: "%.0f%%", cpu)) }
                        if let used = metrics.memory_used_bytes, let total = metrics.memory_total_bytes, total > 0 {
                            stat("memorychip", "\(gigabytes(used)) / \(gigabytes(total))")
                        }
                        if let used = metrics.disk_used_bytes, let total = metrics.disk_total_bytes, total > 0 {
                            stat("internaldrive", "\(Int((used / total * 100).rounded()))%")
                        }
                    }
                    .font(.system(size: 12.5))
                    .monospacedDigit()
                    .foregroundStyle(Theme.fg2)
                }
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("worker-\(worker.id)")
    }

    /// What the worker is doing, or the problem signing in to it; otherwise its system.
    private func detail(_ worker: WorkerComputers.Worker) -> String? {
        if worker.error != nil { return L10n.text("ui.tailnet_problem") }
        if let refs = worker.in_use, !refs.isEmpty {
            return L10n.text("ui.tailnet_in_use", values: ["refs": refs.joined(separator: ", ")])
        }
        if let name = worker.metrics?.os_name, !name.isEmpty {
            return [name, worker.metrics?.os_version ?? ""].filter { !$0.isEmpty }.joined(separator: " ")
        }
        return systemName(worker.os)
    }

    /// Tailscale's OS name as people write it ("linux" is Linux).
    private func systemName(_ os: String?) -> String? {
        switch os?.lowercased() {
        case nil, "": nil
        case "linux": "Linux"
        case "windows": "Windows"
        case "android": "Android"
        case "macos": "macOS"
        case "ios": "iOS"
        default: os
        }
    }

    private func icon(_ worker: WorkerComputers.Worker) -> String {
        switch (worker.metrics?.os_name ?? worker.os ?? "").lowercased() {
        case "ios", "android": "iphone"
        case let os where os.contains("mac"): worker.name.lowercased().contains("macbook") ? "laptopcomputer" : "macmini"
        case let os where os.contains("windows"): "pc"
        default: "desktopcomputer"
        }
    }

    private func stat(_ icon: String, _ value: String) -> some View {
        HStack(spacing: 4) {
            Image(systemName: icon).regularIconWeight().font(.system(size: 11))
            Text(value)
        }
    }

    private func gigabytes(_ bytes: Double) -> String {
        bytes >= 1_073_741_824 ? String(format: "%.0f GB", bytes / 1_073_741_824) : String(format: "%.0f MB", bytes / 1_048_576)
    }
}
