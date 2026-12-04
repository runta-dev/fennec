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

/// How long the pill takes from one tab to the next (matches Menubar's
/// `nav .tab-indicator`: 0.24s cubic-bezier(.23,1,.32,1)).
pub(super) const DURATION: Duration = Duration::from_millis(240);
/// Menubar's strong ease-out for the sliding pill.
pub(super) const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// How long tab label colors cross-fade (matches Menubar's
/// `nav button`: color 0.18s cubic-bezier(.2,.8,.2,1)).
pub(super) const TEXT_DURATION: Duration = Duration::from_millis(180);
/// Menubar's ease-out for tab label color transitions.
pub(super) const TEXT_CURVE: Bezier = Bezier(0.2, 0.8, 0.2, 1.0);
/// The panel's opacity when a switch starts (it fades up to 1).
pub(super) const CONTENT_FROM: f32 = 0.5;

/// Number of tabs in the right pane's segmented control
/// (Threads / OKR / Monitors / Usages).
const TAB_COUNT: usize = 4;

const fn resting_emphasis(at: usize) -> [f32; TAB_COUNT] {
    let mut emphasis = [0.0; TAB_COUNT];
    if at < TAB_COUNT {
        emphasis[at] = 1.0;
    }
    emphasis
}

/// Snapshot of the segment slide for one frame, used by `side_tabs` to
/// cross-fade labels and paint the pill directly between start and end bounds.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Frame {
    from: usize,
    to: usize,
    /// Snapshot of the pill's starting bounds when a switch begins mid-slide,
    /// so the pill turns from its exact current pixel position and width.
    from_bounds: Option<Bounds<Pixels>>,
    /// Starting emphasis of each tab when the slide began.
    from_emphasis: [f32; TAB_COUNT],
    /// Eased pill progress along `CURVE` in `0.0..=1.0` (1.0 at rest).
    pub(super) progress: f32,
    /// Eased label-color progress along `TEXT_CURVE` in `0.0..=1.0` (1.0 at rest).
    pub(super) text_progress: f32,
    /// Whether frames are still needed.
    pub(super) running: bool,
}

impl Frame {
    /// How selected tab `i` looks on this frame: cross-fades only between the
    /// departing and arriving tabs (and any tabs still fading from a mid-slide
    /// turn), never flashing intermediate tabs passed along the way.
    pub(super) fn emphasis(&self, i: usize) -> f32 {
        let start = self.from_emphasis.get(i).copied().unwrap_or(0.0);
        let target = if i == self.to { 1.0 } else { 0.0 };
        (start + (target - start) * self.text_progress).clamp(0.0, 1.0)
    }

    /// The pill's bounds on this frame, interpolating directly from the start
    /// tab (or mid-slide snapshot) to the destination tab in pixel space so
    /// speed and width stay monotonic across any pair of tabs.
    pub(super) fn pill(&self, tabs: &[Option<Bounds<Pixels>>]) -> Option<Bounds<Pixels>> {
        let b = tabs.get(self.to).copied().flatten()?;
        if self.progress >= 1.0 {
            return Some(b);
        }
        let a = self
            .from_bounds
            .or_else(|| tabs.get(self.from).copied().flatten())?;
        let k = self.progress;
        let mix = |x: Pixels, y: Pixels| x + (y - x) * k;
        Some(Bounds {
            origin: gpui::point(mix(a.origin.x, b.origin.x), b.origin.y),
            size: gpui::size(mix(a.size.width, b.size.width), b.size.height),
        })
    }
}

/// Active or resting slide state of the right pane's segmented control.
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Slide {
    from: usize,
    pub(super) to: usize,
    from_bounds: Option<Bounds<Pixels>>,
    from_emphasis: [f32; TAB_COUNT],
    /// When the slide started; `None` = resting on `to`.
    since: Option<Instant>,
}

impl Slide {
    pub(super) const fn resting(at: usize) -> Self {
        Slide {
            from: at,
            to: at,
            from_bounds: None,
            from_emphasis: resting_emphasis(at),
            since: None,
        }
    }

    /// The slide's frame at `now`.
    pub(super) fn at(&self, now: Instant) -> Frame {
        let Some(since) = self.since else {
            return Frame {
                from: self.to,
                to: self.to,
                from_bounds: None,
                from_emphasis: resting_emphasis(self.to),
                progress: 1.0,
                text_progress: 1.0,
                running: false,
            };
        };
        let elapsed = now.saturating_duration_since(since).as_secs_f32();
        let t_pill = elapsed / DURATION.as_secs_f32();
        let t_text = elapsed / TEXT_DURATION.as_secs_f32();
        if t_pill >= 1.0 && t_text >= 1.0 {
            return Frame {
                from: self.to,
                to: self.to,
                from_bounds: None,
                from_emphasis: resting_emphasis(self.to),
                progress: 1.0,
                text_progress: 1.0,
                running: false,
            };
        }
        Frame {
            from: self.from,
            to: self.to,
            from_bounds: self.from_bounds,
            from_emphasis: self.from_emphasis,
            progress: CURVE.at(t_pill),
            text_progress: TEXT_CURVE.at(t_text),
            running: true,
        }
    }

    /// Switches to tab `to` at `now`. A switch mid-slide turns from the pill's
    /// exact current pixel bounds and label emphasis. With `instant` (Reduce
    /// motion) it lands at once.
    pub(super) fn go(
        &mut self,
        to: usize,
        tabs: &[Option<Bounds<Pixels>>],
        now: Instant,
        instant: bool,
    ) {
        let current = self.at(now);
        if to == self.to {
            if !current.running {
                *self = Slide::resting(to);
            }
            return;
        }
        if instant {
            *self = Slide::resting(to);
            return;
        }
        let from_emphasis = std::array::from_fn(|i| current.emphasis(i));
        let from_bounds = if current.running { current.pill(tabs) } else { None };
        *self = Slide {
            from: self.to,
            to,
            from_bounds,
            from_emphasis,
            since: Some(now),
        };
    }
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
pub(super) fn side(selected: usize, now: Instant) -> Frame {
    if let Some(pos) = SIDE_PIN.with(Cell::get) {
        let clamped = pos.clamp(0.0, (TAB_COUNT - 1) as f32);
        let lo = clamped.floor() as usize;
        let hi = clamped.ceil() as usize;
        let progress = if lo == hi { 1.0 } else { clamped - lo as f32 };
        return Frame {
            from: lo,
            to: hi,
            from_bounds: None,
            from_emphasis: resting_emphasis(lo),
            progress,
            text_progress: progress,
            running: false,
        };
    }
    SIDE.with(|s| {
        let mut slide = s.get();
        if slide.to != selected {
            slide = Slide::resting(selected);
            s.set(slide);
        }
        let frame = slide.at(now);
        if !frame.running && slide.since.is_some() {
            s.set(Slide::resting(selected));
        }
        frame
    })
}

/// The person picked tab `to`.
pub(super) fn side_go(to: usize) {
    SIDE_TABS.with(|tabs| {
        let tabs = tabs.borrow();
        SIDE.with(|s| {
            let mut slide = s.get();
            slide.go(to, &tabs, Instant::now(), crate::ui::reduce_motion());
            s.set(slide);
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui::{point, px, size};

    fn four_tabs() -> [Option<Bounds<Pixels>>; 4] {
        // Threads (~70), OKR (~48), Monitors (~76), Usages (~66) with 4 px gaps.
        [
            Some(Bounds { origin: point(px(0.0), px(0.0)), size: size(px(70.0), px(26.0)) }),
            Some(Bounds { origin: point(px(74.0), px(0.0)), size: size(px(48.0), px(26.0)) }),
            Some(Bounds { origin: point(px(126.0), px(0.0)), size: size(px(76.0), px(26.0)) }),
            Some(Bounds { origin: point(px(206.0), px(0.0)), size: size(px(66.0), px(26.0)) }),
        ]
    }

    #[test]
    fn rests_without_frames() {
        let s = Slide::resting(1);
        let f = s.at(Instant::now());
        assert_eq!((f.progress, f.running), (1.0, false));
        assert_eq!(f.emphasis(1), 1.0);
        assert_eq!(f.emphasis(0), 0.0);
    }

    #[test]
    fn slides_with_an_ease_out_then_stops() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(1, &tabs, t0, false);
        let start = s.at(t0);
        assert_eq!((start.progress, start.running), (0.0, true));
        let mid = s.at(t0 + DURATION / 2);
        assert!(mid.running && mid.progress > 0.7 && mid.progress < 1.0, "ease-out: mostly there halfway: {}", mid.progress);
        let end = s.at(t0 + DURATION);
        assert_eq!((end.progress, end.running), (1.0, false), "no frames once landed");
    }

    #[test]
    fn multi_tab_slide_glides_directly_without_shrinking_through_okr_or_flashing_middle_tabs() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(2, &tabs, t0, false);
        let a = tabs[0].unwrap();
        let b = tabs[2].unwrap();
        let mut prev_x = a.origin.x;
        let mut prev_w = a.size.width;
        for step in 1..=10 {
            let t = t0 + DURATION.mul_f32(step as f32 / 10.0);
            let f = s.at(t);
            let p = f.pill(&tabs).unwrap();
            assert!(p.origin.x >= prev_x, "x advances monotonically");
            assert!(p.size.width >= prev_w, "width grows monotonically from Threads (70) to Monitors (76), never dipping to OKR (48)");
            assert!(p.size.width >= a.size.width && p.size.width <= b.size.width);
            assert_eq!(f.emphasis(1), 0.0, "intermediate OKR tab never flashes");
            assert_eq!(f.emphasis(3), 0.0, "unrelated Usages tab stays muted");
            assert!((f.emphasis(0) + f.emphasis(2) - 1.0).abs() < 1e-5, "departing and arriving tabs cross-fade");
            prev_x = p.origin.x;
            prev_w = p.size.width;
        }
    }

    #[test]
    fn a_switch_mid_slide_turns_from_where_the_pill_is() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(3, &tabs, t0, false);
        let t1 = t0 + DURATION / 4;
        let before_turn = s.at(t1);
        let mid_pill = before_turn.pill(&tabs).unwrap();
        let mid_e0 = before_turn.emphasis(0);
        let mid_e3 = before_turn.emphasis(3);
        s.go(1, &tabs, t1, false);
        let after_turn = s.at(t1);
        assert_eq!(after_turn.pill(&tabs).unwrap(), mid_pill, "pill turns from exact pixel bounds");
        assert!((after_turn.emphasis(0) - mid_e0).abs() < 1e-5);
        assert!((after_turn.emphasis(3) - mid_e3).abs() < 1e-5);
        assert_eq!(s.at(t1 + DURATION).pill(&tabs), tabs[1]);
    }

    #[test]
    fn clicking_the_selected_tab_after_landing_does_not_restart_a_slide() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(1, &tabs, t0, false);
        let t1 = t0 + DURATION + Duration::from_secs(1);
        s.go(1, &tabs, t1, false);
        assert!(!s.at(t1).running);
    }

    #[test]
    fn reduce_motion_switches_at_once() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(2, &tabs, t0, true);
        let f = s.at(t0);
        assert_eq!((f.progress, f.running), (1.0, false));
        assert_eq!(f.pill(&tabs), tabs[2]);
    }

    #[test]
    fn the_pill_follows_each_labels_width() {
        let a = Bounds { origin: point(px(0.0), px(0.0)), size: size(px(80.0), px(26.0)) };
        let b = Bounds { origin: point(px(84.0), px(0.0)), size: size(px(50.0), px(26.0)) };
        let tabs = [Some(a), Some(b)];
        let half = Frame {
            from: 0,
            to: 1,
            from_bounds: None,
            from_emphasis: resting_emphasis(0),
            progress: 0.5,
            text_progress: 0.5,
            running: true,
        };
        let p = half.pill(&tabs).unwrap();
        assert_eq!(p.origin.x, px(42.0));
        assert_eq!(p.size.width, px(65.0));
        assert_eq!(half.pill(&[Some(a), None]), None);
    }

    #[test]
    fn labels_cross_fade() {
        let f = Frame {
            from: 0,
            to: 2,
            from_bounds: None,
            from_emphasis: resting_emphasis(0),
            progress: 0.5,
            text_progress: 0.25,
            running: true,
        };
        assert_eq!(f.emphasis(0), 0.75);
        assert_eq!(f.emphasis(1), 0.0);
        assert_eq!(f.emphasis(2), 0.25);
        assert_eq!(f.emphasis(3), 0.0);
    }

    #[test]
    fn text_color_settles_at_menubar_180ms_while_pill_finishes_at_240ms() {
        let t0 = Instant::now();
        let tabs = four_tabs();
        let mut s = Slide::resting(0);
        s.go(2, &tabs, t0, false);
        let at_text_end = s.at(t0 + TEXT_DURATION);
        assert!(at_text_end.running, "pill still gliding past 180 ms until 240 ms");
        assert_eq!(at_text_end.text_progress, 1.0);
        assert_eq!(at_text_end.emphasis(2), 1.0);
        assert_eq!(at_text_end.emphasis(0), 0.0);
        assert!(at_text_end.progress < 1.0, "pill has not landed yet at 180 ms");
        let at_pill_end = s.at(t0 + DURATION);
        assert!(!at_pill_end.running);
        assert_eq!(at_pill_end.progress, 1.0);
        assert_eq!(at_pill_end.text_progress, 1.0);
    }
}
