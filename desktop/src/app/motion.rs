//! FEN-372: Grok Bot's motion for dialogs, menus and images (values read
//! from Grok Bot 1.4.0's CSS/JS, see the project knowledge entry
//! "desktop-motion-and-frame-cost").
//!
//! Only opacity and a paint offset move: a dialog card keeps its width (the
//! FEN-195 width spring re-laid its text out every frame), and the rise is a
//! `relative` top offset, which moves the box without resizing anything.
//! Leaving is done by `leaving.rs`, which keeps a closed dialog or menu on
//! screen while it fades out.

use gpui::{
    Animation, AnimationExt as _, AnyElement, App, ElementId, ImageSource, Img, IntoElement,
    Pixels, Resource, Styled, Window, px,
};
use std::cell::RefCell;
use std::collections::{HashMap, HashSet};
use std::time::{Duration, Instant};

/// A CSS `cubic-bezier(x1, y1, x2, y2)` timing function.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Bezier(pub f32, pub f32, pub f32, pub f32);

impl Bezier {
    /// The curve's progress at time `t` (0..=1).
    pub fn at(self, t: f32) -> f32 {
        if t <= 0.0 {
            return 0.0;
        }
        if t >= 1.0 {
            return 1.0;
        }
        let Bezier(x1, y1, x2, y2) = self;
        let axis = |a: f32, b: f32, s: f32| {
            let r = 1.0 - s;
            3.0 * a * s * r * r + 3.0 * b * s * s * r + s * s * s
        };
        // x(s) rises monotonically for x1, x2 in 0..=1: bisect for x(s) = t.
        let (mut lo, mut hi) = (0.0f32, 1.0f32);
        for _ in 0..24 {
            let mid = (lo + hi) / 2.0;
            if axis(x1, x2, mid) < t {
                lo = mid;
            } else {
                hi = mid;
            }
        }
        axis(y1, y2, (lo + hi) / 2.0)
    }
}

/// Grok's strong ease-out for dialog content, `(.22,1,.36,1)`.
pub const DIALOG_CURVE: Bezier = Bezier(0.22, 1.0, 0.36, 1.0);
/// Grok Bot's strong ease-out, `(.23,1,.32,1)`: a new message's rise, and
/// FEN-434's status text swaps and skeleton crossfades (`swap.rs`).
pub const STRONG: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// Grok's "ease-sharp", `(.165,.84,.44,1)`: backdrops, menus, popovers.
pub const SHARP: Bezier = Bezier(0.165, 0.84, 0.44, 1.0);
/// Grok's exit curve, `(.4,0,1,1)`.
pub const EXIT: Bezier = Bezier(0.4, 0.0, 1.0, 1.0);
/// CSS `ease`.
pub const EASE: Bezier = Bezier(0.25, 0.1, 0.25, 1.0);
/// CSS `ease-in-out`.
pub const EASE_IN_OUT: Bezier = Bezier(0.42, 0.0, 0.58, 1.0);

/// Grok's `--ease-drawer`, `(.32,.72,0,1)`: content travelling a long way.
pub const DRAWER: Bezier = Bezier(0.32, 0.72, 0.0, 1.0);
/// FEN-382: the channel following a new message down to the bottom glides
/// for Grok's drawer duration (500 ms) on its drawer curve: most of the way
/// in the first ~150 ms, then a soft landing. Reduce motion jumps instead.
pub const FOLLOW: Duration = Duration::from_millis(500);

/// Grok's strong ease-out, `(.23,1,.32,1)` (its new-message rise).
pub const OUT_STRONG: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// FEN-432: the channel gliding to a message jumped to (a quote, a session
/// page's title), on `OUT_STRONG`. Far ones jump to a view away first, so
/// this is never more than about two views of travel.
pub const SEEK: Duration = Duration::from_millis(450);

/// With Reduce motion on, entrances and exits are this long a fade only.
pub const REDUCED: Duration = Duration::from_millis(120);
/// A dialog closing.
pub const DIALOG_OUT: Duration = Duration::from_millis(160);
/// A menu or popover closing.
pub const POPOVER_OUT: Duration = Duration::from_millis(100);

/// How something comes in: how long, on which curve, rising how far.
#[derive(Clone, Copy)]
pub struct Enter {
    pub duration: Duration,
    pub curve: Bezier,
    pub rise: f32,
}

/// Dialog card: opacity 0→1 and 8 px up into place, 200 ms, no overshoot.
pub const DIALOG: Enter = Enter { duration: Duration::from_millis(200), curve: DIALOG_CURVE, rise: 8.0 };
/// Dialog backdrop: opacity only, 200 ms ease-sharp.
pub const BACKDROP: Enter = Enter { duration: Duration::from_millis(200), curve: SHARP, rise: 0.0 };
/// Menu / popover: opacity 0→1 and 4 px up, 200 ms ease-sharp.
pub const POPOVER: Enter = Enter { duration: Duration::from_millis(200), curve: SHARP, rise: 4.0 };
/// An image that just finished loading: opacity 0→1, 180 ms ease.
pub const IMAGE: Enter = Enter { duration: Duration::from_millis(180), curve: EASE, rise: 0.0 };

impl Enter {
    /// This entrance as Reduce motion has it: a 120 ms fade, no movement.
    pub(super) fn effective(self) -> Self {
        if crate::ui::reduce_motion() {
            Enter { duration: REDUCED.min(self.duration), rise: 0.0, ..self }
        } else {
            self
        }
    }
}

/// Plays `motion` on `element` the first frame it appears under `id`.
/// `place` moves it down by the given offset (0 when it has landed); it is
/// how the element is offset without changing its size: `relative().top()`
/// for a box in flow, its own `top()` plus the offset for an absolute one.
pub fn enter<E>(
    id: impl Into<ElementId>,
    motion: Enter,
    element: E,
    place: impl Fn(E, Pixels) -> E + 'static,
) -> AnyElement
where
    E: IntoElement + Styled + 'static,
{
    let motion = motion.effective();
    let curve = motion.curve;
    element
        .with_animation(
            id,
            Animation::new(motion.duration).with_easing(move |t| curve.at(t)),
            move |el, t| {
                let el = if motion.rise > 0.0 { place(el, px(motion.rise * (1.0 - t))) } else { el };
                el.opacity(t)
            },
        )
        .into_any_element()
}

/// A dialog card in flow (centred on its backdrop).
pub fn dialog<E>(id: impl Into<ElementId>, card: E) -> AnyElement
where
    E: IntoElement + Styled + 'static,
{
    enter(id, DIALOG, card, |card, dy| card.relative().top(dy))
}

/// A dialog's backdrop (scrim, tint, blurred copy of the window).
pub fn backdrop<E>(id: impl Into<ElementId>, backdrop: E) -> AnyElement
where
    E: IntoElement + Styled + 'static,
{
    enter(id, BACKDROP, backdrop, |b, _| b)
}

/// How opaque something leaving is, `elapsed` into an exit of `duration`.
pub fn leaving_opacity(elapsed: Duration, duration: Duration) -> f32 {
    let t = elapsed.as_secs_f32() / duration.as_secs_f32().max(f32::EPSILON);
    1.0 - EXIT.at(t)
}

/// An exit's length, shortened for Reduce motion.
pub fn exit_duration(duration: Duration) -> Duration {
    if crate::ui::reduce_motion() { REDUCED.min(duration) } else { duration }
}

thread_local! {
    /// Images seen still loading, by the caller's key.
    static LOADING: RefCell<HashSet<String>> = RefCell::new(HashSet::new());
    /// Images fading in, by key, with when they finished loading.
    static FADING: RefCell<HashMap<String, Instant>> = RefCell::new(HashMap::new());
}

/// Whether `source` has finished loading (or failed: nothing to fade then).
fn loaded(source: &ImageSource, window: &mut Window, cx: &mut App) -> bool {
    match source {
        ImageSource::Resource(resource) => {
            window.get_asset::<gpui::ImgResourceLoader>(resource, cx).is_some()
        }
        ImageSource::Image(image) => image.clone().get_render_image(window, cx).is_some(),
        _ => true,
    }
}

/// FEN-372: an image fades in over 180 ms when it finishes loading, like
/// Grok Bot's. `key` names the image across frames (its attachment id and
/// which copy). One already loaded when first drawn (cached, or drawn again
/// after scrolling away) shows at once: only a load that is seen finishing
/// fades. The opacity is applied to the image alone, so only it repaints.
pub fn image(key: &str, source: &ImageSource, image: Img, window: &mut Window, cx: &mut App) -> Img {
    if !loaded(source, window, cx) {
        LOADING.with(|l| l.borrow_mut().insert(key.to_owned()));
        return image;
    }
    if LOADING.with(|l| l.borrow_mut().remove(key)) {
        FADING.with(|f| f.borrow_mut().insert(key.to_owned(), Instant::now()));
    }
    let Some(since) = FADING.with(|f| f.borrow().get(key).copied()) else {
        return image;
    };
    let motion = IMAGE.effective();
    let t = since.elapsed().as_secs_f32() / motion.duration.as_secs_f32();
    if t >= 1.0 {
        FADING.with(|f| f.borrow_mut().remove(key));
        return image;
    }
    window.request_animation_frame();
    image.opacity(motion.curve.at(t))
}

/// `image` for a file on disk.
pub fn image_file(key: &str, path: std::path::PathBuf, window: &mut Window, cx: &mut App) -> Img {
    let source = ImageSource::Resource(Resource::Path(path.into()));
    image(key, &source, gpui::img(source.clone()), window, cx)
}

#[cfg(test)]
mod tests {
    use super::{Bezier, DIALOG_CURVE, EXIT, SHARP, STRONG, leaving_opacity};
    use std::time::Duration;

    #[test]
    fn curves_start_and_end_in_place_without_overshoot() {
        for curve in [DIALOG_CURVE, SHARP, EXIT, STRONG] {
            assert_eq!(curve.at(0.0), 0.0);
            assert_eq!(curve.at(1.0), 1.0);
            let mut last = 0.0;
            for i in 1..100 {
                let v = curve.at(i as f32 / 100.0);
                assert!(v >= last && v <= 1.0, "{curve:?} at {i}%: {v}");
                last = v;
            }
        }
    }

    #[test]
    fn bezier_matches_known_points() {
        // ease-out curves are most of the way there early on.
        assert!(DIALOG_CURVE.at(0.3) > 0.7);
        // The exit curve starts slowly.
        assert!(EXIT.at(0.3) < 0.15);
        // A straight line is linear.
        let linear = Bezier(0.25, 0.25, 0.75, 0.75);
        assert!((linear.at(0.4) - 0.4).abs() < 1e-3);
    }

    #[test]
    fn leaving_fades_from_full_to_nothing() {
        let d = Duration::from_millis(160);
        assert_eq!(leaving_opacity(Duration::ZERO, d), 1.0);
        assert_eq!(leaving_opacity(d, d), 0.0);
        assert!(leaving_opacity(Duration::from_millis(80), d) > 0.5);
    }
}
