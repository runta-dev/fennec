//! FEN-428: the composer's height eases instead of jumping. A new line, a
//! paste, a quote or images make the capsule taller; sending makes it short
//! again. Grok Bot animates its composer's height over 300 ms; here it is
//! 300 ms on Grok's strong ease-out `(.23,1,.32,1)` (FEN-344's curve), with
//! no overshoot, so the list above it never bounces.
//!
//! The capsule's natural height is only known after layout, so the capsule
//! is drawn at the height this state gives, its content laid out at full
//! height inside it (bottom-aligned and clipped while it grows), and a
//! canvas in the content reports the content's height in prepaint. A change
//! starts an ease from where the capsule is to the new height and asks for
//! frames until it lands; at rest nothing runs per frame (FEN-392).
//! Reduce motion, a new width (the window resized, the text rewrapped) and
//! the first measure switch at once.
//!
//! The list above re-pins itself to the bottom on any frame the capsule's
//! drawn height changed while the list was at the bottom (`main_list`), so
//! the last message moves with the capsule's top edge instead of being
//! covered and then corrected.

use crate::app::motion::Bezier;
use std::cell::Cell;
use std::time::{Duration, Instant};

thread_local! {
    /// Preview only (shot hook `grow-at:<t>`): the last ease held still at
    /// `t` of its way (0 to 1), to shoot frames of it.
    pub(crate) static PIN: Cell<Option<f32>> = const { Cell::new(None) };
}

/// Grok Bot's composer height: 300 ms.
pub(crate) const DURATION: Duration = Duration::from_millis(300);
/// Grok's strong ease-out, as for the message rise (FEN-344).
pub(crate) const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// Height differences below this (layout rounding) are no change.
const EPSILON: f32 = 0.5;

/// The capsule's height: what its content needs, and the ease towards it.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(crate) struct Grow {
    /// The content's height and width last measured; `None` before the
    /// first layout (the capsule then takes its natural height).
    natural: Option<(f32, f32)>,
    /// The height the ease started from, and when; `None` = at rest.
    from: f32,
    since: Option<Instant>,
}

impl Grow {
    /// The height to draw the content box at `now` (`None`: its natural
    /// height), and whether the ease still runs.
    pub(crate) fn height(&self, now: Instant) -> (Option<f32>, bool) {
        let Some((to, _)) = self.natural else { return (None, false) };
        let Some(since) = self.since else { return (Some(to), false) };
        if let Some(t) = PIN.with(Cell::get) {
            return (Some(self.from + (to - self.from) * CURVE.at(t.clamp(0.0, 1.0))), false);
        }
        let t = now.saturating_duration_since(since).as_secs_f32() / DURATION.as_secs_f32();
        if t >= 1.0 {
            return (Some(to), false);
        }
        (Some(self.from + (to - self.from) * CURVE.at(t)), true)
    }

    /// The content was laid out `height` tall and `width` wide at `now`.
    /// Returns whether the capsule has to be drawn again (its height
    /// changes); the ease then needs frames.
    pub(crate) fn measured(&mut self, height: f32, width: f32, now: Instant, reduce: bool) -> bool {
        let Some((to, was_width)) = self.natural else {
            // The first layout drew it at its natural height already.
            *self = Grow { natural: Some((height, width)), from: height, since: None };
            return false;
        };
        if (height - to).abs() < EPSILON {
            if (width - was_width).abs() >= EPSILON {
                self.natural = Some((to, width));
            }
            return false;
        }
        let snap = reduce || (width - was_width).abs() >= EPSILON;
        let (current, _) = self.height(now);
        self.from = current.unwrap_or(to);
        self.natural = Some((height, width));
        self.since = (!snap).then_some(now);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::{Grow, DURATION};
    use std::time::{Duration, Instant};

    fn rested(height: f32) -> Grow {
        let mut g = Grow::default();
        assert!(!g.measured(height, 600.0, Instant::now(), false), "the first measure only records");
        g
    }

    #[test]
    fn before_layout_it_takes_its_natural_height() {
        assert_eq!(Grow::default().height(Instant::now()), (None, false));
        assert_eq!(rested(44.0).height(Instant::now()), (Some(44.0), false));
    }

    #[test]
    fn a_new_line_eases_it_taller_then_rests() {
        let mut g = rested(44.0);
        let t0 = Instant::now();
        assert!(g.measured(66.0, 600.0, t0, false));
        assert_eq!(g.height(t0), (Some(44.0), true), "starts where it was");
        let (mid, running) = g.height(t0 + DURATION / 2);
        let mid = mid.unwrap();
        assert!(running);
        assert!(mid > 60.0 && mid < 66.0, "strong ease-out: mostly there halfway: {mid}");
        assert_eq!(g.height(t0 + DURATION), (Some(66.0), false), "no frames once there");
    }

    #[test]
    fn the_same_height_starts_nothing() {
        let mut g = rested(44.0);
        let before = g;
        assert!(!g.measured(44.2, 600.0, Instant::now(), false));
        assert_eq!(g, before);
    }

    #[test]
    fn a_change_mid_ease_carries_on_from_where_it_is() {
        let mut g = rested(44.0);
        let t0 = Instant::now();
        g.measured(110.0, 600.0, t0, false);
        let t1 = t0 + Duration::from_millis(60);
        let (at, _) = g.height(t1);
        g.measured(44.0, 600.0, t1, false);
        assert_eq!(g.height(t1).0, at, "no jump when sending mid-ease");
        assert!(g.height(t1 + DURATION / 2).0.unwrap() < at.unwrap());
    }

    #[test]
    fn reduce_motion_and_a_new_width_switch_at_once() {
        let t0 = Instant::now();
        let mut g = rested(44.0);
        assert!(g.measured(66.0, 600.0, t0, true));
        assert_eq!(g.height(t0), (Some(66.0), false));
        let mut g = rested(44.0);
        assert!(g.measured(66.0, 420.0, t0, false), "rewrapped by a resize");
        assert_eq!(g.height(t0), (Some(66.0), false));
    }
}
