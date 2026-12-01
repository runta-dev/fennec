//! FEN-300: the channel's messages as chat bubbles, like a messenger. The
//! person's sit on the right in a brighter bubble, the owner agent's on the
//! left; a time shows centred between messages that are far apart
//! (`local_time::chat_gap`), not on every one. Both colors are the text
//! color laid thinly over the page, so they follow the theme: in dark mode
//! the person's bubble is the lighter one, in light mode the deeper gray.
use super::*;

/// What a click on a link in a bubble does (FEN-316: a `KEY-n` opens that
/// thread's session modal; anything else opens in the browser).
pub(super) type LinkClick = Arc<dyn Fn(&SharedString, &mut Window, &mut App) + Send + Sync>;

/// FEN-366: a message row's hover group: its tray shows while it's hovered.
pub(super) const ROW_GROUP: &str = "main-row";

/// FEN-366: how long Grok Bot's focus ring plays on a message a quote
/// jumped to (`sand-message-focus-ring`, 2.5 s ease-out).
pub(super) const RING: Duration = Duration::from_millis(2500);

/// FEN-366: opens a message's menu on a right-click.
pub(super) type MenuOpen = Box<dyn Fn(&MouseDownEvent, &mut Window, &mut App)>;

/// One message of the list, sent or on its way.
#[derive(Default)]
pub(super) struct Row {
    pub key: String,
    pub agent: bool,
    /// When it was sent (RFC 3339); now for a message on its way.
    pub at: String,
    pub body: SharedString,
    pub images: Option<AnyElement>,
    pub pending: bool,
    /// FEN-312: a thread event, drawn centred as it is instead of a bubble.
    pub note: Option<AnyElement>,
    pub on_link: Option<LinkClick>,
    /// FEN-316: buttons under the message (an owner-agent reply's Mark done).
    pub actions: Vec<AnyElement>,
    /// FEN-338: the message's first parts, each followed by its buttons
    /// (a review list's items); `body` is what comes after the last one.
    pub sections: Vec<(SharedString, Vec<AnyElement>)>,
    /// FEN-344: how far below its place it is drawn while it rises in (px).
    pub rise: f32,
    /// FEN-366: the quote of the message it replies to, above it.
    pub quote: Option<AnyElement>,
    /// FEN-366: the hover tray beside the bubble, and the right-click menu.
    pub tray: Option<AnyElement>,
    pub on_menu: Option<MenuOpen>,
    /// FEN-366: the focus ring's animation id while it plays here.
    pub ring: Option<SharedString>,
}

/// The rows as bubbles, with the times between them, and the index (among
/// them) of the row keyed `focus`, drawn highlighted (FEN-312), and of the
/// row keyed `ring` (FEN-366: a quote's message, jumped to).
pub(super) fn bubbles(rows: Vec<Row>, focus: Option<&str>, ring: Option<&str>) -> (Vec<AnyElement>, Option<usize>, Option<usize>) {
    let mut focus_ix = None;
    let mut ring_ix = None;
    let mut items = Vec::with_capacity(rows.len());
    // The side of the last bubble (None after an event line) and its time.
    let mut last: Option<(Option<bool>, String)> = None;
    for row in rows {
        let divider = match &last {
            None => !row.at.is_empty(),
            Some((_, prev)) => crate::local_time::chat_gap(prev, &row.at),
        };
        if divider {
            items.push(time_divider(&row.at));
        }
        // A message right after another from the same side sits closer to it.
        let follows = !divider && last.as_ref().is_some_and(|(agent, _)| *agent == Some(row.agent));
        let side = row.note.is_none().then_some(row.agent);
        if !row.at.is_empty() {
            last = Some((side, row.at.clone()));
        }
        let focused = focus == Some(row.key.as_str());
        if focused {
            focus_ix = Some(items.len());
        }
        if ring == Some(row.key.as_str()) {
            ring_ix = Some(items.len());
        }
        let item = match row.note {
            Some(note) => h_flex()
                .w_full()
                .justify_center()
                .pt(px(10.0))
                .child(lowered(div().child(note), row.rise))
                .into_any_element(),
            None => bubble(row, follows),
        };
        items.push(if focused {
            div()
                .w_full()
                .mx(px(-8.0))
                .px(px(8.0))
                .pb(px(4.0))
                .rounded(px(12.0))
                .bg(c("accent").opacity(0.10))
                .child(item)
                .into_any_element()
        } else {
            item
        });
    }
    (items, focus_ix, ring_ix)
}

fn time_divider(at: &str) -> AnyElement {
    h_flex()
        .w_full()
        .justify_center()
        .pt(px(16.0))
        .pb(px(6.0))
        .child(div().text_size(px(11.5)).text_color(c("f_muted")).child(crate::local_time::chat_divider(at)))
        .into_any_element()
}

/// A bubble's fill: `f_text` at this opacity.
fn fill(agent: bool) -> f32 {
    match (agent, crate::settings::get().dark) {
        // FEN-342: #1c1c1c over #111111, Grok bot's reply surface.
        (true, true) => 0.047,
        (true, false) => 0.045,
        (false, true) => 0.15,
        (false, false) => 0.085,
    }
}

/// FEN-318: while the owner agent works, a small bubble on its side with
/// three grey dots that rise and brighten in turn (a typing indicator); it
/// replaced the "Owner agent is working…" line. FEN-344: `rise` is the last
/// message's while it rises in, so the bubble right under it moves with it
/// instead of overlapping.
pub(super) fn typing(rise: f32) -> AnyElement {
    h_flex()
        .w_full()
        .pt(px(10.0))
        .child(lowered(
            h_flex()
                .id("main-typing")
                .debug_selector(|| "main-typing".into())
                .h(px(36.0))
                .px(px(14.0))
                .items_center()
                // FEN-426: Grok Bot's bubble surface, a 36 px pill.
                .map(|d| ui::bubble_surface(d, c("f_text").opacity(fill(true)), true))
                .child(typing_dots()),
            rise,
        ))
        .into_any_element()
}

/// The typing dots' size and spacing.
pub(crate) const DOT: f32 = 6.0;
pub(crate) const DOT_GAP: f32 = 4.0;

/// FEN-372: Grok Bot's typing dots. Each runs a 1.4 s ease-in-out cycle:
/// opacity .35 → 1 → .35, rising 2 px at 30%; the dots are .32 s and .16 s
/// ahead of the last. With Reduce motion they only brighten, over 1.6 s.
/// The dots are painted, not laid out: one fixed-size canvas moves them, so
/// a frame of theirs changes no layout. One clock drives every bubble.
fn typing_dots() -> impl IntoElement {
    let size = gpui::size(px(3.0 * DOT + 2.0 * DOT_GAP), px(DOT));
    // FEN-368: in the cached message list the motion layer paints them, so
    // their frames don't build the list again.
    super::super::motion_layer::typing_dots(size, paint_typing_dots, || {
        canvas(
            |_, _, _| {},
            |bounds, _, window, _| {
                paint_typing_dots(bounds, window);
                window.request_animation_frame();
            },
        )
        .w(size.width)
        .h(size.height)
        .flex_none()
        .into_any_element()
    })
}

/// The three dots in `bounds`, where they are in their cycle now.
fn paint_typing_dots(bounds: Bounds<Pixels>, window: &mut Window) {
    let still = ui::reduce_motion();
    let period = if still { 1.6 } else { 1.4 };
    let now = typing_clock();
    let color = c("f_muted");
    for (i, lead) in [0.32f32, 0.16, 0.0].into_iter().enumerate() {
        let (opacity, lift) = typing_dot_at(((now + lead) / period).rem_euclid(1.0));
        let lift = if still { 0.0 } else { lift };
        let origin = point(
            bounds.left() + px(i as f32 * (DOT + DOT_GAP)),
            bounds.top() - px(lift),
        );
        window.paint_quad(
            gpui::fill(Bounds::new(origin, size(px(DOT), px(DOT))), color.opacity(opacity))
                .corner_radii(px(DOT / 2.0)),
        );
    }
}

/// Seconds on the typing dots' shared clock.
pub(crate) fn typing_clock() -> f32 {
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    START.get_or_init(std::time::Instant::now).elapsed().as_secs_f32()
}

/// A dot's (opacity, rise in px) at `p` (0..1) of its cycle: keyframes at
/// 0% / 30% / 60% / 100% of .35 / 1 / .35 / .35, eased in and out between.
fn typing_dot_at(p: f32) -> (f32, f32) {
    use crate::app::motion::EASE_IN_OUT;
    let k = if p < 0.3 {
        EASE_IN_OUT.at(p / 0.3)
    } else if p < 0.6 {
        1.0 - EASE_IN_OUT.at((p - 0.3) / 0.3)
    } else {
        0.0
    };
    (0.35 + 0.65 * k, 2.0 * k)
}

#[cfg(test)]
mod typing_dot_tests {
    use super::typing_dot_at;

    #[test]
    fn a_dot_peaks_at_30_percent_and_rests_after_60() {
        assert_eq!(typing_dot_at(0.0), (0.35, 0.0));
        let (o, lift) = typing_dot_at(0.3);
        assert!((o - 1.0).abs() < 1e-3 && (lift - 2.0).abs() < 1e-3);
        assert_eq!(typing_dot_at(0.6), (0.35, 0.0));
        assert_eq!(typing_dot_at(0.9), (0.35, 0.0));
    }
}

/// FEN-348: like Grok bot, a message's images sit on their own above its
/// text bubble, on the sender's side, 8 px apart; a message with only images
/// has no bubble at all. Its buttons go in the bubble, or under the images
/// when there is no text.
fn bubble(row: Row, follows: bool) -> AnyElement {
    let fill = fill(row.agent);
    let has_body = !row.body.trim().is_empty() || !row.sections.is_empty();
    let agent = row.agent;
    let actions_row = |key: String, actions: Vec<AnyElement>, top: f32| {
        // Bottom-right of the bubble, one or several (FEN-316).
        h_flex()
            .debug_selector(move || format!("main-actions-{key}"))
            .w_full()
            .justify_end()
            .flex_wrap()
            .gap(px(6.0))
            .mt(px(top))
            .children(actions)
    };
    let (bubble_actions, loose) = if has_body { (row.actions, Vec::new()) } else { (Vec::new(), row.actions) };
    let loose_actions =
        (!loose.is_empty()).then(|| actions_row(row.key.clone(), loose, 0.0).when(agent, |d| d.justify_start()));
    let radius = ui::BUBBLE_RADIUS;
    let ring = row.ring.clone();
    let text_bubble = has_body.then(|| {
        v_flex()
            .relative()
            .min_w_0()
            .max_w_full()
            .px(px(14.0))
            .py(px(9.0))
            // FEN-426: Grok Bot's surface (18 px radius, 0.5 px edge); a
            // one-line message of the person's is still a pill (FEN-348).
            .map(|d| ui::bubble_surface(d, c("f_text").opacity(fill), agent))
            .map(|d| {
                let key = row.key.clone();
                let markdown = |id: String, body: SharedString| {
                    let text = gpui_base::text::TextView::markdown(SharedString::from(id), body)
                        .style(ui::markdown_style())
                        .text_size(px(13.5))
                        .text_color(c("f_text"))
                        // FEN-396: ```mermaid fences draw as diagrams, parsed once per message.
                        .plugin(crate::mermaid::MermaidPlugin);
                    match row.on_link.clone() {
                        Some(on_link) => text.on_link_click(move |url, _, window, cx| on_link(url, window, cx)),
                        None => text,
                    }
                };
                let mut parts: Vec<AnyElement> = Vec::new();
                let count = row.sections.len();
                for (i, (text, actions)) in row.sections.into_iter().enumerate() {
                    parts.push(markdown(format!("main:{key}:{i}"), text).into_any_element());
                    // FEN-338: an item's Mark done right after the item.
                    let key = key.clone();
                    parts.push(
                        h_flex()
                            .debug_selector(move || format!("main-item-actions-{key}-{i}"))
                            .w_full()
                            .justify_end()
                            .flex_wrap()
                            .gap(px(6.0))
                            .mt(px(4.0))
                            .mb(px(6.0))
                            .children(actions)
                            .into_any_element(),
                    );
                }
                if !row.body.trim().is_empty() {
                    parts.push(markdown(format!("main:{key}:{count}"), row.body).into_any_element());
                }
                let selector = key.clone();
                d.child(v_flex().debug_selector(move || format!("main-message-{selector}")).children(parts))
            })
            .when(!bubble_actions.is_empty(), |d| d.child(actions_row(row.key.clone(), bubble_actions, 10.0)))
            .when_some(ring.clone(), |d, id| d.child(focus_ring(id, radius)))
    });
    // No text: the ring goes round the images.
    let column_ring = if has_body { None } else { ring };
    // Grok Bot: the quote sits 4 px above the bubble (the column's gap is 8).
    let quote = row.quote.map(|q| div().flex().mb(px(-4.0)).child(q));
    h_flex()
        .w_full()
        .when(!agent, |d| d.justify_end())
        .pt(px(if follows { 4.0 } else { 10.0 }))
        .when(row.pending, |d| d.opacity(0.55))
        .group(ROW_GROUP)
        .child(lowered(
            v_flex()
                .relative()
                .flex_initial()
                .min_w_0()
                // The person's are narrower, like the reference; the agent's
                // carry lists and code, so they get more room.
                .max_w(relative(if agent { 0.8 } else { 0.68 }))
                .gap(px(8.0))
                .when(agent, |d| d.items_start())
                .when(!agent, |d| d.items_end())
                .children(quote)
                .children(row.images)
                .children(loose_actions)
                .children(text_bubble)
                .when_some(column_ring, |d, id| d.child(focus_ring(id, 12.0)))
                .children(row.tray)
                .when_some(row.on_menu, |d, open| d.on_mouse_down(MouseButton::Right, open)),
            row.rise,
        ))
        .into_any_element()
}

/// FEN-366: Grok Bot's focus ring (`@keyframes` of
/// `sand-message-focus-ring`): a 3 px ring in the text color grows out of
/// the bubble's edge by 8% of 2.5 s, holds until 40%, then fades out, each
/// stretch ease-out. It is drawn over the bubble, outside it, so nothing
/// moves. Reduce motion shows it still, then it goes.
fn focus_ring(id: SharedString, radius: f32) -> AnyElement {
    let ring = |spread: f32, alpha: f32| {
        div()
            .absolute()
            .top(px(-spread))
            .left(px(-spread))
            .right(px(-spread))
            .bottom(px(-spread))
            .rounded(px(radius + spread))
            .border(px(spread))
            .border_color(c("f_text").opacity(alpha))
    };
    if ui::reduce_motion() {
        return ring(3.0, 1.0).into_any_element();
    }
    let ease_out = |t: f32| super::enter::bezier((0.0, 0.0, 0.58, 1.0), t);
    ring(0.0, 0.0)
        .with_animation(id, Animation::new(RING), move |d, t| {
            let (spread, alpha) = if t < 0.08 {
                (3.0 * ease_out(t / 0.08), 1.0)
            } else if t < 0.4 {
                (3.0, 1.0)
            } else {
                (3.0, 1.0 - ease_out((t - 0.4) / 0.6))
            };
            d.top(px(-spread))
                .left(px(-spread))
                .right(px(-spread))
                .bottom(px(-spread))
                .rounded(px(radius + spread))
                .border(px(spread))
                .border_color(c("f_text").opacity(alpha))
        })
        .into_any_element()
}

/// FEN-344: `inner` drawn `rise` px below its place. It is the row's child,
/// not the row: the list's scroll size is the union of its rows' layout
/// bounds, relative offsets included, so offsetting a row would grow the
/// list and the pinned scroll would swallow the motion (and then jump back).
fn lowered<E: Styled>(inner: E, rise: f32) -> E {
    if rise > 0.0 { inner.relative().top(px(rise)) } else { inner }
}
