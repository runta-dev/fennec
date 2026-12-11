//! FEN-677: the window without the mouse. Tab and ⇧Tab move focus through
//! the window's stops (`ui::tab_tier`: the message box, the channel's
//! buttons, the project pane's tabs and Sessions cards, the sidebar's
//! projects, New project, Settings), cycling inside an open thread or
//! dialog; Enter or Space presses the focused stop. ⌘1…⌘9 open the
//! sidebar's first nine projects and ⌥↑ / ⌥↓ the one above or below;
//! ↑ / ↓ pick among search results; Page Down, ↓ and Space scroll
//! Settings; ⌘W closes what is open over the project.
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
    /// The thread detail or New project dialog Tab keeps to while it's open.
    pub(super) fn trap(&self) -> Option<FocusHandle> {
        (self.session_modal.is_some() || self.new_project.is_some()).then(|| self.overlay_focus.clone())
    }

    /// FEN-1080: the keyboard-focused button or row that opened a dialog, so
    /// closing the dialog can give focus back to it.
    pub(super) fn opener_focus(&self, window: &Window, cx: &App) -> Option<FocusHandle> {
        let focused = window.focused(cx)?;
        (focused != self.focus
            && self.focus.contains(&focused, window)
            && focused.tab_index >= ui::tab_tier::CHANNEL
            && focused.tab_index < ui::tab_tier::OVERLAY)
            .then_some(focused)
    }

    /// FEN-1080: returns focus to `opener` if it is still drawn in the window,
    /// else to the project's message box (or the window root outside a
    /// project, preserving FEN-1066 `cf1a329d`).
    pub(super) fn restore_modal_focus(
        &mut self,
        opener: Option<FocusHandle>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.opener_fallback = None;
        if let Some(handle) = opener.filter(|h| self.focus.contains(h, window)) {
            handle.focus(window, cx);
            // FEN-1102: the last frame can still hold an opener the next one
            // no longer draws (the channel behind a thread isn't redrawn while
            // it is open); focus then goes nowhere, so fall back as if the
            // opener were gone. Only for that next frame or so.
            let lost = cx.on_focus_lost(window, |this, window, cx| {
                if let Some((_, armed)) = this.opener_fallback.take() {
                    if armed.elapsed() < std::time::Duration::from_secs(1) {
                        this.restore_modal_focus(None, window, cx);
                    }
                }
            });
            self.opener_fallback = Some((lost, std::time::Instant::now()));
        } else if let Some(Route::Project(_)) = self.route {
            self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        } else {
            self.focus.focus(window, cx);
        }
    }

    /// Tab (`forward`) or ⇧Tab: the next stop in the window's order, or in
    /// the open dialog's.
    pub(super) fn step_focus(&mut self, forward: bool, window: &mut Window, cx: &mut Context<Self>) {
        let step = |window: &mut Window, cx: &mut Context<Self>| {
            if forward {
                window.focus_next(cx)
            } else {
                window.focus_prev(cx)
            }
        };
        let start = window.focused(cx);
        step(window, cx);
        if let Some(trap) = self.trap() {
            // Stepped out of the dialog: go on around until back inside it.
            for _ in 0..4096 {
                if trap.contains_focused(window, cx) || window.focused(cx) == start {
                    break;
                }
                step(window, cx);
            }
        }
        if let Some(focus) = window.focused(cx) {
            for (scroll, target) in window.focused_scroll_targets() {
                if ui::reduce_motion() {
                    scroll.set_offset(target);
                } else {
                    let from = scroll.offset();
                    reveal_focus(scroll, focus.clone(), from, target, from, std::time::Instant::now(), window);
                }
            }
        }
        cx.notify();
    }

    /// Whether the focused element takes `key` itself: a text field with
    /// the cursor, or (for Enter and Space) a focused button. Focus left on
    /// something no longer drawn (the message box behind Settings) doesn't.
    pub(super) fn key_taken(&self, key: &str, window: &Window, cx: &App) -> bool {
        let Some(focused) = window.focused(cx) else { return false };
        if focused == self.focus || !self.focus.contains(&focused, window) {
            return false;
        }
        focused.tab_index < ui::tab_tier::CHANNEL || matches!(key, "space" | "enter")
    }

    /// Esc on a button reached with Tab gives the cursor back to the
    /// project's message box.
    pub(super) fn escape_stop(&mut self, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let on_stop = window.focused(cx).is_some_and(|f| f.tab_index >= ui::tab_tier::CHANNEL);
        // FEN-1102: a dialog still fading out (160 ms after ⌘W) doesn't hold Esc.
        if !on_stop || !matches!(self.route, Some(Route::Project(_))) || self.overlay_live() {
            return false;
        }
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
        true
    }

    /// ⌘1…⌘9: the sidebar's `index`-th project (from 0).
    pub(super) fn pick_project(&mut self, index: usize, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(id) = self.visible_projects().get(index).map(|p| p.id.clone()) {
            self.open_project_from_keys(id, window, cx);
        }
    }

    /// ⌥↑ (`delta` -1) / ⌥↓ (1): the project above or below the shown
    /// one in the sidebar, around at the ends.
    pub(super) fn step_project(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        let ids: Vec<String> = self.visible_projects().iter().map(|p| p.id.clone()).collect();
        if ids.is_empty() {
            return;
        }
        let count = ids.len() as isize;
        let index = match self.project_id().and_then(|id| ids.iter().position(|p| *p == id)) {
            Some(at) => (at as isize + delta).rem_euclid(count),
            None if delta > 0 => 0,
            None => count - 1,
        };
        self.open_project_from_keys(ids[index as usize].clone(), window, cx);
    }

    /// A project picked from the keyboard opens on its channel with the
    /// cursor in its message box, as from search (FEN-675). FEN-1094: its
    /// sidebar row scrolls into view, so ⌥↑ / ⌥↓ around the ends or ⌘1 with
    /// the list scrolled down don't leave the selection below the fold.
    pub(super) fn open_project_from_keys(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        self.search.update(cx, |s, cx| s.set_value("", window, cx));
        self.search_shown.set(false);
        *self.rail_drag.reveal.borrow_mut() = Some(id.clone());
        if self.route == Some(Route::Project(id.clone())) {
            self.close_session_modal(window, cx);
            self.show_channel(window, cx);
        } else {
            self.go(Route::Project(id), window, cx);
        }
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    /// The search result Enter opens: the one ↑ / ↓ picked, else the first.
    pub(super) fn search_picked(&self, query: &str) -> Option<String> {
        let hits = self.search_hits(query);
        hits.get(self.search_pick.min(hits.len().saturating_sub(1))).map(|p| p.id.clone())
    }

    /// ↑ / ↓ in a search with results: picks the one above or below. False
    /// with no query, so the field keeps the keys.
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
    pub(super) fn scroll_settings_key(&mut self, key: &Keystroke, window: &Window, cx: &mut Context<Self>) -> bool {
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

    /// ⌘W outside a session's tabs: closes what is open over the project
    /// (a menu, the image viewer, a dialog, the thread detail). False when
    /// nothing is, so the key is left alone.
    pub(super) fn close_top(&mut self, window: &mut Window, cx: &mut Context<Self>) -> bool {
        if self.context_menu.take().is_some() {
            cx.notify();
        } else if self.image_viewer.is_some() {
            self.close_image_viewer(cx);
        } else if self.developer.open {
            self.close_developer(window, cx);
        } else if self.new_project.is_some() {
            self.close_new_project(window, cx);
        } else if self.session_modal.is_some() {
            self.close_session_modal(window, cx);
        } else {
            return false;
        }
        true
    }
}
