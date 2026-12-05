use super::*;
use crate::app::mark_done::{message_button, quiet_message_button};
use std::collections::HashMap;

#[derive(Default)]
pub(super) struct FormDraft {
    pub(super) sensitive: bool,
    inputs: HashMap<String, Entity<InputState>>,
    values: HashMap<String, board::FormValue>,
    subscriptions: Vec<Subscription>,
    other_placeholder: String,
    step: usize,
    busy: bool,
    error: Option<String>,
}

impl FennecWindow {
    pub(in crate::app) fn sync_form_input_styles(&self, style: &InputEditorStyle, cx: &mut Context<Self>) {
        for draft in self.main.forms.borrow().values() {
            for input in draft.inputs.values() {
                input.update(cx, |input, _| input.set_editor_style(style.clone()));
            }
        }
    }

    pub(super) fn form_actions(&self, project: &str, id: u64, form: &board::MessageForm, ended: Option<&str>, window: &mut Window, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let key = (project.to_owned(), id);
        let closed = form.state == "closed";
        if form.state != "pending" {
            if let Some(draft) = self.main.forms.borrow().get(&key) {
                if draft.inputs.values().any(|input| input.read(cx).focus_handle(cx).is_focused(window)) {
                    self.main.input.read(cx).focus_handle(cx).focus(window, cx);
                }
            }
        }
        if form.state != "pending" && !closed {
            self.main.forms.borrow_mut().remove(&key);
            crate::interaction::reveal(&format!("form-submitted-{id}"), true);
            // FEN-769: "✓ Done · Screen sharing ended" when it had a screen.
            let badge = self.state_badge(true, form_label(form), ended.map(|label| format!("· {label}")), 12.0);
            // FEN-734: keep what was answered on the card, read-only, with
            // the settled badge at the bottom right.
            return match submitted_answers(id, form) {
                Some(answers) => vec![v_flex().w_full().min_w_0().gap(px(10.0))
                    .child(answers)
                    .child(h_flex().w_full().justify_end().child(badge))
                    .into_any_element()],
                None => vec![badge],
            };
        }
        if form.fields.iter().any(|field| field.kind == "password") {
            self.main.forms.borrow_mut().remove(&key);
            return vec![];
        }
        let mut drafts = self.main.forms.borrow_mut();
        let draft = drafts.entry(key.clone()).or_default();
        let other_placeholder = t("form_something_else");
        let language_changed = draft.other_placeholder != other_placeholder;
        draft.other_placeholder = other_placeholder.clone();
        for field in &form.fields {
            draft.sensitive |= field.kind == "password";
            if field.kind == "text" || field.kind == "password" || field.other {
                if !draft.inputs.contains_key(&field.id) {
                    let input = cx.new(|cx| {
                        let mut input = InputState::new(window, cx).masked(field.kind == "password")
                            .placeholder(if field.other { t("form_something_else") } else { String::new() });
                        input.set_editor_style(Self::input_editor_style());
                        input
                    });
                    let draft_key = key.clone();
                    let field_id = field.id.clone();
                    let single = field.kind == "single";
                    let form_copy = form.clone();
                    draft.subscriptions.push(cx.subscribe_in(&input, window, move |this, input, event: &InputEvent, window, cx| {
                        match event {
                            InputEvent::PressEnter { shift: false, .. } => this.advance_form(draft_key.clone(), form_copy.clone(), window, cx),
                            InputEvent::Change => {
                                if let Some(draft) = this.main.forms.borrow_mut().get_mut(&draft_key) {
                                    if single && !input.read(cx).value().trim().is_empty() {
                                        draft.values.entry(field_id.clone()).or_default().picks.clear();
                                    }
                                    draft.error = None;
                                }
                                cx.notify();
                            }
                            InputEvent::Focus | InputEvent::Blur => cx.notify(),
                            _ => {}
                        }
                    }));
                    draft.inputs.insert(field.id.clone(), input);
                }
                if field.other && language_changed {
                    draft.inputs[&field.id].update(cx, |input, cx| input.set_placeholder(other_placeholder.clone(), window, cx));
                }
                draft.inputs[&field.id].update(cx, |input, cx| input.set_disabled(closed || draft.busy, cx));
            }
        }
        let mut view = v_flex().w_full().min_w_0().gap(px(2.0)).text_size(px(15.0));
        for (index, field) in form.fields.iter().enumerate() {
            if form.stepwise && index != draft.step && !closed { continue; }
            let label = if field.required && !matches!(field.kind.as_str(), "single" | "multi") { format!("{} · {}", field.label, t("form_required")) } else { field.label.clone() };
            let multi = field.kind == "multi";
            view = view.child(div().text_size(px(16.0)).font_weight(FontWeight::SEMIBOLD).mt(px(4.0)).mb(px(if multi { 2.0 } else { 12.0 })).child(label));
            if multi {
                view = view.child(div().text_size(px(13.0)).text_color(c("f_muted")).mb(px(12.0)).child(t("form_multi_hint")));
            }
            if let Some(target) = &field.r#use {
                view = view.child(div().text_size(px(11.0)).child(t("form_secret_use").replace("{destination}", &target.url)));
            }
            for (option_index, option) in field.options.iter().enumerate() {
                let selected = draft.values.get(&field.id).is_some_and(|value| value.picks.contains(&option.id));
                let pick = option.id.clone();
                let field_id = field.id.clone();
                let draft_key = key.clone();
                let single = field.kind == "single";
                let immediate = single && (form.fields.len() == 1 || form.stepwise);
                let form_copy = form.clone();
                view = view.child(h_flex()
                    .id(SharedString::from(format!("form-{id}-{}-{}", field.id, option.id)))
                    .debug_selector({ let selector = format!("form-{id}-{}-{}", field.id, option.id); move || selector.clone() })
                    .group("form-choice")
                    // FEN-734 #2856: the hover fill reaches past the letter;
                    // the letter itself stays in line with the title.
                    .mx(px(-ROW_INSET)).px(px(ROW_INSET))
                    .min_w_0().items_start().min_h(px(40.0)).py(px(8.0)).gap(px(10.0)).rounded(px(14.0))
                    .when(!closed && !draft.busy, |row| row.cursor_pointer().hover(|style| style.bg(c("f_field"))).active(|style| style.bg(ui::secondary_press())))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        {
                            let mut drafts = this.main.forms.borrow_mut();
                            let draft = drafts.entry(draft_key.clone()).or_default();
                            if draft.busy || closed { return; }
                            let value = draft.values.entry(field_id.clone()).or_default();
                            if single {
                                value.picks = vec![pick.clone()];
                                value.other.clear();
                                if let Some(input) = draft.inputs.get(&field_id) {
                                    input.update(cx, |input, cx| input.set_value("", window, cx));
                                }
                            } else if value.picks.contains(&pick) {
                                value.picks.retain(|item| item != &pick);
                            } else { value.picks.push(pick.clone()); }
                            draft.error = None;
                        }
                        if immediate { this.advance_form(draft_key.clone(), form_copy.clone(), window, cx); }
                        cx.notify();
                    }))
                    .child(if multi { form_checkbox(selected) } else { form_letter(option_index, selected, !closed && !draft.busy) }.debug_selector({ let selector = format!("form-letter-{id}-{}-{}", field.id, option.id); move || selector.clone() }))
                    .child(div().debug_selector({ let selector = format!("form-label-{id}-{}-{}", field.id, option.id); move || selector.clone() }).pt(px(2.0)).flex_1().min_w_0().whitespace_normal().child(option.label.clone()))
                    .when(selected && !multi, |row| row.child(ui::icon("check", 12.0, c("f_text")))));
            }
            if field.kind == "text" || field.kind == "password" || field.other {
                if let Some(input) = draft.inputs.get(&field.id) {
                    let focused = input.read(cx).focus_handle(cx).is_focused(window);
                    let selected = !input.read(cx).value().trim().is_empty();
                    let focus = input.read(cx).focus_handle(cx);
                    let mut row = h_flex().id(SharedString::from(format!("form-input-{id}-{}", field.id)))
                        .debug_selector({ let selector = format!("form-input-{id}-{}", field.id); move || selector.clone() })
                        .group("form-choice").min_h(px(40.0)).min_w_0().py(px(8.0)).gap(px(10.0)).rounded(px(14.0))
                        .when(focused && !closed, |row| row.bg(c("f_field")))
                        .when(!closed && !draft.busy, |row| row.cursor_text().hover(|row| row.bg(c("f_field"))).on_click(move |_, window, cx| focus.focus(window, cx)));
                    if field.other {
                        // FEN-734 #2856: inset like the option rows, so the
                        // focus fill doesn't start under the letter.
                        row = row.mx(px(-ROW_INSET)).px(px(ROW_INSET)).child(if multi { form_checkbox(selected) } else { form_letter(field.options.len(), focused || selected, !closed && !draft.busy) });
                    } else {
                        // FEN-734: the boxed field keeps its text off the
                        // rounded edge, also while a long value scrolls.
                        row = row.w_full().border_1().border_color(c("f_field")).px(px(TEXT_BOX_INSET));
                    }
                    // FEN-989: a closed card shows its field as text. A
                    // disabled input stays a Tab stop, so ⇧Tab from the
                    // message box went into it and never got out.
                    let field_view = if closed {
                        let value = input.read(cx).value().to_string();
                        let (text, color) = if value.trim().is_empty() {
                            (if field.other { other_placeholder.to_string() } else { String::new() }, "f_muted")
                        } else {
                            (value, "f_text")
                        };
                        div().truncate().text_color(c(color)).child(text).into_any_element()
                    } else {
                        Input::new(input).into_any_element()
                    };
                    view = view.child(row.child(div().debug_selector({ let selector = format!("form-input-text-{id}-{}", field.id); move || selector.clone() })
                        .flex_1().min_w_0().overflow_hidden().child(field_view)));
                }
            }
        }
        if closed {
            return vec![v_flex().w_full().child(view.opacity(0.5)).child(div().mt(px(10.0)).text_size(px(12.0)).text_color(c("f_muted")).child(t("form_closed"))).into_any_element()];
        }
        if let Some(error) = &draft.error { view = view.child(div().text_color(c("f_muted")).child(error.clone())); }
        let mut footer = h_flex().w_full().justify_end().gap(px(10.0));
        if form.stepwise {
            if draft.step > 0 {
                let draft_key = key.clone();
                footer = footer.child(quiet_message_button(SharedString::from(format!("form-back-{id}")), t("form_back"), window)
                    .on_click(cx.listener(move |this, _, window, cx| {
                        if let Some(draft) = this.main.forms.borrow_mut().get_mut(&draft_key) {
                            if !draft.busy {
                                this.main.input.read(cx).focus_handle(cx).focus(window, cx);
                                draft.step = draft.step.saturating_sub(1); draft.error = None;
                            }
                        }
                        cx.notify();
                    })));
            }
            footer = footer.child(div().text_color(c("f_muted")).child(format!("{} / {}", draft.step + 1, form.fields.len())));
        }
        if !draft.busy {
            if form.kind == "task" || form.kind == "decision" {
                let task = form.kind == "task";
                let draft_key = key.clone();
                let form_copy = form.clone();
                footer = footer.child(quiet_message_button(SharedString::from(format!("form-decline-{id}")), t(if task { "form_ignore" } else { "decision_decline" }), window)
                    .on_click(cx.listener(move |this, _, window, cx| this.submit_form(draft_key.clone(), form_copy.clone(), if task { "cannot" } else { "decline" }, window, cx))));
            }
            let next = form.stepwise && draft.step + 1 < form.fields.len();
            let shown = if form.stepwise { &form.fields[draft.step..draft.step + 1] } else { &form.fields[..] };
            let instant = shown.len() == 1 && shown[0].kind == "single";
            let selected_count: usize = shown.iter().filter(|field| field.kind == "multi").map(|field| {
                draft.values.get(&field.id).map_or(0, |value| value.picks.len())
                    + usize::from(draft.inputs.get(&field.id).is_some_and(|input| !input.read(cx).value().trim().is_empty()))
            }).sum();
            let valid = form_values(draft, shown, cx).is_some()
                && !(shown.iter().all(|field| field.kind == "multi") && selected_count == 0);
            if shown.iter().any(|field| field.kind == "multi") {
                footer = footer.child(div().text_size(px(13.0)).text_color(c("f_muted"))
                    .child(t("form_selection_count").replace("{count}", &selected_count.to_string())));
            }
            if !instant || form.kind != "form" {
                let draft_key = key.clone();
                let form_copy = form.clone();
                let label = if form.kind == "task" { "form_done" } else { "decision_approve" };
                let button = if form.kind == "form" {
                    ui::send_shape(SharedString::from(format!("form-send-{id}")), 32.0)
                        .debug_selector(move || format!("form-send-{id}"))
                        .on_mouse_down(gpui::MouseButton::Left, |_, _, cx| cx.stop_propagation())
                        .bg(if valid { c("accent") } else { c("f_field") })
                        .child(ui::icon(if next { "arrow-right" } else { "arrow-up" }, 16.0, if valid { rgb(0xffffff).into() } else { c("f_muted").opacity(0.35) }))
                        .when(valid, |button| button.cursor_pointer().hover(|style| style.opacity(0.85)))
                } else {
                    message_button(SharedString::from(format!("form-submit-{id}")), Some("check"), t(label), window)
                };
                footer = footer.child(button
                    .on_click(cx.listener(move |this, _, window, cx| {
                        if form_copy.kind == "form" && !valid { return; }
                        this.advance_form(draft_key.clone(), form_copy.clone(), window, cx);
                    })));
            }
        }
        vec![view.child(footer).into_any_element()]
    }

    fn advance_form(&mut self, key: (String, u64), form: board::MessageForm, window: &mut Window, cx: &mut Context<Self>) {
        if self.main_message_mut(&key.0, key.1).and_then(|message| message.form.as_ref()).is_none_or(|form| form.state != "pending") { return; }
        {
            let mut drafts = self.main.forms.borrow_mut();
            let Some(draft) = drafts.get_mut(&key) else { return; };
            if draft.busy { return; }
            if form.stepwise && draft.step + 1 < form.fields.len() {
                if form_values(draft, &form.fields[draft.step..draft.step + 1], cx).is_some() {
                    self.main.input.read(cx).focus_handle(cx).focus(window, cx);
                    draft.step += 1;
                    draft.error = None;
                } else { draft.error = Some(t("form_invalid")); }
                cx.notify();
                return;
            }
        }
        let action = match form.kind.as_str() { "task" => "done", "decision" => "approve", _ => "" };
        self.submit_form(key, form, action, window, cx);
    }

    /// FEN-648: background-only benchmark helper that selects the first option
    /// of a channel message's form and submits it, resetting a previously
    /// submitted preview form so repeated samples work cleanly.
    pub(in crate::app) fn bench_submit_form(&mut self, msg_id: u64, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.main.project.clone() else { return; };
        let Some(form) = self.main_message_mut(&project, msg_id).and_then(|message| {
            let form = message.form.as_mut()?;
            form.state = "pending".into();
            form.response = None;
            Some(form.clone())
        }) else {
            return;
        };
        let key = (project.clone(), msg_id);
        {
            let mut drafts = self.main.forms.borrow_mut();
            let draft = drafts.entry(key.clone()).or_default();
            draft.busy = false;
            draft.error = None;
            if let Some(field) = form.fields.first() {
                if let Some(opt) = field.options.first() {
                    draft.values.entry(field.id.clone()).or_default().picks = vec![opt.id.clone()];
                }
            }
        }
        let action = match form.kind.as_str() { "task" => "done", "decision" => "approve", _ => "" };
        crate::interaction::begin_view("form_submit", &project, &format!("form-submitted-{msg_id}"), true);
        self.submit_form(key, form, action, window, cx);
    }

    fn submit_form(&mut self, key: (String, u64), form: board::MessageForm, action: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        if self.main_message_mut(&key.0, key.1).and_then(|message| message.form.as_ref()).is_none_or(|form| form.state != "pending") { return; }
        let Some(scope) = self.board_scope.clone() else { return; };
        let payload = {
            let mut drafts = self.main.forms.borrow_mut();
            let Some(draft) = drafts.get_mut(&key) else { return; };
            if draft.busy { return; }
            let Some((values, secrets)) = form_values(draft, &form.fields, cx) else { draft.error = Some(t("form_invalid")); cx.notify(); return; };
            draft.busy = true;
            draft.error = None;
            serde_json::json!({"author": self.author(), "action": action, "values": values, "secrets": secrets})
        };
        cx.notify();
        let response_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let posting = key.clone();
            let answer = cx.background_spawn(async move {
                board::seal_form_submission(&posting.0, posting.1, &form, payload).and_then(|payload|
                scope.run(|| board::call("POST", &format!("/v1/projects/{}/main/forms/{}", posting.0, posting.1), Some(payload))))
                    .and_then(|value| serde_json::from_value::<board::MainMessage>(value).map_err(Into::into))
            }).await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&response_scope) { return; }
                match answer {
                    Ok(message) => {
                        if let Some(draft) = this.main.forms.borrow().get(&key) {
                            if draft.inputs.values().any(|input| input.read(cx).focus_handle(cx).is_focused(window)) {
                                this.main.input.read(cx).focus_handle(cx).focus(window, cx);
                            }
                        }
                        this.main.forms.borrow_mut().remove(&key);
                        if let Some(current) = this.main_message_mut(&key.0, key.1) { current.form = message.form; }
                    }
                    Err(_) => {
                        if let Some(draft) = this.main.forms.borrow_mut().get_mut(&key) { draft.busy = false; draft.error = Some(t("form_failed")); }
                    }
                }
                cx.notify();
            });
        }));
    }
}

/// FEN-734: horizontal inset of a form's boxed text field, as wide as its
/// corner radius so the text never touches the curve.
pub(super) const TEXT_BOX_INSET: f32 = 14.0;

/// FEN-734 #2856: inner inset of a choice row (options and "Something else"),
/// paid back as a negative margin so letters stay in line with the title.
pub(super) const ROW_INSET: f32 = 10.0;

/// FEN-734: what a submitted form answered, field by field: the label, then
/// the picked options (with their letters), the "Something else" text or the
/// typed text, in the shapes the pending form used. Nothing for forms without
/// fields (task and decision cards keep only their badge).
fn submitted_answers(id: u64, form: &board::MessageForm) -> Option<Div> {
    if form.fields.is_empty() { return None; }
    let response = form.response.clone().unwrap_or_default();
    let mut view = v_flex().w_full().min_w_0().gap(px(2.0)).text_size(px(15.0));
    for field in &form.fields {
        let value = response.values.get(&field.id).cloned().unwrap_or_default();
        view = view.child(div().text_size(px(16.0)).font_weight(FontWeight::SEMIBOLD).mt(px(4.0)).mb(px(8.0)).child(field.label.clone()));
        let row = |selector: String| h_flex().debug_selector(move || selector.clone())
            .w_full().min_w_0().items_start().min_h(px(40.0)).py(px(8.0)).gap(px(10.0));
        let text = |body: String| div().pt(px(2.0)).flex_1().min_w_0().whitespace_normal().child(body);
        let mut answered = false;
        for (index, option) in field.options.iter().enumerate() {
            if !value.picks.contains(&option.id) { continue; }
            answered = true;
            view = view.child(row(format!("form-answer-{id}-{}-{}", field.id, option.id))
                .child(form_letter(index, false, false)).child(text(option.label.clone())));
        }
        if !value.other.trim().is_empty() {
            answered = true;
            view = view.child(row(format!("form-answer-{id}-{}-other", field.id))
                .child(form_letter(field.options.len(), false, false)).child(text(shown_answer(field, &value.other))));
        }
        let typed = if field.kind == "password" || !value.secret_ref.is_empty() { MASK.to_owned() } else { shown_answer(field, &value.text) };
        if !answered && (field.kind == "text" || field.kind == "password") && !typed.trim().is_empty() {
            answered = true;
            view = view.child(row(format!("form-answer-{id}-{}", field.id))
                .rounded(px(14.0)).border_1().border_color(c("f_field")).px(px(TEXT_BOX_INSET))
                .child(text(typed)));
        }
        if !answered {
            view = view.child(row(format!("form-answer-{id}-{}", field.id)).text_color(c("f_muted")).child("\u{2014}"));
        }
    }
    Some(view)
}

const MASK: &str = "\u{2022}\u{2022}\u{2022}\u{2022}\u{2022}\u{2022}";

/// FEN-734: a one-time code, token or key stays in the channel only as its
/// first and last few characters; everything else is shown as typed.
pub(super) fn shown_answer(field: &board::FormField, text: &str) -> String {
    let text = text.trim();
    if !looks_secret(&field.label, text) { return text.to_owned(); }
    let chars: Vec<char> = text.chars().collect();
    let keep = (chars.len() / 6).min(4);
    if keep == 0 { return MASK.to_owned(); }
    format!("{}{MASK}{}", chars[..keep].iter().collect::<String>(), chars[chars.len() - keep..].iter().collect::<String>())
}

fn looks_secret(label: &str, text: &str) -> bool {
    // English hints, then the Chinese words for verification code, key, token, authorization code, password and passphrase.
    const HINTS: [&str; 17] = ["token", "secret", "password", "passcode", "api key", "apikey", "otp", "one-time", "verification code",
        "auth code", "authorization code", "\u{9a8c}\u{8bc1}\u{7801}", "\u{5bc6}\u{94a5}", "\u{4ee4}\u{724c}",
        "\u{6388}\u{6743}\u{7801}", "\u{5bc6}\u{7801}", "\u{53e3}\u{4ee4}"];
    let label = label.to_lowercase();
    if HINTS.iter().any(|hint| label.contains(hint)) { return true; }
    // A long unbroken run of letters and digits reads as a credential; links,
    // addresses and paths don't.
    text.chars().count() >= 20 && !text.chars().any(char::is_whitespace)
        && text.chars().any(|c| c.is_ascii_alphabetic()) && text.chars().any(|c| c.is_ascii_digit())
        && !text.contains("://") && !text.contains('@') && !text.starts_with(['/', '~', '.'])
}

fn form_checkbox(selected: bool) -> Div {
    div().size(px(24.0)).flex_shrink_0().flex().items_center().justify_center().rounded(px(5.0))
        .border_1().border_color(c("f_muted").opacity(0.6))
        .when(selected, |badge| badge.bg(c("accent")).border_color(c("accent"))
            .child(ui::icon("check", 16.0, rgb(0xffffff).into())))
}

fn form_letter(index: usize, selected: bool, interactive: bool) -> Div {
    div().size(px(24.0)).flex_shrink_0().flex().items_center().justify_center().rounded(px(8.0))
        .border_1().border_color(c("f_field")).bg(c("f_field").opacity(0.55)).text_color(c("f_muted")).text_size(px(13.0))
        .when(selected, |badge| badge.bg(c("accent")).border_color(c("accent")).text_color(rgb(0xffffff)))
        .when(interactive, |badge| badge.group_hover("form-choice", |badge| badge.bg(c("accent")).border_color(c("accent")).text_color(rgb(0xffffff))))
        .child(((b'A' + index as u8) as char).to_string())
}

fn form_values(draft: &FormDraft, fields: &[board::FormField], cx: &App) -> Option<(HashMap<String, board::FormValue>, HashMap<String, String>)> {
    let mut values = HashMap::new();
    let mut secrets = HashMap::new();
    for field in fields {
        let text = draft.inputs.get(&field.id).map(|input| input.read(cx).value().to_string()).unwrap_or_default();
        let mut value = draft.values.get(&field.id).cloned().unwrap_or_default();
        if field.kind == "password" {
            if field.required && text.is_empty() { return None; }
            secrets.insert(field.id.clone(), text);
            continue;
        }
        if field.kind == "text" {
            value.text = text.trim().to_owned();
            if field.required && value.text.is_empty() { return None; }
            if !value.text.is_empty() {
                if field.format == "email" && !value.text.contains('@') { return None; }
                if field.format == "number" && value.text.parse::<f64>().is_err() { return None; }
                if field.format == "url" && !(value.text.starts_with("https://") || value.text.starts_with("http://")) { return None; }
            }
        } else {
            if field.other {
                value.other = text.trim().to_owned();
                if field.kind == "single" && !value.other.is_empty() { value.picks.clear(); }
            }
            if field.required && value.picks.is_empty() && value.other.is_empty() { return None; }
        }
        values.insert(field.id.clone(), value);
    }
    Some((values, secrets))
}

fn form_label(form: &board::MessageForm) -> String {
    if form.state == "closed" { return t("decision_closed"); }
    if let Some(response) = &form.response {
        match response.action.as_str() {
            "done" => return t("form_done"), "cannot" => return t("form_ignored"),
            "approve" => return t("proposal_approved"), "decline" => return t("decision_declined"), _ => {}
        }
        if form.fields.len() == 1 && form.fields[0].kind == "single" {
            let field = &form.fields[0];
            if let Some(pick) = response.values.get(&field.id).and_then(|value| value.picks.first()) {
                if let Some(index) = field.options.iter().position(|option| &option.id == pick) {
                    return t("form_selected").replace("{choice}", &((b'A' + index as u8) as char).to_string());
                }
            }
        }
    }
    t("form_submitted")
}

#[cfg(test)]
#[path = "forms_tests.rs"]
mod tests;
