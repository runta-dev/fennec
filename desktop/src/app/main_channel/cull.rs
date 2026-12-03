//! FEN-452: the channel builds in full only the messages in and near the
//! view; the rest are spacers of the height they had when last built.
//!
//! The list is a cached pane (FEN-368), but a wheel scroll notifies it, and
//! its render built every loaded message: Markdown views, images, the hover
//! tray and menu, quotes, watcher tags, Mark done buttons, the bubble edges.
//! Then taffy laid all of it out and it was painted. With a long channel that
//! was 9-13 ms a frame on the MacBook, over a 120 Hz frame's 8.3 ms, on
//! every scroll frame and every frame of a hover fade (gpui's 150 ms hover
//! fade asks for frames, and those notify the pane too).
//!
//! A spacer is an empty box of the item's measured height, so the list's
//! content height, child indexes (`seek`, the older-page anchor) and
//! scrollbar are exactly as with every message built. Heights come from the
//! last layout (`ScrollHandle::bounds_for_item`) and stay valid while
//! nothing that shapes a message changes. All of that arrives as a notify
//! of the window, which every pane observes (`window_notified`); after one,
//! a frame builds everything and measures it again. A glide or a jump
//! builds what lies on its way (`Toward`). A wheel scroll, a scrollbar
//! drag, hover, a caret blink or a refresh build only what is in view, one
//! view's height above and below it included.
//!
//! FEN-606: an earlier page coming in (FEN-358) shapes no message already
//! shown but the one it now sits above, so it notifies only the channel's
//! pane. Its frame builds the new page and that one message in full, keeps
//! the rest as spacers, and the anchor holds the view where it was. Before,
//! that frame built and laid out every loaded message (56-70 ms with 424
//! messages), and it got slower with each page.
use super::*;
use std::collections::HashMap;

/// The least distance past the view, above and below, still built in full.
const MARGIN: f32 = 400.0;

thread_local! {
    /// Notifies of the window so far (each may change a message's shape).
    static WINDOW_GEN: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
    /// FEN-667: the window's next notify changes no message's shape.
    static KEEP_SHAPES: std::cell::Cell<bool> = const { std::cell::Cell::new(false) };
}

/// The window was notified: the next frame builds every message, unless
/// the notify was marked `keep_shapes`.
pub(in crate::app) fn window_notified() {
    if KEEP_SHAPES.with(|k| k.replace(false)) {
        return;
    }
    WINDOW_GEN.with(|g| g.set(g.get().wrapping_add(1)));
}

/// FEN-667: the window's coming notify changes no message already shown,
/// so the next frame needn't build and measure them all again. A send at
/// the bottom of the list: its bubble goes after the last message (built
/// in full, a new item) and the list stays where it is. Before, that
/// frame laid out every loaded message, and with long owner replies (a
/// view per review item) a send took 40-50 ms instead of ~20.
pub(in crate::app) fn keep_shapes() {
    KEEP_SHAPES.with(|k| k.set(true));
}

fn window_gen() -> u64 {
    WINDOW_GEN.with(|g| g.get())
}

/// FEN-693: how many notifies of the window the channel has seen, for tests
/// that check something redraws without building every message again.
#[cfg(test)]
pub(in crate::app) fn window_generation() -> u64 {
    window_gen()
}

/// The list's item key of the time divider shown before row `key`.
pub(super) fn divider_key(key: &str) -> String {
    format!("t:{key}")
}

#[derive(Default)]
pub(super) struct Cull {
    /// The items (time dividers and rows) of the last build, in order: the
    /// list's child `i + 1` is `keys[i]` (child 0 is the earlier-page row).
    keys: Vec<String>,
    /// Whether each was built in full (else it was a spacer).
    full: Vec<bool>,
    /// Whether the last build ended with the typing bubble.
    typing: bool,
    /// Each item's height as last laid out in full.
    heights: HashMap<String, f32>,
    /// The list's width those heights were laid out at.
    width: f32,
    /// FEN-676: last measured viewport height and first-item start offset,
    /// kept so returning from Settings or switching back to a kept project
    /// can cull off-screen messages on the first frame.
    view_h: f32,
    start: f32,
    /// FEN-676: fingerprint of everything that can shape messages (viewport,
    /// language, requests, messages); reused on `restore` only when unchanged.
    shape_stamp: u64,
    /// FEN-676: set on channel reopen or project switch back to a kept
    /// channel to reuse previously measured heights on the first frame.
    restore: Option<Restore>,
    /// The window's notify count the heights were measured after.
    notifies: u64,
    /// The last build didn't come out as planned: build all next frame.
    stale: bool,
}

/// FEN-676: where the list is positioned when returning to a channel whose
/// item heights are already measured.
#[derive(Clone, Copy)]
pub(super) enum Restore {
    /// At the bottom (reopening the same channel, or a kept channel left at
    /// the bottom).
    Bottom,
    /// At a previously saved scroll offset `y` (negative pixels).
    Offset(f32),
}

/// What may change in this frame's items besides what's in view.
#[derive(Clone, Copy, PartialEq)]
pub(super) enum Change {
    /// Nothing: the items are the last build's.
    None,
    /// FEN-606: an earlier page goes in front of them.
    Front,
}

/// Where the list is headed this frame besides where it is: a glide's
/// end, whose frames move the offset after the plan is made.
pub(super) enum Toward {
    /// Nowhere: only the person moves it (wheel, scrollbar).
    Here,
    /// The bottom (FEN-382's glide to a new message).
    Bottom,
    /// A message (FEN-432's glide to a message jumped to), by row key.
    Item(String),
}

/// Which items this frame draws as spacers, and their heights.
#[derive(Default)]
pub(super) struct Plan {
    spacers: HashMap<String, f32>,
    change: Option<Change>,
}

impl Plan {
    /// The spacer height for item `key`, or None to build it in full.
    pub(super) fn spacer(&self, key: &str) -> Option<f32> {
        self.spacers.get(key).copied()
    }

    pub(super) fn is_empty(&self) -> bool {
        self.spacers.is_empty()
    }
}

impl Cull {
    /// FEN-676: records heights and list geometry from the last layout before
    /// leaving the channel (for Settings or another project), so returning can
    /// reuse them even when only one frame ran before leaving.
    pub(super) fn capture(&mut self, scroll: &ScrollHandle) {
        let view = scroll.bounds();
        let width = f32::from(view.size.width);
        let view_h = f32::from(view.size.height);
        let laid_out = scroll.children_count() == 1 + self.keys.len() + usize::from(self.typing);
        if !laid_out || width <= 0.5 {
            return;
        }
        if (width - self.width).abs() > 0.5 {
            self.heights.clear();
            self.width = width;
            self.stale = true;
        }
        self.view_h = view_h;
        if let Some(first) = scroll.bounds_for_item(0) {
            self.start = f32::from(first.bottom() - view.top());
        }
        for (i, key) in self.keys.iter().enumerate() {
            if self.full[i] {
                if let Some(b) = scroll.bounds_for_item(i + 1) {
                    self.heights.insert(key.clone(), f32::from(b.size.height));
                }
            }
        }
        if self.heights.len() > self.keys.len() {
            let keep: std::collections::HashSet<&String> = self.keys.iter().collect();
            self.heights.retain(|k, _| keep.contains(k));
        }
    }

    /// FEN-676: asks the next `plan` to reuse previously measured heights at
    /// `at` if `shape_stamp` and list width still match.
    pub(super) fn restore(&mut self, at: Restore) {
        self.restore = Some(at);
    }

    /// Takes the heights of the items the last frame built in full from its
    /// layout, then plans this frame: with `allowed` and nothing changed
    /// since they were measured, items wholly outside the view and the way
    /// to `toward` (plus a view's height above and below) are spacers.
    /// With `Change::Front`, the items in front of the last build's are new
    /// (built in full), and so is the one they now sit above (it may lose
    /// its time divider or join a run of the same side).
    pub(super) fn plan(
        &mut self,
        scroll: &ScrollHandle,
        allowed: bool,
        toward: Toward,
        change: Change,
        shape_stamp: u64,
    ) -> Plan {
        let mut plan = self.plan_spacers(scroll, allowed, toward, shape_stamp);
        if change == Change::Front && !plan.spacers.is_empty() {
            for key in self.keys.iter().take(2) {
                plan.spacers.remove(key);
            }
        }
        plan.change = Some(change);
        plan
    }

    fn plan_spacers(&mut self, scroll: &ScrollHandle, allowed: bool, toward: Toward, shape_stamp: u64) -> Plan {
        let view = scroll.bounds();
        let width = f32::from(view.size.width);
        let prev_stamp = self.shape_stamp;
        self.shape_stamp = shape_stamp;
        let notifies = window_gen();
        // A `keep_shapes` covers only the notify it came with.
        KEEP_SHAPES.with(|k| k.set(false));

        if let Some(restore) = self.restore.take() {
            self.notifies = notifies;
            self.stale = false;
            if !allowed || self.keys.is_empty() || self.width <= 0.5 || self.view_h <= 0.5 || shape_stamp != prev_stamp {
                return Plan::default();
            }
            if width > 0.5 && (width - self.width).abs() > 0.5 {
                self.heights.clear();
                self.width = width;
                return Plan::default();
            }
            let view_h = if f32::from(view.size.height) > 0.5 { f32::from(view.size.height) } else { self.view_h };
            let mut tops = Vec::with_capacity(self.keys.len());
            let mut y = self.start;
            for key in &self.keys {
                let Some(&h) = self.heights.get(key) else { return Plan::default() };
                tops.push((y, h));
                y += h;
            }
            let total_h = y + super::LIST_FADE + 8.0;
            let max_top = (total_h - view_h).max(0.0);
            let top = match restore {
                Restore::Bottom => max_top,
                Restore::Offset(oy) => (-oy).clamp(0.0, max_top),
            };
            let margin = view_h.max(MARGIN);
            return self.spacers(&tops, top - margin, top + view_h + margin);
        }

        let laid_out = scroll.children_count() == 1 + self.keys.len() + usize::from(self.typing);
        if (width - self.width).abs() > 0.5 {
            // Another width wraps the text anew: measure everything again.
            self.heights.clear();
            self.width = width;
            self.stale = true;
        } else if laid_out {
            self.view_h = f32::from(view.size.height);
            if let Some(first) = scroll.bounds_for_item(0) {
                self.start = f32::from(first.bottom() - view.top());
            }
            for (i, key) in self.keys.iter().enumerate() {
                if self.full[i] {
                    if let Some(b) = scroll.bounds_for_item(i + 1) {
                        self.heights.insert(key.clone(), f32::from(b.size.height));
                    }
                }
            }
            // Only this list's (another channel's may share message ids).
            if self.heights.len() > self.keys.len() {
                let keep: std::collections::HashSet<&String> = self.keys.iter().collect();
                self.heights.retain(|k, _| keep.contains(k));
            }
        }
        let fresh = laid_out && !self.stale && notifies == self.notifies;
        // From the next build on, heights are measured after this notify.
        self.notifies = notifies;
        self.stale = false;
        // A jump the list makes on its own (to the bottom on a new message,
        // the jump button, an earlier page put back) comes with a notify of
        // the window, so those frames build everything; a glide's steps are
        // covered by `toward`.
        if !allowed || !fresh {
            return Plan::default();
        }
        let Some(first) = scroll.bounds_for_item(0) else { return Plan::default() };
        let view_h = f32::from(view.size.height);
        // Where the view's top is in the list's content (0 at the top).
        let top = -f32::from(scroll.offset().y);
        let margin = view_h.max(MARGIN);
        // The items' tops in the content, from where the first one started
        // last layout (under the list's top padding and the earlier-page
        // row). gpui records children's bounds unscrolled.
        let start = f32::from(first.bottom() - view.top());
        let mut tops = Vec::with_capacity(self.keys.len());
        let mut y = start;
        for key in &self.keys {
            let Some(&h) = self.heights.get(key) else { return Plan::default() };
            tops.push((y, h));
            y += h;
        }
        // Where a glide ends: the view there joins the range built.
        let end = match toward {
            Toward::Here => top,
            Toward::Bottom => f32::from(scroll.max_offset().y),
            Toward::Item(key) => match self.keys.iter().position(|k| *k == key) {
                // Anywhere from the item at the view's bottom to its top.
                Some(i) => {
                    let (y, h) = tops[i];
                    return self.spacers(&tops, top.min(y + h - view_h) - margin, top.max(y) + view_h + margin);
                }
                None => return Plan::default(),
            },
        };
        self.spacers(&tops, top.min(end) - margin, top.max(end) + view_h + margin)
    }

    /// The items wholly outside `from..to` (content px), as spacers.
    fn spacers(&self, tops: &[(f32, f32)], from: f32, to: f32) -> Plan {
        let spacers = self
            .keys
            .iter()
            .zip(tops)
            .filter(|(_, (y, h))| y + h < from || *y > to)
            .map(|(k, (_, h))| (k.clone(), *h))
            .collect();
        Plan { spacers, change: None }
    }

    /// The items this frame built (`full[i]` false for a spacer). A build
    /// that didn't match the plan (its items differ from the last build's)
    /// builds everything next frame; returns whether that frame is needed.
    pub(super) fn built(&mut self, plan: &Plan, keys: Vec<String>, full: Vec<bool>, typing: bool) -> bool {
        let as_planned = match plan.change {
            Some(Change::Front) => follows_front(&self.keys, &keys),
            // FEN-667: new items after the last (a bubble on its way, its
            // time divider) are built in full; the rest are as planned.
            _ => keys.starts_with(&self.keys),
        };
        let off_plan = !plan.is_empty() && !as_planned;
        self.keys = keys;
        self.full = full;
        self.typing = typing;
        if off_plan {
            self.stale = true;
        }
        off_plan
    }
}

/// FEN-606: whether `new` is `old` with items in front: `old` ends it,
/// except that its first item, the first row's time divider, may be gone
/// (the row now follows a message close in time).
fn follows_front(old: &[String], new: &[String]) -> bool {
    if new.len() < old.len() {
        return false;
    }
    new.ends_with(old) || (old.len() > 1 && old[0] == divider_key(&old[1]) && new.ends_with(&old[1..]))
}

#[cfg(test)]
impl Cull {
    /// How many items the last build built in full, and how many it had.
    pub(super) fn built_counts(&self) -> (usize, usize) {
        (self.full.iter().filter(|f| **f).count(), self.full.len())
    }

    /// Items the last build drew as spacers that are in view now.
    pub(super) fn spacers_in_view(&self, scroll: &ScrollHandle) -> usize {
        let view = scroll.bounds();
        let top = -f32::from(scroll.offset().y);
        let bottom = top + f32::from(view.size.height);
        (0..self.keys.len())
            .filter(|&i| !self.full[i])
            .filter_map(|i| scroll.bounds_for_item(i + 1))
            .filter(|b| {
                let y = f32::from(b.top() - view.top());
                y + f32::from(b.size.height) > top && y < bottom
            })
            .count()
    }
}
