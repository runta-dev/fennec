import SwiftUI

struct FormOption: Codable, Identifiable {
    var id: String
    var label: String
}

struct FormField: Codable, Identifiable {
    var id: String
    var label: String
    var kind: String
    var required: Bool?
    var options: [FormOption]?
    var other: Bool?
    var format: String?
    var use: FormSecretUse?
}

struct FormSecretUse: Codable {
    var url: String
    var method: String
    var header: String?
    var prefix: String?
    var json_field: String?
    var body: [String: String]?
}

struct FormValue: Codable {
    var text: String?
    var picks: [String]?
    var other: String?
    var secret_ref: String?
}

struct FormResponse: Codable {
    var values: [String: FormValue]?
    var action: String?
}

struct MessageForm: Codable {
    var kind: String
    var state: String
    var fields: [FormField]?
    var stepwise: Bool?
    var response: FormResponse?
    var session: String?
}

struct MessageFormView: View {
    var projectID: String
    var messageID: Int
    var form: MessageForm
    var refresh: () async -> Void
    @Environment(QueueStore.self) private var queues
    @Environment(\.scenePhase) private var scenePhase
    @State private var values: [String: FormValue] = [:]
    @State private var secrets: [String: String] = [:]
    @State private var step = 0
    @State private var busy = false
    @State private var error = ""
    @State private var submitted = false

    private var fields: [FormField] { form.fields ?? [] }
    private var shownFields: [FormField] {
        if form.stepwise == true { return fields.indices.contains(step) ? [fields[step]] : [] }
        return fields
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if form.state != "pending" || submitted {
                HStack {
                    Spacer()
                    Text("✓ " + settledLabel).font(.caption).foregroundStyle(.secondary)
                }
            } else if !fields.contains(where: { $0.kind == "password" }) {
                ForEach(shownFields) { field in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Text(field.label).fontWeight(.semibold)
                            if field.required == true {
                                Text(L10n.text("desktop.form_required")).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        if field.kind == "single" || field.kind == "multi" {
                            ForEach(Array((field.options ?? []).enumerated()), id: \.element.id) { index, option in
                                Button {
                                    var value = values[field.id] ?? FormValue()
                                    if field.kind == "single" {
                                        value.picks = [option.id]
                                        value.other = nil
                                    } else if value.picks?.contains(option.id) == true {
                                        value.picks?.removeAll { $0 == option.id }
                                    } else {
                                        value.picks = (value.picks ?? []) + [option.id]
                                    }
                                    values[field.id] = value
                                    error = ""
                                    if fields.count == 1 && field.kind == "single" { submit() }
                                } label: {
                                    HStack(alignment: .top, spacing: 12) {
                                        Text(String(UnicodeScalar(65 + index)!)).fontWeight(.medium).frame(width: 24)
                                        Text(option.label).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
                                        if values[field.id]?.picks?.contains(option.id) == true { Image(systemName: "checkmark") }
                                    }.padding(.vertical, 9).contentShape(Rectangle())
                                }.buttonStyle(FormRowStyle())
                                Divider()
                            }
                            if field.other == true {
                                TextField(L10n.text("desktop.form_other"), text: Binding(get: { values[field.id]?.other ?? "" }, set: { value in
                                    var current = values[field.id] ?? FormValue()
                                    current.other = value
                                    if field.kind == "single" && !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { current.picks = [] }
                                    values[field.id] = current
                                    error = ""
                                })).textFieldStyle(.roundedBorder).accessibilityIdentifier("form-other-input-" + field.id)
                            }
                        } else if field.kind == "password" {
                            if let target = field.use {
                                Text(L10n.text("desktop.form_secret_use").replacingOccurrences(of: "{destination}", with: target.url)).font(.caption).foregroundStyle(.secondary)
                            }
                            SecureField(field.label, text: Binding(get: { secrets[field.id] ?? "" }, set: { secrets[field.id] = $0 }))
                                .textContentType(.password).autocorrectionDisabled().textInputAutocapitalization(.never)
                                .textFieldStyle(.roundedBorder)
                        } else {
                            TextField(field.label, text: Binding(get: { values[field.id]?.text ?? "" }, set: { values[field.id] = FormValue(text: $0) }))
                                .keyboardType(field.format == "email" ? .emailAddress : field.format == "number" ? .numbersAndPunctuation : .default)
                                .textFieldStyle(.roundedBorder)
                        }
                    }
                }
                if !error.isEmpty { Text(error).font(.caption).foregroundStyle(.secondary) }
                HStack(spacing: 12) {
                    if form.stepwise == true {
                        if step > 0 { Button(L10n.text("desktop.form_back")) { step -= 1; error = "" }.buttonStyle(.plain).accessibilityIdentifier("form-back") }
                        Text("\(step + 1) / \(fields.count)").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    if busy { ProgressView().controlSize(.small) }
                    if form.kind == "task" || form.kind == "decision" {
                        Button(L10n.text(form.kind == "task" ? "desktop.form_cannot" : "desktop.decision_decline")) {
                            submit(action: form.kind == "task" ? "cannot" : "decline")
                        }.buttonStyle(.plain)
                        Button(L10n.text(form.kind == "task" ? "desktop.form_done" : "desktop.decision_approve")) {
                            submit(action: form.kind == "task" ? "done" : "approve")
                        }.buttonStyle(.bordered)
                    } else if form.stepwise == true && step + 1 < fields.count {
                        Button(L10n.text("desktop.form_next")) { advance() }.buttonStyle(.bordered).accessibilityIdentifier("form-next")
                    } else if fields.count != 1 || fields.first?.kind != "single" || fields.first?.other == true {
                        Button(L10n.text("desktop.form_submit")) { submit() }.buttonStyle(.bordered).accessibilityIdentifier("form-submit")
                    }
                }.font(.subheadline.weight(.medium))
            }
        }.disabled(busy)
        .tint(.primary)
        .submitLabel(form.stepwise == true && step + 1 < fields.count ? .next : .send)
        .onSubmit { advance() }
        .onDisappear { secrets.removeAll() }
        .onChange(of: scenePhase) { _, phase in if phase != .active { secrets.removeAll() } }
    }

    private var settledLabel: String {
        if form.state == "closed" { return L10n.text("desktop.decision_closed") }
        let action = form.response?.action
        if action == "done" { return L10n.text("desktop.form_done") }
        if action == "cannot" { return L10n.text("desktop.form_cannot") }
        if action == "approve" { return L10n.text("desktop.proposal_approved") }
        if action == "decline" { return L10n.text("desktop.decision_declined") }
        if fields.count == 1, fields[0].kind == "single", let pick = form.response?.values?[fields[0].id]?.picks?.first,
           let index = fields[0].options?.firstIndex(where: { $0.id == pick }) {
            return L10n.text("desktop.form_selected").replacingOccurrences(of: "{choice}", with: String(UnicodeScalar(65 + index)!))
        }
        return L10n.text("desktop.form_submitted")
    }

    private func valid(_ fields: [FormField]) -> Bool {
        for field in fields {
            let value = values[field.id] ?? FormValue()
            let text = (value.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if field.required == true {
                if field.kind == "password" && (secrets[field.id] ?? "").isEmpty { return false }
                if field.kind == "text" && text.isEmpty { return false }
                if ["single", "multi"].contains(field.kind) && (value.picks ?? []).isEmpty && (value.other ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return false }
            }
            if !text.isEmpty {
                if field.format == "email" && !text.contains("@") { return false }
                if field.format == "number" && Double(text) == nil { return false }
                if field.format == "url", URL(string: text)?.host == nil { return false }
            }
        }
        return true
    }

    private func advance() {
        guard !busy else { return }
        if form.stepwise == true && step + 1 < fields.count {
            if valid(shownFields) { step += 1; error = "" } else { error = L10n.text("desktop.form_invalid") }
        } else {
            submit(action: form.kind == "task" ? "done" : form.kind == "decision" ? "approve" : "")
        }
    }

    private func submit(action: String = "") {
        guard !busy else { return }
        guard valid(fields) else { error = L10n.text("desktop.form_invalid"); return }
        busy = true
        error = ""
        Task {
            defer { busy = false }
            do {
                try await queues.submitForm(projectID, message: messageID, form: form, values: values, secrets: secrets, action: action)
                secrets.removeAll()
                submitted = true
                await refresh()
            } catch { self.error = L10n.text("desktop.form_failed") }
        }
    }
}

private struct FormRowStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.background(configuration.isPressed ? Color.primary.opacity(0.12) : Color.clear)
    }
}

#if DEBUG
extension MessageForm {
    static func preview(_ kind: String?) -> MessageForm? {
        guard let kind else { return nil }
        let options = [FormOption(id: "sg", label: "Singapore"), FormOption(id: "jp", label: kind == "long" ? "Restore the latest backup to a new directory, verify every repository and route the service to the recovered copy without losing existing data. 从备份恢复到新目录，核对仓库后再切换服务，保留现有数据。" : "Tokyo"), FormOption(id: "uk", label: "London")]
        let choice = FormField(id: "region", label: "Choose a region", kind: kind == "multi" || kind == "multi-other" ? "multi" : "single", required: true, options: options, other: ["other", "multi-other", "long", "steps"].contains(kind))
        var fields: [FormField] = []
        switch kind {
        case "single", "multi", "other", "multi-other", "long": fields = [choice]
        case "steps": fields = [choice, FormField(id: "name", label: "Your name", kind: "text", required: true)]
        case "password": fields = [FormField(id: "token", label: "API key", kind: "password", required: true, use: FormSecretUse(url: "https://api.example.com/connect", method: "POST", header: "Authorization", prefix: "Bearer "))]
        case "fields": fields = [FormField(id: "street", label: "Street address", kind: "text", required: true), FormField(id: "city", label: "City", kind: "text", required: true), FormField(id: "postcode", label: "Postal code", kind: "text", required: true)]
        case "task", "decision": break
        default: return nil
        }
        return MessageForm(kind: ["task", "decision"].contains(kind) ? kind : "form", state: "pending", fields: fields, stepwise: kind == "steps")
    }
}
#endif
