//! FEN-404: the scroll-to-bottom button over the channel, back from the old
//! thread view (THI-199, removed with it in FEN-316). A round down arrow
//! floats centred just above the composer while the list is scrolled away
//! from the bottom (further than `follow::NEAR`, the threshold FEN-382
//! follows new messages within). Clicking it glides the list down the way
//! a new message does (`follow`, Grok's drawer curve), or jumps there with
//! Reduce motion on. A green dot on it says a message came in while the
//! person read further up.
//!
//! It comes and goes like Grok Bot's jump-to-latest pill: opacity and a
//! 6 px rise over 150 ms on `(.2,0,0,1)`, reversed to leave, plus a small
//! scale (GPUI can't scale a div, so the circle's size eases .9 → 1; it is
//! absolutely placed, so that moves no layout). Reduce motion: a 120 ms
//! fade only.
//!
//! Whether it shows is decided after layout, not in render: render reads
//! the last frame's offsets, which are stale right after a
//! `scroll_to_bottom` (applied at the next layout) or a list that just
//! grew. A canvas after the list compares the laid-out offsets with what is
//! drawn and, only when they differ, asks the pane for one more frame.
//! Nothing runs per frame while it rests, shown or hidden: the pane draws
//! again on scrolling (gpui notifies it) and on the window's changes, as
//! before.

use crate::app::motion::{self, Bezier};
use std::time::{Duration, Instant};

/// Grok's jump-to-latest pill: 150 ms on its standard curve.
pub(super) const DURATION: Duration = Duration::from_millis(150);
pub(super) const CURVE: Bezier = Bezier(0.2, 0.0, 0.0, 1.0);
/// How far below its place it starts, in px.
pub(super) const RISE: f32 = 6.0;
/// The scale it grows from.
pub(super) const FROM_SCALE: f32 = 0.9;
/// The circle's size at rest, and its gap above the composer.
pub(super) const SIZE: f32 = 32.0;
pub(super) const BOTTOM: f32 = 12.0;

/// The button's state: shown or not, since when (for the fade), and
/// whether a message came in while it showed.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub(super) struct Jump {
    pub(super) shown: bool,
    /// When `shown` last changed; `None` = no fade (the state it started in).
    since: Option<Instant>,
    /// How far in it was then (a turn mid-fade carries on from there).
    from: f32,
    pub(super) unread: bool,
}

/// How the button is drawn at a moment.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Look {
    pub(super) opacity: f32,
    /// px below its place.
    pub(super) lower: f32,
    pub(super) scale: f32,
}

impl Jump {
    /// Shows or hides it from `now`; whether that changed anything. Hiding
    /// clears the dot: the list is at the newest message again.
    pub(super) fn set(&mut self, shown: bool, now: Instant, reduce: bool) -> bool {
        if shown == self.shown {
            return false;
        }
        self.from = self.progress(now, reduce).0;
        self.shown = shown;
        self.since = Some(now);
        if !shown {
            self.unread = false;
        }
        true
    }

    /// How far it is in: 0 hidden, 1 shown, and whether the fade still runs.
    pub(super) fn progress(&self, now: Instant, reduce: bool) -> (f32, bool) {
        let target = if self.shown { 1.0 } else { 0.0 };
        let Some(since) = self.since else { return (target, false) };
        let length = if reduce { motion::REDUCED } else { DURATION };
        let t = now.saturating_duration_since(since).as_secs_f32() / length.as_secs_f32();
        if t >= 1.0 {
            return (target, false);
        }
        let k = if reduce { t } else { CURVE.at(t) };
        (self.from + (target - self.from) * k, true)
    }

    /// What to draw at `now`: `None` when hidden and done fading, and
    /// whether frames are still needed.
    pub(super) fn look(&self, now: Instant, reduce: bool) -> (Option<Look>, bool) {
        let (p, running) = self.progress(now, reduce);
        if p <= 0.0 && !running {
            return (None, false);
        }
        let look = if reduce {
            Look { opacity: p, lower: 0.0, scale: 1.0 }
        } else {
            Look { opacity: p, lower: RISE * (1.0 - p), scale: FROM_SCALE + (1.0 - FROM_SCALE) * p }
        };
        (Some(look), running)
    }
}

#[cfg(test)]
mod tests {
    use super::{Jump, DURATION, FROM_SCALE, RISE};
    use crate::app::motion;
    use std::time::{Duration, Instant};

    #[test]
    fn starts_hidden_and_draws_nothing() {
        let j = Jump::default();
        assert_eq!(j.look(Instant::now(), false), (None, false));
    }

    #[test]
    fn fades_and_rises_in_then_rests() {
        let t0 = Instant::now();
        let mut j = Jump::default();
        assert!(j.set(true, t0, false));
        assert!(!j.set(true, t0, false), "no change, no restart");
        let (start, running) = j.look(t0, false);
        let start = start.expect("drawn from the first frame");
        assert!(running);
        assert_eq!(start.opacity, 0.0);
        assert_eq!(start.lower, RISE);
        assert_eq!(start.scale, FROM_SCALE);
        let (mid, _) = j.look(t0 + DURATION / 2, false);
        let mid = mid.unwrap();
        assert!(mid.opacity > 0.5 && mid.opacity < 1.0, "ease-out: mostly in halfway: {mid:?}");
        let (end, running) = j.look(t0 + DURATION, false);
        assert_eq!(end.unwrap().opacity, 1.0);
        assert_eq!(end.unwrap().lower, 0.0);
        assert!(!running, "no frames once in");
    }

    #[test]
    fn leaves_the_same_way_and_clears_the_dot() {
        let t0 = Instant::now();
        let mut j = Jump::default();
        j.set(true, t0, false);
        j.unread = true;
        let t1 = t0 + Duration::from_secs(1);
        assert!(j.set(false, t1, false));
        assert!(!j.unread);
        let (mid, running) = j.look(t1 + DURATION / 2, false);
        assert!(running);
        assert!(mid.unwrap().opacity < 0.5);
        assert_eq!(j.look(t1 + DURATION, false), (None, false));
    }

    #[test]
    fn reduce_motion_only_fades() {
        let t0 = Instant::now();
        let mut j = Jump::default();
        j.set(true, t0, true);
        let (look, running) = j.look(t0 + motion::REDUCED / 2, true);
        let look = look.unwrap();
        assert!(running);
        assert_eq!((look.lower, look.scale), (0.0, 1.0));
        assert!((look.opacity - 0.5).abs() < 0.01);
        assert!(!j.look(t0 + motion::REDUCED, true).1);
    }

    #[test]
    fn a_turn_mid_fade_reverses() {
        let t0 = Instant::now();
        let mut j = Jump::default();
        j.set(true, t0, false);
        let t1 = t0 + DURATION / 3;
        j.set(false, t1, false);
        let (at_turn, _) = Jump { shown: true, since: Some(t0), from: 0.0, unread: false }.progress(t1, false);
        let (p, running) = j.progress(t1, false);
        assert!(running);
        assert_eq!(p, at_turn, "leaving starts where coming in had got to, no flash");
        assert!(j.progress(t1 + DURATION / 2, false).0 < p);
    }
}
