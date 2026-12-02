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
        if form.state != "pending" {
            self.main.forms.borrow_mut().remove(&key);
            return vec![self.state_badge(true, form_label(form), None, 12.0)];
        }
        if form.fields.iter().any(|field| field.kind == "password") {
            self.main.forms.borrow_mut().remove(&key);
            return vec![];
        }
        let mut drafts = self.main.forms.borrow_mut();
        let draft = drafts.entry(key.clone()).or_default();
        let other_placeholder = t("form_other");
        let language_changed = draft.other_placeholder != other_placeholder;
        draft.other_placeholder = other_placeholder.clone();
        for field in &form.fields {
            draft.sensitive |= field.kind == "password";
            if field.kind == "text" || field.kind == "password" || field.other {
                if !draft.inputs.contains_key(&field.id) {
                    let input = cx.new(|cx| {
                        let mut input = InputState::new(window, cx).masked(field.kind == "password")
                            .placeholder(if field.other { t("form_other") } else { String::new() });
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
                            _ => {}
                        }
                    }));
                    draft.inputs.insert(field.id.clone(), input);
                }
                if field.other && language_changed {
                    draft.inputs[&field.id].update(cx, |input, cx| input.set_placeholder(other_placeholder.clone(), window, cx));
                }
            }
        }
        let mut view = v_flex().w_full().min_w_0().gap(px(10.0)).text_size(px(13.0));
        for (index, field) in form.fields.iter().enumerate() {
            if form.stepwise && index != draft.step { continue; }
            let label = if field.required { format!("{} · {}", field.label, t("form_required")) } else { field.label.clone() };
            view = view.child(div().font_weight(FontWeight::SEMIBOLD).child(label));
            if let Some(target) = &field.r#use {
                view = view.child(div().text_size(px(11.0)).child(t("form_secret_use").replace("{destination}", &target.url)));
            }
            for (option_index, option) in field.options.iter().enumerate() {
                let selected = draft.values.get(&field.id).is_some_and(|value| value.picks.contains(&option.id));
                let pick = option.id.clone();
                let field_id = field.id.clone();
                let draft_key = key.clone();
                let single = field.kind == "single";
                let immediate = single && form.fields.len() == 1;
                let form_copy = form.clone();
                view = view.child(h_flex()
                    .id(SharedString::from(format!("form-{id}-{}-{}", field.id, option.id)))
                    .debug_selector({ let selector = format!("form-{id}-{}-{}", field.id, option.id); move || selector.clone() })
                    .w_full().min_w_0().items_start().py(px(9.0)).px(px(6.0)).gap(px(12.0))
                    .border_b_1().border_color(c("f_field")).cursor_pointer()
                    .hover(|style| style.bg(c("f_field")))
                    .active(|style| style.bg(ui::secondary_press()))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        {
                            let mut drafts = this.main.forms.borrow_mut();
                            let draft = drafts.entry(draft_key.clone()).or_default();
                            if draft.busy { return; }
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
                        if immediate { this.submit_form(draft_key.clone(), form_copy.clone(), "", window, cx); }
                        cx.notify();
                    }))
                    .child(div().debug_selector({ let selector = format!("form-letter-{id}-{}-{}", field.id, option.id); move || selector.clone() }).w(px(20.0)).flex_shrink_0().font_weight(FontWeight::MEDIUM).child(((b'A' + option_index as u8) as char).to_string()))
                    .child(div().debug_selector({ let selector = format!("form-label-{id}-{}-{}", field.id, option.id); move || selector.clone() }).flex_1().min_w_0().whitespace_normal().child(option.label.clone()))
                    .when(selected, |row| row.child(ui::icon("check", 12.0, c("f_text")))));
            }
            if field.kind == "text" || field.kind == "password" || field.other {
                if let Some(input) = draft.inputs.get(&field.id) {
                    view = view.child(div().debug_selector({ let selector = format!("form-input-{id}-{}", field.id); move || selector.clone() }).h(px(30.0)).w_full().px(px(9.0)).rounded(px(7.0)).border_1()
                        .border_color(c("f_field")).bg(c("background")).flex().items_center().child(Input::new(input)));
                }
            }
        }
        if let Some(error) = &draft.error { view = view.child(div().text_color(c("f_muted")).child(error.clone())); }
        let mut footer = h_flex().w_full().justify_end().gap(px(10.0));
        if form.stepwise {
            if draft.step > 0 {
                let draft_key = key.clone();
                footer = footer.child(quiet_message_button(SharedString::from(format!("form-back-{id}")), t("form_back"), window)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        if let Some(draft) = this.main.forms.borrow_mut().get_mut(&draft_key) {
                            if !draft.busy { draft.step = draft.step.saturating_sub(1); draft.error = None; }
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
                footer = footer.child(quiet_message_button(SharedString::from(format!("form-decline-{id}")), t(if task { "form_cannot" } else { "decision_decline" }), window)
                    .on_click(cx.listener(move |this, _, window, cx| this.submit_form(draft_key.clone(), form_copy.clone(), if task { "cannot" } else { "decline" }, window, cx))));
            }
            let next = form.stepwise && draft.step + 1 < form.fields.len();
            let instant = form.fields.len() == 1 && form.fields[0].kind == "single" && !form.fields[0].other;
            if !instant || form.kind != "form" {
                let draft_key = key.clone();
                let form_copy = form.clone();
                let label = if next { "form_next" } else if form.kind == "task" { "form_done" } else if form.kind == "decision" { "decision_approve" } else { "form_submit" };
                footer = footer.child(message_button(SharedString::from(format!("form-submit-{id}")), Some("check"), t(label), window)
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.advance_form(draft_key.clone(), form_copy.clone(), window, cx);
                    })));
            }
        }
        vec![view.child(footer).into_any_element()]
    }

    fn advance_form(&mut self, key: (String, u64), form: board::MessageForm, window: &mut Window, cx: &mut Context<Self>) {
        {
            let mut drafts = self.main.forms.borrow_mut();
            let Some(draft) = drafts.get_mut(&key) else { return; };
            if draft.busy { return; }
            if form.stepwise && draft.step + 1 < form.fields.len() {
                if form_values(draft, &form.fields[draft.step..draft.step + 1], cx).is_some() {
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

    fn submit_form(&mut self, key: (String, u64), form: board::MessageForm, action: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return; };
        let payload = {
            let mut drafts = self.main.forms.borrow_mut();
            let Some(draft) = drafts.get_mut(&key) else { return; };
            if draft.busy { return; }
            let Some((values, secrets)) = form_values(draft, &form.fields, cx) else { draft.error = Some(t("form_invalid")); cx.notify(); return; };
            draft.busy = true;
            draft.error = None;
            serde_json::json!({"author": self.me, "action": action, "values": values, "secrets": secrets})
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
            let _ = this.update_in(cx, |this, _, cx| {
                if this.board_scope.as_ref() != Some(&response_scope) { return; }
                match answer {
                    Ok(message) => {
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
            "done" => return t("form_done"), "cannot" => return t("form_cannot"),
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
