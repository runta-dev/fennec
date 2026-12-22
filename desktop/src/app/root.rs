use super::motion_layer::{self, MotionLayer};
use super::*;
use gpui_base::input::native_caret;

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
        let (overlay, motion) = self
            .app
            .update(cx, |w, cx| (w.overlay_open(), w.motion_entity(cx)));
        let at_root = !overlay;
        // FEN-464: with nothing over the panes, macOS draws a focused input's
        // caret natively (`native_motion`), so its blink draws no frames. The
        // inputs read this when they paint: the window draws again on a change.
        let caret = cfg!(target_os = "macos") && at_root;
        if at_root != motion_layer::at_root() || caret != native_caret::enabled() {
            motion_layer::set_at_root(at_root);
            native_caret::set_enabled(caret);
            self.app.update(cx, |_, cx| cx.notify());
        }
        let app = self
            .app
            .clone()
            .cached(StyleRefinement::default().size_full())
            .into_any_element();
        div()
            .relative()
            .size_full()
            .child(app)
            .when(at_root, |d| {
                d.child(div().absolute().inset_0().child(motion))
            })
            // Painted last: ends the frame's clock.
            .child(div().absolute().size_0().child(crate::bench::frame_end()))
    }
}

impl FennecWindow {
    pub(crate) fn overlay_open(&self) -> bool {
        self.covers_panes()
    }
    pub(crate) fn covers_panes(&self) -> bool {
        self.prefix || self.context_menu.is_some() || self.usage_open
    }
    pub(crate) fn motion_entity(&mut self, _: &mut Context<Self>) -> Entity<MotionLayer> {
        self.motion.clone()
    }
}
