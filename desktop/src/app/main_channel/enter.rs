//! FEN-344: a new message rises into place, the way Grok Bot's transcript
//! does it. Taken from Grok Bot 1.4.0's own renderer (app.asar, the
//! transcript row's `rowContentEnter` style with `data-enter="new"`): the
//! row's content starts 12 px low and slides up over 240 ms on
//! `cubic-bezier(.23, 1, .32, 1)`, with no fade. The list itself jumps to
//! the bottom at once (`navigate({kind: "instant", target: bottom,
//! origin: "submit"})`); the motion is the row's. A row enters when the
//! person sends it, or when it is appended while the list follows the
//! bottom; the rows of a first read don't. With Reduce motion on, nothing
//! moves (Grok sets `animation-name: none` then).
//!
//! The rise is drawn with a relative offset, so it never changes layout: the
//! list's height and scroll are final from the first frame. Entries are kept
//! by the row's key and moved along when a message on its way becomes the
//! stored one, so that swap doesn't restart the motion.

use std::collections::HashMap;
use std::time::{Duration, Instant};

/// How far below its place a new message starts, in px.
pub(super) const RISE: f32 = 12.0;
/// How long the rise takes.
pub(super) const DURATION: Duration = Duration::from_millis(240);
/// Grok Bot's curve, `cubic-bezier(.23, 1, .32, 1)` (an ease-out-quint).
const CURVE: (f32, f32, f32, f32) = (0.23, 1.0, 0.32, 1.0);

/// The messages rising now, by row key, with when each started.
#[derive(Default)]
pub(super) struct Entering {
    started: HashMap<String, Instant>,
}

impl Entering {
    /// Starts `key`'s rise, unless it is rising already.
    pub(super) fn start(&mut self, key: String, now: Instant) {
        self.started.entry(key).or_insert(now);
    }

    /// The row keyed `from` is drawn as `to` from now on (a message on its
    /// way became the board's copy): its rise carries on.
    pub(super) fn rekey(&mut self, from: &str, to: String) {
        if let Some(at) = self.started.remove(from) {
            self.started.insert(to, at);
        }
    }

    pub(super) fn clear(&mut self) {
        self.started.clear();
    }

    /// Drops the finished rises; whether any is still running.
    pub(super) fn prune(&mut self, now: Instant) -> bool {
        self.started.retain(|_, at| now.duration_since(*at) < DURATION);
        !self.started.is_empty()
    }

    /// How far below its place `key` is drawn at `now`, in px.
    pub(super) fn offset(&self, key: &str, now: Instant) -> f32 {
        let Some(at) = self.started.get(key) else { return 0.0 };
        let t = now.duration_since(*at).as_secs_f32() / DURATION.as_secs_f32();
        RISE * (1.0 - ease(t))
    }
}

/// `CURVE` at time `t` (0…1): solves the Bézier's x for `t`, returns its y.
pub(super) fn ease(t: f32) -> f32 {
    bezier(CURVE, t)
}

/// A CSS `cubic-bezier(x1, y1, x2, y2)` at time `t` (0…1).
pub(super) fn bezier(curve: (f32, f32, f32, f32), t: f32) -> f32 {
    if t <= 0.0 {
        return 0.0;
    }
    if t >= 1.0 {
        return 1.0;
    }
    let (x1, y1, x2, y2) = curve;
    let bezier = |p1: f32, p2: f32, s: f32| {
        let r = 1.0 - s;
        3.0 * r * r * s * p1 + 3.0 * r * s * s * p2 + s * s * s
    };
    // x(s) is increasing on 0…1 here, so bisection finds s for x(s) = t.
    let (mut lo, mut hi) = (0.0f32, 1.0f32);
    for _ in 0..24 {
        let mid = (lo + hi) / 2.0;
        if bezier(x1, x2, mid) < t {
            lo = mid;
        } else {
            hi = mid;
        }
    }
    bezier(y1, y2, (lo + hi) / 2.0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_curve_is_grok_bots_ease_out() {
        assert_eq!(ease(0.0), 0.0);
        assert_eq!(ease(1.0), 1.0);
        // cubic-bezier(.23,1,.32,1) is most of the way there early on.
        assert!(ease(0.2) > 0.6 && ease(0.2) < 0.8, "{}", ease(0.2));
        assert!(ease(0.5) > 0.9, "{}", ease(0.5));
        let mut last = 0.0;
        for i in 0..=100 {
            let y = ease(i as f32 / 100.0);
            assert!(y + 1e-4 >= last, "monotonic at {i}");
            last = y;
        }
    }

    #[test]
    fn a_message_rises_12px_over_240ms() {
        let mut e = Entering::default();
        let t0 = Instant::now();
        e.start("pending-1".into(), t0);
        assert_eq!(e.offset("pending-1", t0), RISE);
        assert_eq!(e.offset("other", t0), 0.0);
        let mid = e.offset("pending-1", t0 + DURATION / 2);
        assert!(mid > 0.0 && mid < 1.0, "{mid}");
        assert!(e.prune(t0 + DURATION / 2));
        assert!(!e.prune(t0 + DURATION));
        assert_eq!(e.offset("pending-1", t0 + DURATION), 0.0);
    }

    #[test]
    fn the_stored_copy_carries_on_the_rise_of_the_one_on_its_way() {
        let mut e = Entering::default();
        let t0 = Instant::now();
        e.start("pending-1".into(), t0);
        let at = t0 + Duration::from_millis(60);
        let before = e.offset("pending-1", at);
        e.rekey("pending-1", "42".into());
        // The channel bringing it back doesn't start it over either.
        e.start("42".into(), at);
        assert_eq!(e.offset("42", at), before);
        assert_eq!(e.offset("pending-1", at), 0.0);
    }
}
