//! FEN-382: the channel follows a new message down with an eased scroll
//! instead of jumping to it. When a read adds messages while the list is at
//! (or near) the bottom, the list glides from where it was to the bottom
//! over `motion::FOLLOW` on `motion::DRAWER`, while the message itself
//! rises (FEN-344). Scrolled up, the list stays where the person put it.
//!
//! The target is read from the scroll handle every frame, so it is always
//! the bottom of the list as last laid out: the frame the new message is
//! first drawn still has the old bottom (the list holds still), the next
//! has the new one, and a typing bubble coming or going on the way is
//! followed too. Frames are requested only while the glide runs.

use crate::app::motion;
use gpui::{Pixels, ScrollHandle, point, px};
use std::time::Instant;

/// How close to the bottom the list counts as following it.
pub(super) const NEAR: Pixels = px(32.0);

/// A glide to the bottom: the scroll offset it started from, and when.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Follow {
    from: Pixels,
    started: Instant,
    duration: std::time::Duration,
    curve: motion::Bezier,
}

impl Follow {
    pub(super) fn new(from: Pixels, started: Instant) -> Self {
        Follow { from, started, duration: motion::FOLLOW, curve: motion::DRAWER }
    }

    /// FEN-432: the same glide aimed at a message jumped to (`seek`), on
    /// Grok's strong ease-out.
    pub(super) fn to_message(from: Pixels, started: Instant) -> Self {
        Follow { from, started, duration: motion::SEEK, curve: motion::OUT_STRONG }
    }

    /// The offset at `now` towards `bottom` (the list's lowest offset,
    /// `-max_offset.y`, or FEN-432's message), and whether it still runs.
    pub(super) fn at(&self, bottom: Pixels, now: Instant) -> (Pixels, bool) {
        let t = now.saturating_duration_since(self.started).as_secs_f32() / self.duration.as_secs_f32();
        if t >= 1.0 {
            return (bottom, false);
        }
        let k = self.curve.at(t);
        (self.from + (bottom - self.from) * k, true)
    }

    /// Puts the list where the glide is this frame; `false` once it landed
    /// (the list is then pinned to the bottom).
    pub(super) fn apply(&self, scroll: &ScrollHandle, now: Instant) -> bool {
        let bottom = -scroll.max_offset().y;
        let (y, running) = self.at(bottom, now);
        if running {
            scroll.set_offset(point(px(0.0), y));
        } else {
            scroll.scroll_to_bottom();
        }
        running
    }
}

/// Whether the list is at the bottom, or within `NEAR` of it.
pub(super) fn near_bottom(scroll: &ScrollHandle) -> bool {
    scroll.offset().y <= -scroll.max_offset().y + NEAR
}

#[cfg(test)]
mod tests {
    use super::{Follow, motion};
    use gpui::px;
    use std::time::Instant;
    use std::time::Duration;

    #[test]
    fn glides_from_where_it_was_to_the_bottom() {
        let t0 = Instant::now();
        let f = Follow::new(px(-1000.0), t0);
        let bottom = px(-1400.0);
        assert_eq!(f.at(bottom, t0), (px(-1000.0), true));
        let (mid, running) = f.at(bottom, t0 + motion::FOLLOW / 2);
        assert!(running);
        assert!(mid < px(-1300.0) && mid > bottom, "mostly there halfway: {mid:?}");
        assert_eq!(f.at(bottom, t0 + motion::FOLLOW), (bottom, false));
    }

    #[test]
    fn a_bottom_that_moves_is_followed() {
        let t0 = Instant::now();
        let f = Follow::new(px(-1000.0), t0);
        let at = t0 + Duration::from_millis(100);
        let (a, _) = f.at(px(-1400.0), at);
        let (b, _) = f.at(px(-1500.0), at);
        assert!(b < a, "a lower bottom pulls it further: {a:?} {b:?}");
    }
}
