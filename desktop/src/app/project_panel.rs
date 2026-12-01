//! FEN-318: the project page's right pane, the project's details: a top row
//! with the knowledge book, project settings (gear) and close, the Sessions /
//! Ingestions segment (FEN-296 had put it in the window's title bar, which is
//! gone), then the threads grouped under status labels, with no cards
//! (FEN-394; `FennecWindow::project` in app.rs). No large icon or name (the user found them redundant).
//!
//! Closing the pane gives the channel the whole width; a button at the
//! channel's top right opens it again. Whether it is closed is kept with
//! the window's other local state (`side_hidden`).
use super::*;
use crate::ui::{self, c};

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

    /// The Sessions / Ingestions segment, with an offline note above it when
    /// the board is unreachable (FEN-75). The user had the project's large
    /// icon and name removed from here: the sidebar already shows which
    /// project this is, so the pane starts with the tabs.
    pub(super) fn side_head(&self, p: &Project, now: u64, cx: &mut Context<Self>) -> impl IntoElement {
        v_flex()
            .id("side-head")
            .debug_selector(|| "side-head".into())
            .w_full()
            .flex_none()
            .items_center()
            .gap(px(8.0))
            .when(p.sync_status == "offline", |d| d.child(offline_badge(&p.synced_at, now)))
            .child(self.side_tabs(cx))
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
                .when(!on, |d| d.hover(|s| s.text_color(c("f_text"))).active(|s| s.bg(c("f_line"))))
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.side_tab = which;
                    // FEN-334: the list shows from what was prefetched, and
                    // is read again at once.
                    if which == SideTab::Ingestions {
                        this.ingestions_tab_opened(cx);
                    }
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
}
