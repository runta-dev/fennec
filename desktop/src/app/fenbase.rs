//! FEN-1170: Settings › Fenbase. Desktop has no Fenbase client of its own: the
//! daemon keeps the one connection to the current context of the shared
//! context file (`internal/fenbaselink`, the file `fen login` and
//! `fen context use` write), and this section only reads `fenbase.status` and
//! asks for `fenbase.connect` (log in), `fenbase.use` and `fenbase.logout`.
//! The connection string goes to the daemon once and is never read back;
//! status carries servers without their passwords.
use super::*;
use crate::ui::c;
use serde_json::{Value, json};
use gpui_base::input::{Input, InputState};

#[derive(Default)]
pub(crate) struct Fenbase {
    /// The last `fenbase.status` reply; None before the first answer.
    pub(crate) status: Option<Value>,
    pub(crate) input: Option<Entity<InputState>>,
    pub(crate) busy: bool,
    /// Why the last connect was refused, shown under the field.
    pub(crate) error: Option<String>,
}

impl FennecWindow {
    /// Reads the connection when Settings opens.
    pub(crate) fn load_fenbase(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.fenbase.input.is_none() {
            self.fenbase.input = Some(cx.new(|cx| {
                InputState::new(window, cx)
                    .masked(true)
                    .placeholder("fennec://user:password@host/workspace")
            }));
        }
        if crate::preview::active() {
            return;
        }
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call("fenbase.status", json!({})) })
                .await;
            let _ = this.update(cx, |this, cx| {
                // A failed read keeps the last status instead of blinking.
                if let Ok(status) = result {
                    this.fenbase.status = Some(status);
                }
                cx.notify();
            });
        }));
    }

    fn connect_fenbase(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(input) = self.fenbase.input.clone() else { return };
        let uri = input.read(cx).value().trim().to_owned();
        if uri.is_empty() || self.fenbase.busy {
            return;
        }
        self.fenbase.busy = true;
        self.fenbase.error = None;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call("fenbase.connect", json!({ "uri": uri })) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.fenbase.busy = false;
                match result {
                    Ok(status) => {
                        this.fenbase.status = Some(status);
                        if let Some(input) = &this.fenbase.input {
                            input.update(cx, |s, cx| s.set_value("", window, cx));
                        }
                    }
                    Err(error) => {
                        this.fenbase.error = Some(match crate::control::fault_code(&error) {
                            "authentication_failed" => t("fenbase_rejected"),
                            "invalid_uri" | "invalid_params" => t("fenbase_invalid"),
                            _ => t("try_again"),
                        });
                    }
                }
                cx.notify();
            });
        }));
    }

    /// Runs a context action (`fenbase.use` or `fenbase.logout`) and shows
    /// the daemon's new status.
    fn fenbase_action(&mut self, method: &'static str, params: Value, window: &mut Window, cx: &mut Context<Self>) {
        if self.fenbase.busy {
            return;
        }
        self.fenbase.busy = true;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call(method, params) })
                .await;
            let _ = this.update(cx, |this, cx| {
                this.fenbase.busy = false;
                match result {
                    Ok(status) => this.fenbase.status = Some(status),
                    Err(_) => this.say(t("try_again"), cx),
                }
                cx.notify();
            });
        }));
    }

    /// The section: one card. Each saved context is a row (the same list as
    /// `fen context list`): the current one shows its state and Log out, the
    /// others a Use button. Without a current context the connection-string
    /// field and Connect follow.
    pub(crate) fn fenbase_section(&self, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let title = div()
            .mt(px(8.0))
            .text_size(px(13.0))
            .font_weight(FontWeight::MEDIUM)
            .child(t("fenbase"))
            .into_any_element();
        let mut card = v_flex()
            .px(px(14.0))
            .py(px(4.0))
            .bg(c("f_card"))
            .rounded(px(11.0))
            .border_1()
            .border_color(c("f_line"));
        let busy = self.fenbase.busy;
        let empty = Vec::new();
        let status = self.fenbase.status.as_ref();
        let contexts = status.and_then(|s| s["contexts"].as_array()).unwrap_or(&empty);
        let mut has_current = false;
        for (index, item) in contexts.iter().enumerate() {
            let name = item["name"].as_str().unwrap_or_default().to_owned();
            let server = item["server"].as_str().unwrap_or_default().to_owned();
            let current = item["current"] == true;
            has_current |= current;
            let detail = if current {
                let state = match status.and_then(|s| s["status"]["state"].as_str()) {
                    Some("connected") => t("fenbase_connected"),
                    Some("failed") => t("fenbase_rejected"),
                    Some("connecting") => t("fenbase_connecting"),
                    _ => t("fenbase_offline"),
                };
                format!("{server} · {state}")
            } else {
                server
            };
            let button = if current {
                secondary_button(("fenbase-logout", index), t("fenbase_logout"), false)
                    .opacity(if busy { 0.55 } else { 1.0 })
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.fenbase_action("fenbase.logout", json!({}), window, cx)
                    }))
                    .into_any_element()
            } else {
                let target = name.clone();
                secondary_button(("fenbase-use", index), t("fenbase_use"), false)
                    .opacity(if busy { 0.55 } else { 1.0 })
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.fenbase_action("fenbase.use", json!({ "name": target }), window, cx)
                    }))
                    .into_any_element()
            };
            card = card.child(
                h_flex()
                    .min_h(px(48.0))
                    .gap(px(14.0))
                    .child(
                        v_flex()
                            .flex_1()
                            .min_w_0()
                            .child(div().text_size(px(13.0)).truncate().child(name))
                            .child(div().text_size(px(12.0)).text_color(c("f_muted")).truncate().child(detail)),
                    )
                    .child(button),
            );
        }
        if has_current {
            return vec![title, card.into_any_element()];
        }
        let Some(input) = &self.fenbase.input else {
            return vec![title, card.into_any_element()];
        };
        let field = h_flex()
            .min_h(px(48.0))
            .gap(px(10.0))
            .child(
                div()
                    .h(px(30.0))
                    .flex_1()
                    .min_w_0()
                    .px(px(9.0))
                    .rounded(px(7.0))
                    .border_1()
                    .border_color(c("f_field"))
                    .bg(c("f_card"))
                    .flex()
                    .items_center()
                    .text_size(px(13.0))
                    .child(Input::new(input)),
            )
            .child(
                primary_button("fenbase-connect", t("fenbase_connect"))
                    .opacity(if busy { 0.55 } else { 1.0 })
                    .on_click(cx.listener(|this, _, window, cx| this.connect_fenbase(window, cx))),
            );
        let card = card.child(field).when_some(self.fenbase.error.clone(), |d, error| {
            d.child(div().pb(px(10.0)).text_size(px(12.0)).text_color(c("f_muted")).child(error))
        });
        vec![title, card.into_any_element()]
    }
}
