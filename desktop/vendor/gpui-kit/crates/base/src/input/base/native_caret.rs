//! Carets the host draws itself.
//!
//! A blinking caret drawn by gpui costs a frame every 500 ms: the blink
//! notifies the input, which renders the view holding it again and has the
//! window replay and present its whole scene. A host that can draw the caret
//! outside gpui (Fennec Desktop: a Core Animation layer on macOS, blinking
//! with no app frames at all) turns this on with [`set_enabled`]. Then a
//! focused input in an active window paints no caret: it records where its
//! carets are ([`carets`]) and when their blink starts, and its
//! [`BlinkCursor`](super::blink_cursor::BlinkCursor) stops ticking. Typing
//! still restarts the blink: the input paints again with a new start.
//!
//! The record stays while gpui replays the input's view without painting it
//! (a cached view), and goes when the input paints again without a caret,
//! is blurred, or paints while this is off (then it blinks in gpui again).
//! A host must still check that the record's input is focused: an input
//! that is no longer drawn at all leaves its record behind.
use gpui::{Bounds, EntityId, FocusHandle, Hsla, Pixels, WindowId};
use instant::{Duration, Instant};
use std::cell::{Cell, RefCell};

/// How long the caret stays on after typing before it blinks again.
pub const PAUSE: Duration = super::blink_cursor::PAUSE_DELAY;
/// How long the caret is on, then off, while it blinks.
pub const INTERVAL: Duration = super::blink_cursor::INTERVAL;

/// A focused input's carets, drawn by the host.
#[derive(Clone)]
pub struct Caret {
    pub window: WindowId,
    pub input: EntityId,
    /// The input's focus: draw the caret only while it is focused.
    pub focus: FocusHandle,
    /// One per selection, in window coordinates.
    pub bounds: Vec<Bounds<Pixels>>,
    /// The input's content mask: draw nothing outside it.
    pub mask: Bounds<Pixels>,
    pub color: Hsla,
    /// The caret is on until then, then off for [`INTERVAL`], on for
    /// [`INTERVAL`], and so on.
    pub solid_until: Instant,
}

impl Caret {
    /// Whether the caret is on `at`.
    pub fn on_at(&self, at: Instant) -> bool {
        on_at(self.solid_until, at)
    }

    /// How long until it next turns on or off, from `at`.
    pub fn next_change(&self, at: Instant) -> Duration {
        next_change(self.solid_until, at)
    }
}

fn on_at(solid_until: Instant, at: Instant) -> bool {
    match at.checked_duration_since(solid_until) {
        None => true,
        Some(since) => (since.as_millis() / INTERVAL.as_millis()) % 2 == 1,
    }
}

fn next_change(solid_until: Instant, at: Instant) -> Duration {
    match at.checked_duration_since(solid_until) {
        None => solid_until - at,
        Some(since) => {
            let step = INTERVAL.as_millis();
            Duration::from_millis((step - since.as_millis() % step) as u64)
        }
    }
}

thread_local! {
    static ENABLED: Cell<bool> = const { Cell::new(false) };
    static CARETS: RefCell<Vec<Caret>> = const { RefCell::new(Vec::new()) };
}

/// The host draws carets from now on (`true`), or gpui does again. Read by
/// each input when it paints: an input that doesn't paint keeps what it had.
pub fn set_enabled(on: bool) {
    ENABLED.with(|e| e.set(on));
}

pub fn enabled() -> bool {
    ENABLED.with(|e| e.get())
}

/// The carets the host draws, as their inputs last painted them.
pub fn carets() -> Vec<Caret> {
    CARETS.with(|c| c.borrow().clone())
}

pub(crate) fn put(caret: Caret) {
    CARETS.with(|c| {
        let mut c = c.borrow_mut();
        c.retain(|x| x.input != caret.input);
        c.push(caret);
    });
}

pub(crate) fn forget(input: EntityId) {
    CARETS.with(|c| c.borrow_mut().retain(|x| x.input != input));
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn solid_then_off_then_on() {
        let start = Instant::now();
        let solid = start + PAUSE;
        let ms = |n: u64| start + Duration::from_millis(n);
        assert!(on_at(solid, ms(0)) && on_at(solid, ms(299)));
        assert!(!on_at(solid, ms(300)) && !on_at(solid, ms(799)));
        assert!(on_at(solid, ms(800)) && on_at(solid, ms(1299)));
        assert!(!on_at(solid, ms(1300)));
        assert_eq!(next_change(solid, ms(100)), Duration::from_millis(200));
        assert_eq!(next_change(solid, ms(300)), INTERVAL);
        assert_eq!(next_change(solid, ms(1000)), Duration::from_millis(300));
    }
}
