//! FEN-1327: the hidden developer panel. Nothing in the window points to it:
//! it opens the way the menu bar's developer options do, by Control-clicking
//! the account avatar (the sidebar's foot) five times within 1.8 s. It holds
//! what must stay out of ordinary Settings: the daemon's "Fenbase
//! (experimental)" switch (`fenbase` in the shared settings, off by default,
//! the same one the menu bar's developer options and `fen settings fenbase`
//! write) and, only while that switch is on, the Fenbase connection
//! (`fenbase.rs`). While the switch is off the panel asks the daemon for
//! `settings.get` alone and no `fenbase.*` call is made.
use super::*;
use crate::ui::{self, Hairline as _, c};
use serde_json::json;

const REQUIRED_CLICKS: usize = 5;
const CLICK_WINDOW: Duration = Duration::from_millis(1800);

#[derive(Default)]
pub(crate) struct Developer {
    pub(crate) open: bool,
    /// The avatar's recent Control-clicks, oldest first.
    clicks: Vec<std::time::Instant>,
    /// The daemon's `fenbase` switch; None until `settings.get` answers.
    pub(crate) fenbase_on: Option<bool>,
    /// A change of the switch is on its way to the daemon.
    saving: bool,
}

impl FennecWindow {
    /// One Control-click on the avatar; the fifth within the window opens
    /// the panel.
    pub(super) fn developer_click(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let now = std::time::Instant::now();
        self.developer.clicks.retain(|at| now.duration_since(*at) <= CLICK_WINDOW);
        self.developer.clicks.push(now);
        if self.developer.clicks.len() >= REQUIRED_CLICKS {
            self.developer.clicks.clear();
            self.open_developer(window, cx);
        }
    }

    fn open_developer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.developer.open = true;
        cx.notify();
        if crate::preview::active() {
            return;
        }
        // The switch is the daemon's: read it each time the panel opens, it
        // may have been changed in the menu bar or by `fen settings`.
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call("settings.get", json!({})) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                let Ok(settings) = result else { return };
                if settings["fenbase"] == true {
                    this.developer.fenbase_on = Some(true);
                    this.load_fenbase(window, cx);
                } else if this.developer.fenbase_on == Some(true) {
                    this.fenbase_went_off(window, cx);
                } else {
                    this.developer.fenbase_on = Some(false);
                }
                cx.notify();
            });
        }));
    }

    pub(super) fn close_developer(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.developer.open {
            return;
        }
        self.developer.open = false;
        // Typed connection fields do not wait behind a closed panel.
        for input in &self.fenbase.inputs {
            input.update(cx, |s, cx| s.set_value("", window, cx));
        }
        self.fenbase.error = None;
        self.focus.focus(window, cx);
        cx.notify();
    }

    /// Writes the daemon's `fenbase` switch. On: the connection rows show
    /// and `fenbase.status` is read. Off: the daemon closes the connection,
    /// and here the rows, what they read and a sessions list that came from
    /// Fenbase go away; saved contexts and remote sessions are left alone.
    fn set_fenbase_enabled(&mut self, on: bool, window: &mut Window, cx: &mut Context<Self>) {
        if self.developer.saving || self.developer.fenbase_on == Some(on) || crate::preview::active() {
            return;
        }
        self.developer.saving = true;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move { crate::control::call("settings.set", json!({ "fenbase": on })) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.developer.saving = false;
                match result {
                    Ok(settings) if settings["fenbase"] == true => {
                        this.developer.fenbase_on = Some(true);
                        this.load_fenbase(window, cx);
                    }
                    Ok(_) => this.fenbase_went_off(window, cx),
                    Err(_) => this.say(t("try_again"), cx),
                }
                cx.notify();
            });
        }));
    }

    pub(super) fn developer_dialog(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        const WIDTH: f32 = 420.0;
        if !self.developer.open {
            return None;
        }
        let on = self.developer.fenbase_on == Some(true);
        let saving = self.developer.saving;
        // The same On / Off pair ordinary Settings uses for its switches.
        let choice = |id: &'static str, label: String, selected: bool, value: bool| {
            div()
                .id(id)
                .h(px(28.0))
                .px(px(10.0))
                .rounded(px(6.0))
                .flex()
                .items_center()
                .text_size(px(12.5))
                .text_color(if selected { c("f_text") } else { c("f_muted") })
                .when(selected, |d| d.bg(c("f_card")).shadow(ui::selection_ring()))
                .opacity(if saving { 0.55 } else { 1.0 })
                .when(!selected && !saving, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                .on_click(cx.listener(move |this, _, window, cx| this.set_fenbase_enabled(value, window, cx)))
                .child(label)
        };
        let head = h_flex()
            .gap(px(10.0))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .text_size(px(15.0))
                    .font_weight(FontWeight::MEDIUM)
                    .child(t("developer_options")),
            )
            .child(
                ui::icon_button("developer-close", "close")
                    .on_click(cx.listener(|this, _, window, cx| this.close_developer(window, cx))),
            );
        let switch = h_flex()
            .min_h(px(48.0))
            .gap(px(14.0))
            .child(div().flex_1().min_w_0().text_size(px(13.0)).child(t("fenbase_experimental")))
            .child(
                h_flex()
                    .p(px(2.0))
                    .gap(px(2.0))
                    .rounded(px(8.0))
                    .bg(c("f_line"))
                    .child(choice("developer-fenbase-on", t("on"), on, true))
                    .child(choice("developer-fenbase-off", t("off"), !on, false)),
            );
        let card = v_flex()
            .id("developer-panel")
            .max_h(px(560.0))
            .overflow_y_scroll()
            .w(px(WIDTH))
            .pt(px(16.0))
            .px(px(18.0))
            .pb(px(10.0))
            .gap(px(4.0))
            .rounded(px(14.0))
            .border_1()
            .border_color(c("f_field"))
            .bg(c("f_card"))
            .shadow_lg()
            .on_click(|_, _, cx| cx.stop_propagation())
            .child(head)
            .child(switch.sep_t())
            // Off: no connection rows, and nothing was asked of Fenbase.
            .when(on, |card| card.children(self.fenbase_rows(cx)));
        let scrim = div()
            .id("developer-scrim")
            .absolute()
            .inset_0()
            .flex()
            .items_center()
            .justify_center()
            .occlude()
            .on_click(cx.listener(|this, _, window, cx| this.close_developer(window, cx)))
            .child(motion::backdrop("developer-scrim-in", div().absolute().inset_0().bg(hsla(0.0, 0.0, 0.0, 0.35))))
            .child(motion::dialog("developer-card-in", card));
        Some(scrim.into_any_element())
    }
}
