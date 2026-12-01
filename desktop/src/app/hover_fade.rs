//! FEN-402: a button whose fill fades into its hover color, like Grok Bot's
//! buttons (`transition: background-color` 150 ms `ease`), instead of
//! GPUI's instant `.hover()` jump.
//!
//! It costs frames only on a hover change: the hover listener notifies the
//! view (pane) that drew the button, and that view redraws for the 150 ms
//! of the fade, then stops. Nothing runs while the pointer rests. With
//! Reduce motion on, the fill switches at once.
//!
//! The amount of hover (0 at rest, 1 hovered) is kept per key, so a fade
//! that reverses halfway starts from where it is instead of jumping.

use super::motion::{self, Bezier};
use gpui::{Div, SharedString, Stateful, StatefulInteractiveElement as _, Window};
use std::cell::RefCell;
use std::collections::HashMap;
use std::time::{Duration, Instant};

/// Grok Bot's hover transition: 150 ms on CSS `ease`.
pub const DURATION: Duration = Duration::from_millis(150);
const CURVE: Bezier = motion::EASE;

#[derive(Clone, Copy, Debug, PartialEq)]
struct Fade {
    from: f32,
    to: f32,
    since: Instant,
}

impl Fade {
    /// The hover amount at `now` (0 at rest, 1 hovered).
    fn at(self, now: Instant) -> f32 {
        let t = now.saturating_duration_since(self.since).as_secs_f32() / DURATION.as_secs_f32();
        self.from + (self.to - self.from) * CURVE.at(t.min(1.0))
    }

    /// Done moving (a switch with Reduce motion never moves), so no more
    /// frames are needed.
    fn settled(self, now: Instant) -> bool {
        self.from == self.to || now.saturating_duration_since(self.since) >= DURATION
    }
}

thread_local! {
    static FADES: RefCell<HashMap<SharedString, Fade>> = RefCell::new(HashMap::new());
}

/// The hover amount of `key` at `now`, and whether it is still fading.
fn amount(key: &SharedString, now: Instant) -> (f32, bool) {
    FADES.with(|f| match f.borrow().get(key) {
        Some(fade) => (fade.at(now), !fade.settled(now)),
        None => (0.0, false),
    })
}

/// The pointer entered (`hovered`) or left `key` at `now`.
fn set(key: SharedString, hovered: bool, now: Instant, instant: bool) {
    FADES.with(|f| {
        let mut fades = f.borrow_mut();
        let from = fades.get(&key).map_or(0.0, |fade| fade.at(now));
        let to = if hovered { 1.0 } else { 0.0 };
        if !hovered && (instant || from == 0.0) {
            // At rest: nothing to remember.
            fades.remove(&key);
            return;
        }
        let from = if instant { to } else { from };
        fades.insert(key, Fade { from, to, since: now });
    });
}

/// Drops `key`'s hover, e.g. when its button goes away under the pointer
/// (a clicked Mark done), so it doesn't come back hovered.
pub fn forget(key: &str) {
    FADES.with(|f| f.borrow_mut().remove(key));
}

/// Paints `button`'s fill as `fill(amount)`, fading `amount` between 0 (rest)
/// and 1 (hovered) as the pointer comes and goes. Use it in place of a
/// `.hover(|s| s.bg(..))`; an `.active()` press style still applies on top.
pub fn fill(
    button: Stateful<Div>,
    key: impl Into<SharedString>,
    window: &mut Window,
    fill: impl Fn(f32) -> gpui::Hsla,
) -> Stateful<Div> {
    use gpui::Styled as _;
    let key = key.into();
    let (amount, fading) = amount(&key, Instant::now());
    if fading {
        window.request_animation_frame();
    }
    let view = window.current_view();
    button.bg(fill(amount)).on_hover(move |hovered, _, cx| {
        set(key.clone(), *hovered, Instant::now(), crate::ui::reduce_motion());
        cx.notify(view);
    })
}

#[cfg(test)]
mod tests {
    use super::{DURATION, amount, set};
    use gpui::SharedString;
    use std::time::{Duration, Instant};

    #[test]
    fn hover_fades_in_and_out_over_150_ms() {
        let key = SharedString::from("fade-test-in-out");
        let t0 = Instant::now();
        assert_eq!(amount(&key, t0), (0.0, false));
        set(key.clone(), true, t0, false);
        let (mid, fading) = amount(&key, t0 + DURATION / 2);
        assert!(fading && mid > 0.5 && mid < 1.0, "{mid}");
        assert_eq!(amount(&key, t0 + DURATION), (1.0, false));
        // Leaving halfway back starts from where the fill is, not from 1.
        let t1 = t0 + DURATION;
        set(key.clone(), false, t1, false);
        let (back, _) = amount(&key, t1 + Duration::from_millis(1));
        assert!(back > 0.9, "{back}");
        assert_eq!(amount(&key, t1 + DURATION), (0.0, false));
    }

    #[test]
    fn reduce_motion_switches_at_once() {
        let key = SharedString::from("fade-test-instant");
        let t0 = Instant::now();
        set(key.clone(), true, t0, true);
        assert_eq!(amount(&key, t0), (1.0, false));
        set(key.clone(), false, t0, true);
        assert_eq!(amount(&key, t0), (0.0, false));
    }
}
