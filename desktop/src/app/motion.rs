//! Easing and transitions for session navigation and popovers.

use gpui::{Animation, AnimationExt as _, AnyElement, ElementId, IntoElement, Pixels, Styled, px};
use std::time::Duration;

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

pub const STRONG: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// Grok's "ease-sharp", `(.165,.84,.44,1)`: backdrops, menus, popovers.
pub const SHARP: Bezier = Bezier(0.165, 0.84, 0.44, 1.0);
/// CSS `ease`.
pub const EASE: Bezier = Bezier(0.25, 0.1, 0.25, 1.0);

/// Grok's `--ease-drawer`, `(.32,.72,0,1)`: content travelling a long way.
pub const DRAWER: Bezier = Bezier(0.32, 0.72, 0.0, 1.0);
pub const FOLLOW: Duration = Duration::from_millis(500);

/// With Reduce motion on, entrances and exits are this long a fade only.
pub const REDUCED: Duration = Duration::from_millis(120);

/// How something comes in: how long, on which curve, rising how far.
#[derive(Clone, Copy)]
pub struct Enter {
    pub duration: Duration,
    pub curve: Bezier,
    pub rise: f32,
}

/// Menu / popover: opacity 0→1 and 4 px up, 200 ms ease-sharp.
pub const POPOVER: Enter = Enter { duration: Duration::from_millis(200), curve: SHARP, rise: 4.0 };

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

#[cfg(test)]
mod tests {
    use super::{Bezier, DRAWER, EASE, SHARP, STRONG};

    #[test]
    fn curves_start_and_end_in_place_without_overshoot() {
        for curve in [DRAWER, SHARP, EASE, STRONG] {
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
        assert!(STRONG.at(0.3) > 0.7);
        // A straight line is linear.
        let linear = Bezier(0.25, 0.25, 0.75, 0.75);
        assert!((linear.at(0.4) - 0.4).abs() < 1e-3);
    }
}
