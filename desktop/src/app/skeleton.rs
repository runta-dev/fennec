//! FEN-398: what a list or page shows until its first read comes in: gray
//! bars where its rows will be, in the rows' own geometry (same heights,
//! paddings, icon circles), breathing. One component for all of them: the
//! Sessions and Ingestions lists beside the channel, the session modal's
//! Overview, the ingestion modal's tabs, and the Knowledge page (FEN-215,
//! where it started).
//!
//! Rules (FEN-215's): only before the first read, so a refresh keeps what is
//! shown and never flashes back to bars; and a first read that fails shows
//! `failed()` ("Couldn't load. Retrying…"), not bars forever.
//!
//! Frame cost (FEN-392): the bars are laid out once, like any element. The
//! breathing is a veil of the surface colour painted over them with a
//! changing alpha (bars at opacity o over the surface = the surface at
//! 1 - o over the bars). Inside a cached pane the motion layer paints the
//! veil into a slot (`motion_layer::veil`), so the pane is replayed, not
//! built again; elsewhere (modals, Knowledge) the veil paints in place. The
//! next frame comes from a ~30 fps timer (`TICK`) that each painted veil
//! re-arms, not from `request_animation_frame` (120 Hz), and it notifies
//! only the motion layer. So when the data arrives no veil is painted,
//! nothing re-arms, and the frames stop; a hidden, minimized or covered
//! window draws no frames (gpui stops its display link), so the timer runs
//! out too and starts again with the next frame drawn. Reduce motion: the
//! bars stand still at mid opacity, no frames.
use super::*;
use gpui::{fill, Hsla};
use std::cell::Cell;

/// One breath, as FEN-215's Knowledge skeleton.
const PERIOD_MS: u128 = 1600;
/// The bars' opacity at the bottom of a breath (at the top it is 1).
const LOW: f32 = 0.45;
/// Between two pulse frames: about 30 a second.
const TICK: Duration = Duration::from_millis(33);
/// Text line height (the window's `line_height(relative(1.45))`).
const LINE: f32 = 1.45;

thread_local! {
    /// A pulse frame is already on its way.
    static ARMED: Cell<bool> = const { Cell::new(false) };
}

/// How much of the surface colour covers the bars now (0 = bars at full
/// strength), on one clock so every skeleton breathes in step.
pub(crate) fn veil_alpha() -> f32 {
    if ui::reduce_motion() {
        return (1.0 - LOW) / 2.0;
    }
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    let ms = START.get_or_init(std::time::Instant::now).elapsed().as_millis();
    let phase = (ms % PERIOD_MS) as f32 / PERIOD_MS as f32;
    // Full bars at the start of a breath, faintest halfway, eased (cosine).
    let opacity = LOW + (1.0 - LOW) * (0.5 + 0.5 * (phase * std::f32::consts::TAU).cos());
    1.0 - opacity
}

/// A veil was painted: ask for the next pulse frame in `TICK`, once.
pub(crate) fn rearm(cx: &mut App) {
    if ui::reduce_motion() || ARMED.with(|a| a.replace(true)) {
        return;
    }
    let Some(layer) = motion_layer::handle() else {
        ARMED.with(|a| a.set(false));
        return;
    };
    cx.spawn(async move |cx| {
        cx.background_executor().timer(TICK).await;
        ARMED.with(|a| a.set(false));
        // Notifying the layer draws a frame of the window's own view and the
        // layer; the cached panes are replayed.
        let _ = layer.update(cx, |_, cx| cx.notify());
    })
    .detach();
}

/// The veil painted in place (outside a cached pane).
pub(super) fn veil_in_place(color: Hsla, radius: f32) -> AnyElement {
    canvas(
        |_, _, _| {},
        move |bounds, _, window, cx| {
            window.paint_quad(fill(bounds, color.opacity(veil_alpha())).corner_radii(px(radius)));
            rearm(cx);
        },
    )
    .absolute()
    .inset_0()
    .into_any_element()
}

/// `content` (made of `bar`s) breathing on the `surface` colour token it
/// sits on. `selector` names it for screenshots and tests.
pub(crate) fn pulse(selector: &'static str, surface: &str, content: impl IntoElement) -> Div {
    pulse_rounded(selector, surface, 0.0, content)
}

/// `pulse` for content on a rounded surface of `radius` (the veil keeps
/// to its corners).
pub(crate) fn pulse_rounded(selector: &'static str, surface: &str, radius: f32, content: impl IntoElement) -> Div {
    v_flex()
        .relative()
        .debug_selector(move || selector.into())
        .child(content)
        .child(motion_layer::veil(c(surface), radius))
}

/// A gray bar, fully rounded.
pub(crate) fn bar(width: impl Into<DefiniteLength>, height: f32) -> Div {
    div().w(width.into()).h(px(height)).flex_none().rounded(px(height / 2.0)).bg(c("f_line"))
}

/// A gray circle (an icon, an avatar, a status mark).
pub(crate) fn dot(size: f32) -> Div {
    div().size(px(size)).flex_none().rounded_full().bg(c("f_line"))
}

/// One line of `font` px text as a bar of `width`: the line's own height,
/// so swapping in the text moves nothing.
pub(crate) fn line(font: f32, width: impl Into<DefiniteLength>) -> Div {
    h_flex().h(px(font * LINE)).flex_none().child(bar(width, (font * 0.72).round()))
}

/// What a list or page shows when its first read failed. The readers keep
/// trying, so it says so.
pub(crate) fn failed() -> AnyElement {
    div()
        .debug_selector(|| "load-failed".into())
        .py(px(30.0))
        .flex()
        .justify_center()
        .text_size(px(12.5))
        .text_color(c("f_muted"))
        .child(t("load_failed"))
        .into_any_element()
}

/// Title widths, varied so the rows don't look like one row repeated.
const WIDTHS: [f32; 7] = [0.74, 0.58, 0.82, 0.5, 0.66, 0.78, 0.6];

/// The Sessions list beside the channel (`FennecWindow::project`): two
/// groups under their labels, each row a card's title (with its status at
/// the right), its one-line ask, and its key / agent icon / age line.
pub(crate) fn sessions() -> Div {
    let card = |i: usize| {
        v_flex()
            .w_full()
            .px(px(11.0))
            .py(px(8.0))
            .gap(px(3.0))
            .child(
                h_flex()
                    .h(px(22.0))
                    .gap(px(8.0))
                    .child(div().flex_1().min_w_0().child(line(13.5, relative(WIDTHS[i % WIDTHS.len()]))))
                    .child(bar(px(44.0), 14.0)),
            )
            .child(line(12.0, relative(0.88)))
            .child(
                h_flex()
                    .gap(px(8.0))
                    .child(line(11.5, px(46.0)))
                    .child(div().flex_1())
                    .child(dot(14.0))
                    .child(line(11.5, px(22.0))),
            )
    };
    let group = |first: usize, count: usize| {
        v_flex()
            .child(div().px(px(14.0)).pt(px(SIDE_LIST_TOP)).pb(px(7.0)).child(line(12.0, px(64.0))))
            .child(v_flex().w_full().p(px(4.0)).children((0..count).flat_map(move |i| {
                let rule = (i + 1 < count).then(|| div().mx(px(11.0)).h(px(ui::HAIRLINE)).bg(c("f_sep")));
                std::iter::once(card(first + i).into_any_element()).chain(rule.map(IntoElement::into_any_element))
            })))
    };
    v_flex().w_full().child(group(0, 2)).child(group(2, 3))
}

/// The Ingestions list beside the channel: per card its name, what it does,
/// and how it is doing after a status mark (FEN-388's cards).
pub(crate) fn ingestions() -> Div {
    v_flex().pt(px(SIDE_LIST_TOP)).gap(px(8.0)).children((0..3).map(|i| {
        v_flex()
            .px(px(12.0))
            .py(px(10.0))
            .gap(px(3.0))
            .child(line(13.0, relative(WIDTHS[i] * 0.8)))
            .child(line(12.0, relative(0.92)))
            .child(
                h_flex()
                    .mt(px(3.0))
                    .gap(px(6.0))
                    .child(dot(13.0))
                    .child(div().flex_1().min_w_0().child(line(12.0, relative(0.55)))),
            )
    }))
}

/// A labelled block of text: the label, then `lines` lines of `font` px
/// text (the last one shorter).
pub(crate) fn section(font: f32, lines: usize, seed: usize) -> Div {
    v_flex().gap(px(6.0)).child(line(12.0, px(72.0))).child(v_flex().children((0..lines).map(move |i| {
        let w = if i + 1 == lines { 0.46 } else { 0.86 + 0.12 * ((i + seed) % 2) as f32 };
        line(font, relative(w))
    })))
}

/// The session modal's Overview: "Request" and "Summary" side by side when
/// `wide`, else one above the other, as `session_modal_overview` lays them.
pub(crate) fn session_overview(wide: bool) -> AnyElement {
    let request = || section(13.5, 3, 0);
    let summary = || section(13.5, 5, 1);
    if wide {
        let column = |content: Div| div().flex_1().min_w_0().px(px(26.0)).pt(px(20.0)).child(content);
        h_flex()
            .size_full()
            .items_start()
            .child(column(request()))
            .child(div().w(px(ui::HAIRLINE)).h_full().bg(c("f_sep")))
            .child(column(summary()))
            .into_any_element()
    } else {
        v_flex()
            .w_full()
            .px(px(22.0))
            .pt(px(20.0))
            .gap(px(24.0))
            .child(request())
            .child(div().h(px(ui::HAIRLINE)).bg(c("f_sep")))
            .child(summary())
            .into_any_element()
    }
}

/// A text page of labelled sections (the ingestion modal's Overview and
/// Health tabs).
pub(crate) fn sections() -> Div {
    v_flex().gap(px(18.0)).child(section(13.0, 2, 0)).child(section(13.0, 2, 1)).child(section(13.0, 4, 0))
}

/// A table on `f_card`: a 30 px header and `rows` 34 px rows, with fixed
/// columns of the given widths (`None` = the flexible one).
pub(crate) fn table(columns: &[Option<f32>], gap: f32, rows: usize) -> Div {
    let row = |height: f32, font: f32, i: usize| {
        h_flex().h(px(height)).px(px(12.0)).gap(px(gap)).children(columns.iter().enumerate().map(move |(col, w)| {
            let fill = match col {
                1 => 0.7,
                _ if w.is_none() => WIDTHS[i % WIDTHS.len()],
                _ => 0.55 + 0.1 * ((i + col) % 3) as f32,
            };
            let cell = match w {
                Some(w) => div().w(px(*w)).flex_none(),
                None => div().flex_1().min_w_0(),
            };
            cell.child(line(font, relative(fill))).into_any_element()
        }))
    };
    v_flex()
        .rounded(px(10.0))
        .overflow_hidden()
        .bg(c("f_card"))
        .child(row(30.0, 11.5, 0).sep_b())
        .children((0..rows).map(|i| row(34.0, 12.5, i + 1)))
}
