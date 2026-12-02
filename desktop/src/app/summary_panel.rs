//! FEN-318 (user: "on hover, show the full summary on the left"): hovering a
//! Sessions card shows the thread's whole latest message (the agent's
//! summary, as Markdown) in a panel to the left of the right column, over
//! the channel, with an arrow at the card. Nothing is cut: a long summary
//! scrolls inside the panel. FEN-400 (user: "once the pointer leaves the
//! card, hide the tooltip right away, no delay"): the panel shows only
//! while the pointer is on the card and
//! goes in the same frame it leaves, with no close delay and no keeping it
//! open while the pointer is on the panel. It replaced a small popover under
//! the card that showed one line and covered the next card.
use super::*;
use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;

/// The panel's widest, and the gap kept from the sidebar.
const MAX_WIDTH: f32 = 560.0;
const MIN_WIDTH: f32 = 240.0;
const ARROW: f32 = 8.0;
const MARGIN: f32 = 12.0;

#[derive(Default)]
pub(crate) struct SummaryHover {
    /// The card under the pointer.
    card: Option<u64>,
    /// The card whose summary is shown.
    pub(crate) shown: Option<u64>,
    /// Each card's bounds as last painted, to place the panel and its arrow.
    bounds: Rc<RefCell<HashMap<u64, Bounds<Pixels>>>>,
    scroll: ScrollHandle,
}

impl SummaryHover {
    /// An invisible layer over a card that records where it was painted.
    /// FEN-581: when the shown card moves (the list reordered, rows came in,
    /// it scrolled), the window draws again so the panel follows it or goes
    /// once the card is no longer under the pointer; a card that moves away
    /// sends no "pointer left".
    pub(crate) fn tracker(&self, n: u64) -> impl IntoElement {
        let bounds = self.bounds.clone();
        let shown = self.shown == Some(n);
        canvas(
            move |b, window, _| {
                let moved = bounds.borrow_mut().insert(n, b).is_some_and(|old| old != b);
                if shown && moved {
                    window.refresh();
                }
            },
            |_, _, _, _| {},
        )
        .absolute()
        .inset_0()
    }
}

impl FennecWindow {
    /// The pointer entered or left card `n`. Leaving hides the panel at
    /// once, unless the pointer is already on another card (whose enter
    /// can arrive before this card's leave).
    pub(super) fn card_hover(&mut self, n: u64, hovered: bool, cx: &mut Context<Self>) {
        let s = &mut self.summary;
        if hovered {
            s.card = Some(n);
            if s.shown != Some(n) {
                s.shown = Some(n);
                s.scroll.set_offset(point(px(0.0), px(0.0)));
                cx.notify();
            }
        } else {
            if s.card == Some(n) {
                s.card = None;
            }
            if s.card.is_none() && s.shown.take().is_some() {
                cx.notify();
            }
        }
    }

    /// The panel for the hovered card of project `p`, if it has a summary.
    pub(super) fn summary_panel(&self, p: &Project, visible: &[u64], window: &Window) -> Option<AnyElement> {
        super::computer::occlude(None, window);
        let n = self.summary.shown?;
        if self.session_modal.is_some() {
            return None;
        }
        let r = self.requests.get(&p.id)?.iter().find(|r| r.number == n)?;
        let body = r
            .latest
            .as_ref()
            .map(|m| super::card_preview::readable_body(m.body.trim()))
            .filter(|b| !b.is_empty());
        // Why an open thread isn't moving (stalled agent, a question in its
        // session) says more than its last message, so it leads.
        let reason = match r.failure.as_str() {
            _ if r.resolved() => None,
            "" => None,
            board::STALLED_FAILURE => Some(t("stalled")),
            board::ASKING_FAILURE => Some(super::card_preview::question_preview(r.asking())),
            failure => Some(failure.to_owned()),
        };
        if body.is_none() && reason.is_none() {
            return None;
        }
        let card = *self.summary.bounds.borrow().get(&n)?;
        // FEN-581: only while the pointer is on the card where it now is. A
        // card that left the list or moved from under a still pointer gets no
        // "pointer left" (an inactive window gets no moves at all), and its
        // summary stayed over the channel.
        if !visible.contains(&n) || !card.contains(&window.mouse_position()) {
            return None;
        }
        let size = window.viewport_size();
        let (width_all, height) = (f32::from(size.width), f32::from(size.height));
        // The arrow's tip at the right column's edge: nothing of the
        // column or its cards is covered.
        let tip = width_all - self.queue_width(window);
        let width = (tip - ARROW - self.rail_width(window) - 2.0 * MARGIN).min(MAX_WIDTH);
        if width < MIN_WIDTH {
            return None;
        }
        let center = f32::from(card.center().y);
        let top = (f32::from(card.top()) - 8.0).min(height - MARGIN - 160.0).max(MARGIN);
        let arrow_y = (center - top - ARROW).max(10.0);
        let bg: Hsla = c("f_card"); // FEN-342: Grok bot's raised surface in dark
        let border = c("f_field");
        let arrow = canvas(
            |_, _, _| {},
            move |b, _, window, _| {
                let o = b.origin;
                let (w, h) = (b.size.width, b.size.height);
                let (upper, lower, point_at) = (o, point(o.x, o.y + h), point(o.x + w, o.y + h / 2.0));
                let mut fill = PathBuilder::fill();
                fill.move_to(upper);
                fill.line_to(point_at);
                fill.line_to(lower);
                fill.close();
                if let Ok(path) = fill.build() {
                    window.paint_path(path, bg);
                }
                let mut edge = PathBuilder::stroke(px(1.0));
                edge.move_to(upper);
                edge.line_to(point_at);
                edge.line_to(lower);
                if let Ok(path) = edge.build() {
                    window.paint_path(path, border);
                }
            },
        )
        .absolute()
        .top(px(arrow_y))
        // One pixel over the panel's border, so it reads as one shape.
        .left(px(-1.0))
        .w(px(ARROW + 1.0))
        .h(px(ARROW * 2.0));
        let panel = v_flex()
            .relative()
            .id("session-card-summary")
            .debug_selector(|| "session-card-summary".into())
            .w(px(width))
            .max_h(px(height - top - MARGIN))
            .min_h(px(arrow_y + ARROW * 2.0 + 14.0))
            .rounded(px(12.0))
            .bg(bg)
            .border_1()
            .border_color(border)
            .shadow_lg()
            .occlude()
            .child(canvas(|_, _, _| {}, |bounds, _, window, _| super::computer::occlude(Some(bounds), window)).absolute().inset_0())
            .child(
                h_flex()
                    .flex_none()
                    .px(px(16.0))
                    .pt(px(12.0))
                    .pb(px(6.0))
                    .gap(px(8.0))
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .child(div().flex_none().child(format!("{}-{n}", p.key)))
                    .child(div().min_w_0().truncate().child(r.title.clone())),
            )
            .child(
                div()
                    .id("session-card-summary-scroll")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .track_scroll(&self.summary.scroll)
                    .px(px(16.0))
                    .pb(px(14.0))
                    .when_some(reason, |d, reason| {
                        d.child(div().pb(px(8.0)).text_size(px(13.0)).text_color(c("bug")).child(reason))
                    })
                    .when_some(body, |d, body| {
                        d.child(
                            gpui_base::text::TextView::markdown(SharedString::from(format!("summary:{}:{n}", p.id)), body)
                                .style(ui::markdown_style())
                                .text_size(px(13.5))
                                .text_color(c("f_text"))
                                .plugin(crate::mermaid::MermaidPlugin),
                        )
                    }),
            );
        Some(
            deferred(
                anchored()
                    .position(point(px(tip - 2.0), px(top)))
                    .anchor(Anchor::TopRight)
                    .child(
                        h_flex()
                            .items_start()
                            .child(panel)
                            .child(div().relative().flex_none().w(px(ARROW)).h(px(arrow_y + ARROW * 2.0)).child(arrow)),
                    ),
            )
            .with_priority(2)
            .into_any_element(),
        )
    }
}
