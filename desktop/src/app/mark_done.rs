//! FEN-302: Mark done on an In review card in the Sessions list and in the
//! session modal's header; FEN-316: also under the owner agent's reply on a
//! thread in review, in the project's channel. The thread leaves In review at once, but the board
//! write waits `UNDO_WINDOW`, while the green "Done" in place of the button
//! offers Undo (FEN-316: no toast any more): the board can't move a done
//! thread back to In review (reopen means "needs you", and done has already
//! ended its session), so holding the write back is what makes Undo exact.
//! It is the same `PATCH status=resolved` as the owner agent's `status: done`.
use super::*;

const UNDO_WINDOW: Duration = Duration::from_secs(5);

/// How long a card just marked done flashes green (FEN-338).
const DONE_FLASH: Duration = Duration::from_millis(600);

pub(super) struct PendingDone {
    project: String,
    number: u64,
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
        // One undo at a time: a second Mark done commits the first now.
        self.commit_pending_done(window, cx);
        self.status_override
            .insert((project.clone(), number), "resolved".to_owned());
        self.show_status(&project, number, "resolved");
        self.done_generation += 1;
        let generation = self.done_generation;
        self.pending_done = Some(PendingDone {
            project,
            number,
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

    /// FEN-316: the Mark done under the owner agent's reply on a thread in
    /// review, labeled with the thread ("✓ Mark done FEN-316"); a green
    /// "✓ Done FEN-316" once the thread is done (marked anywhere); nothing
    /// if it was reopened or isn't loaded. The button has its own hover and
    /// keeps its press and click to itself: the bubble around it has none.
    pub(super) fn reply_mark_done(
        &self,
        project: &str,
        key: &str,
        number: u64,
        cx: &Context<Self>,
    ) -> Option<AnyElement> {
        let status = self.requests.get(project)?.iter().find(|r| r.number == number)?.status.as_str();
        let reference = if key.is_empty() { format!("#{number}") } else { format!("{key}-{number}") };
        if Self::can_mark_done(status) {
            let project = project.to_owned();
            return Some(
                h_flex()
                    .id(SharedString::from(format!("reply-mark-done-{number}")))
                    .debug_selector(move || format!("reply-mark-done-{number}"))
                    .flex_none()
                    .h(px(26.0))
                    .px(px(10.0))
                    .gap(px(5.0))
                    .rounded(px(7.0))
                    .border_1()
                    .border_color(c("f_field"))
                    .bg(c("f_card"))
                    .text_size(px(12.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .cursor_pointer()
                    // One clear hover, its own: a fill and a brighter edge.
                    .hover(|s| s.bg(c("f_text").opacity(0.12)).border_color(c("f_text").opacity(0.45)))
                    .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.mark_done(project.clone(), number, window, cx);
                    }))
                    .child(ui::icon("check", 12.0, c("f_text")))
                    .child(t("resolve"))
                    .child(div().text_color(c("f_muted")).child(reference))
                    .into_any_element(),
            );
        }
        (status == "resolved").then(|| {
            div()
                .debug_selector(move || format!("reply-marked-done-{number}"))
                .child(self.done_badge(project, number, Some(reference), 12.0, cx))
                .into_any_element()
        })
    }

    /// FEN-338: a Sessions card the moment it is marked done (from the
    /// card, the channel or the modal): one line, its title and the green
    /// "✓ Done FEN-n · Undo", over a green flash that fades. Being shorter
    /// than the card, the cards below glide up into place right away.
    pub(super) fn done_card(&self, project: &str, key: &str, r: &board::Request, cx: &Context<Self>) -> AnyElement {
        let n = r.number;
        let reference = if key.is_empty() { format!("#{n}") } else { format!("{key}-{n}") };
        let row = h_flex()
            .id(SharedString::from(format!("req-{n}")))
            .debug_selector(move || format!("session-card-done-{n}"))
            .w_full()
            .h(px(34.0))
            .px(px(11.0))
            .gap(px(8.0))
            .rounded(px(9.0))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .truncate()
                    .text_size(px(12.5))
                    .text_color(c("f_muted"))
                    .child(r.title.clone()),
            )
            .child(self.done_badge(project, n, Some(reference), 11.5, cx));
        if ui::reduce_motion() {
            return row.bg(c("f_text").opacity(0.08)).into_any_element();
        }
        let generation = self.done_generation;
        row.with_animation(
            SharedString::from(format!("card-done-{n}-{generation}")),
            Animation::new(DONE_FLASH).with_easing(gpui::ease_out_quint()),
            |d, t| d.bg(c("f_text").opacity(0.24 - 0.16 * t)),
        )
        .into_any_element()
    }

    /// Whether thread `n`'s Mark done is still held back (its Undo window).
    pub(super) fn is_pending_done(&self, project: &str, number: u64) -> bool {
        self.pending_done.as_ref().is_some_and(|p| p.project == project && p.number == number)
    }

    /// FEN-316: "✓ Done [FEN-n]" where a Mark done was (FEN-342: in the
    /// text color, white in dark like Grok bot's, not green), with an Undo
    /// link while the write is held back. It is the only feedback (no
    /// toast). Undo keeps its press and click to itself, so the card or
    /// bubble under it never sees them.
    pub(super) fn done_badge(
        &self,
        project: &str,
        number: u64,
        reference: Option<String>,
        size: f32,
        cx: &Context<Self>,
    ) -> AnyElement {
        let pending = self.is_pending_done(project, number);
        h_flex()
            .flex_none()
            .h(px(size * 2.0 + 2.0))
            .px(px(2.0))
            .gap(px(5.0))
            .text_size(px(size))
            .font_weight(FontWeight::MEDIUM)
            .text_color(c("f_text"))
            .child(ui::icon("check", size, c("f_text")))
            .child(t("resolved"))
            .children(reference.map(|r| div().text_color(c("f_muted")).child(r)))
            .when(pending, |d| {
                d.child(div().text_color(c("f_muted")).child("·")).child(
                    div()
                        .id(SharedString::from(format!("undo-done-{number}")))
                        .debug_selector(move || format!("undo-done-{number}"))
                        .px(px(4.0))
                        .rounded(px(4.0))
                        .text_color(c("f_text"))
                        .cursor_pointer()
                        .hover(|s| s.bg(c("f_text").opacity(0.12)))
                        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                        .on_click(cx.listener(|this, _, _, cx| {
                            cx.stop_propagation();
                            this.undo_mark_done(cx);
                        }))
                        .child(t("undo")),
                )
            })
            .into_any_element()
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
}

#[cfg(test)]
mod tests {
    // Not `super::*`: that brings gpui's `test` attribute, which shadows the
    // built-in `#[test]` and expands into itself until the recursion limit.
    use super::FennecWindow;

    #[test]
    fn only_in_review_threads_get_the_button() {
        assert!(FennecWindow::can_mark_done("review"));
        for status in ["working", "you", "failed", "unknown", "resolved"] {
            assert!(!FennecWindow::can_mark_done(status), "{status}");
        }
    }
}
