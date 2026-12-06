import Foundation

enum FormResponseText {
    static func readable(_ body: String) -> String {
        let prefix = "Form response:"
        guard let start = body.firstIndex(where: { !$0.isWhitespace && !$0.isNewline }),
              body[start...].hasPrefix(prefix) else { return body }
        let trimmed = body[start...].trimmingCharacters(in: .whitespacesAndNewlines)
        let payload = trimmed.dropFirst(prefix.count).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let line = payload.components(separatedBy: "\n").first,
              let root = (try? JSONSerialization.jsonObject(with: Data(line.utf8))) as? [String: Any] else {
            return L10n.text("desktop.form_submitted")
        }
        let response = root["response"] as? [String: Any] ?? root
        switch response["action"] as? String {
        case "done": return L10n.text("desktop.form_done")
        case "cannot", "ignored": return L10n.text("desktop.form_ignored")
        default: break
        }
        let fields = root["fields"] as? [[String: Any]] ?? []
        let values = response["values"] as? [String: [String: Any]] ?? [:]
        var answers: [String] = []
        for id in values.keys.sorted() {
            guard let value = values[id] else { continue }
            let field = fields.first { $0["id"] as? String == id }
            // FEN-979: picked options are answers too. Responses carry their
            // fields since FEN-901; older ones have only option ids.
            let options = field?["options"] as? [[String: Any]] ?? []
            let picked = (value["picks"] as? [String] ?? []).compactMap { pick in
                (options.first { $0["id"] as? String == pick }?["label"] as? String)?
                    .trimmingCharacters(in: .whitespacesAndNewlines)
            }.filter { !$0.isEmpty }
            if !picked.isEmpty { answers.append(picked.joined(separator: ", ")) }
            for key in ["text", "other"] {
                guard let raw = value[key] as? String else { continue }
                let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !text.isEmpty else { continue }
                let numericCode = field == nil && (4...10).contains(text.count) && text.allSatisfy { $0.isASCII && $0.isNumber }
                let hint = id.replacingOccurrences(of: "_", with: " ") + " " + (field?["label"] as? String ?? "")
                let label = (field == nil && id == "code") || numericCode ? "verification code" : hint
                let password = field?["kind"] as? String == "password" || !(value["secret_ref"] as? String ?? "").isEmpty
                answers.append(password ? FormAnswer.mask : FormAnswer.shown(label: label, text: text))
            }
        }
        return answers.isEmpty ? L10n.text("desktop.form_submitted") : answers.joined(separator: "\n")
    }
}
