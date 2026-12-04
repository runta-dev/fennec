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
    var returnFocus: () -> Void = {}
    /// FEN-769: the ended screen's status, after the settled badge.
    var screenEnded: String? = nil
    var sendAnswer: (([String: FormValue], [String: String], String) async throws -> MessageForm)? = nil
    @Environment(ProjectStore.self) private var projectStore
    @Environment(\.scenePhase) private var scenePhase
    @State private var values: [String: FormValue] = [:]
    @State private var secrets: [String: String] = [:]
    @State private var step = 0
    @State private var busy = false
    @State private var error = ""
    @State private var submitted = false
    @State private var closedResponse = false
    @State private var settledResponse: FormResponse?
    @State private var hovered: String?
    @State private var activeField: String?
    @FocusState private var focused: String?

    private var closed: Bool { form.state == "closed" || closedResponse }

    private var fields: [FormField] { form.fields ?? [] }
    private var shownFields: [FormField] {
        if form.stepwise == true && !closed { return fields.indices.contains(step) ? [fields[step]] : [] }
        return fields
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if (form.state != "pending" && !closed) || submitted {
                // FEN-734: keep what was answered, read-only, above the badge.
                ForEach(fields) { field in submittedAnswer(field) }
                HStack {
                    Spacer()
                    Text("✓ " + settledLabel + (screenEnded.map { " · " + $0 } ?? "")).font(.caption).foregroundStyle(.secondary)
                }
            } else if !fields.contains(where: { $0.kind == "password" }) {
                ForEach(shownFields) { field in
                    VStack(alignment: .leading, spacing: 2) {
                        HStack {
                            Text(field.label).font(.system(size: 16, weight: .semibold))
                            if field.required == true && field.kind != "single" && field.kind != "multi" {
                                Text(L10n.text("desktop.form_required")).font(.caption).foregroundStyle(.secondary)
                            }
                        }.padding(.top, 4).padding(.bottom, field.kind == "multi" ? 2 : 12)
                        if field.kind == "multi" {
                            Text(L10n.text("desktop.form_multi_hint")).font(.system(size: 13)).foregroundStyle(.secondary).padding(.bottom, 12)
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
                                    if field.kind == "single" && (fields.count == 1 || form.stepwise == true) { advance() }
                                } label: {
                                    HStack(alignment: .top, spacing: 10) {
                                        if field.kind == "multi" {
                                            checkbox(selected: values[field.id]?.picks?.contains(option.id) == true)
                                        } else {
                                            letter(index, selected: values[field.id]?.picks?.contains(option.id) == true || hovered == field.id + option.id)
                                        }
                                        Text(option.label).font(.system(size: 15)).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading).padding(.top, 2)
                                    }.padding(.vertical, 8).frame(minHeight: 40).padding(.horizontal, Self.rowInset).contentShape(Rectangle())
                                }.buttonStyle(FormRowStyle()).padding(.horizontal, -Self.rowInset)
                                .accessibilityIdentifier("form-option-" + field.id + "-" + option.id)
                                .accessibilityAddTraits(values[field.id]?.picks?.contains(option.id) == true ? .isSelected : [])
                                .onHover { hovered = $0 ? field.id + option.id : nil }
                            }
                            if field.other == true {
                                HStack(spacing: 10) {
                                    if field.kind == "multi" {
                                        checkbox(selected: !(values[field.id]?.other ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                                    } else {
                                        letter(field.options?.count ?? 0, selected: focused == field.id || !(values[field.id]?.other ?? "").isEmpty)
                                    }
                                    TextField(L10n.text("desktop.form_something_else"), text: Binding(get: { values[field.id]?.other ?? "" }, set: { value in
                                    var current = values[field.id] ?? FormValue()
                                    current.other = value
                                    if field.kind == "single" && !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { current.picks = [] }
                                    values[field.id] = current
                                    error = ""
                                    })).textFieldStyle(.plain).focused($focused, equals: field.id).accessibilityIdentifier("form-other-input-" + field.id)
                                }.padding(.vertical, 8).frame(minHeight: 40).padding(.horizontal, Self.rowInset)
                                    .background(focused == field.id ? Color.primary.opacity(0.06) : .clear, in: RoundedRectangle(cornerRadius: 14))
                                    .contentShape(Rectangle()).onTapGesture { if !closed && !busy { focused = field.id } }
                                    .padding(.horizontal, -Self.rowInset)
                            }
                        } else if field.kind == "password" {
                            if let target = field.use {
                                Text(L10n.text("desktop.form_secret_use").replacingOccurrences(of: "{destination}", with: target.url)).font(.caption).foregroundStyle(.secondary)
                            }
                            SecureField(field.label, text: Binding(get: { secrets[field.id] ?? "" }, set: { secrets[field.id] = $0 }))
                                .textContentType(.password).autocorrectionDisabled().textInputAutocapitalization(.never)
                                .modifier(FormTextBox())
                                .focused($focused, equals: field.id)
                        } else {
                            TextField(field.label, text: Binding(get: { values[field.id]?.text ?? "" }, set: { values[field.id] = FormValue(text: $0) }))
                                .keyboardType(field.format == "email" ? .emailAddress : field.format == "number" ? .numbersAndPunctuation : .default)
                                .modifier(FormTextBox())
                                .focused($focused, equals: field.id)
                        }
                    }
                }
                if closed { Text(L10n.text("desktop.form_closed")).font(.caption).foregroundStyle(.secondary) }
                if !closed && !error.isEmpty { Text(error).font(.caption).foregroundStyle(.secondary) }
                if !closed {
                HStack(spacing: 12) {
                    if form.stepwise == true {
                        if step > 0 { Button(L10n.text("desktop.form_back")) { releaseFocus(); step -= 1; error = "" }.buttonStyle(.plain).accessibilityIdentifier("form-back") }
                        Text("\(step + 1) / \(fields.count)").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    if busy { ProgressView().controlSize(.small) }
                    if form.kind == "task" || form.kind == "decision" {
                        Button(L10n.text(form.kind == "task" ? "desktop.form_ignore" : "desktop.decision_decline")) {
                            submit(action: form.kind == "task" ? "cannot" : "decline")
                        }.buttonStyle(.plain)
                        Button(L10n.text(form.kind == "task" ? "desktop.form_done" : "desktop.decision_approve")) {
                            submit(action: form.kind == "task" ? "done" : "approve")
                        }.buttonStyle(.bordered)
                    } else if shownFields.count != 1 || shownFields.first?.kind != "single" {
                        let next = form.stepwise == true && step + 1 < fields.count
                        let selectedCount = shownFields.filter { $0.kind == "multi" }.reduce(0) { count, field in
                            count + (values[field.id]?.picks?.count ?? 0) + ((values[field.id]?.other ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? 0 : 1)
                        }
                        let ready = valid(shownFields) && !(shownFields.allSatisfy { $0.kind == "multi" } && selectedCount == 0)
                        if shownFields.contains(where: { $0.kind == "multi" }) {
                            Text(L10n.text("desktop.form_selection_count").replacingOccurrences(of: "{count}", with: String(selectedCount)))
                                .font(.system(size: 13)).foregroundStyle(.secondary).accessibilityIdentifier("form-selection-count")
                        }
                        Button { advance() } label: {
                            Image(systemName: next ? "arrow.right" : "arrow.up")
                                .foregroundStyle(ready ? Color.white : Color.secondary.opacity(0.35))
                                .frame(width: 32, height: 32)
                                .background(ready ? Theme.formAccent : Color.primary.opacity(0.06), in: Theme.sendShape())
                        }.buttonStyle(.plain).disabled(!ready)
                            .accessibilityLabel(L10n.text(next ? "desktop.form_next" : "desktop.form_send"))
                            .accessibilityIdentifier(next ? "form-next" : "form-send")
                    }
                }.font(.subheadline.weight(.medium))
                }
            }
        }.font(.system(size: 15)).disabled(busy || closed).opacity(closed ? 0.5 : 1)
        .tint(.primary)
        .submitLabel(form.stepwise == true && step + 1 < fields.count ? .next : .send)
        .onSubmit { advance() }
        .onChange(of: focused) { _, field in
            if let field { activeField = field }
            else if !busy && form.state == "pending" { activeField = nil }
        }
        .onChange(of: form.state) { _, state in if state != "pending" { releaseFocus(restore: activeField != nil); error = "" } }
        .onDisappear { secrets.removeAll() }
        .onChange(of: scenePhase) { _, phase in if phase != .active { secrets.removeAll() } }
    }

    /// FEN-734 #2856: choice rows' inner inset, paid back outside so the
    /// letters stay in line with the title while the pressed/focused fill
    /// reaches past them.
    static let rowInset: CGFloat = 10

    private func letter(_ index: Int, selected: Bool) -> some View {
        Text(String(UnicodeScalar(65 + index)!)).font(.system(size: 13, weight: .medium))
            .foregroundStyle(selected ? Color.white : Color.secondary)
            .frame(width: 24, height: 24)
            .background(selected ? Theme.formAccent : Color.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(selected ? Theme.formAccent : Color.primary.opacity(0.08), lineWidth: 1))
    }

    private func checkbox(selected: Bool) -> some View {
        RoundedRectangle(cornerRadius: 5)
            .fill(selected ? Theme.formAccent : Color.clear)
            .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(selected ? Theme.formAccent : Color.secondary.opacity(0.6), lineWidth: 1))
            .overlay {
                if selected { Image(systemName: "checkmark").font(.system(size: 14, weight: .semibold)).foregroundStyle(.white) }
            }
            .frame(width: 24, height: 24).accessibilityHidden(true)
    }

    @ViewBuilder
    private func submittedAnswer(_ field: FormField) -> some View {
        let value = (form.response ?? settledResponse)?.values?[field.id] ?? FormValue()
        let options = Array((field.options ?? []).enumerated()).filter { value.picks?.contains($0.element.id) == true }
        let other = (value.other ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let typed = field.kind == "password" || !(value.secret_ref ?? "").isEmpty ? FormAnswer.mask : FormAnswer.shown(label: field.label, text: value.text ?? "")
        VStack(alignment: .leading, spacing: 2) {
            Text(field.label).font(.system(size: 16, weight: .semibold)).padding(.top, 4).padding(.bottom, 8)
            ForEach(options, id: \.element.id) { index, option in
                answerRow(letter: index, text: option.label)
            }
            if !other.isEmpty {
                answerRow(letter: field.options?.count ?? 0, text: FormAnswer.shown(label: field.label, text: other))
            }
            if options.isEmpty && other.isEmpty {
                if (field.kind == "text" || field.kind == "password") && !typed.isEmpty {
                    Text(typed).frame(maxWidth: .infinity, alignment: .leading).modifier(FormTextBox())
                } else {
                    Text("\u{2014}").foregroundStyle(.secondary).padding(.vertical, 8)
                }
            }
        }.accessibilityElement(children: .combine).accessibilityIdentifier("form-answer-" + field.id)
    }

    private func answerRow(letter index: Int, text: String) -> some View {
        HStack(alignment: .top, spacing: 10) {
            letter(index, selected: false)
            Text(text).font(.system(size: 15)).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading).padding(.top, 2)
        }.padding(.vertical, 8).frame(minHeight: 40)
    }

    private func releaseFocus(restore: Bool = false) {
        if focused != nil || restore {
            focused = nil
            activeField = nil
            DispatchQueue.main.async { returnFocus() }
        }
    }

    private var settledLabel: String {
        if form.state == "closed" { return L10n.text("desktop.decision_closed") }
        let action = form.response?.action
        if action == "done" { return L10n.text("desktop.form_done") }
        if action == "cannot" { return L10n.text("desktop.form_ignored") }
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
        guard !busy && !closed && !submitted && form.state == "pending" else { return }
        if form.stepwise == true && step + 1 < fields.count {
            if valid(shownFields) { releaseFocus(); step += 1; error = "" } else { error = L10n.text("desktop.form_invalid") }
        } else {
            submit(action: form.kind == "task" ? "done" : form.kind == "decision" ? "approve" : "")
        }
    }

    private func submit(action: String = "") {
        guard !busy && !closed && !submitted && form.state == "pending" else { return }
        guard valid(fields) else { error = L10n.text("desktop.form_invalid"); return }
        let answeringField = focused
        busy = true
        error = ""
        Task {
            defer { busy = false }
            do {
                let response: MessageForm
                if let sendAnswer { response = try await sendAnswer(values, secrets, action) }
                else { response = try await projectStore.submitForm(projectID, message: messageID, form: form, values: values, secrets: secrets, action: action) }
                secrets.removeAll()
                releaseFocus(restore: answeringField != nil)
                closedResponse = response.state == "closed"
                settledResponse = response.response
                submitted = response.state == "submitted"
                await refresh()
            } catch {
                self.error = L10n.text("desktop.form_failed")
                if let answeringField { focused = answeringField }
            }
        }
    }
}

/// FEN-734: a form's boxed text field: the text stays 14 points (its corner
/// radius) inside the outline, also while a long value scrolls.
private struct FormTextBox: ViewModifier {
    func body(content: Content) -> some View {
        content.textFieldStyle(.plain).font(.system(size: 15))
            .padding(.horizontal, 14).padding(.vertical, 10).frame(minHeight: 40)
            .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Color.primary.opacity(0.12), lineWidth: 1))
            .contentShape(RoundedRectangle(cornerRadius: 14))
    }
}

/// FEN-734: one-time codes, tokens and keys stay in the channel only as their
/// first and last few characters (same rule as Desktop's `shown_answer`).
enum FormAnswer {
    static let mask = String(repeating: "\u{2022}", count: 6)
    // English hints, then the Chinese words for verification code, key, token, authorization code, password and passphrase.
    private static let hints = ["token", "secret", "password", "passcode", "api key", "apikey", "otp", "one-time", "verification code",
        "auth code", "authorization code", "\u{9a8c}\u{8bc1}\u{7801}", "\u{5bc6}\u{94a5}", "\u{4ee4}\u{724c}",
        "\u{6388}\u{6743}\u{7801}", "\u{5bc6}\u{7801}", "\u{53e3}\u{4ee4}"]

    static func shown(label: String, text: String) -> String {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard looksSecret(label: label, text: text) else { return text }
        let chars = Array(text)
        let keep = min(chars.count / 6, 4)
        if keep == 0 { return mask }
        return String(chars.prefix(keep)) + mask + String(chars.suffix(keep))
    }

    static func looksSecret(label: String, text: String) -> Bool {
        let label = label.lowercased()
        if hints.contains(where: { label.contains($0) }) { return true }
        return text.count >= 20 && !text.contains(where: { $0.isWhitespace })
            && text.contains(where: { $0.isASCII && $0.isLetter }) && text.contains(where: { $0.isASCII && $0.isNumber })
            && !text.contains("://") && !text.contains("@") && !(text.first.map { "/~.".contains($0) } ?? false)
    }
}

private struct FormRowStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.background(configuration.isPressed ? Color.primary.opacity(0.12) : Color.clear, in: RoundedRectangle(cornerRadius: 14))
            .scaleEffect(configuration.isPressed ? 0.985 : 1)
    }
}

#if DEBUG
struct MessageFormPreview: View {
    @State var form: MessageForm
    @State private var draft = ""
    @FocusState private var composerFocused: Bool

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("Please fill in the details below.")
                MessageFormView(projectID: "preview", messageID: 1, form: form, refresh: {}, returnFocus: { composerFocused = true }, sendAnswer: { values, _, action in
                    if UserDefaults.standard.bool(forKey: "PreviewFormFailure") { throw URLError(.notConnectedToInternet) }
                    form.state = "submitted"
                    form.response = FormResponse(values: values, action: action)
                    return form
                })
            }.padding(16).background(Theme.formSurface, in: RoundedRectangle(cornerRadius: 24)).padding(16)
            Button("Close question") { form.state = "closed" }.accessibilityIdentifier("preview-form-close")
            TextField("Message Fennec", text: $draft).focused($composerFocused).tint(.primary).accessibilityIdentifier("preview-composer").padding()
        }
    }
}

extension MessageForm {
    static func preview(_ kind: String?) -> MessageForm? {
        guard let kind else { return nil }
        let options = [FormOption(id: "sg", label: "Singapore"), FormOption(id: "jp", label: kind == "long" ? "Restore the latest backup to a new directory, verify every repository and route the service to the recovered copy without losing existing data. 从备份恢复到新目录，核对仓库后再切换服务，保留现有数据。" : "Tokyo"), FormOption(id: "uk", label: "London")]
        let choice = FormField(id: "region", label: "Choose a region", kind: kind == "multi" || kind == "multi-other" ? "multi" : "single", required: true, options: options, other: ["other", "multi-other", "long", "steps"].contains(kind))
        var fields: [FormField] = []
        switch kind {
        case "onboarding":
            fields = [FormField(id: "first_tasks", label: "What would you like me to take on first?", kind: "single", required: true, options: [
                FormOption(id: "messages", label: "Sorting email and chat messages and drafting replies"),
                FormOption(id: "calendar", label: "Managing my calendar and getting ready for meetings"),
                FormOption(id: "issues", label: "Keeping track of issues and project progress"),
                FormOption(id: "code", label: "Code and GitHub work"),
                FormOption(id: "docs", label: "Docs, research and writing")
            ], other: true)]
        case "single", "multi", "other", "multi-other", "long": fields = [choice]
        case "steps": fields = [choice, FormField(id: "name", label: "Your name", kind: "text", required: true)]
        case "text": fields = [FormField(id: "name", label: "Your name", kind: "text", required: true)]
        case "password": fields = [FormField(id: "token", label: "API key", kind: "password", required: true, use: FormSecretUse(url: "https://api.example.com/connect", method: "POST", header: "Authorization", prefix: "Bearer "))]
        case "fields": fields = [FormField(id: "street", label: "Street address", kind: "text", required: true), FormField(id: "city", label: "City", kind: "text", required: true), FormField(id: "postcode", label: "Postal code", kind: "text", required: true)]
        case "submitted":
            fields = [choice, FormField(id: "code", label: "Verification code", kind: "text", required: true)]
            var form = MessageForm(kind: "form", state: "submitted", fields: fields, stepwise: false)
            form.response = FormResponse(values: ["region": FormValue(picks: ["jp"]), "code": FormValue(text: "4/0AUn6Hd__3qG3g3VEGfhHJ60v2WL1utfJ7P3RHfPmxUsglrXb7GJTkdT")], action: "")
            return form
        case "task", "decision": break
        default: return nil
        }
        return MessageForm(kind: ["task", "decision"].contains(kind) ? kind : "form", state: "pending", fields: fields, stepwise: kind == "steps")
    }
}
#endif
