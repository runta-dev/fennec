//! FEN-1170: Settings › Fenbase. Desktop has no Fenbase client of its own: the
//! daemon keeps the one connection (`internal/fenbaselink`, shared with the
//! fen CLI and the menu bar) and this section only reads `fenbase.status` and
//! asks for `fenbase.connect` / `fenbase.disconnect`. The connection string
//! goes to the daemon once and is never read back; status carries the target
//! without its password.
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

    fn disconnect_fenbase(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.fenbase.busy {
            return;
        }
        self.fenbase.busy = true;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call("fenbase.disconnect", json!({})) })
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

    /// The section: one card. Connected, it shows the server and a
    /// Disconnect button; otherwise the connection-string field and Connect.
    pub(crate) fn fenbase_section(&self, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let title = div()
            .mt(px(8.0))
            .text_size(px(13.0))
            .font_weight(FontWeight::MEDIUM)
            .child(t("fenbase"))
            .into_any_element();
        let card = v_flex()
            .px(px(14.0))
            .py(px(4.0))
            .bg(c("f_card"))
            .rounded(px(11.0))
            .border_1()
            .border_color(c("f_line"));
        let busy = self.fenbase.busy;
        let status = self.fenbase.status.as_ref().filter(|s| s["configured"] == true);
        if let Some(status) = status {
            let target = status["status"]["target"].as_str().unwrap_or_default().to_owned();
            let state = match status["status"]["state"].as_str() {
                Some("connected") => t("fenbase_connected"),
                Some("failed") => t("fenbase_rejected"),
                Some("connecting") => t("fenbase_connecting"),
                _ => t("fenbase_offline"),
            };
            let row = h_flex()
                .min_h(px(48.0))
                .gap(px(14.0))
                .child(
                    v_flex()
                        .flex_1()
                        .min_w_0()
                        .child(div().text_size(px(13.0)).truncate().child(target))
                        .child(div().text_size(px(12.0)).text_color(c("f_muted")).child(state)),
                )
                .child(
                    secondary_button("fenbase-disconnect", t("fenbase_disconnect"), false)
                        .opacity(if busy { 0.55 } else { 1.0 })
                        .on_click(cx.listener(|this, _, window, cx| this.disconnect_fenbase(window, cx))),
                );
            return vec![title, card.child(row).into_any_element()];
        }
        let Some(input) = &self.fenbase.input else {
            return vec![title];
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
