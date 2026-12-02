//! FEN-368: the rail, the channel's message list and the project details
//! pane as cached views.
//!
//! The window is one view, `FennecWindow`, and a frame used to build, lay
//! out and paint all of it, 120 times a second while anything moved (a
//! spinner on a running thread, the typing dots): ~55% CPU with the user
//! idle (FEN-360). Each of these panes is now its own entity, embedded with
//! `.cached(style)`; a frame replays what it drew last unless the pane was
//! notified.
//!
//! The panes keep no state of their own: their render borrows the window
//! and calls the same `FennecWindow` methods as before (`rail`, `main_list`,
//! `project`), so listeners and everything they read stay where they were.
//! A pane is notified whenever the window is (it observes it): any change
//! of the window's state draws them again, as before. What doesn't notify
//! the window is an animation frame of the `motion_layer`, which paints the
//! spinners and the typing dots over the panes; those frames reuse them.
//! An animation inside a pane (a message rising in, a row gliding, hover)
//! notifies only that pane, which draws again until it ends.
use super::motion_layer::{self, MotionLayer, PaneId};
use super::*;

pub(crate) struct Pane {
    root: WeakEntity<FennecWindow>,
    id: PaneId,
    /// FEN-676: a window notify arrived while a modal covered this pane, so
    /// it was deferred until the modal closes.
    deferred: bool,
    _observe: Subscription,
}

impl Render for Pane {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let id = self.id;
        if id == PaneId::Channel {
            crate::bench::channel_built();
        }
        motion_layer::building(cached().then_some(id));
        let element = self.root.upgrade().map(|root| root.update(cx, |w, cx| w.pane_contents(id, window, cx)));
        motion_layer::building(None);
        element.unwrap_or_else(|| div().into_any_element())
    }
}

static CACHED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(true);

/// Whether the panes are cached (always, unless measuring the old way:
/// `bench::no_cache`).
pub(crate) fn cached() -> bool {
    CACHED.load(std::sync::atomic::Ordering::Relaxed)
}

pub(crate) struct Panes {
    rail: Entity<Pane>,
    channel: Entity<Pane>,
    queue: Entity<Pane>,
    pub(super) motion: Entity<MotionLayer>,
}

impl FennecWindow {
    pub(super) fn panes(&mut self, cx: &mut Context<Self>) -> &Panes {
        if self.panes.is_none() {
            let root = cx.entity();
            let pane = |id, cx: &mut Context<Self>| {
                cx.new(|cx| Pane {
                    root: root.downgrade(),
                    id,
                    deferred: false,
                    _observe: cx.observe(&root, move |pane: &mut Pane, root, cx| {
                        if id == PaneId::Channel {
                            if root.read(cx).channel_covered() {
                                pane.deferred = true;
                                return;
                            }
                            pane.deferred = false;
                            // FEN-392: every notify of the window, once.
                            crate::bench::cause("window");
                            // FEN-452: what shapes a message may have changed.
                            super::main_channel::cull::window_notified();
                        }
                        cx.notify()
                    }),
                })
            };
            self.panes = Some(Panes {
                rail: pane(PaneId::Rail, cx),
                channel: pane(PaneId::Channel, cx),
                queue: pane(PaneId::Queue, cx),
                motion: cx.new(|_| MotionLayer),
            });
        }
        self.panes.as_ref().unwrap()
    }

    /// `id`'s pane, laid out at `style` (a cached view isn't measured from
    /// what it draws, so `style` gives it its size).
    pub(super) fn pane(&mut self, id: PaneId, style: StyleRefinement, cx: &mut Context<Self>) -> AnyElement {
        motion_layer::present(id);
        let panes = self.panes(cx);
        let pane = match id {
            PaneId::Rail => &panes.rail,
            PaneId::Channel => &panes.channel,
            PaneId::Queue => &panes.queue,
            // The window's own view isn't a pane (`root.rs` caches it).
            PaneId::Window => return div().into_any_element(),
        }
        .clone();
        if id == PaneId::Channel && !self.channel_covered() && pane.read(cx).deferred {
            pane.update(cx, |p, cx| {
                p.deferred = false;
                crate::bench::cause("window");
                super::main_channel::cull::window_notified();
                cx.notify();
            });
        }
        if !cached() {
            // Measuring the old way (bench.rs): drawn on every frame.
            return div().flex().child(pane).map(|mut d| {
                d.style().refine(&style);
                d
            }).into_any_element();
        }
        pane.cached(style).into_any_element()
    }

    /// Follows `bench::no_cache` between frames, drawing everything afresh
    /// on a switch (a cache kept from before it would be stale).
    pub(super) fn follow_cache_switch(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let want = !crate::bench::no_cache();
        if want != cached() {
            cx.defer_in(window, move |_, window, _| {
                CACHED.store(want, std::sync::atomic::Ordering::Relaxed);
                window.refresh();
            });
        }
    }

    /// FEN-606: draws the channel's list again without notifying the
    /// window: for a change that only the list shows and that shapes none
    /// of its messages (an earlier page, its spinner). A notify of the
    /// window would make the list build and measure every message.
    pub(super) fn notify_channel_pane(&mut self, cx: &mut Context<Self>) {
        if cached() {
            let pane = self.panes(cx).channel.clone();
            pane.update(cx, |_, cx| cx.notify());
        } else {
            cx.notify();
        }
    }

    /// FEN-658: draws the Queue pane again without notifying the window:
    /// for a change only the project's side panel shows (the relative times
    /// on Usages and Roadmap). A notify of the window would also build the
    /// channel's list and every message's text afresh.
    pub(super) fn notify_queue_pane(&mut self, cx: &mut Context<Self>) {
        if cached() {
            let pane = self.panes(cx).queue.clone();
            pane.update(cx, |_, cx| cx.notify());
        } else {
            cx.notify();
        }
    }

    /// A pane's view, for tests that notify it as a frame inside it would.
    #[cfg(test)]
    pub(super) fn pane_view(&mut self, id: PaneId, cx: &mut Context<Self>) -> Entity<Pane> {
        let panes = self.panes(cx);
        match id {
            PaneId::Rail => panes.rail.clone(),
            PaneId::Queue => panes.queue.clone(),
            PaneId::Channel | PaneId::Window => panes.channel.clone(),
        }
    }

    pub(super) fn motion_layer(&mut self, cx: &mut Context<Self>) -> AnyElement {
        self.panes(cx).motion.clone().into_any_element()
    }

    fn pane_contents(&mut self, id: PaneId, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        match id {
            PaneId::Rail => self.rail(window, cx).into_any_element(),
            PaneId::Channel => self.main_list(window, cx),
            PaneId::Queue => match &self.route {
                Some(Route::Project(id)) => match self.projects.iter().find(|p| &p.id == id).cloned() {
                    Some(p) => self.project(&p, window, cx).into_any_element(),
                    None => div().into_any_element(),
                },
                _ => div().into_any_element(),
            },
            PaneId::Window => div().into_any_element(),
        }
    }
}
