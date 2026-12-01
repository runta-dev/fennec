//! FEN-318: the project page's right pane, the project's details: a top row
//! with the knowledge book, project settings (gear) and close, the
//! project's large icon and name, the Sessions / Ingestions segment (FEN-296
//! had put it in the window's title bar, which is gone), then the threads
//! grouped in rounded cards (`FennecWindow::project` in app.rs).
//!
//! Closing the pane gives the channel the whole width; a button at the
//! channel's top right opens it again. Whether it is closed is kept with
//! the window's other local state (`side_hidden`).
use super::*;
use crate::ui::{self, c};

/// The large project icon at the top of the pane.
const HEAD_ICON: f32 = 64.0;

impl FennecWindow {
    /// The pane's top row. Like the sidebar's, it moves the window; the
    /// buttons keep their clicks to themselves.
    pub(super) fn side_top(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let id = p.id.clone();
        h_flex()
            .id("side-top")
            .debug_selector(|| "side-top".into())
            .w_full()
            .h(px(rail::TITLEBAR_HEIGHT))
            .flex_none()
            .px(px(10.0))
            .gap(px(4.0))
            .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
            // FEN-246: the Fennec plan, at the top left of the pane.
            .children(self.plan_chip(cx))
            .child(div().flex_1())
            .child(self.knowledge_button(cx))
            .child(
                ui::icon_button("side-settings", "gear")
                    .debug_selector(|| "side-settings".into())
                    .rounded_full()
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.go(Route::Settings(id.clone(), crate::project_settings::Tab::General), window, cx)
                    })),
            )
            .child(
                ui::icon_button("side-close", "close")
                    .debug_selector(|| "side-close".into())
                    .rounded_full()
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.side_hidden = true;
                        cx.notify();
                    })),
            )
    }

    /// The project's large icon and name, an offline note when its board is
    /// unreachable (FEN-75), and the Sessions / Ingestions segment.
    pub(super) fn side_head(&self, p: &Project, now: u64, cx: &mut Context<Self>) -> impl IntoElement {
        v_flex()
            .id("side-head")
            .debug_selector(|| "side-head".into())
            .w_full()
            .flex_none()
            .items_center()
            .pt(px(4.0))
            .pb(px(4.0))
            .gap(px(10.0))
            .child(ui::project_icon(p, HEAD_ICON))
            .child(
                div()
                    .max_w_full()
                    .px(px(12.0))
                    .truncate()
                    .text_size(px(17.0))
                    .font_weight(FontWeight::SEMIBOLD)
                    .child(p.display_name()),
            )
            .when(p.sync_status == "offline", |d| d.child(offline_badge(&p.synced_at, now)))
            .child(div().pt(px(2.0)).child(self.side_tabs(cx)))
    }

    /// FEN-296: Sessions and Ingestions; the picked one on a faint pill.
    fn side_tabs(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let tab = |id: &'static str, label: String, which: SideTab| {
            let on = self.side_tab == which;
            div()
                .id(id)
                .debug_selector(move || id.into())
                .flex_none()
                .h(px(26.0))
                .px(px(11.0))
                .flex()
                .items_center()
                .rounded(px(13.0))
                .when(on, |d| d.bg(c("f_field")))
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(!on, |d| d.hover(|s| s.text_color(c("f_text"))))
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.side_tab = which;
                    cx.notify();
                }))
                .child(label)
        };
        h_flex()
            .flex_none()
            .gap(px(4.0))
            .child(tab("tab-sessions", t("sessions"), SideTab::Sessions))
            .child(tab("tab-ingestions", t("ingestions"), SideTab::Ingestions))
    }

    /// While the pane is closed: the button at the channel's top right that
    /// opens it again.
    pub(super) fn side_open_button(&self, cx: &mut Context<Self>) -> impl IntoElement {
        ui::icon_button("side-open", "sidebar")
            .debug_selector(|| "side-open".into())
            .rounded_full()
            .bg(c("f_card"))
            .on_click(cx.listener(|this, _, _, cx| {
                this.side_hidden = false;
                cx.notify();
            }))
    }

    /// FEN-318: the project's small label floating at the top of its
    /// channel (icon and name). It moves the window, like a title bar.
    pub(super) fn channel_label(&self, p: &Project) -> impl IntoElement {
        h_flex()
            .id("channel-label")
            .debug_selector(|| "channel-label".into())
            .h(px(30.0))
            .max_w(px(320.0))
            .pl(px(5.0))
            .pr(px(12.0))
            .gap(px(7.0))
            .rounded(px(15.0))
            .bg(c("f_card"))
            .border(px(ui::HAIRLINE))
            .border_color(c("f_field"))
            .shadow_md()
            .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
            .child(ui::project_icon(p, 20.0))
            .child(
                div()
                    .min_w_0()
                    .truncate()
                    .text_size(px(13.0))
                    .font_weight(FontWeight::MEDIUM)
                    .child(p.display_name()),
            )
    }
}
