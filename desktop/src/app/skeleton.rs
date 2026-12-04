//! FEN-398: what a list or page shows until its first read comes in: gray
//! bars where its rows will be, in the rows' own geometry (same heights,
//! paddings, icon circles), breathing. One component for all of them: the
//! Sessions and Ingestions lists beside the channel, the session modal's
//! Overview and the ingestion modal's tabs (it started on FEN-215's
//! Knowledge page, since removed by FEN-916).
//!
//! Rules (FEN-215's): only before the first read, so a refresh keeps what is
//! shown and never flashes back to bars. FEN-764: a first read that fails
//! keeps the bars while it is tried again (a restart's reconnect, a blip);
//! only one that has kept failing for `FAILED_AFTER` gives way to
//! `failed()`, a faint icon and one quiet line, never bars forever.
//!
//! Frame cost (FEN-392): the bars are laid out once, like any element. The
//! breathing is a veil of the surface colour painted over them with a
//! changing alpha (bars at opacity o over the surface = the surface at
//! 1 - o over the bars). Inside a cached pane the motion layer paints the
//! veil into a slot (`motion_layer::veil`), so the pane is replayed, not
//! built again; elsewhere (modals) the veil paints in place. The
//! next frame comes from the motion layer's 30 fps timer (FEN-392's
//! `next_frame`), asked for again by each veil painted, not from
//! `request_animation_frame` (120 Hz), and it notifies only the layer. So
//! when the data arrives no veil is painted and the frames stop; an
//! inactive, hidden, minimized or covered window asks for none (gpui draws
//! no frames for it), and the pulse goes on with the next frame drawn.
//! Reduce motion: the bars stand still at mid opacity, no frames. The bench
//! line (FEN-368) counts veils painted per second as `n_skeleton`.
use super::*;
use gpui::{fill, Hsla};

/// One breath, as FEN-215's first skeleton.
const PERIOD_MS: u128 = 1600;
/// The bars' opacity at the bottom of a breath (at the top it is 1).
const LOW: f32 = 0.45;
/// Text line height (the window's `line_height(relative(1.45))`).
const LINE: f32 = 1.45;

/// Seconds on the veils' shared clock (FEN-392: the native veils start
/// their breath from it too, `native_motion.rs`).
pub(crate) fn veil_clock() -> f64 {
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    START.get_or_init(std::time::Instant::now).elapsed().as_secs_f64()
}

/// The veil's breath (seconds) and the bars' lowest opacity, for the
/// native veils.
pub(crate) const VEIL_PERIOD: f64 = PERIOD_MS as f64 / 1000.0;
pub(crate) const VEIL_LOW: f64 = LOW as f64;

/// How much of the surface colour covers the bars now (0 = bars at full
/// strength), on one clock so every skeleton breathes in step.
pub(crate) fn veil_alpha() -> f32 {
    if ui::reduce_motion() {
        return (1.0 - LOW) / 2.0;
    }
    let ms = (veil_clock() * 1000.0) as u128;
    let phase = (ms % PERIOD_MS) as f32 / PERIOD_MS as f32;
    // Full bars at the start of a breath, faintest halfway, eased (cosine).
    let opacity = LOW + (1.0 - LOW) * (0.5 + 0.5 * (phase * std::f32::consts::TAU).cos());
    1.0 - opacity
}

/// The veil painted in place (outside a cached pane).
pub(super) fn veil_in_place(color: Hsla, radius: f32) -> AnyElement {
    canvas(
        |_, _, _| {},
        move |bounds, _, window, cx| {
            crate::bench::cause("skeleton");
            window.paint_quad(fill(bounds, color.opacity(veil_alpha())).corner_radii(px(radius)));
            motion_layer::tick(window, cx);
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

/// FEN-434: `content` once it is read, until then the skeleton (or
/// `failed()` when `load_failed`: pass `Failures::shown`, so a read that
/// failed only briefly keeps the skeleton, FEN-764). Bars giving way to content
/// crossfade for 150 ms (`swap::REVEAL`) instead of cutting: the content
/// fades in while the bars, held at the strength the veil had, fade out
/// over it. Only a swap seen happening fades; content drawn again later
/// (another tab and back) shows at once. Style the result like the box it
/// stands in (`w_full()`, `flex_1()`...).
pub(crate) fn reveal(
    id: impl Into<SharedString>,
    content: Option<AnyElement>,
    load_failed: bool,
    skeleton: impl FnOnce() -> AnyElement,
    bars: impl Fn() -> AnyElement + 'static,
) -> super::swap::Swap {
    let id = id.into();
    crate::interaction::reveal(&id, content.is_some());
    let (value, steady) = match content {
        Some(content) => ("content", content),
        None if load_failed => ("failed", failed()),
        None => ("skeleton", skeleton()),
    };
    super::swap::swap(id, value, steady, move |value| match value {
        // The bars without their veil, as strong as the veil left them.
        "skeleton" => div().opacity(1.0 - veil_alpha()).child(bars()).into_any_element(),
        "failed" => failed(),
        _ => div().into_any_element(),
    })
    .motion(super::swap::REVEAL)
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

/// FEN-764: how long a list's reads must have kept failing, with nothing
/// read yet, before it says so. Shorter failures (the 3-20 s reconnect after
/// each restart, a network blip) stay behind the skeleton while the readers
/// try again.
pub(crate) const FAILED_AFTER: std::time::Duration = std::time::Duration::from_secs(30);

/// The lists whose reads are failing, by key ("requests:<project>",
/// "agenda:<project>"...), each with when it started failing.
#[derive(Default)]
pub(crate) struct Failures(std::collections::HashMap<String, std::time::Instant>);

impl Failures {
    /// True when `key` was not failing yet.
    pub(crate) fn insert(&mut self, key: impl Into<String>) -> bool {
        let mut fresh = false;
        self.0.entry(key.into()).or_insert_with(|| {
            fresh = true;
            std::time::Instant::now()
        });
        fresh
    }

    /// True when `key` was failing.
    pub(crate) fn remove(&mut self, key: &str) -> bool {
        self.0.remove(key).is_some()
    }

    pub(crate) fn contains(&self, key: &str) -> bool {
        self.0.contains_key(key)
    }

    #[cfg(test)]
    pub(crate) fn clear(&mut self) {
        self.0.clear();
    }

    /// Failing for `FAILED_AFTER` or longer: the list shows `failed()`.
    pub(crate) fn shown(&self, key: &str) -> bool {
        self.0.get(key).is_some_and(|since| since.elapsed() >= FAILED_AFTER)
    }

    /// Tests: as if `key` had been failing for `by` already.
    #[cfg(test)]
    pub(crate) fn backdate(&mut self, key: &str, by: std::time::Duration) {
        if let Some(since) = self.0.get_mut(key) {
            *since -= by;
        }
    }
}

impl FennecWindow {
    /// A read of list `key` failed: notes when it started failing, and
    /// draws the window again once that is `FAILED_AFTER` ago and it still
    /// fails, so `failed()` replaces the skeleton then. True when `key` was
    /// not failing yet.
    pub(crate) fn read_failed(&mut self, key: impl Into<String>, cx: &mut Context<Self>) -> bool {
        let key = key.into();
        if !self.load_failed.insert(key.clone()) {
            return false;
        }
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(FAILED_AFTER).await;
            let _ = this.update(cx, |this, cx| {
                if this.load_failed.contains(&key) {
                    cx.notify();
                }
            });
        }));
        true
    }
}

/// What a list or page shows once its reads have kept failing for
/// `FAILED_AFTER` (FEN-764; FEN-414's empty-state look): a faint icon over
/// one muted line. The readers keep trying, and a read that comes in
/// replaces it.
pub(crate) fn failed() -> AnyElement {
    v_flex()
        .debug_selector(|| "load-failed".into())
        .w_full()
        .py(px(40.0))
        .items_center()
        .gap(px(10.0))
        .child(ui::icon("cloud-off", 20.0, c("f_muted").opacity(0.6)))
        .child(div().text_size(px(12.5)).text_color(c("f_muted")).child(t("load_failed")))
        .into_any_element()
}

/// Title widths, varied so the rows don't look like one row repeated.
const WIDTHS: [f32; 7] = [0.74, 0.58, 0.82, 0.5, 0.66, 0.78, 0.6];

/// The Sessions list beside the channel (`FennecWindow::project`): two
/// groups under their labels, each row a card's title (with its status at
/// the right), its one-line ask, and its key / agent icon / age line.
pub(crate) fn sessions() -> Div {
    // FEN-444: the card's shape: a status mark left of the title, the
    // snippet, and one meta line: "FEN-n <agent>" left, the age at the right.
    let card = |i: usize| {
        h_flex()
            .w_full()
            .items_start()
            .px(px(11.0))
            .py(px(7.0))
            .gap(px(8.0))
            .child(h_flex().flex_none().w(px(16.0)).h(px(20.0)).justify_center().child(dot(12.0)))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(2.0))
                    .child(h_flex().h(px(20.0)).child(line(13.5, relative(WIDTHS[i % WIDTHS.len()]))))
                    .child(line(12.0, relative(0.88)))
                    .child(
                        h_flex()
                            .h(px(19.0))
                            .gap(px(8.0))
                            .child(line(11.5, px(46.0)))
                            .child(dot(13.0))
                            .child(div().flex_1())
                            .child(line(11.5, px(22.0))),
                    ),
            )
    };
    let group = |first: usize, count: usize| {
        v_flex()
            .child(div().px(px(14.0)).pt(px(if first == 0 { 0.0 } else { SIDE_LIST_TOP })).pb(px(7.0)).child(line(12.0, px(64.0))))
            .child(v_flex().w_full().p(px(4.0)).children((0..count).flat_map(move |i| {
                let rule = (i + 1 < count).then(|| div().mx(px(11.0)).h(px(ui::HAIRLINE)).bg(c("f_sep")));
                std::iter::once(card(first + i).into_any_element()).chain(rule.map(IntoElement::into_any_element))
            })))
    };
    v_flex().w_full().child(group(0, 2)).child(group(2, 3))
}

/// The Ingestions ("Watchers", FEN-410) list beside the channel.
pub(crate) fn ingestions() -> Div {
    // FEN-445: the watcher rows' shape: an icon in the 16 px slot, centred
    // on the title and its one-line description.
    v_flex().children((0..3).map(|i| {
        h_flex()
            .px(px(11.0))
            .py(px(7.0))
            .gap(px(8.0))
            .child(h_flex().w(px(16.0)).flex_none().justify_center().child(dot(16.0)))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(1.0))
                    .child(h_flex().h(px(20.0)).child(line(13.5, relative(WIDTHS[i] * 0.5))))
                    .child(line(12.0, relative(WIDTHS[i + 1] * 0.8))),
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

/// The session modal's Overview (FEN-440): the thread as a conversation,
/// a caption line over each bubble, the person's on the right and the
/// agent's on the left, in the bubbles' own paddings and radii.
pub(crate) fn session_conversation() -> AnyElement {
    let message = |agent: bool, lines: usize, width: f32, seed: usize| {
        let text = v_flex().children((0..lines).map(move |i| {
            let w = if i + 1 == lines { 0.5 } else { 0.9 + 0.1 * ((i + seed) % 2) as f32 };
            line(13.5, relative(w))
        }));
        h_flex()
            .w_full()
            .pt(px(10.0))
            .when(!agent, |d| d.justify_end())
            .child(
                v_flex()
                    .w(relative(width))
                    .gap(px(4.0))
                    .when(agent, |d| d.items_start())
                    .when(!agent, |d| d.items_end())
                    .child(line(11.5, px(110.0)))
                    .child(
                        div()
                            .w_full()
                            .px(px(14.0))
                            .py(px(9.0))
                            .rounded(px(if agent { 16.0 } else { 18.0 }))
                            .bg(c("f_text").opacity(0.05))
                            .child(text),
                    ),
            )
    };
    v_flex()
        .w_full()
        .px(px(22.0))
        .pt(px(10.0))
        .child(message(false, 2, 0.42, 0))
        .child(message(true, 4, 0.7, 1))
        .child(message(false, 1, 0.3, 0))
        .child(message(true, 3, 0.62, 0))
        .into_any_element()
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
