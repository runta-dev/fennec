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

    pub(super) fn form_actions(&self, project: &str, id: u64, form: &board::MessageForm, window: &mut Window, cx: &mut Context<Self>) -> Vec<AnyElement> {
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
            return vec![self.state_badge(true, form_label(form), None, 12.0)];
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
                    .w_full().min_w_0().items_start().min_h(px(40.0)).py(px(8.0)).gap(px(10.0)).rounded(px(14.0))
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
                    .child(form_letter(option_index, selected, !closed && !draft.busy).debug_selector({ let selector = format!("form-letter-{id}-{}-{}", field.id, option.id); move || selector.clone() }))
                    .child(div().debug_selector({ let selector = format!("form-label-{id}-{}-{}", field.id, option.id); move || selector.clone() }).pt(px(2.0)).flex_1().min_w_0().whitespace_normal().child(option.label.clone()))
                    .when(selected, |row| row.child(ui::icon("check", 12.0, c("f_text")))));
            }
            if field.kind == "text" || field.kind == "password" || field.other {
                if let Some(input) = draft.inputs.get(&field.id) {
                    let focused = input.read(cx).focus_handle(cx).is_focused(window);
                    let selected = !input.read(cx).value().trim().is_empty();
                    let focus = input.read(cx).focus_handle(cx);
                    let mut row = h_flex().id(SharedString::from(format!("form-input-{id}-{}", field.id)))
                        .debug_selector({ let selector = format!("form-input-{id}-{}", field.id); move || selector.clone() })
                        .group("form-choice").min_h(px(40.0)).w_full().min_w_0().py(px(8.0)).gap(px(10.0)).rounded(px(14.0))
                        .when(focused && !closed, |row| row.bg(c("f_field")))
                        .when(!closed && !draft.busy, |row| row.cursor_text().hover(|row| row.bg(c("f_field"))).on_click(move |_, window, cx| focus.focus(window, cx)));
                    if field.other {
                        row = row.child(form_letter(field.options.len(), focused || selected, !closed && !draft.busy));
                    } else {
                        row = row.border_1().border_color(c("f_field"));
                    }
                    view = view.child(row.child(div().flex_1().min_w_0().child(Input::new(input))));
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
            if !instant || form.kind != "form" {
                let draft_key = key.clone();
                let form_copy = form.clone();
                let label = if form.kind == "task" { "form_done" } else { "decision_approve" };
                let button = if form.kind == "form" {
                    let valid = form_values(draft, shown, cx).is_some();
                    ui::compact_icon_button(SharedString::from(format!("form-send-{id}")), if next { "arrow-right" } else { "arrow-up" })
                        .debug_selector(move || format!("form-send-{id}"))
                        .when(!valid, |button| button.opacity(0.35))
                } else {
                    message_button(SharedString::from(format!("form-submit-{id}")), Some("check"), t(label), window)
                };
                footer = footer.child(button
                    .on_click(cx.listener(move |this, _, window, cx| {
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
