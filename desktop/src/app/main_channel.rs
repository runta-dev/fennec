//! FEN-291: a project's channel with its owner agent. It is not an agent
//! session: the person posts into an asynchronous channel kept on the cloud
//! computer, and each message (or burst of them) wakes a fresh owner agent
//! there, which answers in the channel and files or steers the project's
//! threads. Messages posted while it works interrupt it. The page
//! long-polls the channel while its project is shown.
//!
//! FEN-298: there is no separate Main page any more. Every project has its
//! own channel and owner agent, shown in the middle of the project page
//! whenever no thread is open there.
use super::request_attachments::{main_draft, MAIN_DRAFT};
use super::*;

pub(crate) struct MainState {
    /// The project whose channel this is (FEN-298).
    pub(super) project: Option<String>,
    pub(super) channel: board::MainChannel,
    pub(super) loaded: bool,
    pub(super) input: Entity<TextareaState>,
    /// Messages on their way to the board, shown faded until it has them.
    pending: Vec<PendingMain>,
    /// The project a poll loop is reading (it ends when the project is
    /// left), and that loop's generation: a loop whose generation is no
    /// longer current stops.
    pub(super) polling: Option<String>,
    poll_gen: u64,
    scroll: ScrollHandle,
    /// The newest message id the list was scrolled to.
    seen: u64,
    /// The channel shown, as the key of its draft (FEN-294): its unsent text
    /// here and in the saved state, its images in `Drafts` under the same key.
    /// One per project since FEN-298 (`main_draft`); switching calls
    /// `switch_channel` so each keeps its draft.
    pub(super) key: String,
    /// Unsent text of the channels not shown, by key.
    drafts: std::collections::BTreeMap<String, String>,
}

/// A message on its way, with the images pasted into it (FEN-294).
struct PendingMain {
    body: String,
    images: Vec<board::Attachment>,
}

impl PendingMain {
    fn is(&self, m: &board::MainMessage) -> bool {
        self.body.trim() == m.body.trim()
            && self.images.len() == m.attachments.len()
            && self.images.iter().zip(&m.attachments).all(|(a, b)| a.id == b.id)
    }
}

impl MainState {
    pub(super) fn new(window: &mut Window, cx: &mut Context<FennecWindow>) -> Self {
        let input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(1, 10)
                .submit_on_enter(true)
                .placeholder(t("main_placeholder"))
        });
        Self {
            channel: board::MainChannel::default(),
            loaded: false,
            input,
            pending: Vec::new(),
            project: None,
            polling: None,
            poll_gen: 0,
            scroll: ScrollHandle::new(),
            seen: 0,
            key: super::request_attachments::MAIN_DRAFT.to_owned(),
            drafts: Default::default(),
        }
    }

    /// Every channel's unsent text, the shown one's from its box.
    pub(super) fn drafts_with_current(&self, cx: &App) -> std::collections::BTreeMap<String, String> {
        let mut all = self.drafts.clone();
        all.insert(self.key.clone(), self.input.read(cx).value().to_string());
        all.retain(|_, v| !v.trim().is_empty());
        all
    }

    /// Puts saved drafts back (a restart, or another cloud computer's).
    pub(super) fn restore_drafts(
        &mut self,
        mut saved: std::collections::BTreeMap<String, String>,
        window: &mut Window,
        cx: &mut App,
    ) {
        let text = saved.remove(&self.key).unwrap_or_default();
        self.input.update(cx, |s, cx| s.set_value(text, window, cx));
        self.drafts = saved;
    }

    /// Shows another channel's box: the text typed here is kept for when
    /// this channel comes back. The board-wide channel's draft of before
    /// FEN-298 goes to the first project shown.
    pub(super) fn switch_channel(&mut self, key: String, window: &mut Window, cx: &mut App) {
        if key == self.key {
            return;
        }
        let text = self.input.read(cx).value().to_string();
        let old = std::mem::replace(&mut self.key, key);
        let legacy = self.drafts.remove(MAIN_DRAFT);
        let next = self.drafts.remove(&self.key).filter(|t| !t.trim().is_empty());
        let next = if old == MAIN_DRAFT {
            next.or(Some(text).filter(|t| !t.trim().is_empty()))
        } else {
            self.drafts.insert(old, text);
            next.or(legacy)
        };
        self.input.update(cx, |s, cx| s.set_value(next.unwrap_or_default(), window, cx));
    }
}

impl FennecWindow {
    pub(super) fn main_subscription(input: &Entity<TextareaState>, window: &mut Window, cx: &mut Context<Self>) -> Subscription {
        cx.subscribe_in(input, window, |this, _, ev: &InputEvent, window, cx| match ev {
            InputEvent::PressEnter { shift: false, .. } => this.send_main(window, cx),
            InputEvent::Change => cx.notify(),
            _ => {}
        })
    }

    /// The project whose channel the window shows: the project page's,
    /// with no thread open there. A thread on its way keeps the channel
    /// until it is in, so the middle never flashes empty.
    pub(super) fn channel_project(&self) -> Option<&str> {
        match &self.route {
            Some(Route::Project(id)) if self.open.is_none() => Some(id),
            _ => None,
        }
    }

    /// FEN-298: back from a thread to the project's channel.
    pub(super) fn show_channel(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.save_reply_draft(cx);
        self.open = None;
        self.opening = None;
        self.thread = None;
        if let Some(Route::Project(id)) = self.route.clone() {
            self.open_main(id, window, cx);
        }
        cx.notify();
    }

    /// Shows a project's channel with the cursor in its box.
    pub(super) fn open_main(&mut self, project: String, window: &mut Window, cx: &mut Context<Self>) {
        self.sync_main(project, window, cx);
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        self.main.scroll.scroll_to_bottom();
    }

    /// Starts reading a project's channel while the project is shown: once
    /// at once, then a wait for each change. Render calls it too, for a
    /// project shown without `go` (the one restored at launch).
    pub(super) fn sync_main(&mut self, project: String, window: &mut Window, cx: &mut Context<Self>) {
        if self.main.project.as_deref() != Some(project.as_str()) {
            // Another project's channel: its own history, pending messages
            // and draft.
            self.main.switch_channel(main_draft(&project), window, cx);
            self.main.channel = board::MainChannel::default();
            self.main.loaded = false;
            self.main.pending.clear();
            self.main.seen = 0;
            self.main.project = Some(project.clone());
            cx.notify();
        }
        if self.main.polling.as_deref() == Some(project.as_str()) {
            return;
        }
        let Some(scope) = self.board_scope.clone() else { return };
        self.main.poll_gen += 1;
        let generation = self.main.poll_gen;
        self.main.polling = Some(project.clone());
        let preview = crate::preview::active();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let mut since: Option<String> = None;
            loop {
                let worker_scope = scope.clone();
                let wait = since.clone();
                let reading = project.clone();
                let read = cx
                    .background_spawn(async move { worker_scope.run(|| board::main_channel(&reading, wait.as_deref())) })
                    .await;
                let keep = this
                    .update(cx, |this, cx| {
                        if this.main.poll_gen != generation {
                            return false;
                        }
                        if this.board_scope.as_ref() != Some(&scope)
                            || this.route != Some(Route::Project(project.clone()))
                            || this.main.project.as_deref() != Some(project.as_str())
                        {
                            this.main.polling = None;
                            return false;
                        }
                        match &read {
                            Ok(channel) => {
                                since = Some(channel.stamp());
                                this.show_main(channel.clone(), cx);
                            }
                            Err(e) => tracing::warn!("main channel: {e:#}"),
                        }
                        true
                    })
                    .unwrap_or(false);
                if !keep {
                    return;
                }
                if read.is_err() || preview {
                    cx.background_executor().timer(Duration::from_secs(if preview { 3600 } else { 2 })).await;
                }
            }
        }));
    }

    fn show_main(&mut self, channel: board::MainChannel, cx: &mut Context<Self>) {
        // A message on its way shows until the board has it.
        for m in channel.messages.iter().filter(|m| !m.agent) {
            if let Some(i) = self.main.pending.iter().position(|p| p.is(m)) {
                self.main.pending.remove(i);
            }
        }
        let newest = channel.messages.last().map_or(0, |m| m.id);
        if newest != self.main.seen {
            self.main.seen = newest;
            self.main.scroll.scroll_to_bottom();
        }
        self.main.channel = channel;
        self.main.loaded = true;
        cx.notify();
    }

    pub(super) fn send_main(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.main.project.clone() else { return };
        let text = self.main.input.read(cx).value().trim().to_owned();
        let key = self.main.key.clone();
        // FEN-294: images still importing; it goes out once they're in.
        if self.request_images.is_pending(&key) {
            self.request_images.send_when_ready.insert(key);
            cx.notify();
            return;
        }
        let images = self.request_images.by_queue.get(&key).cloned().unwrap_or_default();
        if text.is_empty() && images.is_empty() {
            return;
        }
        let Some(scope) = self.board_scope.clone() else { return };
        self.main.pending.push(PendingMain { body: text.clone(), images: images.clone() });
        self.request_images.by_queue.remove(&key);
        self.request_images.errors.remove(&key);
        self.main.input.update(cx, |s, cx| s.set_value("", window, cx));
        self.main.scroll.scroll_to_bottom();
        cx.notify();
        let me = self.me.clone();
        let worker_scope = scope.clone();
        // The board needs only the IDs; the thumbnails stay here.
        let ids: Vec<board::Attachment> =
            images.iter().map(|a| board::Attachment { id: a.id.clone(), ..Default::default() }).collect();
        let submitted = text.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let sent = cx
                .background_spawn(async move { worker_scope.run(|| board::post_main(&project, &me, &text, &ids)) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if let Err(e) = sent {
                    this.main.pending.clear();
                    // The text too, unless something new was typed (or another
                    // channel is shown) meanwhile.
                    if this.main.key == key && this.main.input.read(cx).value().trim().is_empty() {
                        this.main.input.update(cx, |s, cx| s.set_value(submitted, window, cx));
                    }
                    // Put the images back in the box, so they aren't lost.
                    let draft = this.request_images.by_queue.entry(key).or_default();
                    for image in images {
                        if !draft.iter().any(|a| a.id == image.id) {
                            draft.push(image);
                        }
                    }
                    this.say(format!("{e:#}"), cx);
                }
                cx.notify();
            });
        }));
    }

    pub(super) fn main_page(&self, p: &Project, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let mut items: Vec<AnyElement> = Vec::new();
        for m in &self.main.channel.messages {
            let name = if m.agent { t("main_owner_agent") } else { m.author.clone() };
            let images = (!m.attachments.is_empty()).then(|| self.stored_images(&m.attachments, m.id, cx));
            items.push(main_message(m.id.to_string(), m.agent, name, crate::local_time::clock(&m.at), &m.body, images, false));
        }
        for (i, p) in self.main.pending.iter().enumerate() {
            let images = (!p.images.is_empty()).then(|| self.stored_images(&p.images, u64::MAX - i as u64, cx));
            items.push(main_message(format!("pending-{i}"), false, self.me.clone(), String::new(), &p.body, images, true));
        }
        let working = self.main.channel.working || !self.main.pending.is_empty();
        let empty = self.main.loaded && items.is_empty();
        let has_text = !self.main.input.read(cx).value().trim().is_empty()
            || self.request_images.has_images(&self.main.key);
        let key = self.main.key.clone();
        let focused = self.main.input.read(cx).focus_handle(cx).is_focused(window);
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(
                h_flex()
                    .id("main-head")
                    .h(px(58.0))
                    .flex_none()
                    .px(px(18.0))
                    .gap(px(8.0))
                    .sep_b()
                    .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
                    .child(
                        div()
                            .flex_none()
                            .text_size(px(13.5))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_text"))
                            .child(p.display_name()),
                    )
                    .child(div().text_size(px(12.0)).text_color(c("f_muted")).truncate().child(t("main_subtitle"))),
            )
            .child(
                v_flex()
                    .id("main-messages")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .track_scroll(&self.main.scroll)
                    .px(px(22.0))
                    .py(px(14.0))
                    .when(empty, |d| {
                        d.justify_center().items_center().child(
                            div()
                                .max_w(px(420.0))
                                .text_center()
                                .text_size(px(13.0))
                                .text_color(c("f_muted"))
                                .child(t("main_empty")),
                        )
                    })
                    .children(items)
                    .when(working, |d| {
                        d.child(
                            h_flex()
                                .gap(px(8.0))
                                .py(px(8.0))
                                .text_size(px(12.0))
                                .text_color(c("f_muted"))
                                .child(ui::icon("message-circle", 13.0, c("f_muted")))
                                .child(t("main_working")),
                        )
                    }),
            )
            .child(
                div().flex_none().px(px(18.0)).pb(px(16.0)).child(
                    v_flex()
                        .relative()
                        .on_mouse_down(
                            MouseButton::Left,
                            cx.listener(|this, _, window, cx| this.main.input.read(cx).focus_handle(cx).focus(window, cx)),
                        )
                        .rounded(px(10.0))
                        .bg(c("f_card"))
                        .border_1()
                        .border_color(if focused { c("f_text").opacity(0.22) } else { c("f_field") })
                        .px(px(13.0))
                        .py(px(9.0))
                        .min_h(px(42.0))
                        .text_size(px(13.5))
                        .line_height(relative(1.6))
                        .pb(px(38.0))
                        // FEN-294: image files dropped here join the draft, like a paste.
                        .drag_over::<ExternalPaths>(|s, _, _, _| s.border_color(c("f_text").opacity(0.4)))
                        .on_drop(cx.listener(|this, paths: &ExternalPaths, window, cx| {
                            this.drop_draft_images(this.main.key.clone(), paths, window, cx)
                        }))
                        .child(div().w_full().flex_none().debug_selector(|| "main-input".into()).child(Textarea::new(&self.main.input)))
                        .when_some(self.draft_images(&key, cx), |d, images| d.child(images))
                        .when_some(self.request_image_status(&key), |d, status| {
                            d.child(div().text_size(px(11.0)).text_color(c("f_muted")).child(t(status)))
                        })
                        .when(!has_text, |d| d.child(send_newline_hints()))
                        .child(
                            h_flex()
                                .absolute()
                                .right(px(8.0))
                                .bottom(px(8.0))
                                .when(has_text, |d| {
                                    d.child(
                                        primary_button("main-send", t("send"))
                                            .on_click(cx.listener(|this, _, window, cx| this.send_main(window, cx))),
                                    )
                                }),
                        ),
                ),
            )
            .into_any_element()
    }
}

/// One message: the owner agent's with the channel icon, the person's with
/// their initial, like a thread's messages.
fn main_message(
    key: String,
    agent: bool,
    name: String,
    time: String,
    body: &str,
    images: Option<AnyElement>,
    pending: bool,
) -> AnyElement {
    let avatar = if agent {
        div()
            .size(px(32.0))
            .flex_none()
            .rounded(px(9.0))
            .bg(c("f_expanded"))
            .border_1()
            .border_color(c("f_line"))
            .flex()
            .items_center()
            .justify_center()
            .child(ui::icon("message-circle", 17.0, c("f_text")))
    } else {
        div()
            .size(px(32.0))
            .flex_none()
            .rounded(px(9.0))
            .bg(c("orange"))
            .text_color(white())
            .text_size(px(14.0))
            .font_weight(FontWeight::MEDIUM)
            .flex()
            .items_center()
            .justify_center()
            .child(name.chars().next().map(|ch| ch.to_uppercase().to_string()).unwrap_or_default())
    };
    h_flex()
        .items_start()
        .gap(px(12.0))
        .py(px(10.0))
        .when(pending, |d| d.opacity(0.55))
        .child(avatar)
        .child(
            v_flex()
                .flex_1()
                .min_w_0()
                .gap(px(3.0))
                .child(
                    h_flex()
                        .gap(px(6.0))
                        .child(div().text_size(px(13.0)).font_weight(FontWeight::MEDIUM).text_color(c("f_text")).child(name))
                        .child(div().text_size(px(11.0)).text_color(c("f_muted")).child(time)),
                )
                .when(!body.is_empty(), |d| {
                    d.child(
                        gpui_base::text::TextView::markdown(SharedString::from(format!("main:{key}")), body.to_owned())
                            .style(ui::markdown_style())
                            .text_size(px(13.5))
                            .text_color(c("f_text")),
                    )
                })
                .children(images),
        )
        .into_any_element()
}
