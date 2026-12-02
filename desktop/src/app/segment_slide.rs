//! FEN-418: the right pane's Sessions / Senses segment slides its pill.
//!
//! Before, the selected tab's faint pill jumped from one tab to the other.
//! Now the pill glides from the old tab to the new one (220 ms on Grok's
//! strong ease-out `(.23,1,.32,1)`, the curve of its message rise), the two
//! labels cross-fade between the muted and the primary text color, and the
//! panel below fades in from half opacity over the same time.
//!
//! The pill is painted, not laid out: each tab records its laid-out bounds
//! in prepaint, and a canvas behind the tabs paints the pill between the
//! two tabs' bounds in paint (the whole tree is prepainted before anything
//! paints, so it always reads this frame's bounds). So its width follows
//! each label's width in any language, and a renamed tab ("Automations" →
//! "Senses" and its Chinese label, FEN-410) needs nothing here.
//!
//! Frames: only while a slide runs (the pane's render asks for the next
//! frame then; inside the cached project pane that redraws that pane only).
//! At rest nothing runs. With Reduce motion on the switch is instant.

use super::motion::Bezier;
use gpui::{Bounds, Pixels};
use std::cell::{Cell, RefCell};
use std::time::{Duration, Instant};

/// How long the pill takes from one tab to the next.
pub(super) const DURATION: Duration = Duration::from_millis(220);
/// Grok Bot's strong ease-out.
pub(super) const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// The panel's opacity when a switch starts (it fades up to 1).
pub(super) const CONTENT_FROM: f32 = 0.5;

/// Where the pill is: a position along the tabs (0.0 = first tab, 1.0 =
/// second, 0.5 = halfway between them) moving towards `to`.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Slide {
    from: f32,
    pub(super) to: usize,
    /// When the slide started; `None` = resting on `to`.
    since: Option<Instant>,
}

impl Slide {
    pub(super) const fn resting(at: usize) -> Self {
        Slide { from: at as f32, to: at, since: None }
    }

    /// The pill's position at `now`, the eased progress of the slide
    /// (1 at rest) and whether frames are still needed.
    pub(super) fn at(&self, now: Instant) -> (f32, f32, bool) {
        let Some(since) = self.since else { return (self.to as f32, 1.0, false) };
        let t = now.saturating_duration_since(since).as_secs_f32() / DURATION.as_secs_f32();
        if t >= 1.0 {
            return (self.to as f32, 1.0, false);
        }
        let k = CURVE.at(t);
        (self.from + (self.to as f32 - self.from) * k, k, true)
    }

    /// Switches to tab `to` at `now`. A switch mid-slide starts from where
    /// the pill is. With `instant` (Reduce motion) it lands at once.
    pub(super) fn go(&mut self, to: usize, now: Instant, instant: bool) {
        if to == self.to && self.since.is_none() {
            return;
        }
        let (pos, _, _) = self.at(now);
        *self = if instant { Slide::resting(to) } else { Slide { from: pos, to, since: Some(now) } };
    }
}

/// How selected tab `i` looks with the pill at `pos`: 1 under the pill,
/// 0 once it is a whole tab away.
pub(super) fn emphasis(pos: f32, i: usize) -> f32 {
    (1.0 - (pos - i as f32).abs()).clamp(0.0, 1.0)
}

/// The pill's bounds at `pos`, between the laid-out bounds of the tabs on
/// either side; `None` before they are known.
pub(super) fn pill(tabs: &[Option<Bounds<Pixels>>], pos: f32) -> Option<Bounds<Pixels>> {
    let lo = pos.floor().max(0.0) as usize;
    let hi = (pos.ceil().max(0.0) as usize).min(tabs.len().saturating_sub(1));
    let (a, b) = (tabs.get(lo).copied().flatten()?, tabs.get(hi).copied().flatten()?);
    let k = pos - lo as f32;
    let mix = |x: Pixels, y: Pixels| x + (y - x) * k;
    Some(Bounds {
        origin: gpui::point(mix(a.origin.x, b.origin.x), mix(a.origin.y, b.origin.y)),
        size: gpui::size(mix(a.size.width, b.size.width), mix(a.size.height, b.size.height)),
    })
}

thread_local! {
    /// The side pane's segment (one per window: Fennec has one).
    pub(super) static SIDE: Cell<Slide> = const { Cell::new(Slide::resting(0)) };
    /// Its tabs' bounds from this frame's prepaint.
    pub(super) static SIDE_TABS: RefCell<Vec<Option<Bounds<Pixels>>>> = const { RefCell::new(Vec::new()) };
    /// Preview only (shot hook `side-slide:<pos>`): the pill held still at
    /// a position, to shoot frames of the slide.
    pub(super) static SIDE_PIN: Cell<Option<f32>> = const { Cell::new(None) };
}

/// The side segment now: `selected` is the tab picked (a switch made
/// elsewhere, e.g. restoring the last tab, lands without sliding).
pub(super) fn side(selected: usize, now: Instant) -> (f32, f32, bool) {
    if let Some(pos) = SIDE_PIN.with(Cell::get) {
        return (pos, 1.0, false);
    }
    SIDE.with(|s| {
        let mut slide = s.get();
        if slide.to != selected {
            slide = Slide::resting(selected);
            s.set(slide);
        }
        slide.at(now)
    })
}

/// The person picked tab `to`.
pub(super) fn side_go(to: usize) {
    SIDE.with(|s| {
        let mut slide = s.get();
        slide.go(to, Instant::now(), crate::ui::reduce_motion());
        s.set(slide);
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui::{point, px, size};

    #[test]
    fn rests_without_frames() {
        let s = Slide::resting(1);
        assert_eq!(s.at(Instant::now()), (1.0, 1.0, false));
    }

    #[test]
    fn slides_with_an_ease_out_then_stops() {
        let t0 = Instant::now();
        let mut s = Slide::resting(0);
        s.go(1, t0, false);
        assert_eq!(s.at(t0), (0.0, 0.0, true));
        let (mid, _, running) = s.at(t0 + DURATION / 2);
        assert!(running && mid > 0.7 && mid < 1.0, "ease-out: mostly there halfway: {mid}");
        assert_eq!(s.at(t0 + DURATION), (1.0, 1.0, false), "no frames once landed");
    }

    #[test]
    fn a_switch_mid_slide_turns_from_where_the_pill_is() {
        let t0 = Instant::now();
        let mut s = Slide::resting(0);
        s.go(1, t0, false);
        let t1 = t0 + DURATION / 4;
        let (pos, _, _) = s.at(t1);
        s.go(0, t1, false);
        assert_eq!(s.at(t1).0, pos);
        assert_eq!(s.at(t1 + DURATION).0, 0.0);
    }

    #[test]
    fn reduce_motion_switches_at_once() {
        let t0 = Instant::now();
        let mut s = Slide::resting(0);
        s.go(1, t0, true);
        assert_eq!(s.at(t0), (1.0, 1.0, false));
    }

    #[test]
    fn the_pill_follows_each_labels_width() {
        let a = Bounds { origin: point(px(0.0), px(0.0)), size: size(px(80.0), px(26.0)) };
        let b = Bounds { origin: point(px(84.0), px(0.0)), size: size(px(50.0), px(26.0)) };
        let tabs = [Some(a), Some(b)];
        assert_eq!(pill(&tabs, 0.0), Some(a));
        assert_eq!(pill(&tabs, 1.0), Some(b));
        let half = pill(&tabs, 0.5).unwrap();
        assert_eq!(half.origin.x, px(42.0));
        assert_eq!(half.size.width, px(65.0));
        assert_eq!(pill(&[Some(a), None], 0.5), None);
    }

    #[test]
    fn labels_cross_fade() {
        assert_eq!(emphasis(0.0, 0), 1.0);
        assert_eq!(emphasis(0.0, 1), 0.0);
        assert_eq!(emphasis(0.25, 0), 0.75);
        assert_eq!(emphasis(0.25, 1), 0.25);
    }
}
