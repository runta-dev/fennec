//! FEN-330: the modal opens on an overview of the thread; the terminal is
//! its Session tab. FEN-440: the overview is the thread as a conversation,
//! like the thread page FEN-316 removed (the user found FEN-330's two
//! columns of "Request" / "Latest summary" impossible to read).
//!
//! THI-115: "Open session" and a click on a thread's agent peek show the
//! agent's terminal in a modal over the thread, so the user keeps their place
//! instead of switching the whole window to the session. Behind it, a blurred
//! copy of the window: gpui has no backdrop filter, so the last frame is read
//! back once (`render_to_image`), shrunk and box-blurred off the main thread.
use crate::ui::Hairline as _;
use super::*;
use gpui::{ImageSource, ObjectFit, RenderImage};

/// FEN-330: the modal's two tabs. It opens on Overview, the thread's
/// conversation (FEN-440); Session is the agent's raw terminal.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum ModalTab {
    Overview,
    Session,
}

/// FEN-584: desired overview scroll anchor kept until the person scrolls
/// manually, so async layout growth (>4 KB Markdown parsed off-thread by
/// `TextViewState`, images) still lands on the target line.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum OverviewAnchor {
    Bottom,
    ItemTop(usize),
}

pub(crate) struct SessionModal {
    /// The terminal's key (its address, `cloud:tXXX` for cloud agents), once
    /// known: None for a thread that never started, or whose ended session
    /// is resumed only when the Session tab is picked.
    pub address: Option<String>,
    /// The thread shown (project, number), when the modal is about one.
    pub thread: Option<(String, u64)>,
    pub tab: ModalTab,
    /// The thread with its messages, for the overview.
    pub(super) detail: Option<board::Request>,
    /// FEN-398: since when the reads of `detail` have failed (it is read
    /// again every 3 s). FEN-764: the overview keeps its skeleton, and says
    /// so only after `skeleton::FAILED_AFTER`.
    load_failed: Option<std::time::Instant>,
    /// `updated` of the thread when it was last fetched (or is being).
    fetched: Option<String>,
    /// The Session tab is resuming the thread's ended session.
    resuming: bool,
    /// FEN-440: the conversation's scroll, its scrollbar's grab (FEN-416),
    /// and the last drawn (item count, working) pair so initial load and
    /// new messages position the viewport without jumping.
    pub(super) scroll: ScrollHandle,
    scrollbar_grab: std::rc::Rc<std::cell::Cell<Option<f32>>>,
    drawn: std::cell::Cell<(usize, bool, bool)>,
    /// FEN-584: active scroll anchor cleared as soon as the user scrolls or
    /// toggles the folded brief.
    anchor: std::rc::Rc<std::cell::Cell<Option<OverviewAnchor>>>,
    /// FEN-440: the request the owner agent wrote for the working agent,
    /// shown under the person's own words: always folded until clicked
    /// (the user, on FEN-440: "collapse this by default").
    brief_open: bool,
    pub backdrop: Option<Arc<RenderImage>>,
    pub backdrop_settled: std::rc::Rc<std::cell::Cell<bool>>,
    focused: bool,
    retrying: bool,
    /// FEN-1080: the keyboard-focused event line or card that opened the
    /// modal, to give focus back on close if it is still drawn.
    return_focus: Option<FocusHandle>,
}

/// Each side of the window is shrunk this many times before blurring; the
/// GPU's filtering when it is drawn at full size smooths it further.
const SHRINK: u32 = 8;
const BLUR_RADIUS: i32 = 3;
const BLUR_PASSES: usize = 3;

/// The panel's corner radius. gpui's `overflow_hidden` clips to a rectangle,
/// not to rounded corners, so square children would poke out of the corners
/// (FEN-51): the header is rounded on top, and the terminal is inset from the
/// bottom corners by more than `radius × (1 − 1/√2)`.
pub(super) const RADIUS: f32 = 12.0;
pub(super) const INNER_RADIUS: f32 = RADIUS - 1.0;
const CORNER_INSET: f32 = 4.0;

impl FennecWindow {
    fn retry_failed_session(&mut self, project: String, number: u64, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return; };
        let Some(modal) = self.session_modal.as_mut().filter(|modal| !modal.retrying) else { return; };
        modal.retrying = true;
        let modal_target = (modal.thread.clone(), modal.address.clone());
        let worker = scope.clone();
        let author = self.author();
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let target = project.clone();
            let result = cx.background_spawn(async move {
                worker.run(|| board::call("POST", &format!("/v1/projects/{target}/requests/{number}/continue"),
                    Some(serde_json::json!({"body": "", "author": author, "attachments": []}))))
            }).await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&scope) { return; }
                if let Some(modal) = this.session_modal.as_mut().filter(|modal| (modal.thread.clone(), modal.address.clone()) == modal_target) {
                    modal.retrying = false;
                    if result.is_ok() {
                        if let Some(detail) = modal.detail.as_mut() {
                            detail.status = "working".into();
                        }
                        modal.fetched = None;
                    }
                }
                if let Err(error) = result {
                    tracing::warn!("thread retry failed: {error:#}");
                    this.say(t("failure_other"), cx);
                } else {
                    this.show_status(&project, number, "working");
                }
                this.refresh_now(window, cx);
                cx.notify();
            });
        }));
    }

    /// FEN-316: opening a thread, from anywhere (a Sessions card, a channel
    /// event line, a `KEY-n` link, the request list in Settings), shows it in this
    /// modal over the project's channel. There is no thread page any more.
    /// FEN-330: it opens on the overview (the thread's conversation); the
    /// agent's screen is the Session tab. FEN-1175 (user, 2026-12-07): every
    /// open lands on Overview, running or not, and the last tab picked is not
    /// remembered (this replaces FEN-440's "a running thread opens on
    /// Session"); the Overview's peek of the agent's lines opens Session. A
    /// thread whose
    /// session ended is resumed only when that tab is picked; one that never
    /// started says so there.
    pub(crate) fn open_thread(
        &mut self,
        project: String,
        number: u64,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.open_thread_from(project, number, None, window, cx);
    }

    pub(super) fn open_thread_from(
        &mut self,
        project: String,
        number: u64,
        mut return_focus: Option<FocusHandle>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if self.project_id().as_deref() != Some(project.as_str())
            || !matches!(self.route, Some(Route::Project(_)))
        {
            return_focus = None;
            self.go(Route::Project(project.clone()), window, cx);
        }
        let address = self
            .requests
            .get(&project)
            .and_then(|list| list.iter().find(|r| r.number == number))
            .and_then(|r| r.active_session(&self.sessions))
            .map(|s| s.address.clone());
        if !self.show_modal(Some((project, number)), address, return_focus, window, cx) {
            self.pick_modal_tab(ModalTab::Overview, window, cx);
        }
    }

    /// Shows the modal; false when it was already open on that thread (it
    /// keeps its tab then).
    fn show_modal(
        &mut self,
        thread: Option<(String, u64)>,
        address: Option<String>,
        return_focus: Option<FocusHandle>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        if let Some(m) = self.session_modal.as_mut() {
            let same = match (&thread, &m.thread) {
                (Some(a), Some(b)) => a == b,
                _ => address.is_some() && address == m.address,
            };
            if same {
                if m.address.is_none() && address.is_some() {
                    m.address = address;
                    cx.notify();
                }
                return false;
            }
        }
        self.close_session_modal(window, cx);
        self.context_menu = None;
        if let Some(address) = &address {
            self.cloud_attach_failed.remove(address);
        }
        // Read before the modal is drawn, so the copy is of the thread alone.
        let frame = window.render_to_image().ok();
        let tab = if thread.is_some() { ModalTab::Overview } else { ModalTab::Session };
        self.session_modal = Some(SessionModal {
            address,
            thread: thread.clone(),
            tab,
            detail: None,
            load_failed: None,
            fetched: None,
            resuming: false,
            scroll: ScrollHandle::new(),
            scrollbar_grab: Default::default(),
            drawn: Default::default(),
            anchor: Default::default(),
            brief_open: false,
            backdrop: None,
            backdrop_settled: Default::default(),
            focused: false,
            retrying: false,
            return_focus,
        });
        if let Some(frame) = frame {
            self._tasks.push(cx.spawn(async move |this, cx| {
                let image = cx.background_spawn(async move { blurred(frame) }).await;
                let _ = this.update(cx, |this, cx| {
                    if let Some(m) = this.session_modal.as_mut().filter(|m| m.thread == thread) {
                        m.backdrop = image;
                        cx.notify();
                    }
                });
            }));
        }
        // The overview's first frame focuses the window, so Escape works.
        self.focus.focus(window, cx);
        cx.notify();
        true
    }

    /// FEN-330: the thread `project`/`number`'s ended session was resumed for
    /// the Session tab (or could not be: `address` None).
    pub(super) fn session_modal_resumed(
        &mut self,
        project: &str,
        number: u64,
        address: Option<String>,
        cx: &mut Context<Self>,
    ) {
        if let Some(m) = self
            .session_modal
            .as_mut()
            .filter(|m| m.thread.as_ref().is_some_and(|(p, n)| p == project && *n == number))
        {
            m.resuming = false;
            if address.is_some() {
                m.address = address;
                m.focused = false;
            }
            cx.notify();
        }
    }

    pub(super) fn pick_modal_tab(&mut self, tab: ModalTab, window: &mut Window, cx: &mut Context<Self>) {
        let failed = self.modal_thread_failure().is_some();
        let Some(m) = self.session_modal.as_mut() else {
            return;
        };
        if m.tab == tab {
            return;
        }
        m.tab = tab;
        m.focused = false;
        // FEN-998: a failed thread's ended session is not resumed: that only
        // gave a bare shell; the tab shows why it failed instead.
        let resume = (tab == ModalTab::Session && m.address.is_none() && !m.resuming && !failed)
            .then(|| m.thread.clone())
            .flatten();
        if let Some((project, number)) = resume {
            let started = self.modal_thread_summary().is_none_or(|r| !r.runs.is_empty())
                || self.session_modal.as_ref().and_then(|m| m.detail.as_ref()).is_some_and(|r| !r.runs.is_empty());
            if started && self.open_request_session(project, number, window, cx) {
                if let Some(m) = self.session_modal.as_mut() {
                    m.resuming = true;
                }
            }
        }
        if tab == ModalTab::Overview {
            self.focus.focus(window, cx);
        }
        cx.notify();
    }

    /// FEN-998: the modal's thread when it failed, as the list or the read
    /// thread has it.
    fn modal_thread_failure(&self) -> Option<&Request> {
        self.modal_thread_summary()
            .or_else(|| self.session_modal.as_ref()?.detail.as_ref())
            .filter(|r| r.status == "failed")
    }

    /// The modal's thread as the loaded list has it.
    fn modal_thread_summary(&self) -> Option<&Request> {
        let (project, n) = self.session_modal.as_ref()?.thread.as_ref()?;
        self.requests.get(project)?.iter().find(|r| r.number == *n)
    }

    /// FEN-330: fetches the modal's thread with its messages, when it opens
    /// and again whenever the list shows the thread changed (a new report).
    fn fetch_modal_thread(&mut self, cx: &mut Context<Self>) {
        let updated = self.modal_thread_summary().map(|r| r.updated.clone()).unwrap_or_default();
        let Some(m) = self.session_modal.as_mut() else {
            return;
        };
        let Some((project, n)) = m.thread.clone() else {
            return;
        };
        if m.fetched.as_deref() == Some(updated.as_str()) {
            return;
        }
        m.fetched = Some(updated);
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        let worker = scope.clone();
        let (fetch_project, thread) = (project.clone(), Some((project, n)));
        self._tasks.push(cx.spawn(async move |this, cx| {
            let result = cx
                .background_spawn(async move { worker.run(|| board::request(&fetch_project, n)) })
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                match result {
                    Ok(request) => {
                        for message in &request.messages { this.prefetch_previews(&message.body, &message.attachments, cx); }
                        if let Some(m) = this.session_modal.as_mut().filter(|m| m.thread == thread) {
                            m.detail = Some(request);
                            m.load_failed = None;
                            cx.notify();
                        }
                    }
                    Err(e) => {
                        tracing::warn!("thread {n}: {e:#}");
                        // FEN-398: no skeleton forever; read again in 3 s (the
                        // list may not change to trigger it), and say so after
                        // `skeleton::FAILED_AFTER` (FEN-764).
                        let Some(m) = this.session_modal.as_mut().filter(|m| m.thread == thread && m.detail.is_none())
                        else {
                            return;
                        };
                        m.load_failed.get_or_insert_with(std::time::Instant::now);
                        cx.notify();
                        this._tasks.push(cx.spawn(async move |this, cx| {
                            cx.background_executor().timer(Duration::from_secs(3)).await;
                            let _ = this.update(cx, |this, cx| {
                                if let Some(m) = this.session_modal.as_mut().filter(|m| m.thread == thread && m.detail.is_none()) {
                                    m.fetched = None;
                                    cx.notify();
                                }
                            });
                        }));
                    }
                }
            });
        }));
    }

    /// Close the modal. Its terminal stops streaming unless the window is
    /// showing that session (as when leaving a session's page, see `go`).
    pub(super) fn close_session_modal(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(mut modal) = self.session_modal.take() else {
            return;
        };
        let opener = modal.return_focus.take();
        // FEN-372: it fades out over 160 ms; its terminal keeps drawing
        // until then, and is let go after.
        let detach = modal.address.clone();
        self.leave(super::leaving::Ghost::Session { modal, detach }, cx);
        self.restore_modal_focus(opener, window, cx);
        cx.notify();
    }

    /// Stops `address`'s terminal streaming, unless the window shows that
    /// session or a modal on it is open again.
    pub(super) fn detach_unless_shown(&mut self, address: &str, cx: &mut Context<Self>) {
        let on_screen = matches!(&self.route, Some(Route::Session(a)) if self.shown_tab(a) == address);
        let reopened = self.session_modal.as_ref().is_some_and(|m| m.address.as_deref() == Some(address));
        // FEN-1122: a cloud session's view is kept (`kept_views`).
        if !on_screen && !reopened && !address.starts_with("cloud:") {
            if let Some(view) = self.terms.remove(address) {
                view.read(cx).detach();
            }
        }
    }

    /// FEN-330: the Overview / Session segment in the modal's header.
    fn modal_tabs(&self, tab: ModalTab, cx: &mut Context<Self>) -> impl IntoElement {
        let item = |id: &'static str, label: String, which: ModalTab| {
            let on = tab == which;
            // FEN-677: Tab stops in the open thread.
            ui::key_stop(div().id(id), ui::tab_tier::OVERLAY, true)
                .debug_selector(move || id.into())
                .flex_none()
                .h(px(24.0))
                .px(px(9.0))
                .flex()
                .items_center()
                .rounded(px(12.0))
                .when(on, |d| d.bg(c("f_field")))
                .text_size(px(12.5))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(!on, |d| d.hover(|s| s.text_color(c("f_text"))).active(|s| s.bg(c("f_line"))))
                .on_click(cx.listener(move |this, _, window, cx| this.pick_modal_tab(which, window, cx)))
                .child(label)
        };
        h_flex()
            .flex_none()
            .gap(px(2.0))
            .child(item("modal-tab-overview", t("thread_overview"), ModalTab::Overview))
            .child(item("modal-tab-session", t("thread_session"), ModalTab::Session))
    }

    /// FEN-440: the thread as a conversation, oldest first, in the
    /// channel's bubbles (FEN-300): the person's own words and images (the
    /// origin the owner agent kept, else the first message), the request it
    /// wrote for the working agent (folded until clicked),
    /// then every message, each with its author and time; a working thread
    /// ends with a still "working…" line (no animation, FEN-392). It opens
    /// at the newest message and follows new ones while at the bottom.
    fn thread_overview(&self, n: u64, agent: &str, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        use super::skeleton;
        let failed = self.session_modal.as_ref().and_then(|m| m.load_failed).is_some_and(|since| since.elapsed() >= skeleton::FAILED_AFTER);
        let content = self.thread_overview_content(n, agent, window, cx);
        let root = || {
            div()
                .id("session-modal-overview")
                .debug_selector(|| "session-modal-overview".into())
                .flex_1()
                .min_h_0()
                .flex()
                .rounded_b(px(INNER_RADIUS))
                .bg(c("background"))
        };
        if content.is_none() && failed {
            return root().child(div().flex_1().child(skeleton::failed())).into_any_element();
        }
        // FEN-398: the conversation's skeleton until the thread is read;
        // FEN-434: it crossfades into the conversation.
        skeleton::reveal(
            format!("session-overview-reveal-{n}"),
            content,
            false,
            move || {
                root()
                    .child(
                        skeleton::pulse("session-overview-skeleton", "background", skeleton::session_conversation())
                            .flex_1(),
                    )
                    .into_any_element()
            },
            move || div().flex().child(skeleton::session_conversation()).into_any_element(),
        )
        .flex_1()
        .min_h_0()
        .into_any_element()
    }

    /// The conversation, once the thread is read.
    fn thread_overview_content(&self, n: u64, agent: &str, window: &mut Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        use super::main_channel::bubbles::{self, Row};
        let m = self.session_modal.as_ref()?;
        let r = m.detail.as_ref()?;
        let root = || {
            div()
                .id("session-modal-overview")
                .debug_selector(|| "session-modal-overview".into())
                .relative()
                .flex_1()
                .min_h_0()
                .size_full()
                .rounded_b(px(INNER_RADIUS))
                .bg(c("background"))
        };
        let caption = |who: &str, agent: bool, at: &str| {
            h_flex()
                .gap(px(5.0))
                .px(px(4.0))
                .text_size(px(11.5))
                .text_color(c("f_muted"))
                .when(agent, |d| d.child(ui::agent_icon(who, 12.0)))
                .child(if agent { sessions::agent_name(who).to_owned() } else { who.to_owned() })
                .when(!at.is_empty(), |d| d.child("·").child(crate::local_time::chat_divider(at)))
                .into_any_element()
        };
        // FEN-631: the person's own messages show the account's name.
        let account = self.app_preferences.profile_name.as_deref();
        let preview_link: bubbles::LinkClick = {
            let this = cx.weak_entity();
            Arc::new(move |url, window, cx| {
                let handled = this.update(cx, |this, cx| this.open_file_preview(url, window, cx)).unwrap_or(false);
                if !handled { cx.open_url(url); }
            })
        };
        let mut rows: Vec<Row> = Vec::new();
        let mut brief_el = None;
        let mut messages = r.messages.iter().peekable();
        let origin = r
            .origin
            .as_ref()
            .filter(|o| !o.body.trim().is_empty() || !o.attachments.is_empty());
        if let Some(o) = origin {
            rows.push(Row {
                key: "origin".into(),
                // FEN-677: the lines the person typed stay lines (FEN-675).
                body: bubbles::keep_typed_lines(&o.body).into(),
                images: (!o.attachments.is_empty()).then(|| self.chat_images(&o.attachments, n << 20, false, window, cx)),
                caption: Some(caption(&board::person_name(&o.author, account), false, &o.at)),
                ..Default::default()
            });
            // Its first message is what the owner agent wrote for the agent.
            if let Some(brief) = messages.next().filter(|b| !b.body.trim().is_empty()) {
                let open = m.brief_open;
                brief_el = Some(self.thread_brief(n, brief, open, cx));
            }
        }
        for msg in messages {
            let is_agent = !msg.agent.is_empty();
            let body = match &msg.permission {
                Some(p) if msg.body.trim().is_empty() => {
                    format!("{} `{}`", if p.allow { "✓" } else { "✗" }, p.command)
                }
                _ if is_agent => msg.body.clone(),
                _ => person_body(&msg.body),
            };
            if body.trim().is_empty() && msg.attachments.is_empty() {
                continue;
            }
            let who = msg.shown_author(account);
            rows.push(Row {
                key: format!("m{}", msg.id),
                agent: is_agent,
                body: body.into(),
                on_link: Some(preview_link.clone()),
                images: (!msg.attachments.is_empty())
                    .then(|| self.chat_images(&msg.attachments, (n << 20) + msg.id, is_agent, window, cx)),
                caption: Some(caption(&who, is_agent, &msg.at)),
                ..Default::default()
            });
        }
        let working = thread_running(&r.status);
        // FEN-998: a failed thread says so, with its reason, as the
        // conversation's last line (the same mark and catalog copy as cards).
        let failed = (r.status == "failed").then(|| board::failure_key(&r.failure_code));
        // Each bubble carries its time, so no time dividers between them
        // (`bubbles` draws one only for a row with `at`).
        let (mut items, _) = bubbles::bubbles(rows, None);
        // Right under the person's words (item 0: no dividers before it).
        let has_brief = brief_el.is_some();
        if let Some(brief) = brief_el {
            items.insert(1.min(items.len()), brief);
        }
        // FEN-584: for a finished/review thread, open at the top of the
        // latest message so the user reads the final report from its first
        // line (short reports clamp to the bottom in gpui prepaint).
        // Working threads keep following the bottom for live output.
        let last_message_ix = if items.is_empty() {
            None
        } else if has_brief && items.len() == 2 {
            Some(0)
        } else {
            Some(items.len() - 1)
        };
        let item_count = items.len();
        // FEN-1175: the agent's latest lines under the working line.
        let peek_box = if working { self.thread_peek_box(cx) } else { None };
        let peeking = peek_box.is_some();
        let (prev_items, prev_working, prev_peeking) = m.drawn.replace((item_count, working, peeking));
        let at_bottom = m.scroll.offset().y <= -m.scroll.max_offset().y + px(48.0);
        let should_scroll = (prev_items == 0 && (item_count > 0 || working))
            || (item_count > prev_items && (at_bottom || m.anchor.get().is_some()))
            || (working && !prev_working && (at_bottom || m.anchor.get().is_some()))
            // FEN-1175: the peek arriving under the working line must not
            // land below the fold of a conversation read at its bottom.
            || (peeking && !prev_peeking && (at_bottom || m.anchor.get().is_some()));
        if should_scroll {
            let target = if working {
                OverviewAnchor::Bottom
            } else if let Some(ix) = last_message_ix {
                OverviewAnchor::ItemTop(ix)
            } else {
                OverviewAnchor::Bottom
            };
            m.anchor.set(Some(target));
        }
        match m.anchor.get() {
            Some(OverviewAnchor::Bottom) => m.scroll.scroll_to_bottom(),
            // Match `overview-conversation`'s `pt(12.0)` top inset.
            Some(OverviewAnchor::ItemTop(ix)) => m.scroll.scroll_to_item_at(ix, px(12.0)),
            None => {}
        }
        let clear_wheel = m.anchor.clone();
        let list = v_flex()
            .id("overview-conversation")
            .debug_selector(|| "overview-conversation".into())
            .size_full()
            .overflow_y_scroll()
            .track_scroll(&m.scroll)
            .on_scroll_wheel(move |_, _, _| clear_wheel.set(None))
            .px(px(22.0))
            .pt(px(12.0))
            .pb(px(24.0))
            .children(items)
            .when(working, |d| {
                // The thread's own agent, else the session's.
                let who = if r.agent.is_empty() { agent.to_owned() } else { r.agent.clone() };
                d.child(
                    h_flex()
                        .debug_selector(|| "overview-working".into())
                        .pt(px(14.0))
                        .px(px(4.0))
                        .gap(px(6.0))
                        .text_size(px(12.5))
                        .text_color(c("f_muted"))
                        .when(!who.is_empty(), |d| d.child(ui::agent_icon(&who, 13.0)))
                        // FEN-1175: no trailing dots; the words shimmer instead.
                        .child(ui::shimmer_text(
                            "overview-working-shimmer",
                            tf("thread_working", &[("agent", if who.is_empty() { "" } else { sessions::agent_name(&who) })]).into(),
                            c("f_muted"),
                            c("f_text"),
                        )),
                )
                .children(peek_box)
            })
            .when_some(failed, |d, reason| {
                d.child(
                    h_flex()
                        .debug_selector(|| "overview-failed".into())
                        .pt(px(14.0))
                        .px(px(4.0))
                        .gap(px(6.0))
                        .text_size(px(12.5))
                        .text_color(c("f_muted"))
                        .child(ui::card_state_mark(ui::CardState::Failed))
                        .child(div().flex_none().text_color(c("bug")).child(t("failed")))
                        .child("·")
                        .child(div().min_w_0().child(t(reason))),
                )
            });
        Some(
            root()
                .child(list)
                .child(super::main_channel::scrollbar::list_scrollbar(
                    m.scroll.clone(),
                    m.scrollbar_grab.clone(),
                    |this| {
                        if let Some(m) = this.session_modal.as_ref() {
                            m.anchor.set(None);
                        }
                    },
                    cx,
                ))
                .into_any_element(),
        )
    }

    /// FEN-440: the request the owner agent wrote for the working agent,
    /// under the person's own words: a fold line, and the text when open.
    fn thread_brief(&self, n: u64, brief: &board::Message, open: bool, cx: &mut Context<Self>) -> AnyElement {
        let toggle = h_flex()
            .id("overview-brief-toggle")
            .debug_selector(|| "overview-brief-toggle".into())
            .gap(px(4.0))
            .px(px(8.0))
            .h(px(22.0))
            .rounded(px(11.0))
            .text_size(px(11.5))
            .text_color(c("f_muted"))
            .hover(|s| s.text_color(c("f_text")).bg(c("f_line")))
            .active(|s| s.opacity(ui::PRESS_OPACITY))
            .child(t("thread_brief"))
            .child(
                ui::icon("chevron", 12.0, c("f_muted"))
                    .when(!open, |i| i.with_transformation(Transformation::rotate(percentage(0.75)))),
            )
            .on_click(cx.listener(move |this, _, _, cx| {
                if let Some(m) = this.session_modal.as_mut() {
                    m.anchor.set(None);
                    m.brief_open = !open;
                    cx.notify();
                }
            }));
        v_flex()
            .w_full()
            .pt(px(8.0))
            .items_center()
            .gap(px(6.0))
            .child(toggle)
            .when(open, |d| {
                d.child(
                    div()
                        .debug_selector(|| "overview-brief".into())
                        .w_full()
                        .px(px(14.0))
                        .py(px(10.0))
                        .rounded(px(12.0))
                        .border_1()
                        .border_color(c("f_line"))
                        .child(
                            gpui_base::text::TextView::markdown(SharedString::from(format!("overview-brief-{n}")), brief.body.clone())
                                .style(ui::markdown_style())
                                .text_size(px(13.0))
                                .text_color(c("f_muted"))
                                .plugin(crate::mermaid::MermaidPlugin),
                        ),
                )
            })
            .into_any_element()
    }

    pub(super) fn session_modal_view(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        self.fetch_modal_thread(cx);
        let modal = self.session_modal.as_ref()?;
        let address = modal.address.clone();
        let backdrop = modal.backdrop.clone();
        let backdrop_settled = modal.backdrop_settled.clone();
        let backdrop_motion = super::motion::BACKDROP.effective();
        let thread = modal.thread.clone();
        let tab = modal.tab;
        let resuming = modal.resuming;
        let on_session = tab == ModalTab::Session;
        let session = address
            .as_ref()
            .and_then(|a| self.sessions.iter().find(|s| &s.address == a).cloned());
        let cloud_failed = address.as_ref().is_some_and(|a| self.cloud_attach_failed.contains(a));
        let summary = self.modal_thread_summary().cloned();
        let detail = self.session_modal.as_ref().and_then(|m| m.detail.clone());
        let request = match &thread {
            Some((project, n)) => Some((
                project.clone(),
                *n,
                summary
                    .as_ref()
                    .map(|r| r.title.clone())
                    .or_else(|| detail.as_ref().map(|r| r.title.clone()))
                    .unwrap_or_default(),
            )),
            None => session.as_ref().and_then(|s| self.session_request(s)),
        };
        let started = summary
            .as_ref()
            .or(detail.as_ref())
            .is_none_or(|r| !r.runs.is_empty());
        let failure = summary.as_ref().or(detail.as_ref()).or_else(|| {
            let (project, number, _) = request.as_ref()?;
            self.requests.get(project)?.iter().find(|r| r.number == *number)
        }).filter(|r| r.status == "failed").cloned();
        // FEN-998: when no agent ever ran (not signed in, none set up, could
        // not start), the session is only a bare shell; the failure stands in
        // its place instead of a prompt and a local address.
        let shell_only = failure
            .as_ref()
            .is_some_and(|f| matches!(f.failure_code.as_str(), "agent_sign_in" | "no_agent" | "could_not_start"));
        // The terminal streams only while the Session tab shows it.
        let view = match (&address, on_session && !shell_only) {
            (Some(address), true) => self.terminal(address, window, cx),
            _ => None,
        };
        // The terminal schedules output paints only while marked in this frame.
        if let Some(view) = &view {
            view.read(cx).mark_shown();
            if let Some(m) = self.session_modal.as_mut().filter(|m| !m.focused) {
                view.read(cx).focus_target(cx).focus(window, cx);
                m.focused = true;
            }
        }
        let connecting = on_session && view.is_none() && !cloud_failed && !shell_only && (address.is_some() || resuming);
        // FEN-302: Mark done, only while the session's thread is In review.
        // FEN-316: just marked done, "✓ Done" stands there (FEN-342: no Undo).
        // FEN-999: and stays while the thread is done, however it got there
        // (this Mark done, a card's, another device's), not only the 1.5 s
        // the just-done linger lasts.
        let done_pending = request
            .as_ref()
            .filter(|(project, n, _)| {
                self.is_just_done(project, *n)
                    || self
                        .requests
                        .get(project)
                        .and_then(|list| list.iter().find(|r| r.number == *n))
                        .or(detail.as_ref())
                        .is_some_and(|r| r.status == "resolved")
            })
            .map(|_| self.done_badge(None, 12.0));
        let done_target = request.as_ref().and_then(|(project, n, _)| {
            self.requests
                .get(project)
                .and_then(|list| list.iter().find(|r| r.number == *n))
                .filter(|r| Self::can_mark_done(&r.status))
                .map(|_| (project.clone(), *n))
        });
        // FEN-316: the thread's ticket number leads the title ("FEN-318 ·
        // title"), wherever the modal was opened from.
        let reference = request.as_ref().map(|(project, n, _)| {
            self.projects
                .iter()
                .find(|p| &p.id == project)
                .map(|p| format!("{}-{n}", p.key))
                .unwrap_or_else(|| format!("#{n}"))
        });
        let title = request.as_ref().map(|(_, _, title)| title.clone()).filter(|t| !t.is_empty());
        let agent = session
            .as_ref()
            .map(|s| s.agent.clone())
            .filter(|a| !a.is_empty())
            .or_else(|| summary.as_ref().map(|r| r.agent.clone()))
            .unwrap_or_default();
        // FEN-743: the model beside the agent, what the thread really runs.
        let model = detail
            .as_ref()
            .or(summary.as_ref())
            .map(|r| r.running_model().to_owned())
            .filter(|m| !agent.is_empty() && !m.is_empty());
        let activity = session
            .as_ref()
            .map(|s| s.activity.clone())
            .unwrap_or_default();
        let body = if !on_session {
            let n = request.as_ref().map(|(_, n, _)| *n).unwrap_or_default();
            self.thread_overview(n, &agent, window, cx)
        } else {
            let not_started = ((address.is_none() && !resuming) || shell_only).then(|| {
                if failure.is_some() {
                    // FEN-998: the reason is in the notice above; this says
                    // why there is no terminal under it.
                    tf("thread_failed_no_session", &[("ref", reference.as_deref().unwrap_or_default())])
                } else if done_pending.is_some() {
                    // FEN-1070: a done thread whose session can't be reopened
                    // (Mark done clears a failed run's reason) says so
                    // instead of an empty pane.
                    tf("thread_done_no_session", &[("ref", reference.as_deref().unwrap_or_default())])
                } else if started {
                    String::new()
                } else {
                    tf("thread_not_started", &[("ref", reference.as_deref().unwrap_or_default())])
                }
            });
            div()
                .flex_1()
                .min_h_0()
                .px(px(CORNER_INSET))
                .pb(px(CORNER_INSET))
                .rounded_b(px(INNER_RADIUS))
                .bg(c("background"))
                .when(connecting, |d| {
                    d.flex().items_center().justify_center().child(
                        svg()
                            .path("programs/activity-spinner.svg")
                            .size(px(18.0))
                            .text_color(c("muted"))
                            .with_animation(
                                "session-modal-connecting",
                                Animation::new(Duration::from_millis(900)).repeat(),
                                |icon, delta| {
                                    icon.with_transformation(Transformation::rotate(percentage(
                                        delta,
                                    )))
                                },
                            ),
                    )
                })
                .when_some(not_started.filter(|s| !s.is_empty()), |d, text| {
                    d.flex()
                        .items_center()
                        .justify_center()
                        .debug_selector(|| "session-modal-not-started".into())
                        .text_size(px(13.0))
                        .text_color(c("f_muted"))
                        .child(text)
                })
                .when_some(address.clone().filter(|_| cloud_failed && !shell_only), |d, address| {
                    d.flex()
                        .items_center()
                        .justify_center()
                        .child(self.cloud_failure("session-modal-retry", address, cx))
                })
                .when_some(view, |d, v| d.child(v))
                .into_any_element()
        };
        let header = h_flex()
            .h(px(44.0))
            .flex_none()
            .pl(px(14.0))
            .pr(px(8.0))
            .gap(px(8.0))
            .rounded_t(px(INNER_RADIUS))
            .bg(c("f_bg"))
            .sep_b()
            .when(!agent.is_empty(), |d| d.child(ui::agent_icon(&agent, 16.0)))
            .child(
                div()
                    .flex_none()
                    .text_size(px(13.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .child(if agent.is_empty() {
                        t("thread_session")
                    } else {
                        sessions::agent_name(&agent).to_owned()
                    }),
            )
            .when_some(model, |d, model| {
                d.child(
                    div()
                        .debug_selector(|| "session-modal-model".into())
                        .flex_none()
                        .text_size(px(12.5))
                        .text_color(c("f_muted"))
                        .child(model),
                )
            })
            .when_some(reference, |d, reference| {
                d.child(
                    h_flex()
                        .flex_none()
                        .gap(px(6.0))
                        .text_size(px(12.5))
                        .child(
                            div()
                                .debug_selector(|| "session-modal-ref".into())
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(c("f_text"))
                                .child(reference),
                        )
                        .child(div().text_color(c("f_muted")).child("·")),
                )
            })
            .child(
                div()
                    .min_w_0()
                    .flex_1()
                    .truncate()
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .child(match (title, activity.is_empty()) {
                        (Some(title), true) => title,
                        (Some(title), false) => format!("{title} · {activity}"),
                        (None, _) => activity,
                    }),
            )
            .when(thread.is_some(), |d| d.child(self.modal_tabs(tab, cx)))
            .children(done_pending)
            .when_some(done_target, |d, (project, n)| {
                d.child(
                    ui::key_stop(secondary_button("session-modal-done", t("resolve"), true), ui::tab_tier::OVERLAY, false)
                        .debug_selector(|| "session-modal-done".into())
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.mark_done(project.clone(), n, window, cx)
                        })),
                )
            })
            .child(
                ui::key_stop(ui::icon_button("session-modal-close", "close"), ui::tab_tier::OVERLAY, true).on_click(
                    cx.listener(|this, _, window, cx| this.close_session_modal(window, cx)),
                ),
            );
        let panel = v_flex()
            .id("session-modal")
            // FEN-677: Tab cycles inside the open thread (`keyboard::trap`).
            .track_focus(&self.overlay_focus)
            .w(relative(0.88))
            .max_w(px(1360.0))
            .h(relative(0.86))
            .rounded(px(RADIUS))
            .overflow_hidden()
            .border_1()
            .border_color(c("f_line"))
            .bg(c("background"))
            .shadow(vec![BoxShadow {
                color: hsla(0.0, 0.0, 0.0, 0.45),
                offset: point(px(0.0), px(18.0)),
                blur_radius: px(48.0),
                spread_radius: px(0.0),
                inset: false,
            }])
            // Clicks inside stay inside; only the backdrop closes the modal.
            .on_click(|_, _, cx| cx.stop_propagation())
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(header)
            .when_some(failure.filter(|_| on_session), |panel, failure| {
                panel.child(
                    h_flex()
                        .debug_selector(|| "session-failure".into())
                        .flex_none()
                        .px(px(14.0)).py(px(12.0)).gap(px(12.0))
                        .bg(c("f_bg")).sep_b()
                        .child(div().flex_1().min_w_0().text_size(px(13.0))
                            .text_color(c("f_text")).child(t(board::failure_key(&failure.failure_code))))
                        .when(matches!(failure.failure_code.as_str(), "agent_sign_in" | "no_agent"), |row| {
                            row.child(ui::key_stop(secondary_button("session-failure-sign-in", t("channel_open_menubar"), false), ui::tab_tier::OVERLAY, false)
                                .on_click(|_, _, _| super::main_channel::readiness::open_menubar_panel(None)))
                        })
                        .when_some(request.clone(), |row, (project, number, _)| {
                            row.child(ui::key_stop(secondary_button("session-failure-retry", t("retry_request"), false), ui::tab_tier::OVERLAY, false)
                                .on_click(cx.listener(move |this, _, window, cx| {
                                    this.retry_failed_session(project.clone(), number, window, cx);
                                })))
                        }),
                )
            })
            .child(body);
        Some(
            div()
                .id("session-modal-backdrop")
                .absolute()
                .inset_0()
                .occlude()
                .flex()
                .items_center()
                .justify_center()
                // FEN-372: the backdrop fades in (200 ms ease-sharp) while
                // the panel fades in and rises 8 px into place.
                .child(
                    div()
                        .absolute()
                        .inset_0()
                        .when_some(backdrop, |d, image| {
                            d.child(
                                img(ImageSource::Render(image))
                                    .absolute()
                                    .inset_0()
                                    .size_full()
                                    .object_fit(ObjectFit::Fill),
                            )
                        })
                        // The tint alone stands in for the blur until it is ready
                        // (and on platforms that cannot read the frame back).
                        .child(
                            div()
                                .absolute()
                                .inset_0()
                                .bg(hsla(0.0, 0.0, 0.0, 0.38)),
                        )
                        .with_animation(
                            "session-modal-backdrop-in",
                            Animation::new(backdrop_motion.duration).with_easing(move |progress| backdrop_motion.curve.at(progress)),
                            move |backdrop, progress| {
                                backdrop_settled.set(progress >= 1.0);
                                backdrop.opacity(progress)
                            },
                        ),
                )
                .on_click(cx.listener(|this, _, window, cx| this.close_session_modal(window, cx)))
                .child(super::motion::dialog("session-modal-in", panel))
                .into_any_element(),
        )
    }
}

/// FEN-440: a thread whose agent is at work now (the board's `working`;
/// the same test as the overview's "working…" line).
pub(super) fn thread_running(status: &str) -> bool {
    status == "working"
}

/// A small, blurred BGRA copy of an RGBA frame.
pub(super) fn blurred(frame: image::RgbaImage) -> Option<Arc<RenderImage>> {
    let (w, h) = (frame.width() / SHRINK, frame.height() / SHRINK);
    if w == 0 || h == 0 {
        return None;
    }
    let (w, h) = (w as usize, h as usize);
    let src = frame.as_raw();
    let stride = frame.width() as usize * 4;
    let n = (SHRINK * SHRINK) as u32;
    // Average each SHRINK×SHRINK block, as BGRA.
    let mut px = vec![[0f32; 4]; w * h];
    for y in 0..h {
        for x in 0..w {
            let mut sum = [0u32; 4];
            for dy in 0..SHRINK as usize {
                let row = (y * SHRINK as usize + dy) * stride;
                for dx in 0..SHRINK as usize {
                    let i = row + (x * SHRINK as usize + dx) * 4;
                    sum[0] += src[i + 2] as u32;
                    sum[1] += src[i + 1] as u32;
                    sum[2] += src[i] as u32;
                    sum[3] += src[i + 3] as u32;
                }
            }
            px[y * w + x] = sum.map(|v| (v / n) as f32);
        }
    }
    for _ in 0..BLUR_PASSES {
        px = box_pass(&px, w, h, true);
        px = box_pass(&px, w, h, false);
    }
    let bytes: Vec<u8> = px
        .iter()
        .flat_map(|p| p.map(|v| v.round().clamp(0.0, 255.0) as u8))
        .collect();
    let buf = image::RgbaImage::from_raw(w as u32, h as u32, bytes)?;
    Some(Arc::new(RenderImage::new(smallvec::smallvec![
        image::Frame::new(buf)
    ])))
}

/// One box blur along rows (or columns), clamping at the edges.
fn box_pass(src: &[[f32; 4]], w: usize, h: usize, horizontal: bool) -> Vec<[f32; 4]> {
    let mut out = vec![[0f32; 4]; w * h];
    let (len, lines) = if horizontal { (w, h) } else { (h, w) };
    let at = |line: usize, i: usize| if horizontal { line * w + i } else { i * w + line };
    let span = (2 * BLUR_RADIUS + 1) as f32;
    for line in 0..lines {
        for i in 0..len {
            let mut sum = [0f32; 4];
            for k in -BLUR_RADIUS..=BLUR_RADIUS {
                let j = (i as i32 + k).clamp(0, len as i32 - 1) as usize;
                let p = src[at(line, j)];
                for c in 0..4 {
                    sum[c] += p[c];
                }
            }
            out[at(line, i)] = sum.map(|v| v / span);
        }
    }
    out
}

/// A person's (or the board's) message in the thread view. FEN-899: a
/// submitted form is stored as `Form response: {json}` for the agent; show
/// what the person answered (Completed / Ignored / their words), as the
/// Sessions hover panel does since FEN-603, never the raw JSON.
fn person_body(body: &str) -> String {
    super::main_channel::bubbles::keep_typed_lines(&super::card_preview::readable_body(body))
}

#[cfg(test)]
mod tests {
    // Not `super::*`: that brings gpui's `test` macro over the built-in one.
    use super::{blurred, person_body};

    #[test]
    fn form_responses_read_as_words_in_the_thread() {
        let done = r#"Form response: {"action":"done","by":"Fennec Patrol QA","at":"2026-12-03T04:32:25.205834845Z"}"#;
        assert_eq!(person_body(done), crate::i18n::t("form_done"));
        let typed = r#"Form response: {"values":{"why":{"text":"Use Codex"}},"by":"a","at":"x"}"#;
        assert_eq!(person_body(typed), "Use Codex");
        assert!(!person_body(done).contains('{'));
        assert_eq!(person_body("Please ship it"), "Please ship it");
    }

    #[test]
    fn blur_shrinks_and_swaps_to_bgra() {
        let mut frame = image::RgbaImage::new(64, 32);
        for p in frame.pixels_mut() {
            *p = image::Rgba([200, 100, 50, 255]);
        }
        let image = blurred(frame).unwrap();
        let size = image.size(0);
        assert_eq!((size.width.0, size.height.0), (8, 4));
        let bytes = image.as_bytes(0).unwrap();
        assert_eq!(&bytes[..4], &[50, 100, 200, 255]);
    }

    #[test]
    fn blur_skips_tiny_frames() {
        assert!(blurred(image::RgbaImage::new(4, 4)).is_none());
    }
}
