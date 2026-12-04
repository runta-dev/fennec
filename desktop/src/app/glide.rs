//! Request cards glide to their new place when a request's status moves them
//! (working → needs you / in review, ...), instead of jumping there,
//! and newly listed cards fade in.
//!
//! FEN-430: 240 ms on Grok Bot's strong ease-out `(.23,1,.32,1)`, as the
//! segment pill (FEN-418) and the channel's rise (FEN-344). A card whose
//! group changed is *lifted* while it slides (drawn after the rest, over
//! them, see [`Glided`]), so it never shows through the cards it passes; the
//! cards around it glide too, which closes its old slot and opens the new
//! one. A card or group label that leaves the list fades out where it was
//! ([`Glide::leaving`]) while the slot closes, and a group's count rolls to
//! its new number ([`Glide::count`]). Reduce motion: everything at once.
//! Frames are asked for only while something moves (FEN-392).
//!
//! Cards differ in height (titles wrap, a reply line comes and goes), so their places can't be predicted the way the sidebar's
//! fixed rows are. Each card instead goes through a [`Glided`] element that,
//! once layout is done, reports where the card actually sits; a card whose
//! place changed is drawn at its old place in that same frame and eases into
//! the new one. A [`origin`] marker at the top of the list goes first, so
//! places are measured from the list's top and scrolling never animates.

use gpui::{
    AnyElement, App, Bounds, Element, ElementId, GlobalElementId, InspectorElementId, IntoElement,
    LayoutId, Pixels, Styled as _, Window, point, px,
};
use super::motion::Bezier;
use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;
use std::time::{Duration, Instant};

/// How long a move takes.
pub const SECONDS: f32 = 0.24;
/// How long a new card takes to fade in (its slot opens meanwhile).
pub const FADE_SECONDS: f32 = 0.24;
/// How long a card or label that left takes to fade out (its slot closes
/// meanwhile).
pub const LEAVE_SECONDS: f32 = 0.24;
/// How long a group's count takes to roll to its new number.
pub const ROLL_SECONDS: f32 = 0.24;
/// Grok Bot's strong ease-out, as FEN-344 / FEN-418.
pub const CURVE: Bezier = Bezier(0.23, 1.0, 0.32, 1.0);
/// How far a leaving card rises while it fades (Grok's row exit: −4 px).
pub const LEAVE_RISE: f32 = 4.0;
/// How far the old and new count travel while they cross-fade.
pub const ROLL_TRAVEL: f32 = 6.0;

pub type Shared = Rc<RefCell<Glide>>;

thread_local! {
    /// Preview only (shot hook `list-clock:…`): the list's clock held still
    /// at an instant plus some seconds, to shoot frames of its motion.
    static CLOCK: Cell<Option<(Instant, f32)>> = const { Cell::new(None) };
}

/// The instant the list is drawn at: now, unless a shot holds the clock.
pub fn now() -> Instant {
    CLOCK
        .with(Cell::get)
        .map_or_else(Instant::now, |(at, seconds)| at + Duration::from_secs_f32(seconds))
}

/// Preview only: `freeze` holds the clock now, `<seconds>` moves the held
/// clock that far past the instant it was frozen at, `off` lets it run.
pub fn hold_clock(arg: &str) {
    CLOCK.with(|c| {
        let at = c.get().map_or_else(Instant::now, |(at, _)| at);
        c.set(match arg {
            "off" => None,
            "freeze" => Some((Instant::now(), 0.0)),
            seconds => seconds.parse().ok().map(|s: f32| (at, s.max(0.0))),
        });
    });
}

#[derive(Default)]
pub struct Glide {
    /// What the list shows (project, tab, filters). When it or the list's
    /// width changes, everything is placed at once.
    scope: String,
    width: f32,
    /// The window y of the list's top in this frame.
    origin: f32,
    /// The instant this frame is drawn at.
    now: Option<Instant>,
    /// Whether this frame already asked for the next one.
    requested: bool,
    /// Each item's place in the last drawn frame, from the list's top.
    placed: HashMap<String, f32>,
    /// Each item's place in this frame.
    current: HashMap<String, f32>,
    /// Running moves: the offset the item started from, and when.
    moves: HashMap<String, (f32, Instant)>,
    /// Running fade-ins: when the item first appeared.
    appeared: HashMap<String, Instant>,
    /// FEN-430: Reduce motion (or a test): no moves, fades or rolls.
    instant: bool,
    /// Whether a moving card may be lifted over the others in this frame:
    /// a lifted card is drawn after the whole window, so not while a dialog
    /// or menu covers the list.
    may_lift: bool,
    /// Each item's group in the last drawn frame, and in this one.
    groups: HashMap<String, String>,
    current_groups: HashMap<String, String>,
    /// Moving items whose group changed: drawn over the others while they move.
    lifted: HashSet<String>,
    /// Items gone from the list, fading out where they were last drawn:
    /// their place from the list's top, and since when.
    leaving: HashMap<String, (f32, Instant)>,
    /// Each label's count as last rendered, and running rolls (the number
    /// rolled from, since when).
    counts: HashMap<String, usize>,
    rolls: HashMap<String, (usize, Instant)>,
}

/// An item that left the list, drawn fading out where it was.
#[derive(Clone, Debug, PartialEq)]
pub struct Leaving {
    pub key: String,
    /// Its place from the list's top (where it was drawn when it left).
    pub y: f32,
    /// How far the fade is, 0..1 (already eased).
    pub progress: f32,
}

/// A group count's roll: the number it rolls from and how far it is.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Roll {
    pub from: usize,
    /// 0..1, already eased.
    pub progress: f32,
}

impl Glide {
    /// Forgets every place, so the list is placed at once the next time it is
    /// drawn (it was not shown, and anything may have changed meanwhile).
    pub fn reset(&mut self) {
        *self = Self::default();
    }

    /// While rendering: how opaque `key` is drawn. An item that was not in the
    /// last drawn frame of the same list fades in.
    pub fn appear(&mut self, scope: &str, key: &str, now: Instant) -> f32 {
        let known = self.instant
            || scope != self.scope
            || self.current.is_empty()
            || self.current.contains_key(key);
        if !known {
            self.appeared.entry(key.to_owned()).or_insert(now);
        }
        let Some(&start) = self.appeared.get(key) else {
            return 1.0;
        };
        let t = now.duration_since(start).as_secs_f32() / FADE_SECONDS;
        if t >= 1.0 {
            self.appeared.remove(key);
            return 1.0;
        }
        ease(t)
    }

    /// While rendering, before anything else of the list: whether this frame
    /// switches at once (Reduce motion) and whether a moving card may be
    /// drawn over the others. Turning `instant` on stops what is running.
    pub fn frame(&mut self, instant: bool, may_lift: bool) {
        self.instant = instant;
        self.may_lift = may_lift;
        if instant {
            self.moves.clear();
            self.lifted.clear();
            self.appeared.clear();
            self.leaving.clear();
            self.rolls.clear();
        }
    }

    /// Whether a fade-in, fade-out or roll is still running (moves ask for
    /// their own frames while they are drawn).
    pub fn fading(&self) -> bool {
        self.fading_at(Instant::now())
    }

    /// FEN-600: judged by time, not by what is left in the maps. An item that
    /// started fading in and was not drawn again (it left the list or was
    /// culled) kept its entry, and the list asked for frames at the display
    /// rate forever (36% of a core on the main thread).
    fn fading_at(&self, now: Instant) -> bool {
        let running = |start: &Instant, seconds: f32| now.duration_since(*start).as_secs_f32() < seconds;
        self.appeared.values().any(|start| running(start, FADE_SECONDS))
            || self.leaving.values().any(|(_, start)| running(start, LEAVE_SECONDS))
            || self.rolls.values().any(|(_, start)| running(start, ROLL_SECONDS))
    }

    /// FEN-600: drops fades and rolls that ended without their item being
    /// drawn again, so the maps don't grow.
    fn forget_finished(&mut self, now: Instant) {
        let running = |start: &Instant, seconds: f32| now.duration_since(*start).as_secs_f32() < seconds;
        self.appeared.retain(|_, start| running(start, FADE_SECONDS));
        self.leaving.retain(|_, (_, start)| running(start, LEAVE_SECONDS));
        self.rolls.retain(|_, (_, start)| running(start, ROLL_SECONDS));
    }

    /// While rendering, once the list's items are known (`live` holds their
    /// keys): what left the list since the last drawn frame, each fading out
    /// where it was drawn. A key back in the list stops fading at once.
    pub fn leaving(&mut self, scope: &str, live: &HashSet<String>, now: Instant) -> Vec<Leaving> {
        if scope != self.scope {
            // Another list: nothing of the old one fades over it.
            self.leaving.clear();
            return Vec::new();
        }
        self.leaving.retain(|key, _| !live.contains(key));
        if !self.instant {
            let gone: Vec<(String, f32)> = self
                .current
                .iter()
                .filter(|(key, _)| !live.contains(*key) && !self.leaving.contains_key(*key))
                .map(|(key, &y)| (key.clone(), y + self.offset(key, now)))
                .collect();
            for (key, y) in gone {
                self.leaving.insert(key, (y, now));
            }
        }
        for key in self.current.keys().filter(|key| !live.contains(*key)) {
            self.counts.remove(key);
            self.rolls.remove(key);
        }
        let mut out: Vec<Leaving> = Vec::new();
        self.leaving.retain(|key, &mut (y, start)| {
            let t = now.duration_since(start).as_secs_f32() / LEAVE_SECONDS;
            if t >= 1.0 {
                return false;
            }
            out.push(Leaving { key: key.clone(), y, progress: ease(t) });
            true
        });
        out.sort_by(|a, b| a.y.total_cmp(&b.y));
        out
    }

    /// While rendering a group label: its count `n`, and the roll from the
    /// number it showed before when that changed.
    pub fn count(&mut self, scope: &str, key: &str, n: usize, now: Instant) -> Option<Roll> {
        if scope != self.scope {
            // Another list (or its first frame): shown as it is.
            return None;
        }
        let before = self.counts.insert(key.to_owned(), n);
        if !self.instant
            && let Some(before) = before
            && before != n
        {
            self.rolls.insert(key.to_owned(), (before, now));
        }
        let &(from, start) = self.rolls.get(key)?;
        let t = now.duration_since(start).as_secs_f32() / ROLL_SECONDS;
        if t >= 1.0 || from == n {
            self.rolls.remove(key);
            return None;
        }
        Some(Roll { from, progress: ease(t) })
    }

    /// Whether `key` is drawn over the rest in this frame.
    fn is_lifted(&self, key: &str) -> bool {
        self.may_lift && self.lifted.contains(key)
    }

    /// Starts a drawn frame of the list showing `scope`, whose top is at `origin`.
    fn begin(&mut self, scope: &str, width: f32, origin: f32, now: Instant) {
        if scope != self.scope || width != self.width {
            self.scope = scope.to_owned();
            self.width = width;
            self.placed.clear();
            self.current.clear();
            self.moves.clear();
            self.appeared.clear();
            self.groups.clear();
            self.current_groups.clear();
            self.lifted.clear();
            self.leaving.clear();
            self.counts.clear();
            self.rolls.clear();
        } else {
            self.placed = std::mem::take(&mut self.current);
            self.groups = std::mem::take(&mut self.current_groups);
            self.forget_finished(now);
        }
        self.origin = origin;
        self.now = Some(now);
        self.requested = false;
    }

    /// Records that `key` (in `group`, if it is a card) is laid out at
    /// window y `y` in this frame, starting a move if its place changed, and
    /// returns how far from there it is drawn. A card that moved because its
    /// group changed is lifted until it lands.
    fn place(&mut self, key: &str, group: Option<&str>, y: f32) -> f32 {
        let now = self.now.unwrap_or_else(Instant::now);
        let y = y - self.origin;
        if let Some(&before) = self.placed.get(key)
            && (before - y).abs() > 0.5
            && !self.instant
        {
            // Continue from where it is drawn, even if a move was under way.
            let from = before + self.offset(key, now) - y;
            self.moves.insert(key.to_owned(), (from, now));
            if let (Some(group), Some(was)) = (group, self.groups.get(key))
                && group != was
            {
                self.lifted.insert(key.to_owned());
            }
        }
        self.current.insert(key.to_owned(), y);
        if let Some(group) = group {
            self.current_groups.insert(key.to_owned(), group.to_owned());
        }
        let offset = self.offset(key, now);
        if offset == 0.0 {
            self.moves.remove(key);
            self.lifted.remove(key);
        }
        offset
    }

    /// How far `key` is drawn from its layout place at `now`.
    fn offset(&self, key: &str, now: Instant) -> f32 {
        let Some(&(from, start)) = self.moves.get(key) else {
            return 0.0;
        };
        let elapsed = now.duration_since(start);
        if elapsed >= Duration::from_secs_f32(SECONDS) {
            return 0.0;
        }
        from * (1.0 - ease(elapsed.as_secs_f32() / SECONDS))
    }
}

/// Grok's strong ease-out: most of the way at once, a long soft landing.
pub(super) fn ease(t: f32) -> f32 {
    CURVE.at(t.clamp(0.0, 1.0))
}

/// The marker at the top of the list: place it before the glided items.
pub fn origin(glide: &Shared, scope: String) -> Origin {
    Origin {
        glide: glide.clone(),
        scope,
        child: gpui::div().w_full().h(px(0.0)).into_any_element(),
    }
}

/// `child`, drawn gliding to its place under `key`.
pub fn glided(glide: &Shared, key: String, child: impl IntoElement) -> Glided {
    Glided {
        glide: glide.clone(),
        key,
        group: None,
        child: Some(child.into_any_element()),
    }
}

impl Glided {
    /// The card's group (its status): a move that changes it lifts the card
    /// over the others until it lands.
    pub fn group(mut self, group: impl Into<String>) -> Self {
        self.group = Some(group.into());
        self
    }
}

pub struct Origin {
    glide: Shared,
    scope: String,
    child: AnyElement,
}

pub struct Glided {
    glide: Shared,
    key: String,
    group: Option<String>,
    /// Taken when the card is lifted (handed to a deferred draw).
    child: Option<AnyElement>,
}

impl Element for Origin {
    type RequestLayoutState = ();
    type PrepaintState = ();

    fn id(&self) -> Option<ElementId> {
        None
    }

    fn source_location(&self) -> Option<&'static core::panic::Location<'static>> {
        None
    }

    fn request_layout(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        window: &mut Window,
        cx: &mut App,
    ) -> (LayoutId, ()) {
        (self.child.request_layout(window, cx), ())
    }

    fn prepaint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        bounds: Bounds<Pixels>,
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) {
        // A new width rewraps titles and moves every card: place them at once.
        self.glide.borrow_mut().begin(
            &self.scope,
            f32::from(bounds.size.width).round(),
            f32::from(bounds.origin.y),
            now(),
        );
        self.child.prepaint(window, cx);
    }

    fn paint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        _bounds: Bounds<Pixels>,
        _: &mut (),
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) {
        self.child.paint(window, cx);
    }
}

impl Element for Glided {
    type RequestLayoutState = ();
    type PrepaintState = ();

    fn id(&self) -> Option<ElementId> {
        None
    }

    fn source_location(&self) -> Option<&'static core::panic::Location<'static>> {
        None
    }

    fn request_layout(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        window: &mut Window,
        cx: &mut App,
    ) -> (LayoutId, ()) {
        let child = self.child.as_mut().expect("laid out once");
        (child.request_layout(window, cx), ())
    }

    fn prepaint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        bounds: Bounds<Pixels>,
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) {
        let (dy, lifted) = {
            let mut glide = self.glide.borrow_mut();
            let dy = glide.place(&self.key, self.group.as_deref(), f32::from(bounds.origin.y));
            if dy != 0.0 && !glide.requested {
                glide.requested = true;
                window.request_animation_frame();
            }
            (dy, dy != 0.0 && glide.is_lifted(&self.key))
        };
        if lifted {
            // FEN-430: a card changing group passes over the others: drawn
            // after them (still clipped to the list), with its own fill.
            let child = self.child.take().expect("prepainted once");
            let offset = window.element_offset() + point(px(0.0), px(dy));
            let mask = window.content_mask();
            window.defer_draw(child, offset, 1, Some(mask));
            return;
        }
        let child = self.child.as_mut().expect("prepainted once");
        window.with_element_offset(point(px(0.0), px(dy)), |window| {
            child.prepaint(window, cx);
        });
    }

    fn paint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        _bounds: Bounds<Pixels>,
        _: &mut (),
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) {
        if let Some(child) = self.child.as_mut() {
            child.paint(window, cx);
        }
    }
}

impl IntoElement for Origin {
    type Element = Self;

    fn into_element(self) -> Self {
        self
    }
}

impl IntoElement for Glided {
    type Element = Self;

    fn into_element(self) -> Self {
        self
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(start: Instant, seconds: f32) -> Instant {
        start + Duration::from_secs_f32(seconds)
    }

    fn frame(g: &mut Glide, now: Instant, origin: f32, items: &[(&str, f32)]) -> Vec<f32> {
        g.begin("p", 300.0, origin, now);
        items.iter().map(|(k, y)| g.place(k, None, origin + y)).collect()
    }

    /// A frame of cards in groups: `(key, group, y)`.
    fn grouped(g: &mut Glide, now: Instant, items: &[(&str, &str, f32)]) -> Vec<f32> {
        g.begin("p", 300.0, 0.0, now);
        items.iter().map(|(k, group, y)| g.place(k, Some(group), *y)).collect()
    }

    fn live(keys: &[&str]) -> HashSet<String> {
        keys.iter().map(|k| (*k).to_owned()).collect()
    }

    #[test]
    fn first_frame_does_not_move() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        assert_eq!(frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 80.0)]), [0.0, 0.0]);
    }

    #[test]
    fn a_card_whose_status_moved_it_starts_where_it_was_and_eases_in() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 80.0)]);
        // b goes above a (needs you sorts first): laid out at 0, drawn at 80.
        assert_eq!(frame(&mut g, t0, 0.0, &[("b", 0.0), ("a", 60.0)]), [80.0, -60.0]);
        let half = frame(&mut g, at(t0, SECONDS / 2.0), 0.0, &[("b", 0.0), ("a", 60.0)]);
        assert!(half[0] > 0.0 && half[0] < 80.0 * 0.2, "{half:?}");
        assert_eq!(
            frame(&mut g, at(t0, SECONDS), 0.0, &[("b", 0.0), ("a", 60.0)]),
            [0.0, 0.0]
        );
    }

    #[test]
    fn a_move_redirected_midway_continues_from_where_it_is_drawn() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        frame(&mut g, t0, 0.0, &[("a", 100.0)]);
        let mid = at(t0, SECONDS / 2.0);
        let drawn = 100.0 + frame(&mut g, mid, 0.0, &[("a", 100.0)])[0];
        let redirected = 40.0 + frame(&mut g, mid, 0.0, &[("a", 40.0)])[0];
        assert!((redirected - drawn).abs() < 1e-3);
    }

    #[test]
    fn scrolling_does_not_move_cards() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 80.0)]);
        assert_eq!(frame(&mut g, t0, -120.0, &[("a", 0.0), ("b", 80.0)]), [0.0, 0.0]);
    }

    #[test]
    fn another_list_is_placed_at_once() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 80.0)]);
        // Rendering comes before the list's frame begins.
        assert_eq!(g.appear("q", "c", t0), 1.0);
        g.begin("q", 300.0, 0.0, t0);
        assert_eq!(g.place("b", None, 0.0), 0.0);
        assert_eq!(g.place("c", None, 80.0), 0.0);
    }

    #[test]
    fn a_new_width_places_cards_at_once() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 80.0)]);
        g.begin("p", 200.0, 0.0, t0);
        assert_eq!(g.place("b", None, 100.0), 0.0);
    }

    #[test]
    fn a_new_card_fades_in_but_known_ones_do_not() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        // Nothing drawn yet: the first list shows at once.
        assert_eq!(g.appear("p", "a", t0), 1.0);
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        assert_eq!(g.appear("p", "a", t0), 1.0);
        assert_eq!(g.appear("p", "b", t0), 0.0);
        assert!(g.fading());
        let half = g.appear("p", "b", at(t0, FADE_SECONDS / 2.0));
        assert!(half > 0.5 && half < 1.0, "{half}");
        assert_eq!(g.appear("p", "b", at(t0, FADE_SECONDS)), 1.0);
        assert!(!g.fading());
    }

    #[test]
    fn moves_use_groks_curve_for_240_ms() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        assert_eq!(frame(&mut g, t0, 0.0, &[("a", 100.0)]), [-100.0]);
        // (.23,1,.32,1) is ~78% of the way by a quarter of the time.
        let quarter = frame(&mut g, at(t0, SECONDS / 4.0), 0.0, &[("a", 100.0)])[0];
        assert!(quarter > -25.0 && quarter < -20.0, "{quarter}");
        assert_eq!(frame(&mut g, at(t0, 0.24), 0.0, &[("a", 100.0)]), [0.0]);
    }

    #[test]
    fn a_card_changing_group_is_lifted_until_it_lands() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        g.frame(false, true);
        grouped(&mut g, t0, &[("a", "working", 0.0), ("b", "working", 60.0)]);
        // b goes to review (sorted first); a only shifts down.
        grouped(&mut g, t0, &[("b", "review", 0.0), ("a", "working", 60.0)]);
        assert!(g.is_lifted("b"));
        assert!(!g.is_lifted("a"));
        grouped(&mut g, at(t0, SECONDS), &[("b", "review", 0.0), ("a", "working", 60.0)]);
        assert!(!g.is_lifted("b"));
    }

    #[test]
    fn nothing_is_lifted_while_something_covers_the_list() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        g.frame(false, false);
        grouped(&mut g, t0, &[("a", "working", 0.0), ("b", "working", 60.0)]);
        let moved = grouped(&mut g, t0, &[("b", "review", 0.0), ("a", "working", 60.0)]);
        assert_eq!(moved, [60.0, -60.0], "it still glides");
        assert!(!g.is_lifted("b"));
    }

    #[test]
    fn a_card_that_left_fades_out_where_it_was_drawn() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 60.0), ("c", 120.0)]);
        // b is done: it leaves the list.
        let gone = g.leaving("p", &live(&["a", "c"]), t0);
        assert_eq!(gone, [Leaving { key: "b".into(), y: 60.0, progress: 0.0 }]);
        assert!(g.fading());
        // c glides up into b's slot meanwhile.
        assert_eq!(frame(&mut g, t0, 0.0, &[("a", 0.0), ("c", 60.0)]), [0.0, 60.0]);
        let half = g.leaving("p", &live(&["a", "c"]), at(t0, LEAVE_SECONDS / 2.0));
        assert_eq!(half.len(), 1);
        assert!(half[0].progress > 0.5 && half[0].progress < 1.0, "{half:?}");
        frame(&mut g, at(t0, LEAVE_SECONDS / 2.0), 0.0, &[("a", 0.0), ("c", 60.0)]);
        assert!(g.leaving("p", &live(&["a", "c"]), at(t0, LEAVE_SECONDS)).is_empty());
        assert!(!g.fading(), "no frames once it is gone");
    }

    /// FEN-600: a card that started fading in and is never drawn again (it
    /// left, or scrolled out of the culled list) must not keep the list
    /// asking for frames.
    #[test]
    fn a_fade_in_that_is_never_drawn_again_stops_asking_for_frames() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        assert!(g.appear("p", "b", t0) < 1.0);
        assert!(g.fading_at(t0));
        // b is not drawn again; its fade has ended all the same.
        assert!(!g.fading_at(at(t0, FADE_SECONDS + 0.01)));
        g.rolls.insert("label".into(), (3, t0));
        assert!(!g.fading_at(at(t0, ROLL_SECONDS + 0.01)));
        frame(&mut g, at(t0, FADE_SECONDS + 0.01), 0.0, &[("a", 0.0)]);
        assert!(g.appeared.is_empty() && g.rolls.is_empty(), "finished entries are dropped");
    }

    #[test]
    fn a_card_back_in_the_list_stops_fading_out() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0), ("b", 60.0)]);
        assert_eq!(g.leaving("p", &live(&["a"]), t0).len(), 1);
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        assert!(g.leaving("p", &live(&["a", "b"]), t0).is_empty());
    }

    #[test]
    fn another_list_leaves_nothing_behind() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[("a", 0.0)]);
        assert!(g.leaving("q", &live(&["x"]), t0).is_empty());
    }

    #[test]
    fn a_count_rolls_when_it_changes_and_rests_after() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[]);
        assert_eq!(g.count("p", "group-working", 9, t0), None);
        assert_eq!(g.count("p", "group-working", 9, t0), None, "same number: still");
        assert_eq!(
            g.count("p", "group-working", 8, t0),
            Some(Roll { from: 9, progress: 0.0 })
        );
        assert!(g.fading());
        let half = g.count("p", "group-working", 8, at(t0, ROLL_SECONDS / 2.0)).unwrap();
        assert_eq!(half.from, 9);
        assert!(half.progress > 0.5 && half.progress < 1.0);
        assert_eq!(g.count("p", "group-working", 8, at(t0, ROLL_SECONDS)), None);
        assert!(!g.fading());
    }

    #[test]
    fn a_label_that_came_back_does_not_roll_from_its_old_count() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        frame(&mut g, t0, 0.0, &[]);
        g.count("p", "group-you", 2, t0);
        frame(&mut g, t0, 0.0, &[("group-you", 0.0)]);
        g.leaving("p", &live(&[]), t0);
        frame(&mut g, at(t0, 1.0), 0.0, &[]);
        assert_eq!(g.count("p", "group-you", 1, at(t0, 1.0)), None);
    }

    #[test]
    fn reduce_motion_switches_everything_at_once() {
        let mut g = Glide::default();
        let t0 = Instant::now();
        g.frame(true, true);
        grouped(&mut g, t0, &[("a", "working", 0.0), ("b", "working", 60.0)]);
        g.count("p", "group-working", 2, t0);
        assert_eq!(g.appear("p", "c", t0), 1.0);
        assert_eq!(grouped(&mut g, t0, &[("b", "review", 0.0), ("a", "working", 60.0)]), [0.0, 0.0]);
        assert!(!g.is_lifted("b"));
        assert!(g.leaving("p", &live(&["a"]), t0).is_empty());
        assert_eq!(g.count("p", "group-working", 1, t0), None);
        assert!(!g.fading());
    }
}
