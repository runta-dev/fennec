import Foundation

/// What versions before FEN-1272 kept on the phone under "project" names,
/// moved to the workspace names when the app starts: an update keeps the open
/// workspace, the time zone it reported, each workspace's agent pick and the
/// last list, and the person does nothing.
enum LegacyProjectState {
    static let defaultsKeys = [
        "projects.selected": "workspaces.selected",
        "projects.timeZone": "workspaces.timeZone",
        "newRequestAgentByProject": "newRequestAgentByWorkspace",
    ]

    static func migrate(defaults: UserDefaults = .standard, caches: URL = .cachesDirectory) {
        for (old, new) in defaultsKeys {
            guard let value = defaults.object(forKey: old) else { continue }
            if defaults.object(forKey: new) == nil { defaults.set(value, forKey: new) }
            defaults.removeObject(forKey: old)
        }
        // projects-<environment>.json → workspaces-<environment>.json; the
        // list inside is read under either name (WorkspaceStore.Cached).
        let files = FileManager.default
        for name in (try? files.contentsOfDirectory(atPath: caches.path)) ?? [] where name.hasPrefix("projects-") && name.hasSuffix(".json") {
            let old = caches.appending(path: name)
            let new = caches.appending(path: "workspaces-" + name.dropFirst("projects-".count))
            if files.fileExists(atPath: new.path) {
                try? files.removeItem(at: old)
            } else {
                try? files.moveItem(at: old, to: new)
            }
        }
    }
}
