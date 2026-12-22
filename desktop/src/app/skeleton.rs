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
/// "monitors:<project>"...), each with when it started failing.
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
