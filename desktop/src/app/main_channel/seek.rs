//! FEN-432: jumping to a message (a quote, a session page's title) glides
//! the list there instead of snapping, then lights the message's row and
//! fades the light out, so the person sees where they landed.
//!
//! The glide is FEN-382's `Follow` aimed at the message instead of the
//! bottom: the target (the message's top `JUMP_TOP` below the view's top,
//! clamped to the list) is worked out from the last layout every frame, on
//! Grok Bot's strong ease-out `(.23,1,.32,1)`; the light fades on
//! ease-in-out. A long way off, the list first jumps to a view's height
//! from the message and glides the rest.
//! Only colour animates (the highlight is an absolute layer under the row),
//! and frames are asked for only while something moves. Reduce motion:
//! the list jumps, the highlight shows still and goes.

use super::follow::Follow;
use crate::app::motion;
use gpui::{Pixels, ScrollHandle, point, px};
use std::time::{Duration, Instant};

impl super::MainState {
    /// Whether a jump to a message is still moving the list.
    pub(super) fn seek_moving(&self) -> bool {
        self.seek.get().is_some_and(|s| !matches!(s.phase, Phase::Landed(_)))
    }

    /// The person took over the scroll: a jump stops where it is.
    pub(super) fn stop_seek(&self) {
        if let Some(mut s) = self.seek.get() {
            s.interrupt(Instant::now());
            self.seek.set(Some(s));
        }
    }
}

impl crate::app::FennecWindow {
    /// Glides the channel to message `id` (loaded) and lights it up.
    pub(super) fn seek_message(&mut self, id: u64, cx: &mut gpui::Context<Self>) {
        self.main.seek.set(Some(Seek::new(id)));
        // FEN-382: a glide down to a new message gives way.
        self.main.follow.set(None);
        if crate::ui::reduce_motion() {
            // No frames run the light out: drawn once more when it's over.
            let task = cx.spawn(async move |this, cx| {
                cx.background_executor().timer(HOLD + FADE + Duration::from_millis(100)).await;
                let _ = this.update(cx, |_, cx| cx.notify());
            });
            self._tasks.push(task);
        }
        cx.notify();
    }
}

thread_local! {
    static PREVIEW_CLOCK: std::cell::Cell<Option<Duration>> = const { std::cell::Cell::new(None) };
}

/// Preview only (`seek-clock:<ms>`, `seek-clock:off`): draws a jump at a
/// fixed time after it was asked for, for screenshots.
pub(crate) fn set_preview_clock(at: Option<Duration>) {
    PREVIEW_CLOCK.with(|c| c.set(at));
}

/// How long the light stays full once the list landed.
pub(super) const HOLD: Duration = Duration::from_millis(250);
/// Then how long it fades out.
pub(super) const FADE: Duration = Duration::from_millis(750);
/// Further than this many view heights, the list jumps closer first.
const FAR_VIEWS: f32 = 2.0;
/// The highlight's strongest tint of the accent colour.
pub(super) const TINT: f32 = 0.14;

/// A jump to message `id`, from asking until its light has faded.
#[derive(Clone, Copy, Debug)]
pub(super) struct Seek {
    pub id: u64,
    pub phase: Phase,
    /// When it was asked for (the preview clock counts from here).
    asked: Instant,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) enum Phase {
    /// Asked; waits for a layout of the list that has the message.
    Waiting,
    /// On its way.
    Gliding(Glide),
    /// There since this instant; the light fades.
    Landed(Instant),
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub(super) struct Glide(Follow);

impl Seek {
    pub(super) fn new(id: u64) -> Self {
        Seek { id, phase: Phase::Waiting, asked: Instant::now() }
    }

    /// The time this jump is drawn at: `real`, or in a preview with
    /// `seek-clock:<ms>` set, that long after it was asked for (so a shot
    /// can show any moment of it).
    pub(super) fn clock(&self, real: Instant) -> Instant {
        PREVIEW_CLOCK.with(|c| c.get()).map_or(real, |d| self.asked + d)
    }

    /// How strong the light is at `now` (0..=1), and whether it still
    /// changes (so another frame is wanted).
    pub(super) fn light(&self, now: Instant, reduce_motion: bool) -> (f32, bool) {
        match self.phase {
            Phase::Waiting | Phase::Gliding(_) => (1.0, true),
            Phase::Landed(at) => light_after(now.saturating_duration_since(at), reduce_motion),
        }
    }

    /// Whether it is over (the light is gone).
    pub(super) fn done(&self, now: Instant, reduce_motion: bool) -> bool {
        matches!(self.phase, Phase::Landed(_)) && self.light(now, reduce_motion).0 <= 0.0
    }

    /// The person scrolled: the glide stops where it is, the light fades.
    pub(super) fn interrupt(&mut self, now: Instant) {
        if !matches!(self.phase, Phase::Landed(_)) {
            self.phase = Phase::Landed(now);
        }
    }

    /// One frame of the list. `child` is the message's child index in the
    /// list, `fresh` whether the scroll handle's last layout is this list's
    /// (else the target can't be read yet). Moves the list; returns whether
    /// it wants another frame for the scroll.
    pub(super) fn step(&mut self, scroll: &ScrollHandle, child: usize, fresh: bool, now: Instant, reduce_motion: bool) -> bool {
        match self.phase {
            Phase::Landed(_) => false,
            Phase::Waiting => {
                let Some(to) = fresh.then(|| target(scroll, child)).flatten() else { return true };
                let from = scroll.offset().y;
                if reduce_motion || (to - from).abs() < px(1.0) {
                    scroll.set_offset(point(px(0.0), to));
                    self.phase = Phase::Landed(now);
                    return false;
                }
                let from = closer(from, to, scroll.bounds().size.height);
                if from != scroll.offset().y {
                    scroll.set_offset(point(px(0.0), from));
                }
                self.phase = Phase::Gliding(Glide(Follow::to_message(from, now)));
                true
            }
            Phase::Gliding(Glide(glide)) => {
                // Read from the last layout; a stale one keeps the last target.
                let to = fresh.then(|| target(scroll, child)).flatten();
                let Some(to) = to else { return true };
                let (y, running) = glide.at(to, now);
                scroll.set_offset(point(px(0.0), y));
                if !running {
                    self.phase = Phase::Landed(now);
                }
                running
            }
        }
    }
}

/// The light `since` the list landed: full for `HOLD`, then out over
/// `FADE` on ease-in-out (on Grok's strong ease-out the band was mostly
/// gone 200 ms into the fade and read as a blink; this one lingers, then
/// dissolves). Reduce motion: full, then gone, no fade.
pub(super) fn light_after(since: Duration, reduce_motion: bool) -> (f32, bool) {
    if since < HOLD {
        return (1.0, true);
    }
    if reduce_motion {
        return if since < HOLD + FADE { (1.0, true) } else { (0.0, false) };
    }
    let t = (since - HOLD).as_secs_f32() / FADE.as_secs_f32();
    if t >= 1.0 {
        return (0.0, false);
    }
    (1.0 - motion::EASE_IN_OUT.at(t), true)
}

/// The offset that puts child `child`'s top `JUMP_TOP` below the view's
/// top, as far as the list goes, from the last layout.
pub(super) fn target(scroll: &ScrollHandle, child: usize) -> Option<Pixels> {
    let item = scroll.bounds_for_item(child)?;
    let view = scroll.bounds();
    let y = view.top() - item.top() + px(super::quote::JUMP_TOP);
    Some(y.min(px(0.0)).max(-scroll.max_offset().y))
}

/// Where a glide to `to` starts from: `from`, or a far one brought to
/// `FAR_VIEWS - 1` view heights from it, on the side it came from.
pub(super) fn closer(from: Pixels, to: Pixels, view: Pixels) -> Pixels {
    let far = view * FAR_VIEWS;
    if view <= px(0.0) || (to - from).abs() <= far {
        return from;
    }
    let near = view * (FAR_VIEWS - 1.0);
    if from > to { to + near } else { to - near }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_light_holds_then_fades_out() {
        assert_eq!(light_after(Duration::ZERO, false), (1.0, true));
        assert_eq!(light_after(HOLD - Duration::from_millis(1), false), (1.0, true));
        let (mid, running) = light_after(HOLD + FADE / 2, false);
        assert!(running && (mid - 0.5).abs() < 0.05, "half gone halfway: {mid}");
        let (early, _) = light_after(HOLD + FADE / 5, false);
        assert!(early > 0.85, "still bright early in the fade: {early}");
        assert_eq!(light_after(HOLD + FADE, false), (0.0, false));
    }

    #[test]
    fn reduce_motion_keeps_it_still_then_drops_it() {
        assert_eq!(light_after(HOLD + FADE / 2, true), (1.0, true));
        assert_eq!(light_after(HOLD + FADE, true), (0.0, false));
    }

    #[test]
    fn a_far_glide_starts_a_view_away() {
        let view = px(600.0);
        assert_eq!(closer(px(-5000.0), px(-4500.0), view), px(-5000.0), "near: from where it is");
        assert_eq!(closer(px(-9000.0), px(-1000.0), view), px(-1600.0), "far below: a view under it");
        assert_eq!(closer(px(0.0), px(-8000.0), view), px(-7400.0), "far above: a view over it");
    }

    #[test]
    fn scrolling_stops_the_glide_and_starts_the_fade() {
        let t0 = Instant::now();
        let mut s = Seek::new(3);
        assert_eq!(s.light(t0, false), (1.0, true));
        s.interrupt(t0);
        assert_eq!(s.phase, Phase::Landed(t0));
        assert!(!s.done(t0, false));
        assert!(s.done(t0 + HOLD + FADE, false));
    }
}
