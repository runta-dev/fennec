//! FEN-302: Mark done on an In review card in the Sessions list and in the
//! session modal's header; FEN-316: also under the owner agent's reply on a
//! thread in review, in the project's channel. FEN-342: there is no Undo
//! (the user had it removed): the board write goes out at once and "✓ Done"
//! stands where the button was. It is the same `PATCH status=resolved` as
//! the owner agent's `status: done`; reopening stays a status action.
use super::*;

/// How long a card just marked done stays as its one-line "✓ Done" row
/// before it leaves the list (FEN-338's row; no Undo window behind it).
const DONE_LINGER: Duration = Duration::from_millis(1500);

/// How long a card just marked done flashes green (FEN-338).
const DONE_FLASH: Duration = Duration::from_millis(600);

pub(super) struct JustDone {
    project: String,
    number: u64,
    generation: u64,
}

impl FennecWindow {
    pub(super) fn can_mark_done(status: &str) -> bool {
        matches!(status, "review" | "you" | "failed")
    }

    /// FEN-688: one-click Reopen for a self-accepted thread in the daily summary.
    pub(super) fn reopen_thread(
        &mut self,
        project: String,
        number: u64,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let previous = self.requests.get(&project).and_then(|requests| requests.iter().find(|request| request.number == number)).map(|request| request.status.clone());
        self.status_override
            .insert((project.clone(), number), "you".to_owned());
        self.show_status(&project, number, "you");
        self.write_status(project, number, "you", previous, window, cx);
        cx.notify();
    }

    pub(super) fn mark_done(
        &mut self,
        project: String,
        number: u64,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let previous = self.requests.get(&project).and_then(|requests| requests.iter().find(|request| request.number == number)).map(|request| request.status.clone());
        self.status_override
            .insert((project.clone(), number), "resolved".to_owned());
        self.show_status(&project, number, "resolved");
        self.write_status(project.clone(), number, "resolved", previous, window, cx);
        self.done_generation += 1;
        let generation = self.done_generation;
        self.just_done = Some(JustDone { project, number, generation });
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(DONE_LINGER).await;
            let _ = this.update(cx, |this, cx| {
                if this.just_done.as_ref().is_some_and(|d| d.generation == generation) {
                    this.just_done = None;
                    cx.notify();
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
        // FEN-677: a Tab stop after its card; Enter or Space marks it done.
        ui::key_stop(Self::mark_done_face().id(SharedString::from(format!("mark-done-{number}"))), ui::tab_tier::PANE, false)
            .debug_selector(move || format!("mark-done-{number}"))
            .cursor_pointer()
            .hover(|s| s.bg(ui::secondary_fill(1.0)))
            .active(|s| s.bg(ui::secondary_press()))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .on_click(cx.listener(move |this, _, window, cx| {
                cx.stop_propagation();
                this.mark_done(project.clone(), number, window, cx);
            }))
            .into_any_element()
    }

    /// The card's Mark done as it looks, with nothing to click: the button
    /// above, and its copy fading in or out when the card's status changes
    /// (FEN-434).
    pub(super) fn mark_done_face() -> Div {
        h_flex()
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
            .child(ui::icon("check", 11.0, c("f_text")))
            .child(t("resolve"))
    }

    /// FEN-316: the Mark done under the owner agent's reply on a thread in
    /// review, labeled with the thread ("✓ Mark done FEN-316"); a white
    /// "✓ Done FEN-316" once the thread is done (marked anywhere); nothing
    /// if it was reopened or isn't loaded. FEN-412: every reply that lists
    /// the thread (`message`) shows it; the state is the thread's status, so
    /// they all change together. The button has its own hover and
    /// keeps its press and click to itself: the bubble around it has none.
    ///
    /// FEN-402: its hover is the secondary buttons' (`ui::secondary_fill`):
    /// only the fill tints, faded in over 150 ms like Grok Bot's; the edge
    /// stays the quiet `f_field`. (206e9dad's brighter edge read as a heavy
    /// grey box on the dark bubble.)
    pub(super) fn reply_mark_done(
        &self,
        project: &str,
        key: &str,
        message: u64,
        number: u64,
        window: &mut Window,
        cx: &Context<Self>,
    ) -> Option<AnyElement> {
        let status = self.requests.get(project)?.iter().find(|r| r.number == number)?.status.as_str();
        let reference = if key.is_empty() { format!("#{number}") } else { format!("{key}-{number}") };
        if Self::can_mark_done(status) {
            let project = project.to_owned();
            let id = SharedString::from(format!("reply-mark-done-{message}-{number}"));
            let forget = id.clone();
            // FEN-677: a Tab stop from the message box.
            return Some(
                ui::key_stop(message_button(id, Some("check"), t("resolve"), window), ui::tab_tier::CHANNEL, false)
                    .debug_selector(move || format!("reply-mark-done-{message}-{number}"))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        hover_fade::forget(&forget);
                        this.mark_done(project.clone(), number, window, cx);
                    }))
                    .child(div().text_color(c("f_muted")).child(reference))
                    .into_any_element(),
            );
        }
        (status == "resolved").then(|| {
            div()
                .debug_selector(move || format!("reply-marked-done-{message}-{number}"))
                .child(self.done_badge(Some(reference), 12.0))
                .into_any_element()
        })
    }

    /// FEN-688 / FEN-698: compact one-click Reopen secondary button for a
    /// self-accepted item in the daily summary: borderless and backgroundless
    /// at rest, hover fade and press feedback, label only ("Reopen" without
    /// repeating the thread ref), or the right-side Reopened status label.
    pub(super) fn reply_reopen(
        &self,
        project: &str,
        message: u64,
        number: u64,
        window: &mut Window,
        cx: &Context<Self>,
    ) -> Option<AnyElement> {
        let status = self.requests.get(project)?.iter().find(|r| r.number == number)?.status.as_str();
        if status == "resolved" {
            let project = project.to_owned();
            let id = SharedString::from(format!("reply-reopen-{message}-{number}"));
            let forget = id.clone();
            return Some(
                ui::key_stop(compact_quiet_button(id, t("reopen"), window), ui::tab_tier::CHANNEL, false)
                    .debug_selector(move || format!("reply-reopen-{message}-{number}"))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        hover_fade::forget(&forget);
                        this.reopen_thread(project.clone(), number, window, cx);
                    }))
                    .into_any_element(),
            );
        }
        Some(
            h_flex()
                .flex_none()
                .h(px(22.0))
                .px(px(6.0))
                .items_center()
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted"))
                .debug_selector(move || format!("reply-reopened-{message}-{number}"))
                .child(t("ingestion_a_reopen"))
                .into_any_element(),
        )
    }

    /// FEN-430: the "✓ Done" row as it rests after its flash, for its copy
    /// fading out once the thread leaves the list.
    pub(super) fn done_row(&self, key: &str, r: &board::Request) -> gpui::Div {
        self.done_row_base(key, r).bg(c("f_text").opacity(0.08))
    }

    fn done_row_base(&self, key: &str, r: &board::Request) -> gpui::Div {
        let n = r.number;
        let reference = if key.is_empty() { format!("#{n}") } else { format!("{key}-{n}") };
        h_flex()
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
            .child(self.done_badge(Some(reference), 11.5))
    }

    /// FEN-338: a Sessions card the moment it is marked done (from the
    /// card, the channel or the modal): one line, its title and "✓ Done
    /// FEN-n", over a flash that fades (FEN-342: white, no Undo). Being shorter
    /// than the card, the cards below glide up into place right away.
    pub(super) fn done_card(&self, key: &str, r: &board::Request) -> AnyElement {
        let n = r.number;
        let row = self.done_row_base(key, r).id(SharedString::from(format!("req-{n}")));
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

    /// Whether thread `n` was marked done here a moment ago (its card is
    /// still the one-line Done row).
    pub(super) fn is_just_done(&self, project: &str, number: u64) -> bool {
        self.just_done.as_ref().is_some_and(|d| d.project == project && d.number == number)
    }

    /// The thread's Mark done failed to reach the board: its card comes back.
    pub(super) fn forget_just_done(&mut self, project: &str, number: u64) {
        if self.is_just_done(project, number) {
            self.just_done = None;
        }
    }

    /// FEN-316: "✓ Done [FEN-n]" where a Mark done was (FEN-342: in the
    /// text color, white in dark like Grok bot's, not green; no Undo).
    pub(super) fn done_badge(&self, reference: Option<String>, size: f32) -> AnyElement {
        self.state_badge(true, t("resolved"), reference, size)
    }

    /// The Done label for any settled state (FEN-456, #598: a decided
    /// proposal card's "✓ Approved", and "Rejected" without the check, in
    /// the muted colour).
    pub(super) fn state_badge(&self, mark: bool, label: String, reference: Option<String>, size: f32) -> AnyElement {
        h_flex()
            .flex_none()
            .h(px(size * 2.0 + 2.0))
            .px(px(2.0))
            .gap(px(5.0))
            .text_size(px(size))
            .font_weight(FontWeight::MEDIUM)
            .text_color(if mark { c("f_text") } else { c("f_muted") })
            .when(mark, |d| d.child(ui::icon("check", size, c("f_text"))))
            .child(label)
            .children(reference.map(|r| div().text_color(c("f_muted")).child(r)))
            .into_any_element()
    }
}

/// FEN-477 (#689): the one button of the channel's messages: Mark done, a
/// card's Approve / Reject (agenda, thread and trigger cards), an unsent
/// message's Retry / Edit. Mark done's look: 26 px, 7 px corners, the quiet
/// `f_field` edge, 12 px medium text; its fill fades in on hover like Grok
/// Bot's (`hover_fade`, no scaling) and darkens on press. The press and
/// click stay on the button (the bubble around it has none). A decided card
/// or a done thread ends in `state_badge` instead. New cards reuse this;
/// don't draw a filled or differently sized button beside it.
pub(super) fn message_button(
    id: SharedString,
    icon: Option<&'static str>,
    label: impl Into<SharedString>,
    window: &mut Window,
) -> Stateful<Div> {
    message_button_face(id, icon, label, false, window)
}

/// FEN-477 (#716, #723): the quiet one for a secondary choice (a card's
/// Reject or Keep, an agenda card's Ignore, an unsent message's Edit): the
/// same size and text, with no edge and no fill at rest; the hover fill
/// fades in the same way and it darkens on press.
pub(super) fn quiet_message_button(id: SharedString, label: impl Into<SharedString>, window: &mut Window) -> Stateful<Div> {
    message_button_face(id, None, label, true, window)
}

/// FEN-698: compact inline quiet secondary button (daily summary Reopen and
/// collapse/expand toggle): 22 px high so the row matches normal text line
/// height, no border and no fill at rest, rounded hover fade and press feedback.
pub(super) fn compact_quiet_button(id: SharedString, label: impl Into<SharedString>, window: &mut Window) -> Stateful<Div> {
    let button = h_flex()
        .id(id.clone())
        .flex_none()
        .h(px(22.0))
        .px(px(8.0))
        .items_center()
        .rounded(px(ui::control_radius(22.0)))
        .text_size(px(12.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(c("f_muted"))
        .cursor_pointer();
    hover_fade::fill(button, id, window, |hover| c("f_text").opacity(0.08 * hover))
        .active(|s| s.bg(c("f_text").opacity(0.14)))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .child(label.into())
}

fn message_button_face(
    id: SharedString,
    icon: Option<&'static str>,
    label: impl Into<SharedString>,
    quiet: bool,
    window: &mut Window,
) -> Stateful<Div> {
    let button = h_flex()
        .id(id.clone())
        .flex_none()
        .h(px(26.0))
        .px(px(10.0))
        .gap(px(5.0))
        .rounded(px(7.0))
        .border_1()
        .border_color(if quiet { gpui::transparent_black() } else { c("f_field") })
        .text_size(px(12.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(c("f_text"))
        .cursor_pointer();
    if quiet {
        return hover_fade::fill(button, id, window, |hover| c("f_text").opacity(0.06 * hover))
            .active(|s| s.bg(c("f_text").opacity(0.12)))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(label.into());
    }
    hover_fade::fill(button, id, window, ui::secondary_fill)
        .active(|s| s.bg(ui::secondary_press()))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .children(icon.map(|name| ui::icon(name, 12.0, c("f_text"))))
        .child(label.into())
}

#[cfg(test)]
mod tests {
    // Not `super::*`: that brings gpui's `test` attribute, which shadows the
    // built-in `#[test]` and expands into itself until the recursion limit.
    use super::FennecWindow;

    #[test]
    fn only_non_running_open_threads_get_the_button() {
        for status in ["review", "you", "failed"] {
            assert!(FennecWindow::can_mark_done(status), "{status}");
        }
        for status in ["working", "unknown", "running", "resolved"] {
            assert!(!FennecWindow::can_mark_done(status), "{status}");
        }
    }

    #[test]
    fn mark_done_tracks_status_transitions() {
        for (status, visible) in [("working", false), ("review", true), ("working", false), ("you", true), ("unknown", false), ("failed", true), ("resolved", false)] {
            assert_eq!(FennecWindow::can_mark_done(status), visible, "{status}");
        }
    }
}
