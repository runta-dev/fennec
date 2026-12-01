use gpui::{Context, Pixels, Task, px};
use instant::{Duration, Instant};

pub(crate) const INTERVAL: Duration = Duration::from_millis(500);
pub(crate) const PAUSE_DELAY: Duration = Duration::from_millis(300);

// On Windows, Linux, we should use integer to avoid blurry cursor.
#[cfg(not(target_os = "macos"))]
pub(super) const CURSOR_WIDTH: Pixels = px(2.);
#[cfg(target_os = "macos")]
pub(super) const CURSOR_WIDTH: Pixels = px(1.5);

/// To manage the Input cursor blinking.
///
/// It will start blinking with a interval of 500ms.
/// Every loop will notify the view to update the `visible`, and Input will observe this update to touch repaint.
///
/// The input painter will check if this in visible state, then it will draw the cursor.
///
/// While the host draws the caret (`native_caret`), it doesn't tick at all:
/// `start` and `pause` only note when the host's blink starts (`solid_until`)
/// and notify once, so the input paints that.
pub(crate) struct BlinkCursor {
    visible: bool,
    paused: bool,
    epoch: usize,
    /// The host draws the caret: no ticking.
    native: bool,
    /// The host's caret is on until then, then blinks.
    solid_until: Instant,

    _task: Task<()>,
}

impl BlinkCursor {
    pub(crate) fn new() -> Self {
        Self {
            visible: false,
            paused: false,
            epoch: 0,
            native: false,
            solid_until: Instant::now(),
            _task: Task::ready(()),
        }
    }

    /// Start the blinking
    pub(crate) fn start(&mut self, cx: &mut Context<Self>) {
        if self.native {
            // As gpui's: on for one interval, then off.
            self.restart(INTERVAL, cx);
            return;
        }
        self.blink(self.epoch, cx);
    }

    /// The host's caret starts again: on for `solid`, then blinking.
    fn restart(&mut self, solid: Duration, cx: &mut Context<Self>) {
        self.next_epoch();
        self.paused = false;
        self.visible = true;
        self.solid_until = Instant::now() + solid;
        self._task = Task::ready(());
        cx.notify();
    }

    /// Whether the host draws the caret, and from when it blinks.
    pub(crate) fn native(&self) -> Option<Instant> {
        self.native.then_some(self.solid_until)
    }

    /// The host draws the caret from now on, blinking after `solid_until`
    /// (`Some`), or gpui does again (`None`): a focused input blinks again.
    /// Called while the input paints, so it doesn't notify for itself; going
    /// back to gpui does, to paint the caret it then draws.
    pub(crate) fn set_native(&mut self, solid_until: Option<Instant>, cx: &mut Context<Self>) {
        match solid_until {
            Some(at) => {
                self.native = true;
                self.solid_until = at;
                self.paused = false;
                self.visible = true;
                self._task = Task::ready(());
            }
            None if self.native => {
                self.native = false;
                if self.epoch != 0 {
                    // Blinking again from a visible caret.
                    self.visible = false;
                    let epoch = self.next_epoch();
                    self.blink(epoch, cx);
                }
            }
            None => {}
        }
    }

    /// Stop the blinking and clear the blink state, so the next [`Self::start`]
    /// begins from a visible cursor instead of resuming a stale pause.
    pub(crate) fn stop(&mut self, cx: &mut Context<Self>) {
        self.epoch = 0;
        self.paused = false;
        self.visible = false;
        self._task = Task::ready(());
        cx.notify();
    }

    fn next_epoch(&mut self) -> usize {
        self.epoch += 1;
        self.epoch
    }

    fn blink(&mut self, epoch: usize, cx: &mut Context<Self>) {
        // A task from an earlier blink lifecycle must not mutate the current state.
        if epoch != self.epoch {
            return;
        }
        if self.native {
            self.visible = true;
            return;
        }

        if self.paused {
            self.visible = true;
            return;
        }

        self.visible = !self.visible;
        cx.notify();

        // Schedule the next blink
        let epoch = self.next_epoch();
        self._task = cx.spawn(async move |this, cx| {
            cx.background_executor().timer(INTERVAL).await;
            if let Some(this) = this.upgrade() {
                this.update(cx, |this, cx| this.blink(epoch, cx));
            }
        });
    }

    pub(crate) fn visible(&self) -> bool {
        // Keep showing the cursor if paused; the host blinks its own.
        self.native || self.paused || self.visible
    }

    /// Show the cursor immediately and restart the idle delay before blinking resumes.
    ///
    /// This is a no-op on a cursor that is not blinking. `epoch` is zero only
    /// before the first [`Self::start`] and after [`Self::stop`], so a zero
    /// epoch means the input is not focused, and there is no cursor on screen
    /// to keep visible. Pausing it anyway would start a blink loop that no blur
    /// is left to stop, and every blink repaints the view that the input is in.
    pub(crate) fn pause(&mut self, cx: &mut Context<Self>) {
        if self.epoch == 0 {
            return;
        }
        if self.native {
            self.restart(PAUSE_DELAY, cx);
            return;
        }

        self.paused = true;
        self.visible = true;
        cx.notify();

        // Every pause replaces the pending timer, keeping repeated input visible.
        let epoch = self.next_epoch();
        self._task = cx.spawn(async move |this, cx| {
            cx.background_executor().timer(PAUSE_DELAY).await;

            if let Some(this) = this.upgrade() {
                this.update(cx, |this, cx| {
                    if epoch != this.epoch {
                        return;
                    }

                    this.paused = false;
                    this.blink(epoch, cx);
                });
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use gpui::{AppContext as _, TestAppContext};
    use std::{cell::Cell, rc::Rc};

    #[gpui::test]
    fn repeated_pauses_keep_cursor_visible_until_idle(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
        // Only a focused input blinks, and only a blinking cursor pauses.
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        for _ in 0..5 {
            cursor.update(cx, |cursor, cx| cursor.pause(cx));
            cx.run_until_parked();
            cx.executor().advance_clock(Duration::from_millis(200));
            cx.run_until_parked();
            assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
        }
        cx.executor().advance_clock(Duration::from_millis(100));
        cx.run_until_parked();
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
        cx.executor().advance_clock(INTERVAL);
        cx.run_until_parked();
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
    }

    #[gpui::test]
    fn pausing_a_cursor_that_is_not_blinking_does_not_start_it(cx: &mut TestAppContext) {
        // Never focused, so `start` was never called: the epoch is still zero.
        let cursor = cx.new(|_| BlinkCursor::new());

        // What a programmatic `set_value` on an unfocused input does.
        cursor.update(cx, |cursor, cx| cursor.pause(cx));
        cx.run_until_parked();
        cx.executor().advance_clock(PAUSE_DELAY);
        cx.run_until_parked();
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));

        let notifies = Rc::new(Cell::new(0usize));
        let counter = notifies.clone();
        let _observer =
            cx.update(|cx| cx.observe(&cursor, move |_, _| counter.set(counter.get() + 1)));
        cx.run_until_parked();

        cx.executor().advance_clock(INTERVAL * 6);
        cx.run_until_parked();

        assert_eq!(
            notifies.get(),
            0,
            "a cursor that was never started is blinking, and every blink repaints the view"
        );
    }

    #[gpui::test]
    fn blurring_a_paused_cursor_leaves_the_next_focus_blinking(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();

        // Typing pauses the blink, then the input is blurred before the pause
        // elapses: tabbing away right after a keystroke does exactly this.
        cursor.update(cx, |cursor, cx| cursor.pause(cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.stop(cx));
        cx.run_until_parked();
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));

        // Focusing again shows the cursor and blinks it, rather than leaving a
        // stale pause to swallow the start.
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
        cx.executor().advance_clock(INTERVAL);
        cx.run_until_parked();
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
    }

    #[gpui::test]
    fn stopping_a_paused_cursor_ends_the_blink_loop(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.pause(cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.stop(cx));
        cx.run_until_parked();

        let notifications = Rc::new(Cell::new(0usize));
        let count = notifications.clone();
        let _observer = cx.update(|cx| cx.observe(&cursor, move |_, _| count.set(count.get() + 1)));
        cx.run_until_parked();

        cx.executor().advance_clock(Duration::from_secs(3));
        cx.run_until_parked();

        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
        assert_eq!(notifications.get(), 0, "a stopped cursor kept blinking");

        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
    }

    fn counting(cursor: &gpui::Entity<BlinkCursor>, cx: &mut TestAppContext) -> (Rc<Cell<usize>>, gpui::Subscription) {
        let notifies = Rc::new(Cell::new(0usize));
        let count = notifies.clone();
        let observer = cx.update(|cx| cx.observe(cursor, move |_, _| count.set(count.get() + 1)));
        (notifies, observer)
    }

    #[gpui::test]
    fn a_native_caret_does_not_tick(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        // gpui's test clock doesn't move `Instant`: a start already passed.
        let at = Instant::now();
        cursor.update(cx, |cursor, cx| cursor.set_native(Some(at), cx));
        let (notifies, _observer) = counting(&cursor, cx);
        cx.run_until_parked();

        cx.executor().advance_clock(INTERVAL * 10);
        cx.run_until_parked();
        assert_eq!(notifies.get(), 0, "a caret the host draws kept ticking");
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
        assert_eq!(cursor.read_with(cx, |cursor, _| cursor.native()), Some(at));

        // Typing restarts the host's blink with one notify, and no timer.
        cursor.update(cx, |cursor, cx| cursor.pause(cx));
        cx.run_until_parked();
        cx.executor().advance_clock(INTERVAL * 10);
        cx.run_until_parked();
        assert_eq!(notifies.get(), 1);
        let since = cursor.read_with(cx, |cursor, _| cursor.native()).unwrap();
        assert!(since > at, "typing moved the blink's start");

        // Blurred and focused again: one notify for the new start.
        cursor.update(cx, |cursor, cx| cursor.stop(cx));
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        cx.executor().advance_clock(INTERVAL * 10);
        cx.run_until_parked();
        assert_eq!(notifies.get(), 3);
    }

    #[gpui::test]
    fn a_caret_given_back_to_gpui_blinks_again(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.set_native(Some(Instant::now()), cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.set_native(None, cx));
        cx.run_until_parked();
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
        let (notifies, _observer) = counting(&cursor, cx);
        cx.executor().advance_clock(INTERVAL);
        cx.run_until_parked();
        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
        cx.executor().advance_clock(INTERVAL);
        cx.run_until_parked();
        assert!(cursor.read_with(cx, |cursor, _| cursor.visible()));
        assert_eq!(notifies.get(), 2);
    }

    #[gpui::test]
    fn an_unfocused_caret_given_back_to_gpui_stays_still(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.set_native(Some(Instant::now()), cx));
        cursor.update(cx, |cursor, cx| cursor.set_native(None, cx));
        let (notifies, _observer) = counting(&cursor, cx);
        cx.executor().advance_clock(INTERVAL * 6);
        cx.run_until_parked();
        assert_eq!(notifies.get(), 0);
    }

    #[gpui::test]
    fn stopping_a_blinking_cursor_ends_the_blink_loop(cx: &mut TestAppContext) {
        let cursor = cx.new(|_| BlinkCursor::new());
        cursor.update(cx, |cursor, cx| cursor.start(cx));
        cx.run_until_parked();
        cursor.update(cx, |cursor, cx| cursor.stop(cx));
        cx.run_until_parked();

        let notifications = Rc::new(Cell::new(0usize));
        let count = notifications.clone();
        let _observer = cx.update(|cx| cx.observe(&cursor, move |_, _| count.set(count.get() + 1)));
        cx.run_until_parked();

        cx.executor().advance_clock(Duration::from_secs(3));
        cx.run_until_parked();

        assert!(!cursor.read_with(cx, |cursor, _| cursor.visible()));
        assert_eq!(notifications.get(), 0, "a stopped cursor kept blinking");
    }
}
