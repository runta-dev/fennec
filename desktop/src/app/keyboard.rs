use super::*;

/// How far ↑ / ↓ scroll Settings.
const LINE: f32 = 40.0;
/// What Page Down leaves of the page it scrolls off, to read on from.
const PAGE_OVERLAP: f32 = 48.0;

fn reveal_focus(
    scroll: ScrollHandle,
    focus: FocusHandle,
    from: Point<Pixels>,
    target: Point<Pixels>,
    expected: Point<Pixels>,
    started: std::time::Instant,
    window: &mut Window,
) {
    window.on_next_frame(move |window, _cx| {
        let drift = scroll.offset() - expected;
        if !focus.is_focused(window) || drift.x.abs() > px(0.02) || drift.y.abs() > px(0.02) {
            return;
        }
        let progress = (started.elapsed().as_secs_f32() / motion::FOLLOW.as_secs_f32()).min(1.0);
        let offset = from + (target - from) * motion::DRAWER.at(progress);
        scroll.set_offset(offset);
        window.refresh();
        if progress < 1.0 {
            reveal_focus(scroll, focus, from, target, offset, started, window);
        }
    });
}

impl FennecWindow {
    pub(super) fn step_focus(
        &mut self,
        forward: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let step = |window: &mut Window, cx: &mut Context<Self>| {
            if forward {
                window.focus_next(cx)
            } else {
                window.focus_prev(cx)
            }
        };
        step(window, cx);
        if let Some(focus) = window.focused(cx) {
            for (scroll, target) in window.focused_scroll_targets() {
                if ui::reduce_motion() {
                    scroll.set_offset(target);
                } else {
                    let from = scroll.offset();
                    reveal_focus(
                        scroll,
                        focus.clone(),
                        from,
                        target,
                        from,
                        std::time::Instant::now(),
                        window,
                    );
                }
            }
        }
        cx.notify();
    }

    /// Whether the focused element takes `key` itself: a text field with
    /// the cursor, or (for Enter and Space) a focused button. Focus left on
    /// something no longer drawn (the message box behind Settings) doesn't.
    pub(super) fn key_taken(&self, key: &str, window: &Window, cx: &App) -> bool {
        let Some(focused) = window.focused(cx) else {
            return false;
        };
        if focused == self.focus || !self.focus.contains(&focused, window) {
            return false;
        }
        focused.tab_index < ui::tab_tier::PANE || matches!(key, "space" | "enter")
    }
    pub(super) fn move_search_pick(&mut self, delta: isize, cx: &mut Context<Self>) -> bool {
        let query = self.query(cx);
        if query.is_empty() {
            return false;
        }
        let count = self.search_hits(&query).len();
        if count > 0 {
            let at = self.search_pick.min(count - 1) as isize;
            self.search_pick = (at + delta).clamp(0, count as isize - 1) as usize;
            cx.notify();
        }
        true
    }

    /// Page Down / Page Up, ↓ / ↑, Space / ⇧Space, Home / End on Settings
    /// scroll it, unless a field there has the cursor or a dialog is open.
    pub(super) fn scroll_settings_key(
        &mut self,
        key: &Keystroke,
        window: &Window,
        cx: &mut Context<Self>,
    ) -> bool {
        if self.route != Some(Route::AppSettings)
            || self.covers_panes()
            || key.modifiers.platform
            || key.modifiers.control
            || key.modifiers.alt
            || self.key_taken(&key.key, window, cx)
        {
            return false;
        }
        let scroll = &self.settings_scroll;
        let page = (f32::from(scroll.bounds().size.height) - PAGE_OVERLAP).max(LINE);
        let delta = match (key.key.as_str(), key.modifiers.shift) {
            ("down", false) => LINE,
            ("up", false) => -LINE,
            ("pagedown", _) | ("space", false) => page,
            ("pageup", _) | ("space", true) => -page,
            ("end", _) => f32::INFINITY,
            ("home", _) => f32::NEG_INFINITY,
            _ => return false,
        };
        let max = f32::from(scroll.max_offset().y).max(0.0);
        let mut offset = scroll.offset();
        offset.y = px((f32::from(offset.y) - delta).clamp(-max, 0.0));
        scroll.set_offset(offset);
        cx.notify();
        true
    }
    pub(super) fn close_top(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> bool {
        if self.context_menu.take().is_some() {
            cx.notify();
        } else {
            return false;
        }
        true
    }
}
