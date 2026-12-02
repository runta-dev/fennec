//! FEN-436: the window's own transitions, on Grok Bot's strong ease-out
//! `(.23,1,.32,1)` (as FEN-344's rise and FEN-418's pill):
//!
//! - the right pane (project details) slides in from and out to the
//!   window's right edge, 220 ms. The channel takes its final width at the
//!   click (one reflow) and the pane moves over it, so no frame re-lays out
//!   text; only the pane's paint offset changes.
//! - switching projects fades the new channel's messages and the pane's
//!   content in, 140 ms, opacity only.
//! - the dark/light switch blends every theme colour, 200 ms
//!   (`settings::color`, started in `settings::set`).
//!
//! Frames are asked for only while one of them runs (`running`); at rest
//! nothing ticks (FEN-392). Reduce motion: all three are instant.
//! Preview only: `motion-pin:<t>` holds every transition started meanwhile
//! at progress `t` (0..=1), to shoot its frames.

use super::motion::Bezier;
use std::cell::Cell;
use std::time::{Duration, Instant};

pub(super) const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
pub(super) const SIDE: Duration = Duration::from_millis(220);
pub(super) const PROJECT: Duration = Duration::from_millis(140);

/// Eased progress of something started at `since` lasting `length`; `None`
/// once it has finished.
pub(crate) fn progress(since: Instant, length: Duration, now: Instant) -> Option<f32> {
    if let Some(t) = pinned() {
        return Some(CURVE.at(t));
    }
    let t = now.saturating_duration_since(since).as_secs_f32() / length.as_secs_f32();
    (t < 1.0).then(|| CURVE.at(t))
}

/// The right pane's slide: how far out of its place it is (0 = in place,
/// 1 = just past the window's right edge).
#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Slide {
    from: f32,
    to: f32,
    since: Instant,
}

impl Slide {
    /// Where the pane is at `now`; `None` once it has landed.
    pub(super) fn out(&self, now: Instant) -> Option<f32> {
        progress(self.since, SIDE, now).map(|k| self.from + (self.to - self.from) * k)
    }

    /// True while the pane is on its way in (it has a place in the row).
    pub(super) fn opening(&self) -> bool {
        self.to == 0.0
    }
}

thread_local! {
    static SIDE_SLIDE: Cell<Option<Slide>> = const { Cell::new(None) };
    static PROJECT_FADE: Cell<Option<Instant>> = const { Cell::new(None) };
    static PIN: Cell<Option<f32>> = const { Cell::new(None) };
}

pub(crate) fn pinned() -> Option<f32> {
    PIN.with(Cell::get)
}

/// Preview only: holds transitions at `t`, or lets them go (`None`).
pub(super) fn pin(t: Option<f32>) {
    PIN.with(|p| p.set(t.map(|t| t.clamp(0.0, 1.0))));
}

fn instant() -> bool {
    crate::ui::reduce_motion() || cfg!(test)
}

/// The right pane was opened (`open`) or closed. A toggle mid-slide turns
/// from where the pane is.
pub(super) fn side_toggled(open: bool) {
    side_toggled_at(open, Instant::now(), instant());
}

fn side_toggled_at(open: bool, now: Instant, instant: bool) {
    SIDE_SLIDE.with(|s| {
        let from = s.get().and_then(|slide| slide.out(now)).unwrap_or(if open { 1.0 } else { 0.0 });
        let to = if open { 0.0 } else { 1.0 };
        s.set((!instant && from != to).then_some(Slide { from, to, since: now }));
    });
}

/// The pane's slide now, if one runs.
pub(super) fn side(now: Instant) -> Option<Slide> {
    SIDE_SLIDE.with(|s| {
        let slide = s.get()?;
        if slide.out(now).is_none() {
            s.set(None);
            return None;
        }
        Some(slide)
    })
}

/// Another project's channel is shown.
pub(super) fn project_switched() {
    PROJECT_FADE.with(|f| f.set((!instant()).then(Instant::now)));
}

/// The opacity of a project's content now (1 at rest).
pub(crate) fn project_opacity(now: Instant) -> f32 {
    PROJECT_FADE.with(|f| match f.get().and_then(|since| progress(since, PROJECT, now)) {
        Some(k) => k,
        None => {
            f.set(None);
            1.0
        }
    })
}

/// Whether any of the window's transitions still needs frames.
pub(super) fn running(now: Instant) -> bool {
    if pinned().is_some() {
        return false;
    }
    side(now).is_some() || project_opacity(now) < 1.0 || crate::settings::theme_fading()
}

#[cfg(test)]
mod tests {
    use super::{SIDE, Slide, side_toggled_at, SIDE_SLIDE};
    use std::time::{Duration, Instant};

    fn slide() -> Option<Slide> {
        SIDE_SLIDE.with(|s| s.get())
    }

    #[test]
    fn the_pane_slides_out_with_an_ease_out_then_lands() {
        let t0 = Instant::now();
        side_toggled_at(false, t0, false);
        let s = slide().unwrap();
        assert!(!s.opening());
        assert_eq!(s.out(t0), Some(0.0));
        let quarter = s.out(t0 + SIDE / 4).unwrap();
        assert!(quarter > 0.5, "ease-out: most of the way early, got {quarter}");
        assert!(s.out(t0 + SIDE).is_none());
    }

    #[test]
    fn opening_mid_close_turns_from_where_the_pane_is() {
        let t0 = Instant::now();
        side_toggled_at(false, t0, false);
        let mid = t0 + Duration::from_millis(40);
        let out = slide().unwrap().out(mid).unwrap();
        side_toggled_at(true, mid, false);
        let s = slide().unwrap();
        assert!(s.opening());
        assert!((s.out(mid).unwrap() - out).abs() < 1e-6);
    }

    #[test]
    fn reduce_motion_toggles_at_once() {
        side_toggled_at(true, Instant::now(), true);
        assert_eq!(slide(), None);
    }
}
