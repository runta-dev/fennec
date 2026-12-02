//! FEN-434: something on a card that changes in place (a session card's
//! status, Running → In review; a sense's "checked 2 min ago" line; a
//! list's skeleton giving way to its rows) changes with a short transition
//! instead of a cut. One element for all of them, `Swap`:
//!
//! - It remembers the value it last showed, in gpui element state, so it
//!   lives exactly as long as the element is drawn in consecutive frames
//!   (a cached pane that is only replayed keeps it). A value it sees for
//!   the first time (a card appearing, the list drawn again after visiting
//!   another project) shows at once: only a change seen happening animates.
//! - Values are compared, not elements: a relative time redrawn with the
//!   same visible words ("12 min ago" again) does nothing, and one whose
//!   words changed animates once.
//! - Only opacity and a paint offset (`relative().top()`) move; the layout
//!   is the new value's from the first frame, so nothing around it jumps.
//!   The old value is drawn over it, absolutely placed, until it is gone.
//! - Frames are asked for only while a transition runs (≤ 300 ms); at rest
//!   it is the plain element and costs nothing (FEN-392).
//!
//! Text (`TEXT`): the old words fade out (150 ms) while the new ones fade in
//! moving up 4 px into place (240 ms, 60 ms later), on Grok Bot's strong
//! ease-out `(.23,1,.32,1)` (Grok's own status swap: opacity + 4 px, 300 ms,
//! text 60 ms later). A skeleton giving way (`REVEAL`): a 150 ms crossfade,
//! no movement. Reduce motion: a 120 ms crossfade, nothing moves.
use super::motion::{REDUCED, STRONG};
use gpui::{
    div, px, AnyElement, App, Div, Element, ElementId, GlobalElementId, InspectorElementId,
    IntoElement, LayoutId, ParentElement as _, Pixels, SharedString, StyleRefinement,
    Styled, Window,
};
use std::rc::Rc;
use std::time::{Duration, Instant};

/// How a swap moves.
#[derive(Clone, Copy, Debug)]
pub(crate) struct SwapMotion {
    /// The old value fades out over this, from the start.
    pub out: Duration,
    /// The new value starts this long after the change...
    pub delay: Duration,
    /// ...and fades in (and rises) over this.
    pub fade_in: Duration,
    /// How far below its place the new value starts.
    pub rise: f32,
}

/// Text changing in place (statuses, relative times): ~300 ms in all.
pub(crate) const TEXT: SwapMotion = SwapMotion {
    out: Duration::from_millis(150),
    delay: Duration::from_millis(60),
    fade_in: Duration::from_millis(240),
    rise: 4.0,
};

/// A skeleton crossfading into what it stood for: 150 ms, no movement.
pub(crate) const REVEAL: SwapMotion = SwapMotion {
    out: Duration::from_millis(150),
    delay: Duration::ZERO,
    fade_in: Duration::from_millis(150),
    rise: 0.0,
};

impl SwapMotion {
    /// This motion as Reduce motion has it: a short crossfade in place.
    fn effective(self, reduce: bool) -> Self {
        if !reduce {
            return self;
        }
        let d = REDUCED.min(self.total());
        SwapMotion { out: d, delay: Duration::ZERO, fade_in: d, rise: 0.0 }
    }

    pub(crate) fn total(self) -> Duration {
        self.out.max(self.delay + self.fade_in)
    }

    /// At `elapsed`: (old value's opacity, new value's opacity, new value's
    /// offset below its place).
    pub(crate) fn at(self, elapsed: Duration) -> (f32, f32, f32) {
        let part = |from: Duration, len: Duration| {
            let t = elapsed.saturating_sub(from).as_secs_f32() / len.as_secs_f32().max(f32::EPSILON);
            STRONG.at(t.clamp(0.0, 1.0))
        };
        let old = 1.0 - part(Duration::ZERO, self.out);
        let new = part(self.delay, self.fade_in);
        (old, new, self.rise * (1.0 - new))
    }
}

/// See the module docs. Style it like the box it replaces (`flex_1()`,
/// `min_w_0()`, `flex_none()`...); its content is laid out in a flex
/// column inside it.
pub(crate) struct Swap {
    id: SharedString,
    value: SharedString,
    /// What the current value looks like at rest (live: listeners, motion
    /// layer slots).
    steady: Option<AnyElement>,
    /// A plain copy of a value (no listeners, no motion layer slots: a
    /// spinner in place): the old value fading out, and the new one fading
    /// in when `enter_ghost`.
    ghost: Rc<dyn Fn(&str) -> AnyElement>,
    enter_ghost: bool,
    /// The old value keeps to the right edge (a badge at a row's end).
    end: bool,
    motion: SwapMotion,
    root: Option<Div>,
}

/// `value`, shown as `steady`; `ghost` draws any value without listeners.
pub(crate) fn swap(
    id: impl Into<SharedString>,
    value: impl Into<SharedString>,
    steady: impl IntoElement,
    ghost: impl Fn(&str) -> AnyElement + 'static,
) -> Swap {
    Swap {
        id: id.into(),
        value: value.into(),
        steady: Some(steady.into_any_element()),
        ghost: Rc::new(ghost),
        enter_ghost: false,
        end: false,
        motion: TEXT,
        root: Some(div().relative().flex().flex_col()),
    }
}

/// A line of text: `style` dresses the text box (size, colour, truncation).
pub(crate) fn swap_text(id: impl Into<SharedString>, text: impl Into<SharedString>, style: fn(Div) -> Div) -> Swap {
    let text = text.into();
    swap(id, text.clone(), style(div()).child(text), move |s| style(div()).child(SharedString::from(s.to_owned())).into_any_element())
}

impl Swap {
    /// The new value fades in as its ghost, not as `steady` (`steady`
    /// holds something that can't fade, like a native spinner).
    pub(crate) fn enter_ghost(mut self) -> Self {
        self.enter_ghost = true;
        self
    }

    /// The old value keeps to the right edge while it fades.
    pub(crate) fn end(mut self) -> Self {
        self.end = true;
        self
    }

    pub(crate) fn motion(mut self, motion: SwapMotion) -> Self {
        self.motion = motion;
        self
    }
}

impl Styled for Swap {
    fn style(&mut self) -> &mut StyleRefinement {
        self.root.as_mut().expect("styled before layout").style()
    }
}

/// What a `Swap` remembers between frames.
struct SwapState {
    value: SharedString,
    /// The value fading out, and when the change was seen.
    prev: Option<(SharedString, Instant)>,
}

thread_local! {
    /// Preview only (`"swap_pin"` in a fixture): every transition held at
    /// this point (0..1), for screenshots.
    static PIN: std::cell::Cell<Option<Option<f32>>> = const { std::cell::Cell::new(None) };
}

fn pin() -> Option<f32> {
    PIN.with(|p| {
        if p.get().is_none() {
            p.set(Some(crate::preview::swap_pin()));
        }
        p.get().flatten()
    })
}

/// The box the value is laid out in, at rest and while it changes alike.
fn inner() -> Div {
    div().flex().flex_col().flex_1().min_w_0().min_h_0()
}

impl IntoElement for Swap {
    type Element = Self;

    fn into_element(self) -> Self {
        self
    }
}

impl Element for Swap {
    type RequestLayoutState = AnyElement;
    type PrepaintState = ();

    fn id(&self) -> Option<ElementId> {
        Some(ElementId::Name(self.id.clone()))
    }

    fn source_location(&self) -> Option<&'static core::panic::Location<'static>> {
        None
    }

    fn request_layout(
        &mut self,
        global_id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        window: &mut Window,
        cx: &mut App,
    ) -> (LayoutId, AnyElement) {
        let now = Instant::now();
        let pinned = pin();
        // Asked only while something changes: at rest a swap costs a compare.
        let base = self.motion;
        let motion = std::cell::OnceCell::new();
        let motion = move || *motion.get_or_init(|| base.effective(crate::ui::reduce_motion()));
        let value = self.value.clone();
        let id = self.id.clone();
        let prev = window.with_element_state(global_id.expect("Swap has an id"), |state: Option<SwapState>, _| {
            let mut state = state.unwrap_or_else(|| SwapState {
                value: value.clone(),
                // Preview only: a fixture's `"swap_from": {"<id>": "<old value>"}`.
                prev: crate::preview::swap_from(&id).map(|from| (from.into(), now)),
            });
            if state.value != value {
                let old = std::mem::replace(&mut state.value, value.clone());
                state.prev = Some((old, now));
            }
            let shown = state.prev.as_ref().and_then(|(old, since)| {
                let elapsed = match pinned {
                    Some(t) => motion().total().mul_f32(t.clamp(0.0, 1.0)),
                    None => now.saturating_duration_since(*since),
                };
                (pinned.is_some() || elapsed < motion().total()).then(|| (old.clone(), elapsed))
            });
            if shown.is_none() {
                state.prev = None;
            }
            (shown, state)
        });
        let root = self.root.take().expect("laid out once");
        let steady = self.steady.take().expect("laid out once");
        if crate::shot::measuring_list() {
            let opacity = prev.as_ref().map_or(1.0, |(_, elapsed)| motion().at(*elapsed).1);
            crate::shot::measure_list_reveal(&id, value.as_ref() == "content" && opacity >= 0.99);
        }
        let mut element = match prev {
            None => root.child(inner().child(steady)).into_any_element(),
            Some((old, elapsed)) => {
                if pinned.is_none() {
                    window.request_animation_frame();
                }
                let (old_opacity, new_opacity, below) = motion().at(elapsed);
                let entering = if self.enter_ghost { (self.ghost)(&value) } else { steady };
                let leaving = div().absolute().top_0().opacity(old_opacity).child((self.ghost)(&old));
                let leaving = if self.end { leaving.right_0() } else { leaving.left_0().right_0() };
                // Keep `entering` at child index 0 (matching the `None` branch)
                // so GPUI preserves stateful children like `ScrollHandle` across
                // the end of the reveal crossfade (FEN-584).
                root.child(inner().relative().top(px(below)).opacity(new_opacity).child(entering))
                    .child(leaving)
                    .into_any_element()
            }
        };
        (element.request_layout(window, cx), element)
    }

    fn prepaint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        _bounds: gpui::Bounds<Pixels>,
        element: &mut AnyElement,
        window: &mut Window,
        cx: &mut App,
    ) {
        element.prepaint(window, cx);
    }

    fn paint(
        &mut self,
        _id: Option<&GlobalElementId>,
        _inspector_id: Option<&InspectorElementId>,
        _bounds: gpui::Bounds<Pixels>,
        element: &mut AnyElement,
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) {
        element.paint(window, cx);
    }
}

#[cfg(test)]
mod tests {
    use super::{REVEAL, TEXT};
    use std::time::Duration;

    #[test]
    fn text_swap_starts_old_and_lands_new() {
        let (old, new, below) = TEXT.at(Duration::ZERO);
        assert_eq!((old, new, below), (1.0, 0.0, 4.0));
        // The new words wait 60 ms, then rise from 4 px below.
        assert_eq!(TEXT.at(Duration::from_millis(60)).1, 0.0);
        let (old, new, below) = TEXT.at(TEXT.total());
        assert_eq!((old, new, below), (0.0, 1.0, 0.0));
        assert_eq!(TEXT.total(), Duration::from_millis(300));
        // Strong ease-out: the old words are mostly gone by mid-way.
        assert!(TEXT.at(Duration::from_millis(75)).0 < 0.2);
    }

    #[test]
    fn reveal_is_a_150ms_crossfade_in_place() {
        assert_eq!(REVEAL.total(), Duration::from_millis(150));
        for ms in [0, 20, 75, 150] {
            let (old, new, below) = REVEAL.at(Duration::from_millis(ms));
            assert!((old + new - 1.0).abs() < 1e-5, "{ms} ms: {old} + {new}");
            assert_eq!(below, 0.0);
        }
    }

    #[test]
    fn reduce_motion_is_a_short_fade_without_movement() {
        let m = TEXT.effective(true);
        assert_eq!(m.total(), Duration::from_millis(120));
        assert_eq!(m.at(Duration::ZERO).2, 0.0);
        assert_eq!(REVEAL.effective(true).total(), Duration::from_millis(120));
    }
}
