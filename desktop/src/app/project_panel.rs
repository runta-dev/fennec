//! FEN-318: the project page's right pane, the project's details: a top row
//! with the knowledge book, Integrations, project settings (gear) and close, the Sessions /
//! Ingestions segment (FEN-296 had put it in the window's title bar, which is
//! gone; since FEN-482 (#791) it stays put and only what is under it
//! scrolls), then the threads grouped under status labels, with no cards
//! (FEN-394; `FennecWindow::project` in app.rs). No large icon or name (the user found them redundant).
//!
//! Closing the pane gives the channel the whole width; a button at the
//! channel's top right opens it again. Whether it is closed is kept with
//! the window's other local state (`side_hidden`).
use super::*;
use super::segment_slide;
use crate::ui::{self, c};
use gpui::{canvas, fill};

pub(super) const SIDE_TAB_HEIGHT: f32 = 26.0;
pub(super) const SIDE_TAB_PX: f32 = 11.0;
pub(super) const SIDE_TAB_FONT_SIZE: f32 = 13.0;
pub(super) const SIDE_TAB_GAP: f32 = 4.0;

impl FennecWindow {
    /// The pane's top row. Like the sidebar's, it moves the window; the
    /// buttons keep their clicks to themselves.
    pub(super) fn side_top(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let id = p.id.clone();
        let integrations_id = id.clone();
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
            // FEN-581: "Offline" sits in this row's free space. Above the
            // tabs it pushed them down each time it came and went, and a
            // click aimed at a tab landed on the list.
            .when(p.sync_status == "offline", |d| d.child(offline_badge(&p.synced_at, sessions::now_ms())))
            .child(div().flex_1())
            .child(self.knowledge_button(cx))
            .child(
                ui::icon_button("side-integrations", "integrations")
                    .debug_selector(|| "side-integrations".into())
                    .when(matches!(self.route, Some(Route::Integrations(_))), |d| d.bg(c("f_line")))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        let route = match this.route {
                            Some(Route::Integrations(_)) => Route::Project(integrations_id.clone()),
                            _ => Route::Integrations(integrations_id.clone()),
                        };
                        this.go(route, window, cx)
                    })),
            )
            .child(
                ui::icon_button("side-settings", "gear")
                    .debug_selector(|| "side-settings".into())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.go(Route::Settings(id.clone(), crate::project_settings::Tab::General), window, cx)
                    })),
            )
            .child(
                ui::icon_button("side-close", "close")
                    .debug_selector(|| "side-close".into())
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.side_hidden = true;
                        super::screen_motion::side_toggled(false);
                        cx.notify();
                    })),
            )
    }

    /// The Sessions / Ingestions segment. The offline note (FEN-75) is in the
    /// top row since FEN-581, so the tabs never move. The user had the project's large
    /// icon and name removed from here: the sidebar already shows which
    /// project this is, so the pane starts with the tabs.
    pub(super) fn side_head(&self, slide: segment_slide::Frame, cx: &mut Context<Self>) -> impl IntoElement {
        v_flex()
            .id("side-head")
            .debug_selector(|| "side-head".into())
            .w_full()
            .flex_none()
            .items_center()
            .pb(px(super::SIDE_LIST_TOP))
            .child(self.side_tabs(slide, cx))
    }

    /// FEN-296: Sessions and Ingestions; FEN-470 (#659): Agenda; FEN-489:
    /// Sessions first again, then Agenda, Triggers, Usages. The picked one
    /// on a faint pill.
    /// FEN-418: the pill slides between them and the labels cross-fade
    /// (`segment_slide`).
    fn side_tabs(&self, slide: segment_slide::Frame, cx: &mut Context<Self>) -> impl IntoElement {
        let tab = |id: &'static str, label: String, which: SideTab| {
            let i = side_index(which);
            let lit = slide.emphasis(i);
            // FEN-677: a Tab stop; its clear 1 px edge comes out of the
            // padding, so the tab keeps its size.
            // FEN-883: match Menubar's `nav button` + `nav .tab-indicator` —
            // the tabs themselves never paint a hover/active/selected
            // background or snap text color on hover; only the sliding pill
            // behind them carries the background, and label color cross-fades
            // strictly through `slide.emphasis(i)`.
            ui::key_stop(div().id(id), ui::tab_tier::PANE, true)
                .debug_selector(move || id.into())
                .relative()
                .flex_none()
                .h(px(SIDE_TAB_HEIGHT))
                .px(px(SIDE_TAB_PX - 1.0))
                .flex()
                .items_center()
                .rounded(px(13.0))
                .cursor_pointer()
                .text_size(px(SIDE_TAB_FONT_SIZE))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted").blend(c("f_text").opacity(lit)))
                .on_click(cx.listener(move |this, _, _, cx| {
                    segment_slide::side_go(i);
                    this.side_tab = which;
                    // FEN-334: the list shows from what was prefetched, and
                    // is read again at once.
                    match which {
                        SideTab::Ingestions => this.ingestions_tab_opened(cx),
                        SideTab::Agenda => this.agenda_tab_opened(cx),
                        SideTab::Usage => this.usage_tab_opened(cx),
                        SideTab::Sessions => this.sessions_tab_opened(cx),
                    }
                    cx.notify();
                }))
                // Its laid-out border-box bounds, for the pill painted behind
                // the tabs. `key_stop` adds a 1 px transparent border, so the
                // `inset_0` child spans the padding box; expand by 1 px on
                // each side to match the full 26 px tab pill.
                .child(
                    canvas(
                        move |bounds, _, _| {
                            let outer = Bounds {
                                origin: point(bounds.origin.x - px(1.0), bounds.origin.y - px(1.0)),
                                size: size(bounds.size.width + px(2.0), bounds.size.height + px(2.0)),
                            };
                            segment_slide::SIDE_TABS.with(|t| {
                                let mut t = t.borrow_mut();
                                if t.len() <= i {
                                    t.resize(i + 1, None);
                                }
                                t[i] = Some(outer);
                            })
                        },
                        |_, _, _, _| {},
                    )
                    .absolute()
                    .inset_0(),
                )
                .child(label)
        };
        h_flex()
            .relative()
            .flex_none()
            .gap(px(SIDE_TAB_GAP))
            // The pill, under the labels, between the two tabs' bounds of
            // this frame (prepaint runs for the whole tree before paint).
            .child(
                canvas(
                    |_, _, _| {},
                    move |_, _, window, _| {
                        let pill = segment_slide::SIDE_TABS.with(|t| slide.pill(&t.borrow()));
                        if let Some(pill) = pill {
                            window.paint_quad(fill(pill, c("f_field")).corner_radii(px(13.0)));
                        }
                    },
                )
                .absolute()
                .inset_0(),
            )
            .child(tab("tab-sessions", t("sessions"), SideTab::Sessions))
            .child(tab("tab-agenda", t("agenda"), SideTab::Agenda))
            .child(tab("tab-ingestions", t("ingestions"), SideTab::Ingestions))
            .child(tab("tab-usage", t("usages"), SideTab::Usage))
    }

    /// While the pane is closed: the button at the channel's top right that
    /// opens it again.
    pub(super) fn side_open_button(&self, cx: &mut Context<Self>) -> impl IntoElement {
        ui::icon_button("side-open", "sidebar")
            .debug_selector(|| "side-open".into())
            .bg(c("f_card"))
            .on_click(cx.listener(|this, _, _, cx| {
                this.side_hidden = false;
                super::screen_motion::side_toggled(true);
                cx.notify();
            }))
    }
}

/// FEN-418: a side tab's place in the segment.
pub(super) fn side_index(tab: SideTab) -> usize {
    match tab {
        SideTab::Sessions => 0,
        SideTab::Agenda => 1,
        SideTab::Ingestions => 2,
        SideTab::Usage => 3,
    }
}
