//! FEN-392: the window's root view. It holds `FennecWindow` as a cached
//! view and, beside it, the `motion_layer` that paints the spinners and the
//! typing dots.
//!
//! Every frame renders the root view. Before, the root was `FennecWindow`
//! itself, so each frame of a spinner (and every notify of the motion layer,
//! whose ancestor it was) built, laid out and painted the window's own tree:
//! about 1 ms of main thread per frame, plus the frame itself. Now a frame
//! that only the motion layer asked for replays the window as it was drawn
//! and paints the layer over it.
//!
//! The layer has to stay under menus and dialogs. While one is open (or
//! fading out), `FennecWindow` draws the layer in its own tree, as before
//! (`overlay_open`), and the root leaves it out; when that changes the root
//! notifies the window during this draw, which makes it render again now
//! (a view notified during a draw is dirty for that draw), so the layer is
//! never drawn twice or not at all.
use super::motion_layer::{self, MotionLayer};
use gpui_base::input::native_caret;
use super::*;

pub(crate) struct Root {
    app: Entity<FennecWindow>,
}

impl Root {
    pub(crate) fn new(app: Entity<FennecWindow>) -> Self {
        Root { app }
    }

    pub(crate) fn app(&self) -> &Entity<FennecWindow> {
        &self.app
    }
}

impl Render for Root {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        // Every frame renders this view, so the frame clock starts here;
        // bench::frame_end stops it.
        crate::bench::frame_start();
        crate::bench::count(&crate::bench::WINDOW);
        let (overlay, motion) = self.app.update(cx, |w, cx| (w.overlay_open(), w.motion_entity(cx)));
        let at_root = !overlay;
        motion_layer::set_occluded(self.app.read(cx).session_modal.as_ref()
            .filter(|modal| modal.backdrop.is_some())
            .map(|modal| modal.backdrop_settled.clone()));
        // FEN-464: with nothing over the panes, macOS draws a focused input's
        // caret natively (`native_motion`), so its blink draws no frames. The
        // inputs read this when they paint: the window draws again on a change.
        let caret = cfg!(target_os = "macos") && at_root;
        if at_root != motion_layer::at_root() || caret != native_caret::enabled() {
            motion_layer::set_at_root(at_root);
            native_caret::set_enabled(caret);
            self.app.update(cx, |_, cx| cx.notify());
        }
        let app = self.app.clone().cached(StyleRefinement::default().size_full()).into_any_element();
        div()
            .relative()
            .size_full()
            .child(app)
            .when(at_root, |d| d.child(div().absolute().inset_0().child(motion)))
            // Painted last: ends the frame's clock.
            .child(div().absolute().size_0().child(crate::bench::frame_end()))
    }
}

impl FennecWindow {
    /// Something is drawn over the panes (a menu, a dialog, a modal, one
    /// fading out, the ⌘ prefix hint, a card's summary): the motion layer goes under it, in
    /// the window's own tree.
    pub(crate) fn overlay_open(&self) -> bool {
        self.covers_panes()
            // The Sessions card's summary, over the channel.
            || self.summary.shown.is_some()
    }

    /// Whether a menu, dialog or modal (or one fading out) may be drawn over
    /// the panes. The Sessions summary doesn't count: it sits beside the
    /// list, over the channel. FEN-430 lifts a sliding card only when false.
    pub(crate) fn covers_panes(&self) -> bool {
        self.covers_inline_computers()
            || !self.leaving.is_empty()
            || self.context_menu.is_some()
    }

    /// A menu, dialog or modal open now; unlike `covers_panes`, not one
    /// still fading out (FEN-1102).
    pub(super) fn overlay_live(&self) -> bool {
        self.prefix
            || self.new_project.is_some()
            || self.session_modal.is_some()
            || self.archive.is_some()
            || self.developer.open
            || self.image_viewer.is_some()
            || self.context_menu.is_some()
    }

    pub(super) fn covers_inline_computers(&self) -> bool {
        self.prefix
            || self.leaving.iter().any(|leaving| leaving.covers_inline_computers())
            || self.new_project.is_some()
            || self.session_modal.is_some()
            || self.archive.is_some()
            || self.developer.open
            || self.image_viewer.is_some()
    }

    /// FEN-676: whether a full-window modal covers the channel pane so window
    /// notifies (modal detail loads, reveal/swap animations) should not
    /// rebuild the channel underneath.
    pub(crate) fn channel_covered(&self) -> bool {
        self.session_modal.is_some()
            || self.image_viewer.is_some()
    }

    pub(crate) fn motion_entity(&mut self, cx: &mut Context<Self>) -> Entity<MotionLayer> {
        self.panes(cx).motion.clone()
    }
}
