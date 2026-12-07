//! FEN-300: the channel's messages as chat bubbles, like a messenger. The
//! person's sit on the right in a brighter bubble, the owner agent's on the
//! left; a time shows centred between messages that are far apart
//! (`local_time::chat_gap`), not on every one. Both colors are the text
//! color laid thinly over the page, so they follow the theme: in dark mode
//! the person's bubble is the lighter one, in light mode the deeper gray.
use super::*;

/// What a click on a link in a bubble does (FEN-316: a `KEY-n` opens that
/// thread's session modal; anything else opens in the browser).
pub(in crate::app) type LinkClick = Arc<dyn Fn(&SharedString, &mut Window, &mut App) + Send + Sync>;

/// FEN-366: a message row's hover group: its tray shows while it's hovered.
pub(super) const ROW_GROUP: &str = "main-row";

/// FEN-366: opens a message's menu on a right-click.
pub(in crate::app) type MenuOpen = Box<dyn Fn(&MouseDownEvent, &mut Window, &mut App)>;

/// One section of a channel reply (FEN-338, FEN-698).
pub(in crate::app) enum Section {
    /// Review-checklist item: Markdown body followed by its Mark done row.
    Review {
        text: SharedString,
        parsed: Option<Entity<gpui_base::text::TextViewState>>,
        actions: Vec<AnyElement>,
    },
    /// Compact pre-built block (e.g. daily self-accepted reopen rows) with an
    /// optional leading intro paragraph.
    Compact {
        lead: Option<SharedString>,
        parsed: Option<Entity<gpui_base::text::TextViewState>>,
        element: AnyElement,
    },
}

/// One message of the list, sent or on its way.
#[derive(Default)]
pub(in crate::app) struct Row {
    pub traces: Vec<crate::telemetry::Trace>,
    pub form_card: bool,
    pub key: String,
    pub agent: bool,
    /// When it was sent (RFC 3339); now for a message on its way.
    pub at: String,
    pub body: SharedString,
    pub images: Option<AnyElement>,
    pub content: Option<AnyElement>,
    /// A message on its way: drawn this opaque (0.55 until the board has
    /// it, then easing to solid); None is solid.
    pub pending: Option<f32>,
    /// FEN-312: a thread event, drawn centred as it is instead of a bubble.
    pub note: Option<AnyElement>,
    pub on_link: Option<LinkClick>,
    /// FEN-316: buttons under the message (an owner-agent reply's Mark done).
    pub actions: Vec<AnyElement>,
    /// FEN-338 / FEN-698: review items (each with its Mark done row) or
    /// compact daily-summary reopen rows; `body` is what comes after the last one.
    pub sections: Vec<Section>,
    /// FEN-667: the parsed Markdown of `body`, kept between builds (`DerivedCache::texts`).
    pub body_text: Option<Entity<gpui_base::text::TextViewState>>,
    /// FEN-344: how far below its place it is drawn while it rises in (px).
    pub rise: f32,
    /// FEN-366: the quote of the message it replies to, above it.
    pub quote: Option<AnyElement>,
    /// FEN-366: the hover tray beside the bubble, and the right-click menu.
    pub tray: Option<AnyElement>,
    pub on_menu: Option<MenuOpen>,
    /// FEN-440: a line above the bubble, on its side (the thread modal's
    /// author and time).
    pub caption: Option<AnyElement>,
    /// FEN-452: far from the view, drawn as an empty box this tall (its
    /// height when last built), and the time divider before it too.
    pub spacer: Option<f32>,
    pub divider_spacer: Option<f32>,
    /// FEN-1080: optional secondary tab-group index inside `tab_tier::CHANNEL`
    /// so channel rows walk newest-first when Tab leaves the message box.
    pub tab_order: Option<isize>,
}

/// FEN-452: the list's items as built: each one's key (a row's own, a
/// time divider's `cull::divider_key`) and whether it was built in full.
#[derive(Default)]
pub(in crate::app) struct Built {
    pub keys: Vec<String>,
    pub full: Vec<bool>,
}

/// The rows as bubbles, with the times between them, and the index (among
/// them) of the row `lit` names: a message jumped to (FEN-432), drawn on
/// the accent at that strength (0..=1).
pub(in crate::app) fn bubbles(rows: Vec<Row>, lit: Option<(&str, f32)>) -> (Vec<AnyElement>, Option<usize>) {
    let (items, lit_ix, _) = bubbles_built(rows, lit);
    (items, lit_ix)
}

/// `bubbles`, with what was built (FEN-452).
pub(in crate::app) fn bubbles_built(rows: Vec<Row>, lit: Option<(&str, f32)>) -> (Vec<AnyElement>, Option<usize>, Built) {
    let mut lit_ix = None;
    let mut items = Vec::with_capacity(rows.len());
    let mut built = Built::default();
    // The side of the last bubble (None after an event line) and its time.
    let mut last: Option<(Option<bool>, String)> = None;
    for row in rows {
        let divider = match &last {
            None => !row.at.is_empty(),
            Some((_, prev)) => crate::local_time::chat_gap(prev, &row.at),
        };
        if divider {
            built.keys.push(super::cull::divider_key(&row.key));
            built.full.push(row.divider_spacer.is_none());
            items.push(match row.divider_spacer {
                Some(h) => spacer(h),
                None => time_divider(&row.at),
            });
        }
        // A message right after another from the same side sits closer to it.
        let follows = !divider && last.as_ref().is_some_and(|(agent, _)| *agent == Some(row.agent));
        let side = row.note.is_none().then_some(row.agent);
        if !row.at.is_empty() {
            last = Some((side, row.at.clone()));
        }
        let light = lit.filter(|(key, _)| *key == row.key).map(|(_, light)| light);
        if light.is_some() {
            lit_ix = Some(items.len());
        }
        // The row's own top padding: the band starts 6 px above its content.
        let pad = if row.note.is_some() || !follows { 10.0 } else { 4.0 };
        built.keys.push(row.key.clone());
        built.full.push(row.spacer.is_none());
        if let Some(h) = row.spacer {
            items.push(spacer(h));
            continue;
        }
        let measurement_key = row.key.clone();
        let tab_order = row.tab_order;
        let item = match row.note {
            Some(note) => h_flex()
                .debug_selector({ let key = row.key.clone(); move || format!("main-message-{key}") })
                .w_full()
                .when_some(row.on_menu, |d, open| d.capture_any_mouse_down(open))
                .justify_center()
                .pt(px(10.0))
                .child(lowered(h_flex().w_full().min_w_0().justify_center().child(note), row.rise))
                .into_any_element(),
            None => bubble(row, follows),
        };
        let item = match tab_order {
            Some(order) => div()
                .w_full()
                .tab_group()
                .tab_index(crate::ui::tab_tier::CHANNEL)
                .tab_stop(false)
                .child(div().w_full().tab_group().tab_index(order).tab_stop(false).child(item))
                .into_any_element(),
            None => item,
        };
        let item = crate::interaction::row(&measurement_key, item);
        items.push(match light {
            Some(light) => lit_row(item, light, pad),
            None => item,
        });
    }
    (items, lit_ix, built)
}

/// FEN-452: an item far from the view: nothing but its height.
fn spacer(h: f32) -> AnyElement {
    div().w_full().flex_none().h(px(h)).into_any_element()
}

/// FEN-432: a row jumped to, on a band of the accent colour that fades
/// with `light`. The band is an absolute layer under the row, reaching a
/// little past it, so the row is laid out exactly as when it isn't lit
/// (only a colour changes while it fades).
fn lit_row(item: AnyElement, light: f32, pad: f32) -> AnyElement {
    div()
        .relative()
        .w_full()
        .child(
            div()
                .debug_selector(|| "main-lit".into())
                .absolute()
                .top(px(pad - 6.0))
                .bottom(px(-6.0))
                .left(px(-8.0))
                .right(px(-8.0))
                .rounded(px(14.0))
                .bg(c("accent").opacity(super::seek::TINT * light.clamp(0.0, 1.0))),
        )
        .child(item)
        .into_any_element()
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

/// FEN-609: when no agent or model is available to answer the person's message,
/// show a restrained notice bubble with a menu-bar action instead of spinning
/// the typing indicator forever.
pub(super) fn agent_notice(message: String, action: AnyElement, rise: f32) -> AnyElement {
    // FEN-1129: the notice is below every row, so its action comes first in
    // the channel's newest-first Tab order (rows use `-(row_index)`, FEN-1080).
    let notice = h_flex()
        .w_full()
        .pt(px(10.0))
        .child(lowered(
            v_flex()
                .id("main-agent-notice")
                .debug_selector(|| "main-agent-notice".into())
                .max_w(relative(0.8))
                .px(px(14.0))
                .py(px(9.0))
                .gap(px(10.0))
                .map(|d| ui::bubble_surface(d, c("f_text").opacity(fill(true)), true))
                .child(div().text_size(px(13.5)).text_color(c("f_text")).child(message))
                .child(h_flex().w_full().justify_end().child(action)),
            rise,
        ));
    div()
        .w_full()
        .tab_group()
        .tab_index(crate::ui::tab_tier::CHANNEL)
        .tab_stop(false)
        .child(div().w_full().tab_group().tab_index(isize::MIN).tab_stop(false).child(notice))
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
/// FEN-675: the person's message keeps the lines they typed (Shift+Enter).
/// Markdown reflows a single line break into a space, which suits an
/// agent's wrapped prose but showed "line one line two" for two typed
/// lines. Outside code fences, a break between two non-empty lines becomes
/// a hard one (two trailing spaces).
/// FEN-677: the thread detail keeps them too (the person's request and
/// their later messages in it).
pub(in crate::app) fn keep_typed_lines(body: &str) -> String {
    let mut out = String::with_capacity(body.len() + 16);
    let mut fenced = false;
    let mut lines = body.split('\n').peekable();
    while let Some(line) = lines.next() {
        let line = line.strip_suffix('\r').unwrap_or(line);
        let fence = matches!(line.trim_start().get(..3), Some("```" | "~~~"));
        if fence {
            fenced = !fenced;
        }
        out.push_str(line);
        let Some(next) = lines.peek() else { break };
        if !fenced && !fence && !line.trim().is_empty() && !next.trim().is_empty() && !line.ends_with("  ") {
            out.push_str("  ");
        }
        out.push('\n');
    }
    out
}

fn bubble(row: Row, follows: bool) -> AnyElement {
    let traces = row.traces;
    let fill = fill(row.agent);
    let has_text = !row.body.trim().is_empty() || !row.sections.is_empty();
    let has_body = has_text || row.content.is_some() || row.form_card;
    let action_top = if has_text || row.content.is_some() { 10.0 } else { 0.0 };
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
    let text_bubble = has_body.then(|| {
        v_flex()
            .relative()
            .min_w_0()
            .max_w_full()
            .px(px(14.0))
            .py(px(9.0))
            // FEN-426: Grok Bot's surface (18 px radius, 0.5 px edge); a
            // one-line message of the person's is still a pill (FEN-348).
            .map(|d| if row.form_card {
                d.w(px(560.0)).p(px(16.0)).rounded(px(24.0))
                    .bg(if crate::settings::get().dark { c("f_card") } else { c("f_text").opacity(fill) })
                    .border(px(ui::HAIRLINE)).border_color(c("f_text").opacity(0.04))
            } else { ui::bubble_surface(d, c("f_text").opacity(fill), agent) })
            .map(|d| {
                let key = row.key.clone();
                let markdown = |id: String, body: SharedString, parsed: Option<Entity<gpui_base::text::TextViewState>>| {
                    // FEN-667: the part's kept parse, else a view of its own.
                    let text = match parsed {
                        Some(state) => gpui_base::text::TextView::new(&state),
                        None => gpui_base::text::TextView::markdown(SharedString::from(id), body),
                    };
                    let text = text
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
                for (i, section) in row.sections.into_iter().enumerate() {
                    match section {
                        Section::Review { text, parsed, actions } => {
                            parts.push(markdown(format!("main:{key}:{i}"), text, parsed).into_any_element());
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
                        Section::Compact { lead, parsed, element } => {
                            if let Some(lead) = lead {
                                parts.push(
                                    div()
                                        .mb(px(6.0))
                                        .child(markdown(format!("main:{key}:{i}"), lead, parsed))
                                        .into_any_element(),
                                );
                            }
                            parts.push(element);
                        }
                    }
                }
                if !row.body.trim().is_empty() {
                    let body_el = markdown(format!("main:{key}:{count}"), row.body, row.body_text);
                    parts.push(
                        div()
                            .when(count > 0, |d| d.mt(px(6.0)))
                            .child(body_el)
                            .into_any_element(),
                    );
                }
                let selector = key.clone();
                d.child(v_flex().w_full().min_w_0().debug_selector(move || format!("main-message-{selector}")).children(parts))
            })
            .when_some(row.content, |d, content| d.child(div().min_w_0().max_w_full().mt(px(if has_text { 8.0 } else { 0.0 })).child(content)))
            .when(!bubble_actions.is_empty(), |d| d.child(actions_row(row.key.clone(), bubble_actions, action_top)))
    });
    // Grok Bot: the quote sits 4 px above the bubble (the column's gap is 8).
    let quote = row.quote.map(|q| div().flex().min_w_0().max_w_full().mb(px(-4.0)).child(q));
    h_flex()
        .w_full()
        .relative()
        .child(canvas(|_, _, _| {}, move |bounds, _, window, _| {
            let visible = bounds.intersect(&window.content_mask().bounds);
            if visible.size.width > px(0.0) && visible.size.height > px(0.0) {
                crate::telemetry::reply("client_reply_displayed", &traces);
            }
        }).absolute().size_full())
        .when(!agent, |d| d.justify_end())
        .pt(px(if follows { 4.0 } else { 10.0 }))
        .when_some(row.pending, |d, opacity| d.opacity(opacity))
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
                .children(row.caption.map(|c| div().flex().mb(px(-4.0)).child(c)))
                .children(quote)
                .children(row.images)
                .children(loose_actions)
                .children(text_bubble)
                .children(row.tray)
                .when_some(row.on_menu, |d, open| d.capture_any_mouse_down(open)),
            row.rise,
        ))
        .into_any_element()
}

/// FEN-344: `inner` drawn `rise` px below its place. It is the row's child,
/// not the row: the list's scroll size is the union of its rows' layout
/// bounds, relative offsets included, so offsetting a row would grow the
/// list and the pinned scroll would swallow the motion (and then jump back).
fn lowered<E: Styled>(inner: E, rise: f32) -> E {
    if rise > 0.0 { inner.relative().top(px(rise)) } else { inner }
}

#[cfg(test)]
mod typed_lines_tests {
    use super::keep_typed_lines;

    #[test]
    fn typed_line_breaks_survive_markdown() {
        assert_eq!(keep_typed_lines("line one\nline two"), "line one  \nline two");
        assert_eq!(keep_typed_lines("a\r\nb"), "a  \nb");
        // Paragraphs, lines already ending in a hard break and code stay as written.
        assert_eq!(keep_typed_lines("a\n\nb"), "a\n\nb");
        assert_eq!(keep_typed_lines("a  \nb"), "a  \nb");
        assert_eq!(keep_typed_lines("x\n```\nfn a()\nfn b()\n```\ny"), "x  \n```\nfn a()\nfn b()\n```\ny");
    }
}
