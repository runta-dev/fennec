//! FEN-302: Mark done on an In review card in the Sessions list and in the
//! session modal's header; FEN-316: also on the thread's "→ review" line in
//! the project's channel. The thread leaves In review at once, but the board
//! write waits `UNDO_WINDOW` behind an Undo toast: the board can't move a done
//! thread back to In review (reopen means "needs you", and done has already
//! ended its session), so holding the write back is what makes Undo exact.
//! It is the same `PATCH status=resolved` as the owner agent's `status: done`.
use super::*;

const UNDO_WINDOW: Duration = Duration::from_secs(5);

pub(super) struct PendingDone {
    project: String,
    number: u64,
    /// "FEN-294", for the toast.
    reference: String,
    scope: Option<board::Scope>,
    generation: u64,
}

impl FennecWindow {
    /// Whether request `n` shows a Mark done button: only In review
    /// threads do.
    pub(super) fn can_mark_done(status: &str) -> bool {
        status == "review"
    }

    pub(super) fn mark_done(
        &mut self,
        project: String,
        number: u64,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        // One toast at a time: a second Mark done commits the first now.
        self.commit_pending_done(window, cx);
        let reference = self
            .projects
            .iter()
            .find(|p| p.id == project)
            .map(|p| format!("{}-{number}", p.key))
            .unwrap_or_else(|| format!("#{number}"));
        self.status_override
            .insert((project.clone(), number), "resolved".to_owned());
        self.show_status(&project, number, "resolved");
        self.done_generation += 1;
        let generation = self.done_generation;
        self.pending_done = Some(PendingDone {
            project,
            number,
            reference,
            scope: self.board_scope.clone(),
            generation,
        });
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            cx.background_executor().timer(UNDO_WINDOW).await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.pending_done.as_ref().is_some_and(|p| p.generation == generation) {
                    this.commit_pending_done(window, cx);
                }
            });
        }));
    }

    /// The card's Mark done, in place of its In review badge and the same
    /// size (19 px), so In review cards are as tall as the others. Its click
    /// stays on the button: the card's own click opens the modal.
    pub(super) fn card_mark_done(
        &self,
        project: String,
        number: u64,
        cx: &Context<Self>,
    ) -> AnyElement {
        h_flex()
            .id(SharedString::from(format!("mark-done-{number}")))
            .debug_selector(move || format!("mark-done-{number}"))
            .flex_none()
            .h(px(19.0))
            .px(px(6.0))
            .gap(px(3.0))
            .rounded(px(5.0))
            .border_1()
            .border_color(c("f_field"))
            .bg(c("f_card"))
            .text_size(px(11.0))
            .font_weight(FontWeight::MEDIUM)
            .text_color(c("f_text"))
            .cursor_pointer()
            .hover(|s| s.bg(c("f_expanded")))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(ui::icon("check", 11.0, c("f_text")))
            .child(t("resolve"))
            .on_click(cx.listener(move |this, _, window, cx| {
                cx.stop_propagation();
                this.mark_done(project.clone(), number, window, cx);
            }))
            .into_any_element()
    }

    /// FEN-316: what a thread's newest "→ review" line in the channel ends
    /// with: Mark done while the thread is still In review, a quiet "Done"
    /// once it is (marked here, on its card, in its modal or by the owner
    /// agent), nothing otherwise (reopened, or not loaded).
    pub(super) fn event_mark_done(
        &self,
        project: &str,
        number: u64,
        cx: &Context<Self>,
    ) -> Option<AnyElement> {
        let status = self
            .requests
            .get(project)?
            .iter()
            .find(|r| r.number == number)?
            .status
            .as_str();
        if Self::can_mark_done(status) {
            return Some(
                div()
                    .flex_none()
                    .debug_selector(move || format!("event-mark-done-{number}"))
                    .child(self.card_mark_done(project.to_owned(), number, cx))
                    .into_any_element(),
            );
        }
        (status == "resolved").then(|| {
            h_flex()
                .debug_selector(move || format!("marked-done-{number}"))
                .flex_none()
                .h(px(19.0))
                .px(px(2.0))
                .gap(px(3.0))
                .text_size(px(11.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("ok"))
                .child(ui::icon("check", 11.0, c("ok")))
                .child(t("resolved"))
                .into_any_element()
        })
    }

    /// Writes the held-back Mark done to the board now.
    fn commit_pending_done(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(p) = self.pending_done.take() else {
            return;
        };
        cx.notify();
        // Signed into another account meanwhile: that board has no such thread.
        if p.scope != self.board_scope {
            self.status_override.remove(&(p.project, p.number));
            return;
        }
        self.write_status(
            p.project,
            p.number,
            "resolved",
            Some("review".to_owned()),
            window,
            cx,
        );
    }

    fn undo_mark_done(&mut self, cx: &mut Context<Self>) {
        let Some(p) = self.pending_done.take() else {
            return;
        };
        self.status_override.remove(&(p.project.clone(), p.number));
        self.show_status(&p.project, p.number, "review");
        cx.notify();
    }

    /// "FEN-294 marked done · Undo", bottom centre, above the session modal.
    pub(super) fn mark_done_toast(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let p = self.pending_done.as_ref()?;
        Some(
            h_flex()
                .absolute()
                .bottom(px(22.0))
                .left_0()
                .right_0()
                .justify_center()
                .child(
                    h_flex()
                        .id("mark-done-toast")
                        .debug_selector(|| "mark-done-toast".into())
                        .occlude()
                        .h(px(36.0))
                        .pl(px(12.0))
                        .pr(px(5.0))
                        .gap(px(8.0))
                        .rounded(px(10.0))
                        .bg(c("popover"))
                        .border_1()
                        .border_color(c("border"))
                        .shadow_md()
                        .text_size(px(12.5))
                        .text_color(c("foreground"))
                        .child(ui::icon("check", 14.0, c("ok")))
                        .child(
                            div()
                                .flex_none()
                                .text_color(c("f_muted"))
                                .child(p.reference.clone()),
                        )
                        .child(div().flex_none().child(t("marked_done")))
                        .child(
                            secondary_button("mark-done-undo", t("undo"), false).on_click(
                                cx.listener(|this, _, _, cx| {
                                    cx.stop_propagation();
                                    this.undo_mark_done(cx);
                                }),
                            ),
                        ),
                )
                .into_any_element(),
        )
    }
}

#[cfg(test)]
mod tests {
    // Not `super::*`: that brings gpui's `test` attribute, which shadows the
    // built-in `#[test]` and expands into itself until the recursion limit.
    use super::FennecWindow;

    #[test]
    fn only_in_review_threads_get_the_button() {
        assert!(FennecWindow::can_mark_done("review"));
        for status in ["working", "queued", "you", "failed", "unknown", "resolved"] {
            assert!(!FennecWindow::can_mark_done(status), "{status}");
        }
    }
}
