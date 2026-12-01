//! FEN-366: quote replies in the channel, like Grok Bot's (1.4.0, read from
//! its renderer). Hovering a message shows a small tray beside its bubble
//! (`hoverActionTray`: centred on it, 6 px off its side, 24 px buttons 2 px
//! apart, mirrored for the person's messages); Reply puts a pill with the
//! message's start above the box (`sand-prompt-reply-pill`, with a × and
//! Esc to cancel); the sent message carries the quote, drawn as the same
//! pill above its bubble (`sand-reply-quote`), and a click on it scrolls to
//! the original and rings it (`sand-message-focus-ring`). Right-click or
//! the tray's "…" opens the message menu: Reply and Copy. Reactions are
//! left out.
use super::*;

/// Grok Bot's tray button: 24 px square, `--cursor-radius-base`.
const TRAY_BUTTON: f32 = 24.0;
/// `hoverActionTrayEnd/Start`: the tray's distance from the bubble.
const TRAY_GAP: f32 = 6.0;
/// `replyQuotePillMaxWidth`: min(252px, 80%).
const PILL_MAX: f32 = 252.0;
/// FEN-358's paging can't find a quoted message after this many pages.
const SEEK_PAGES: usize = 20;
/// Where a quoted message lands below the view's top when jumped to.
pub(super) const JUMP_TOP: f32 = 56.0;

/// What the quote shows: the quoted message's start on one line, or
/// "Image" for a message of images only.
pub(super) fn quote_text(q: &board::MainQuote) -> String {
    // Plain text, as Grok Bot's pill shows it: no Markdown marks, no line
    // starts (headings, quotes, list bullets), one line.
    let plain = q.body.replace("**", "").replace("__", "").replace('`', "");
    let lines = plain.lines().map(|l| l.trim().trim_start_matches(['#', '>', '-', '*', '+']).trim());
    let text = lines.filter(|l| !l.is_empty()).collect::<Vec<_>>().join(" ");
    let text = text.split_whitespace().collect::<Vec<_>>().join(" ");
    if text.is_empty() && q.images > 0 {
        return t("main_quote_image").to_string();
    }
    text
}

impl FennecWindow {
    /// Reply on a message: its quote goes above the box, and the cursor
    /// into the box.
    pub(crate) fn start_reply(&mut self, id: u64, window: &mut Window, cx: &mut Context<Self>) {
        let Some(m) = self.main.channel.messages.iter().find(|m| m.id == id && !m.system) else { return };
        let quote = board::MainQuote::of(m);
        self.keep_bottom();
        self.main.replying = Some(quote);
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    /// The × on the box's quote, or Esc in the box.
    pub(crate) fn cancel_reply(&mut self, cx: &mut Context<Self>) -> bool {
        if self.main.replying.is_none() {
            return false;
        }
        self.keep_bottom();
        self.main.replying = None;
        cx.notify();
        true
    }

    /// The box grows or shrinks by the quote's height: a list at the bottom
    /// stays there, so the last message doesn't slip under the box.
    fn keep_bottom(&self) {
        let scroll = &self.main.scroll;
        if scroll.offset().y <= -scroll.max_offset().y + px(2.0) {
            scroll.scroll_to_bottom();
        }
    }

    /// A click on a quote: scrolls to the quoted message and rings it. One
    /// not loaded yet (FEN-358 opens the channel on its last page) is
    /// looked for in earlier pages; one the channel no longer has says so.
    pub(super) fn jump_to_quote(&mut self, id: u64, window: &mut Window, cx: &mut Context<Self>) {
        if self.main.channel.messages.iter().any(|m| m.id == id) {
            self.ring_message(id, cx);
            return;
        }
        let first = self.main.channel.messages.first().map_or(0, |m| m.id);
        if !self.main.channel.older || id > first {
            self.say(t("main_quote_gone").to_string(), cx);
            return;
        }
        if self.main.seeking.replace(id).is_some() {
            return;
        }
        let (Some(project), Some(scope)) = (self.main.project.clone(), self.board_scope.clone()) else { return };
        self.main.loading_older = true;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            for _ in 0..SEEK_PAGES {
                let Ok(Some(before)) = this.update(cx, |this, _| {
                    let main = &this.main;
                    (main.seeking == Some(id) && main.project.as_deref() == Some(project.as_str()))
                        .then(|| main.channel.messages.first().map_or(0, |m| m.id))
                }) else {
                    return;
                };
                let reading = project.clone();
                let worker = scope.clone();
                // One read reaches it when the ids between are all shown.
                let limit = (before.saturating_sub(id) + 5).clamp(board::MAIN_PAGE, 200);
                let page = cx
                    .background_spawn(async move { worker.run(|| board::main_page(&reading, before, limit)) })
                    .await;
                let done = this.update(cx, |this, cx| {
                    if this.main.seeking != Some(id) || this.main.project.as_deref() != Some(project.as_str()) {
                        return true;
                    }
                    if this.main.channel.messages.first().map(|m| m.id) != Some(before) {
                        // Something else changed the list; try again from its top.
                        return false;
                    }
                    match page {
                        Ok(page) => this.main.put_older(page),
                        Err(e) => {
                            tracing::warn!("main channel quote page: {e:#}");
                            this.main.seeking = None;
                            this.main.loading_older = false;
                            this.say(t("main_quote_gone").to_string(), cx);
                            return true;
                        }
                    }
                    let found = this.main.channel.messages.iter().any(|m| m.id == id);
                    if found || !this.main.channel.older {
                        this.main.seeking = None;
                        this.main.loading_older = false;
                        if found {
                            this.ring_message(id, cx);
                        } else {
                            this.say(t("main_quote_gone").to_string(), cx);
                        }
                        return true;
                    }
                    cx.notify();
                    false
                });
                if !matches!(done, Ok(false)) {
                    return;
                }
            }
            let _ = this.update(cx, |this, cx| {
                if this.main.seeking == Some(id) {
                    this.main.seeking = None;
                    this.main.loading_older = false;
                    cx.notify();
                }
            });
        }));
    }

    /// Scrolls to message `id` (loaded) and plays the ring on it.
    fn ring_message(&mut self, id: u64, cx: &mut Context<Self>) {
        static RINGS: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(1);
        let n = RINGS.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        self.main.ring = Some((id, std::time::Instant::now(), n));
        self.main.ring_scroll.set(true);
        // FEN-382: nor does a glide down to a new message.
        self.main.follow.set(None);
        // An earlier page's anchor would undo the jump in the same frame.
        self.main.older_anchor.set(None);
        // Drawn once more when it's over, so it goes.
        let task = cx.spawn(async move |this, cx| {
            cx.background_executor().timer(bubbles::RING + Duration::from_millis(50)).await;
            let _ = this.update(cx, |_, cx| cx.notify());
        });
        self._tasks.push(task);
        cx.notify();
    }

    /// The ring's animation id while it plays on `id`'s bubble.
    pub(super) fn ring_on(&self, id: u64) -> Option<SharedString> {
        let (ring, at, n) = self.main.ring?;
        (ring == id && at.elapsed() < bubbles::RING).then(|| SharedString::from(format!("main-ring-{id}-{n}")))
    }

    /// FEN-366: the tray beside a message's bubble (Grok Bot's
    /// `sand-message-hover-actions`): Reply, then "…" for the menu. It shows
    /// while its row is hovered, or while that message's menu is open.
    pub(super) fn message_tray(&self, id: u64, agent: bool, text: &str, cx: &Context<Self>) -> AnyElement {
        let button = |name: &'static str, icon: &'static str| {
            div()
                .id(SharedString::from(format!("main-{name}-{id}")))
                .debug_selector(move || format!("main-{name}-{id}"))
                .size(px(TRAY_BUTTON))
                .flex_none()
                .flex()
                .items_center()
                .justify_center()
                .rounded(px(6.0))
                .cursor_pointer()
                // --sand-bg-secondary on hover, the icon in text-secondary.
                .hover(|s| s.bg(c("f_text").opacity(0.06)))
                .active(|s| s.bg(c("f_text").opacity(0.10)))
                .child(ui::icon(icon, 16.0, c("f_text").opacity(0.62)))
        };
        let reply = button("reply", "reply")
            .on_click(cx.listener(move |this, _, window, cx| this.start_reply(id, window, cx)));
        let body = text.to_owned();
        let more = button("more", "more")
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, e: &MouseDownEvent, window, cx| {
                    cx.stop_propagation();
                    this.open_message_menu(id, body.clone(), e.position, window, cx);
                }),
            );
        let open = self.message_menu_open() == Some(id);
        h_flex()
            .debug_selector(move || format!("main-tray-{id}"))
            .absolute()
            .top(relative(0.5))
            .mt(px(-TRAY_BUTTON / 2.0))
            .gap(px(2.0))
            .map(|d| if agent { d.left(relative(1.0)).ml(px(TRAY_GAP)) } else { d.right(relative(1.0)).mr(px(TRAY_GAP)).flex_row_reverse() })
            // No fade: Grok Bot shows it at once on hover.
            .when(!open, |d| d.opacity(0.0).group_hover(bubbles::ROW_GROUP, |s| s.opacity(1.0)))
            .child(reply)
            .child(more)
            .into_any_element()
    }

    /// FEN-366: the quote above a reply's bubble, on its side; a click
    /// jumps to the quoted message.
    pub(super) fn message_quote(&self, key: &str, q: &board::MainQuote, cx: &Context<Self>) -> AnyElement {
        let id = q.id;
        let selector = format!("main-quote-{key}");
        pill(quote_text(q))
            .id(SharedString::from(selector.clone()))
            .debug_selector(move || selector.clone())
            .max_w(px(PILL_MAX))
            .on_click(cx.listener(move |this, _, window, cx| this.jump_to_quote(id, window, cx)))
            .into_any_element()
    }

    /// FEN-366: the reply being written, above the text in the box: the
    /// quoted message's start, with a × (Grok Bot's composer reply pill).
    pub(crate) fn composer_quote(&self, cx: &Context<Self>) -> Option<AnyElement> {
        let q = self.main.replying.as_ref()?;
        let id = q.id;
        let dismiss = div()
            .id("main-reply-cancel")
            .debug_selector(|| "main-reply-cancel".into())
            .absolute()
            .right(px(4.0))
            .top(px(0.0))
            .bottom(px(0.0))
            .my_auto()
            .size(px(20.0))
            .rounded_full()
            .flex()
            .items_center()
            .justify_center()
            .cursor_pointer()
            .hover(|s| s.bg(c("f_text").opacity(0.06)))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .on_click(cx.listener(|this, _, _, cx| {
                this.cancel_reply(cx);
            }))
            .child(ui::icon("close", 12.0, c("f_text").opacity(0.62)));
        Some(
            div()
                .relative()
                .w_full()
                .min_w_0()
                .flex()
                // The capsule focuses its box on press; the pill doesn't.
                .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                .child(
                    pill(quote_text(q))
                        .id("main-reply-quote")
                        .debug_selector(|| "main-reply-quote".into())
                        .flex_1()
                        .pr(px(4.0 * 2.0 + 20.0))
                        .on_click(cx.listener(move |this, _, window, cx| this.jump_to_quote(id, window, cx))),
                )
                .child(dismiss)
                .into_any_element(),
        )
    }
}

/// Grok Bot's reply pill (`sand-reply-quote-pill`): one line of muted text
/// in a round pill with a hairline ring, filled on hover.
fn pill(text: String) -> Div {
    div()
        .flex()
        .items_center()
        .min_w_0()
        .px(px(10.0))
        .py(px(6.0))
        .rounded_full()
        .border_1()
        .border_color(c("f_text").opacity(0.12))
        .text_size(px(12.0))
        .line_height(px(16.0))
        .text_color(c("f_text").opacity(0.62))
        .cursor_pointer()
        .hover(|s| s.bg(c("f_text").opacity(0.06)).text_color(c("f_text")))
        .child(div().min_w_0().overflow_hidden().text_ellipsis().whitespace_nowrap().child(text))
}

#[cfg(test)]
mod tests {
    use super::quote_text;
    use crate::board::MainQuote;

    #[test]
    fn a_quote_is_one_line_of_its_text() {
        let q = MainQuote { id: 3, body: "## Done\n\n- **fixed**  the   `sidebar`\n> later".into(), ..Default::default() };
        assert_eq!(quote_text(&q), "Done fixed the sidebar later");
        let images = MainQuote { id: 4, images: 2, ..Default::default() };
        assert!(!quote_text(&images).is_empty());
    }
}
