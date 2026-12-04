//! FEN-372: a closed dialog or menu fades out instead of vanishing.
//!
//! Closing still clears the dialog's state at once, so everything else
//! (keys, focus, "is a modal open?") sees it closed. The state moves here
//! for the exit: each frame it is lent back to its field just long enough to
//! draw it, then taken again, and the drawing is faded (dialogs 160 ms,
//! menus 100 ms, `cubic-bezier(.4,0,1,1)`). A dialog's copy sits under a
//! layer that takes the clicks, so nothing on it can be pressed while it
//! goes; a menu's copy is drawn without its handlers.

use super::{FennecWindow, NewProject, motion};
use gpui::{AnyElement, Context, InteractiveElement, IntoElement, ParentElement, Styled, Window, div};
use std::time::{Duration, Instant};

pub(super) enum Ghost {
    NewProject(NewProject),
    /// `detach`: the terminal to stop streaming once the modal is gone,
    /// unless it is on screen again by then.
    Session { modal: super::session_modal::SessionModal, detach: Option<String> },
    Ingestion(super::ingestions::IngestionModal),
    Archive(crate::app_archive::Dialog),
    Image(super::request_attachments::Viewer),
    Menu(super::context_menu::ContextMenu),
}

pub(super) struct Leaving {
    ghost: Ghost,
    since: Instant,
    duration: Duration,
}

impl Leaving {
    pub(super) fn covers_inline_computers(&self) -> bool {
        !matches!(&self.ghost, Ghost::Menu(_))
    }
}

/// Puts `value` in the field `slot` picks while `draw` runs, then takes it
/// back out, restoring what the field held. None if `draw` cleared it.
fn lend<T>(
    this: &mut FennecWindow,
    slot: fn(&mut FennecWindow) -> &mut Option<T>,
    value: T,
    draw: impl FnOnce(&mut FennecWindow) -> Option<AnyElement>,
) -> Option<(T, AnyElement)> {
    let live = std::mem::replace(slot(this), Some(value));
    let drawn = draw(this);
    let value = std::mem::replace(slot(this), live)?;
    Some((value, drawn?))
}

impl FennecWindow {
    /// Starts `ghost`'s exit.
    pub(super) fn leave(&mut self, ghost: Ghost, cx: &mut Context<Self>) {
        let duration = match ghost {
            Ghost::Menu(_) => motion::POPOVER_OUT,
            _ => motion::DIALOG_OUT,
        };
        self.leaving.push(Leaving { ghost, since: Instant::now(), duration: motion::exit_duration(duration) });
        cx.notify();
    }

    /// The Settings archive dialog (outside this module) fades out.
    pub(crate) fn archive_leaves(&mut self, dialog: crate::app_archive::Dialog, cx: &mut Context<Self>) {
        self.leave(Ghost::Archive(dialog), cx);
    }

    /// Everything still fading out, drawn over the window.
    pub(super) fn leaving_views(&mut self, window: &mut Window, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let mut kept = Vec::new();
        let mut drawn = Vec::new();
        for leaving in std::mem::take(&mut self.leaving) {
            let elapsed = leaving.since.elapsed();
            if elapsed >= leaving.duration {
                self.finish_leaving(leaving.ghost, cx);
                continue;
            }
            let opacity = motion::leaving_opacity(elapsed, leaving.duration);
            let Some((ghost, element, blocks)) = self.draw_ghost(leaving.ghost, window, cx) else {
                continue;
            };
            window.request_animation_frame();
            let layer = div().absolute().inset_0().child(div().absolute().inset_0().opacity(opacity).child(element));
            drawn.push(if blocks {
                layer.child(div().id("leaving-block").absolute().inset_0().occlude()).into_any_element()
            } else {
                layer.into_any_element()
            });
            kept.push(Leaving { ghost, ..leaving });
        }
        // Anything that started leaving while these were drawn stays too.
        kept.append(&mut self.leaving);
        self.leaving = kept;
        drawn
    }

    /// Draws one leaving dialog or menu: the ghost back, its drawing, and
    /// whether a layer over it should take the clicks.
    fn draw_ghost(
        &mut self,
        ghost: Ghost,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<(Ghost, AnyElement, bool)> {
        Some(match ghost {
            Ghost::NewProject(np) => {
                let (np, el) = lend(self, |s| &mut s.new_project, np, |s| s.new_project_dialog(cx))?;
                (Ghost::NewProject(np), el, true)
            }
            Ghost::Session { modal, detach } => {
                let (modal, el) =
                    lend(self, |s| &mut s.session_modal, modal, |s| s.session_modal_view(window, cx))?;
                (Ghost::Session { modal, detach }, el, true)
            }
            Ghost::Ingestion(m) => {
                let (m, el) = lend(self, |s| &mut s.ingestion_modal, m, |s| s.ingestion_modal_view(cx))?;
                (Ghost::Ingestion(m), el, true)
            }
            Ghost::Archive(d) => {
                let (d, el) = lend(self, |s| &mut s.archive, d, |s| s.archive_dialog(cx))?;
                (Ghost::Archive(d), el, true)
            }
            Ghost::Image(v) => {
                let (v, el) = lend(self, |s| &mut s.image_viewer, v, |s| s.image_viewer_view(window, cx))?;
                (Ghost::Image(v), el, true)
            }
            Ghost::Menu(menu) => {
                let el = self.context_menu_element(&menu, false, window, cx);
                (Ghost::Menu(menu), el, false)
            }
        })
    }

    fn finish_leaving(&mut self, ghost: Ghost, cx: &mut Context<Self>) {
        if let Ghost::Session { detach: Some(address), .. } = ghost {
            self.detach_unless_shown(&address, cx);
        }
    }
}
