//! Project settings (docs/desktop-app.md): General, Queue and Channels
//! (FEN-228, `project_channels.rs`). The Agents tab
//! is gone (FEN-145): the composer picks agent, model and effort. Knowledge
//! has its own page (FEN-211), opened from the book right of the title bar's
//! search; its state still lives here.

use crate::app::{FennecWindow, Route, primary_button, secondary_button};
use crate::board::{self, KnowledgeEntry, Project};
use crate::knowledge_kept::{Kept, Note};
use std::collections::HashMap;
use crate::i18n::{t, tf};
use crate::ui::{self, Hairline as _, c};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_base::input::{Input, InputEditorStyle, InputEvent, InputState, TextareaState};
use gpui_base::{Textarea, h_flex, v_flex};
use serde_json::json;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Tab {
    General,
    Channels,
}

#[derive(Clone, Copy, PartialEq, Eq, Default)]
pub enum KnowledgeFilter {
    #[default]
    All,
    Deprecated,
}

#[derive(Default)]
pub struct State {
    pub(crate) project: String,
    name: Option<Entity<InputState>>,
    key: Option<Entity<InputState>>,
    description: Option<Entity<InputState>>,
    repository: Option<Entity<InputState>>,
    /// FEN-483: each project's knowledge read this app session (the list,
    /// and the notes opened), kept across project switches.
    pub(crate) kept: HashMap<String, Kept>,
    filter: KnowledgeFilter,
    pub(crate) concept: String,
    /// FEN-454: the fixed note the person is editing on the Knowledge page.
    editing: Option<Editing>,
    /// Settings › Channels: the kind picker under "Add channel" is open.
    pub(crate) adding_channel: bool,
    /// Settings › Channels: the connect / edit form that is open.
    pub(crate) channel_form: Option<crate::project_channels::ChannelForm>,
    /// FEN-491: the agents that can start on the cloud computer, read when
    /// Settings opens; None until read (the project's own agents show).
    pub(crate) ready_agents: Option<Vec<String>>,
}

/// A fixed note (the shared TASTE, the project's TASTE or AGENDA) open for
/// editing: its whole text in a box, saved as one logged rewrite.
pub(crate) struct Editing {
    id: String,
    input: Entity<TextareaState>,
    saving: bool,
    failed: bool,
}

impl State {
    pub(crate) fn sync_input_styles(&self, style: &InputEditorStyle, cx: &mut App) {
        if let Some(e) = &self.editing {
            e.input.update(cx, |s, _| s.set_editor_style(style.clone()));
        }
        for input in [
            &self.name,
            &self.key,
            &self.description,
            &self.repository,
        ]
        .into_iter()
        .flatten()
        {
            input.update(cx, |s, _| s.set_editor_style(style.clone()));
        }
        for input in self.channel_form.iter().flat_map(|f| f.inputs()) {
            input.update(cx, |s, _| s.set_editor_style(style.clone()));
        }
    }
}

impl FennecWindow {
    pub(crate) fn focus_project_name(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(input) = &self.settings.name {
            input.read(cx).focus_handle(cx).focus(window, cx);
            input.update(cx, |input, cx| input.select_all(window, cx));
        }
    }

    /// Fills the forms from the project and loads its knowledge and queue.
    pub(crate) fn open_settings(
        &mut self,
        id: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(p) = self.projects.iter().find(|p| p.id == id).cloned() else {
            return;
        };
        if self.settings.project != id {
            let input = |value: &str, window: &mut Window, cx: &mut Context<Self>| {
                let value = value.to_owned();
                cx.new(|cx| {
                    let mut s = InputState::new(window, cx);
                    s.set_value(value, window, cx);
                    s
                })
            };
            let kept = std::mem::take(&mut self.settings.kept);
            let ready_agents = self.settings.ready_agents.take();
            self.settings = State {
                project: id.clone(),
                kept,
                ready_agents,
                name: Some(input(&p.display_name(), window, cx)),
                key: Some(input(&p.key, window, cx)),
                description: Some(input(&p.display_description(), window, cx)),
                repository: Some(input(&p.repository, window, cx)),
                ..Default::default()
            };
            for input in [
                &self.settings.name,
                &self.settings.key,
                &self.settings.description,
                &self.settings.repository,
            ]
            .into_iter()
            .flatten()
            {
                self._subs.push(cx.subscribe_in(
                    input,
                    window,
                    |this, _, event: &InputEvent, window, cx| {
                        if matches!(event, InputEvent::Blur) {
                            this.save_general(window, cx);
                        }
                    },
                ));
            }
        }
        self.load_knowledge(window, cx);
        self.load_ready_agents(window, cx);
    }

    /// FEN-491: which agents a project can schedule (`/v1/agents`). Read
    /// each time Settings opens; a failed read keeps the last list.
    fn load_ready_agents(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let read = cx.background_spawn(async move { worker_scope.run(board::ready_agents) }).await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Ok(agents) = read {
                    this.settings.ready_agents = Some(agents);
                    cx.notify();
                }
            });
        }));
    }


    /// FEN-483: brings the open project's knowledge list up to date. A list
    /// read in full before shows at once and asks only for what changed;
    /// otherwise it reads the first page (the page leaves its skeleton) and
    /// the rest after it. Runs when the page opens; nothing polls.
    pub(crate) fn load_knowledge(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let project = self.settings.project.clone();
        let kept = self.settings.kept.entry(project.clone()).or_default();
        if kept.busy {
            return;
        }
        if !kept.complete() {
            return self.load_knowledge_page(0, window, cx);
        }
        let Some(scope) = self.board_scope.clone() else { return };
        kept.busy = true;
        let at = kept.at;
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let read = cx
                .background_spawn({
                    let project = project.clone();
                    async move { worker_scope.run(|| board::knowledge_since(&project, at)) }
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let Some(kept) = this.settings.kept.get_mut(&project) else { return };
                kept.busy = false;
                match read.map(|page| kept.since(page)) {
                    Ok(true) => {}
                    // Something it can't place, or an older board: read it all.
                    Ok(false) => return this.load_knowledge_page(0, window, cx),
                    Err(e) if board::is_missing_route(&e) => return this.load_knowledge_page(0, window, cx),
                    // Keep showing what was read; the next open tries again.
                    Err(_) => {}
                }
                this.open_current_note(window, cx);
                cx.notify();
            });
        }));
    }

    /// Reads the list's page from `offset`, then the next one, until the
    /// last. A board without pages gets the whole list the old way.
    fn load_knowledge_page(&mut self, offset: usize, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let project = self.settings.project.clone();
        let Some(kept) = self.settings.kept.get_mut(&project) else { return };
        kept.busy = true;
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let read = cx
                .background_spawn({
                    let project = project.clone();
                    async move {
                        worker_scope.run(|| match board::knowledge_index(&project, offset) {
                            Err(e) if offset == 0 && board::is_missing_route(&e) => {
                                board::knowledge(&project).map(Err)
                            }
                            other => other.map(Ok),
                        })
                    }
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let Some(kept) = this.settings.kept.get_mut(&project) else { return };
                kept.busy = false;
                match read {
                    Ok(Ok(page)) => {
                        let next = page.next;
                        kept.page(offset, page);
                        if next != 0 {
                            this.load_knowledge_page(next, window, cx);
                        }
                    }
                    Ok(Err(list)) => kept.whole(list),
                    // The list stays as far as it got; with nothing to show,
                    // the page says so instead of a skeleton.
                    Err(_) => kept.failed = !kept.listed,
                }
                if offset == 0 {
                    this.open_current_note(window, cx);
                }
                cx.notify();
            });
        }));
    }

    /// Reads the note the reader shows, unless it is kept or on its way.
    pub(crate) fn open_current_note(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let s = &self.settings;
        let Some(kept) = s.kept.get(&s.project) else { return };
        let Some(id) = current_note(kept, s.filter, &s.concept) else { return };
        if kept.wants(&id) {
            self.open_note(id, window, cx);
        }
    }

    /// Reads one note's text and history; a failure stays with that note.
    fn open_note(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let project = self.settings.project.clone();
        let Some(kept) = self.settings.kept.get_mut(&project) else { return };
        kept.notes.insert(id.clone(), Note::Loading);
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let read = cx
                .background_spawn({
                    let (project, id) = (project.clone(), id.clone());
                    async move { worker_scope.run(|| board::knowledge_note(&project, &id)) }
                })
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Some(kept) = this.settings.kept.get_mut(&project) {
                    kept.notes.insert(id, read.map_or(Note::Failed, Note::Ready));
                    cx.notify();
                }
            });
        }));
    }

    pub(crate) fn patch_project(
        &mut self,
        change: serde_json::Value,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let id = self.settings.project.clone();
        let Some(scope) = self.board_scope.clone() else { return; };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let changed = cx
                .background_spawn(async move { worker_scope.run(|| { board::update_project(&id, change) }) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| { if this.board_scope.as_ref() != Some(&scope) { return; } match changed {
                Ok(p) => {
                    if let Some(old) = this.projects.iter_mut().find(|o| o.id == p.id) {
                        let (open, needs_you) = (old.open, old.needs_you);
                        *old = Project {
                            open,
                            needs_you,
                            ..p
                        };
                    }
                    this.refresh_now(window, cx);
                }
                Err(_) => this.say(t("try_again"), cx),
            } });
        }));
    }

    fn save_general(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let s = &self.settings;
        let value = |i: &Option<Entity<InputState>>| {
            i.as_ref()
                .map(|i| i.read(cx).value().trim().to_owned())
                .unwrap_or_default()
        };
        let mut name = value(&s.name);
        let mut description = value(&s.description);
        if let Some(project) = self.projects.iter().find(|p| p.id == s.project) {
            // Merely opening or blurring a translated default is not a rename.
            if name == project.display_name() { name = project.name.clone(); }
            if description == project.display_description() { description = project.description.clone(); }
        }
        let change = json!({
            "name": name,
            "key": value(&s.key).to_uppercase(),
            "description": description,
            "repository": value(&s.repository),
        });
        self.patch_project(change, window, cx);
    }

    pub(crate) fn project_settings(
        &mut self,
        p: &Project,
        tab: Tab,
        _window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let tabs = [
            (Tab::General, "general", "sliders"),
            (Tab::Channels, "channels", "plug"),
        ]
        .map(|(which, label, icon)| {
            let id = p.id.clone();
            h_flex()
                .id(SharedString::from(format!("tab-{which:?}")))
                .h(px(30.0))
                .w_full()
                .px(px(8.0))
                .gap(px(9.0))
                .mb(px(1.0))
                .rounded(px(7.0))
                .text_size(px(13.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_text"))
                .when(which == tab, |d| {
                    d.bg(c("f_card")).shadow(ui::selection_shadow())
                })
                .when(which != tab, |d| {
                    d.hover(|s| s.bg(c("f_line").opacity(0.5))).active(|s| s.bg(c("f_line")))
                })
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.go(Route::Settings(id.clone(), which), window, cx)
                }))
                .child(ui::icon(icon, 15.0, c("f_muted")))
                .child(t(label))
        });
        let body = match tab {
            Tab::General => self.general(p, cx).into_any_element(),
            Tab::Channels => self.channels_tab(p, cx).into_any_element(),
        };
        let heading = match tab {
            Tab::General => "general",
            Tab::Channels => "channels",
        };
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(self.page_head(p, "project_settings", cx))
            .child(
                h_flex()
                    .flex_1()
                    .min_h_0()
                    .items_stretch()
                    .child(
                        v_flex()
                            .w(px(188.0))
                            .flex_none()
                            .px(px(8.0))
                            .py(px(12.0))
                            .sep_r()
                            .children(tabs),
                    )
                    .child(
                        div()
                            .id("settings-body")
                            .flex_1()
                            .min_w_0()
                            .min_h_0()
                            .overflow_y_scroll()
                            .child(
                                v_flex()
                                    .w_full()
                                    .max_w(px(760.0))
                                    .pb(px(40.0))
                                    .px(px(28.0))
                                    .pt(px(20.0))
                                    .child(
                                        div()
                                            .mb(px(14.0))
                                            .text_size(px(17.0))
                                            .font_weight(FontWeight::MEDIUM)
                                            .child(t(heading)),
                                    )
                                    .child(body),
                            ),
                    ),
            )
    }

    /// FEN-454: opens a fixed note's text for editing.
    fn edit_knowledge(&mut self, id: String, body: &str, window: &mut Window, cx: &mut Context<Self>) {
        let body = body.trim_end().to_owned();
        let input = cx.new(|cx| {
            let mut s = TextareaState::new(window, cx).auto_grow(12, 400);
            s.set_value(body, window, cx);
            s
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        self.settings.editing = Some(Editing { id, input, saving: false, failed: false });
        cx.notify();
    }

    /// Saves the note being edited, then reads it and what changed.
    fn save_knowledge(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let project = self.settings.project.clone();
        let by = format!("human:{}", self.me);
        let Some(e) = self.settings.editing.as_mut() else { return };
        if e.saving {
            return;
        }
        let unchanged = matches!(
            self.settings.kept.get(&project).and_then(|k| k.notes.get(&e.id)),
            Some(Note::Ready(k)) if k.body.trim_end() == e.input.read(cx).value().trim_end()
        );
        if unchanged {
            self.settings.editing = None;
            cx.notify();
            return;
        }
        e.saving = true;
        e.failed = false;
        let (id, body) = (e.id.clone(), e.input.read(cx).value().to_string());
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let saved = cx
                .background_spawn(async move {
                    scope.run(|| board::rewrite_knowledge(&project, &id, &body, &by, &t("k_edited_why")))?;
                    scope.run(|| board::knowledge_note(&project, &id))
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                match saved {
                    Ok(note) => {
                        let project = this.settings.project.clone();
                        if let Some(kept) = this.settings.kept.get_mut(&project) {
                            kept.notes.insert(note.id.clone(), Note::Ready(note));
                        }
                        this.settings.editing = None;
                        this.load_knowledge(window, cx);
                    }
                    Err(_) => {
                        if let Some(e) = this.settings.editing.as_mut() {
                            e.saving = false;
                            e.failed = true;
                        }
                    }
                }
                cx.notify();
            });
        }));
    }

    /// A project's knowledge on a page of its own (FEN-211): a list beside a
    /// reader, each scrolling on its own, under the same head as Settings.
    pub(crate) fn knowledge_page(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(self.page_head(p, "knowledge", cx))
            .child(
                v_flex()
                    .id("knowledge-body")
                    .flex_1()
                    .min_w_0()
                    .min_h_0()
                    .px(px(28.0))
                    .pt(px(16.0))
                    .child(self.knowledge(cx)),
            )
    }

    /// The head of a project's Settings and Knowledge pages: back to the
    /// project, its icon and name, and what the page is.
    fn page_head(&self, p: &Project, subtitle: &str, cx: &mut Context<Self>) -> impl IntoElement {
        let back = p.id.clone();
        h_flex()
        .id("settings-head")
        .h(px(58.0))
        .flex_none()
        .px(px(18.0))
        .gap(px(11.0))
        .sep_b()
        .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
        .pl(px(18.0))
        .child(
            ui::icon_button("settings-back", "back").on_click(cx.listener(move |this, _, window, cx| {
                this.go(Route::Project(back.clone()), window, cx)
            })),
        )
        .child(ui::project_icon(p, 30.0))
        .child(
            v_flex()
                .gap(px(2.0))
                .child(
                    div()
                        .text_size(px(13.5))
                        .font_weight(FontWeight::MEDIUM)
                        .child(p.display_name()),
                )
                .child(
                    div()
                        .text_size(px(11.5))
                        .text_color(c("f_muted"))
                        .child(t(subtitle)),
                ),
        )
    }

    fn upload_project_icon(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let project = self.settings.project.clone();
        let selected = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: false,
            prompt: Some(t("upload_image").into()),
        });
        let Some(scope) = self.board_scope.clone() else { return; };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let Ok(Ok(Some(paths))) = selected.await else {
                return;
            };
            let Some(path) = paths.first() else {
                return;
            };
            let path = path.to_string_lossy().into_owned();
            let target = project.clone();
            let result = cx
                .background_spawn(async move { worker_scope.run(|| {
                    let value = crate::control::call("board.icon", json!({"path":path}))?;
                    board::update_project(&target, json!({"icon":value["icon"]}))
                }) })
                .await;
            let _ = this.update(cx, |this, cx| { if this.board_scope.as_ref() != Some(&scope) { return; } match result {
                Ok(project) => {
                    if let Some(old) = this.projects.iter_mut().find(|p| p.id == project.id) {
                        let (open, needs_you) = (old.open, old.needs_you);
                        *old = Project {
                            open,
                            needs_you,
                            ..project
                        };
                    }
                    cx.notify();
                }
                Err(error) => {
                    tracing::warn!("project icon update failed: {error:#}");
                    if this.project_id().as_deref() == Some(project.as_str()) {
                        this.say(t("try_again"), cx);
                    }
                }
            } });
        }));
    }

    fn general(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let s = &self.settings;
        let field = |label: String, hint: Option<String>, input: &Option<Entity<InputState>>| {
            let compact = hint.is_some();
            h_flex()
                .min_h(px(46.0))
                .py(px(8.0))
                .gap(px(14.0))
                .sep_t()
                .child(
                    div()
                        .w(px(150.0))
                        .flex_none()
                        .text_size(px(13.0))
                        .child(label),
                )
                .when_some(input.as_ref(), |d, i| {
                    d.child(
                        div()
                            .h(px(30.0))
                            .when(compact, |d| d.w(px(110.0)).flex_none())
                            .when(!compact, |d| d.flex_1())
                            .min_w_0()
                            .px(px(9.0))
                            .rounded(px(7.0))
                            .border_1()
                            .border_color(c("f_field"))
                            .bg(c("f_card"))
                            .flex()
                            .items_center()
                            .text_size(px(13.0))
                            .child(Input::new(i)),
                    )
                })
                .when_some(hint, |d, h| {
                    d.child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_size(px(12.0))
                            .text_color(c("f_muted"))
                            .child(h),
                    )
                })
        };
        let swatches = board::COLORS.iter().map(|color| {
            let on = p.color.eq_ignore_ascii_case(color);
            let value = color.to_string();
            let tint = crate::settings::parse_hex(color).unwrap_or(c("orange"));
            div()
                .id(SharedString::from(format!("color-{color}")))
                .size(px(18.0))
                .rounded_full()
                .bg(tint)
                .when(on, |d| {
                    d.shadow(vec![BoxShadow {
                        color: tint,
                        offset: point(px(0.0), px(0.0)),
                        blur_radius: px(0.0),
                        spread_radius: px(3.0),
                        inset: false,
                    }])
                    .border_2()
                    .border_color(c("f_card"))
                })
                .when(!on, |d| d.hover(|s| s.opacity(0.85)))
                .active(|s| s.opacity(0.7))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.patch_project(json!({"color":value,"icon":""}), window, cx)
                }))
        });
        let key = s
            .key
            .as_ref()
            .map(|k| k.read(cx).value().trim().to_uppercase())
            .filter(|k| !k.is_empty())
            .unwrap_or_else(|| p.key.clone());
        let card = || {
            v_flex()
                .bg(c("f_card"))
                .border_1()
                .border_color(c("f_line"))
                .rounded(px(11.0))
                .px(px(14.0))
                .py(px(4.0))
        };
        v_flex()
            .child(
                card()
                    .child(
                        h_flex()
                            .min_h(px(56.0))
                            .py(px(8.0))
                            .gap(px(14.0))
                            .child(
                                div()
                                    .w(px(150.0))
                                    .flex_none()
                                    .text_size(px(13.0))
                                    .child(t("icon")),
                            )
                            .child(ui::project_icon(p, 40.0))
                            .child(h_flex().gap(px(6.0)).children(swatches))
                            .child(div().flex_1())
                            .child(
                                secondary_button("upload-icon", t("upload_image"), false).on_click(
                                    cx.listener(|this, _, window, cx| {
                                        this.upload_project_icon(window, cx)
                                    }),
                                ),
                            ),
                    )
                    .child(field(t("name"), None, &s.name))
                    .child(field(
                        t("key"),
                        Some(tf("key_hint", &[("key", &key)])),
                        &s.key,
                    ))
                    .child(field(t("description"), None, &s.description))
                    .child(field(t("repository"), None, &s.repository)),
            )
            .child(
                div()
                    .mt(px(22.0))
                    .mb(px(10.0))
                    .text_size(px(13.0))
                    .font_weight(FontWeight::MEDIUM)
                    .child(t("queue")),
            )
            .child(self.dispatch_card(p, cx))
    }

    /// FEN-491: one agent for every thread, or several picked by what is
    /// left of each plan, among the ones the person ticks (#896). The
    /// choices are every agent that can start on the cloud computer.
    fn dispatch_card(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let choice = |id: SharedString, label: String, on: bool, change: serde_json::Value| {
            div()
                .id(id)
                .h(px(28.0))
                .px(px(10.0))
                .rounded(px(6.0))
                .flex()
                .items_center()
                .text_size(px(12.5))
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(on, |d| d.bg(c("f_card")).shadow(ui::selection_ring()))
                .when(!on, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                .on_click(cx.listener(move |this, _, window, cx| {
                    if !on {
                        this.patch_project(change.clone(), window, cx)
                    }
                }))
                .child(label)
        };
        let row = |label: AnyElement, control: AnyElement| {
            h_flex()
                .min_h(px(48.0))
                .gap(px(10.0))
                .child(h_flex().flex_1().min_w_0().gap(px(10.0)).text_size(px(13.0)).child(label))
                .child(control)
        };
        let single = p.single_agent();
        let pool = p.pool();
        // Every agent that can start, then any saved one that no longer can.
        let mut agents = self.settings.ready_agents.clone().unwrap_or_else(|| p.agents_on());
        for a in pool.iter().chain(single.iter()) {
            if !a.is_empty() && !agents.contains(a) {
                agents.push(a.clone());
            }
        }
        let mut rows = vec![row(
            t("dispatch").into_any_element(),
            h_flex()
                .p(px(2.0))
                .gap(px(2.0))
                .rounded(px(8.0))
                .bg(c("f_line"))
                .child(choice("dispatch-single".into(), t("dispatch_single"), single.is_some(), json!({"dispatch": "single"})))
                .child(choice("dispatch-multiple".into(), t("dispatch_multiple"), single.is_none(), json!({"dispatch": "multiple"})))
                .into_any_element(),
        )];
        if let Some(picked) = single {
            let project = p.id.clone();
            let menu_agents = agents.clone();
            let current = picked.clone();
            let picker = h_flex()
                .id("dispatch-agent")
                .h(px(28.0))
                .pl(px(9.0))
                .pr(px(7.0))
                .gap(px(7.0))
                .rounded(px(7.0))
                .border_1()
                .border_color(c("f_field"))
                .bg(c("f_card"))
                .text_size(px(12.5))
                .text_color(c("f_text"))
                .hover(|s| s.bg(ui::secondary_fill(1.0)))
                .active(|s| s.bg(ui::secondary_press()))
                .child(ui::agent_icon(&picked, 14.0))
                .child(crate::sessions::agent_name(&picked).to_string())
                .child(ui::icon("chevron", 13.0, c("f_muted")))
                .on_mouse_down(
                    MouseButton::Left,
                    cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                        cx.stop_propagation();
                        this.open_agent_menu(project.clone(), current.clone(), menu_agents.clone(), event.position, window, cx);
                    }),
                );
            rows.push(row(t("agent").into_any_element(), picker.into_any_element()));
        } else {
            for agent in agents {
                let on = pool.contains(&agent);
                // #896: never none; the last ticked one stays.
                let locked = on && pool.len() == 1;
                let change = {
                    let mut next: Vec<String> = pool.iter().filter(|a| **a != agent).cloned().collect();
                    if !on {
                        next.push(agent.clone());
                    }
                    json!({"dispatch": "multiple", "agents": next})
                };
                let mark = div()
                    .size(px(15.0))
                    .rounded(px(4.0))
                    .border_1()
                    .border_color(if on { c("orange") } else { c("f_field") })
                    .when(on, |d| d.bg(c("orange")))
                    .flex()
                    .items_center()
                    .justify_center()
                    .when(on, |d| d.child(ui::icon("check", 11.0, gpui::white())));
                let toggle = div()
                    .id(SharedString::from(format!("dispatch-pool-{agent}")))
                    .p(px(6.0))
                    .rounded_full()
                    .opacity(if locked { 0.45 } else { 1.0 })
                    .when(!locked, |d| {
                        d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())).on_click(cx.listener(
                            move |this, _, window, cx| this.patch_project(change.clone(), window, cx),
                        ))
                    })
                    .child(mark);
                rows.push(row(
                    h_flex()
                        .gap(px(9.0))
                        .child(ui::agent_icon(&agent, 16.0))
                        .child(crate::sessions::agent_name(&agent).to_string())
                        .into_any_element(),
                    toggle.into_any_element(),
                ));
            }
        }
        v_flex()
            .bg(c("f_card"))
            .border_1()
            .border_color(c("f_line"))
            .rounded(px(11.0))
            .px(px(14.0))
            .py(px(4.0))
            .children(rows.into_iter().enumerate().map(|(i, r)| r.when(i > 0, |r| r.sep_t())))
    }

    fn knowledge(&self, cx: &mut Context<Self>) -> AnyElement {
        // FEN-434: the skeleton crossfades into the page when it loads.
        // FEN-483: it leaves the skeleton with the list's first page, or
        // when the list can't be read.
        let shown = self.settings.kept.get(&self.settings.project).is_some_and(|k| k.listed || k.failed);
        let content = shown.then(|| self.knowledge_page_content(cx));
        crate::app::skeleton::reveal(
            "knowledge-reveal",
            content,
            false,
            || knowledge_skeleton().into_any_element(),
            || knowledge_bars().into_any_element(),
        )
        .flex_1()
        .min_h_0()
        .into_any_element()
    }

    fn knowledge_page_content(&self, cx: &mut Context<Self>) -> AnyElement {
        let s = &self.settings;
        let empty = Kept::default();
        let kept = s.kept.get(&s.project).unwrap_or(&empty);
        if kept.failed && kept.entries.is_empty() {
            return load_failed("knowledge-list-retry", t("k_list_failed"), cx, |this, window, cx| {
                this.load_knowledge(window, cx);
                cx.notify();
            });
        }
        let has_global = kept.entries.iter().any(|k| k.global);
        // FEN-483: the counts are the whole list's, while later pages load.
        let filters = [
            (KnowledgeFilter::All, t("all"), kept.total.max(kept.entries.len())),
            (KnowledgeFilter::Deprecated, t("k_deprecated"), kept.deprecated),
        ]
        .map(|(f, label, count)| {
            let on = s.filter == f;
            h_flex()
                .id(SharedString::from(format!("kf-{label}")))
                .h(px(24.0))
                .px(px(10.0))
                .gap(px(6.0))
                .rounded(px(12.0))
                .text_size(px(12.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(on, |d| d.bg(c("f_line")))
                .when(!on, |d| d.hover(|s| s.bg(c("f_line").opacity(0.5))).active(|s| s.bg(c("f_line"))))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.settings.filter = f;
                    this.open_current_note(window, cx);
                    cx.notify();
                }))
                .child(label)
                .child(div().text_color(c("f_muted")).child(count.to_string()))
        });
        let sections = knowledge_sections(&kept.entries, s.filter);
        let section_name = |folder: &str| match folder {
            // FEN-454: the shared taste above, then this project's own.
            GLOBAL_SECTION => t("k_global"),
            FIXED_SECTION if has_global => t("k_project_fixed"),
            FIXED_SECTION => t("k_fixed"),
            "architecture" | "runbooks" | "decisions" | "glossary" => {
                t(&format!("section_{folder}"))
            }
            other => {
                let words = other.replace(['-', '_'], " ");
                let mut chars = words.chars();
                chars
                    .next()
                    .map(|f| f.to_uppercase().collect::<String>() + chars.as_str())
                    .unwrap_or_default()
            }
        };
        let current = current_entry(&sections, &s.concept);
        let row = |k: &KnowledgeEntry| {
            let id = k.id.clone();
            let selected = current.is_some_and(|c| c.id == k.id);
            let gone = k.status == "deprecated";
            let meta = [crate::local_time::day(&k.generated_at), k.sources.join(", ")]
                .into_iter()
                .filter(|s| !s.is_empty())
                .collect::<Vec<_>>()
                .join(" · ");
            v_flex()
                .id(SharedString::from(format!("concept-{}", k.id)))
                .min_w_0()
                .px(px(9.0))
                .py(px(6.0))
                .gap(px(2.0))
                .rounded(px(8.0))
                .border_1()
                .border_color(gpui::transparent_black())
                .overflow_hidden()
                .when(selected, |d| d.bg(c("f_card")).border_color(c("f_line")))
                .when(!selected, |d| d.hover(|s| s.bg(c("f_line").opacity(0.5))).active(|s| s.bg(c("f_line"))))
                .on_click(cx.listener(move |this, _, window, cx| {
                    if this.settings.concept != id {
                        this.settings.editing = None;
                    }
                    this.settings.concept = id.clone();
                    this.open_current_note(window, cx);
                    cx.notify();
                }))
                // FEN-463: two lines ending in "…" when too long; `line_clamp`
                // alone clipped the second line mid-glyph with no ellipsis.
                .child(
                    div()
                        .text_size(px(13.0))
                        .line_height(px(18.0))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(if gone { c("f_muted") } else { c("f_text") })
                        .line_clamp(2)
                        .text_ellipsis()
                        .child(k.title.split_whitespace().collect::<Vec<_>>().join(" ")),
                )
                .when(!meta.is_empty(), |d| {
                    d.child(
                        div()
                            .text_size(px(11.0))
                            .text_color(c("f_muted"))
                            .truncate()
                            .child(meta),
                    )
                })
        };
        let editing = s.editing.as_ref();
        let concept = |k: &KnowledgeEntry| {
            let edit = editing.filter(|e| e.id == k.id);
            let note = match kept.notes.get(&k.id) {
                Some(Note::Ready(n)) => Some(Ok(n)),
                Some(Note::Failed) => Some(Err(())),
                _ => None,
            };
            // FEN-454: say where a taste note applies, in plain words,
            // instead of its stored description.
            let description = if k.global {
                t("k_global_note").to_string()
            } else if k.fixed && k.id == "TASTE" && has_global {
                t("k_project_taste_note").to_string()
            } else {
                k.description.clone()
            };
            // Agents keep the status and there is no review step, so only a
            // retired entry is marked; everything else is simply live.
            let gone = k.status == "deprecated";
            let head = v_flex()
                .gap(px(6.0))
                .child(
                    h_flex()
                        .gap(px(10.0))
                        .items_start()
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .text_size(px(18.0))
                                .line_height(px(25.0))
                                .font_weight(FontWeight::MEDIUM)
                                .child(k.title.clone()),
                        )
                        // FEN-470 (#669): the agenda is the agent's to keep.
                        .when_some(
                            note.and_then(Result::ok).filter(|_| k.fixed && k.id != board::AGENDA_DOC && edit.is_none()),
                            |d, n| {
                                let (id, body) = (n.id.clone(), n.body.clone());
                                d.child(secondary_button("knowledge-edit", t("k_edit"), false).flex_none().on_click(
                                    cx.listener(move |this, _, window, cx| this.edit_knowledge(id.clone(), &body, window, cx)),
                                ))
                            },
                        )
                        .when(gone, |d| {
                            d.child(
                                div()
                                    .mt(px(3.0))
                                    .px(px(8.0))
                                    .py(px(2.0))
                                    .rounded(px(10.0))
                                    .bg(c("f_line"))
                                    .text_size(px(11.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(c("f_muted"))
                                    .child(t("k_deprecated")),
                            )
                        }),
                )
                .when(!description.is_empty(), |d| {
                    d.child(
                        div()
                            .text_size(px(13.0))
                            .line_height(px(19.0))
                            .text_color(c("f_muted"))
                            .child(description),
                    )
                });
            let page = v_flex().w_full().max_w(px(760.0)).gap(px(14.0)).child(head);
            // FEN-483: the text and history come when the note is opened;
            // until then bars where they will be, and a note that can't be
            // read says so here alone.
            let n = match note {
                None => return page.child(note_skeleton()),
                Some(Err(())) => {
                    let id = k.id.clone();
                    return page.child(load_failed("knowledge-note-retry", t("k_open_failed"), cx, move |this, window, cx| {
                        let project = this.settings.project.clone();
                        if let Some(kept) = this.settings.kept.get_mut(&project) {
                            kept.notes.remove(&id);
                        }
                        this.open_note(id.clone(), window, cx);
                        cx.notify();
                    }));
                }
                Some(Ok(n)) => n,
            };
            let written = [sessions_actor(&n.generated_by), crate::local_time::stamp(&n.generated_at)]
                .into_iter()
                .filter(|s| !s.is_empty())
                .collect::<Vec<_>>()
                .join(" · ");
            let facts = [
                (t("written_by"), written),
                (t("based_on"), n.sources.join(" · ")),
                (t("tags"), n.tags.join(" · ")),
            ];
            page.child(
                    v_flex()
                        .pb(px(14.0))
                        .gap(px(6.0))
                        .sep_b()
                        .children(facts.into_iter().filter(|(_, v)| !v.is_empty()).map(
                            |(label, value)| {
                                h_flex()
                                    .gap(px(12.0))
                                    .items_start()
                                    .text_size(px(12.0))
                                    .child(
                                        div()
                                            .w(px(84.0))
                                            .flex_none()
                                            .text_color(c("f_muted"))
                                            .child(label),
                                    )
                                    .child(div().flex_1().min_w_0().child(value))
                            },
                        )),
                )
                .when_some(edit, |d, e| {
                    d.child(
                        v_flex()
                            .gap(px(10.0))
                            .child(
                                div()
                                    .px(px(10.0))
                                    .py(px(8.0))
                                    .rounded(px(8.0))
                                    .border_1()
                                    .border_color(c("f_field"))
                                    .bg(c("background"))
                                    .text_size(px(13.0))
                                    .child(Textarea::new(&e.input)),
                            )
                            .child(
                                h_flex()
                                    .gap(px(8.0))
                                    .child(
                                        primary_button("knowledge-save", t("save_changes").to_string())
                                            .when(e.saving, |d| d.opacity(0.6))
                                            .on_click(cx.listener(|this, _, window, cx| this.save_knowledge(window, cx))),
                                    )
                                    .child(secondary_button("knowledge-cancel", t("cancel"), false).on_click(cx.listener(
                                        |this, _, _, cx| {
                                            this.settings.editing = None;
                                            cx.notify();
                                        },
                                    )))
                                    .when(e.failed, |d| {
                                        d.child(div().text_size(px(12.0)).text_color(c("f_muted")).child(t("k_save_failed")))
                                    }),
                            ),
                    )
                })
                .when(edit.is_none() && !n.body.is_empty(), |d| {
                    d.child(
                        gpui_base::text::TextView::markdown(
                            SharedString::from(format!("knowledge-{}", n.id)),
                            n.body.clone(),
                        )
                        .plugin(crate::mermaid::MermaidPlugin)
                        .style(ui::markdown_style())
                        .text_size(px(13.5))
                        .text_color(c("f_text")),
                    )
                })
                .when(!n.changes.is_empty(), |d| d.child(knowledge_changes(&n.changes)))
        };
        v_flex()
            .flex_1()
            .min_h_0()
            .gap(px(12.0))
            .child(
                h_flex()
                    .justify_end()
                    .child(h_flex().flex_none().gap(px(4.0)).children(filters)),
            )
            .when(sections.is_empty(), |d| {
                d.child(
                    div()
                        .py(px(30.0))
                        .text_size(px(12.5))
                        .text_color(c("f_muted"))
                        .child(t("nothing_here")),
                )
            })
            .when(!sections.is_empty(), |d| {
                d.child(
                    h_flex()
                        .flex_1()
                        .min_h_0()
                        .items_stretch()
                        .sep_t()
                        .child(
                            div()
                                .id("knowledge-list")
                                .debug_selector(|| "knowledge-list".into())
                                .w(px(300.0))
                                .flex_none()
                                .h_full()
                                .pr(px(10.0))
                                .pb(px(24.0))
                                .sep_r()
                                .overflow_y_scroll()
                                .children(sections.iter().map(|(folder, list)| {
                                    v_flex()
                                        .child(
                                            h_flex()
                                                .px(px(10.0))
                                                .pt(px(14.0))
                                                .pb(px(4.0))
                                                .text_size(px(11.0))
                                                .font_weight(FontWeight::MEDIUM)
                                                .text_color(c("f_muted"))
                                                .child(div().flex_1().child(section_name(folder)))
                                                .child(list.len().to_string()),
                                        )
                                        .children(list.iter().map(|k| row(k)))
                                })),
                        )
                        .when_some(current, |d, k| {
                            d.child(
                                div()
                                    .id("knowledge-reader")
                                    .flex_1()
                                    .min_w_0()
                                    .h_full()
                                    .pl(px(28.0))
                                    .pt(px(18.0))
                                    .pb(px(40.0))
                                    .overflow_y_scroll()
                                    .child(concept(k)),
                            )
                        }),
                )
            })
            .into_any_element()
    }
}

/// The list as the page shows it (FEN-449): the shared TASTE, the project's
/// fixed notes, the known folders in a fixed order, the rest by name;
/// newest first inside a folder. The board pages it in the same order.
fn knowledge_sections(entries: &[KnowledgeEntry], filter: KnowledgeFilter) -> Vec<(String, Vec<&KnowledgeEntry>)> {
    let mut sections: Vec<(String, Vec<&KnowledgeEntry>)> = Vec::new();
    let show = |k: &KnowledgeEntry| match filter {
        KnowledgeFilter::All => true,
        KnowledgeFilter::Deprecated => k.status == "deprecated",
    };
    for k in entries.iter().filter(|k| show(k)) {
        let folder = if k.global {
            GLOBAL_SECTION.to_owned()
        } else if k.fixed {
            FIXED_SECTION.to_owned()
        } else {
            k.id.split('/').next().unwrap_or_default().to_owned()
        };
        match sections.iter_mut().find(|(f, _)| *f == folder) {
            Some((_, list)) => list.push(k),
            None => sections.push((folder, vec![k])),
        }
    }
    const ORDER: [&str; 4] = ["architecture", "decisions", "runbooks", "glossary"];
    let rank = |f: &str| {
        if f == GLOBAL_SECTION {
            0
        } else if f == FIXED_SECTION {
            1
        } else {
            2 + ORDER.iter().position(|o| *o == f).unwrap_or(ORDER.len())
        }
    };
    sections.sort_by(|(a, _), (b, _)| rank(a).cmp(&rank(b)).then_with(|| a.cmp(b)));
    // The fixed notes keep the board's order: TASTE, then AGENDA.
    for (_, list) in sections.iter_mut().filter(|(f, _)| f != FIXED_SECTION && f != GLOBAL_SECTION) {
        list.sort_by(|a, b| b.generated_at.cmp(&a.generated_at).then_with(|| a.title.cmp(&b.title)));
    }
    sections
}

/// The note the reader shows: the one picked, else the first listed.
fn current_entry<'a>(sections: &[(String, Vec<&'a KnowledgeEntry>)], picked: &str) -> Option<&'a KnowledgeEntry> {
    let mut visible = sections.iter().flat_map(|(_, l)| l.iter().copied());
    visible.clone().find(|k| k.id == picked).or_else(|| visible.next())
}

fn current_note(kept: &Kept, filter: KnowledgeFilter, picked: &str) -> Option<String> {
    current_entry(&knowledge_sections(&kept.entries, filter), picked).map(|k| k.id.clone())
}

/// FEN-483: a short muted line and a Retry, where something couldn't be
/// read (the whole list, or one note in the reader).
fn load_failed(
    id: &'static str,
    text: String,
    cx: &Context<FennecWindow>,
    retry: impl Fn(&mut FennecWindow, &mut Window, &mut Context<FennecWindow>) + 'static,
) -> AnyElement {
    h_flex()
        .debug_selector(move || id.into())
        .py(px(18.0))
        .gap(px(10.0))
        .text_size(px(12.5))
        .text_color(c("f_muted"))
        .child(text)
        .child(secondary_button(id, t("k_retry"), false).on_click(cx.listener(move |this, _, window, cx| retry(this, window, cx))))
        .into_any_element()
}

/// FEN-483: where an opened note's facts and text will be, breathing until
/// they arrive (the same bars as the page's skeleton reader).
fn note_skeleton() -> impl IntoElement {
    use crate::app::skeleton;
    crate::app::skeleton::pulse(
        "knowledge-note-skeleton",
        "background",
        v_flex()
            .gap(px(12.0))
            .pt(px(4.0))
            .child(skeleton::bar(px(260.0), 10.0))
            .child(div().h(px(6.0)))
            .children([0.92, 0.86, 0.95, 0.7, 0.88, 0.5].map(|w| div().w_full().child(skeleton::bar(relative(w), 10.0)))),
    )
}

/// The section the fixed notes (TASTE, AGENDA) are listed under.
const FIXED_SECTION: &str = "\u{0}fixed";
/// FEN-454: the section of the taste shared by all projects, above them.
const GLOBAL_SECTION: &str = "\u{0}global";

/// A note's logged edits under its text (FEN-449): when, what changed and
/// why, newest first, in the muted small type of the facts above.
fn knowledge_changes(changes: &[board::KnowledgeChange]) -> impl IntoElement {
    v_flex()
        .pt(px(14.0))
        .gap(px(8.0))
        .sep_t()
        .child(
            div()
                .text_size(px(11.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted"))
                .child(t("k_changes")),
        )
        .children(changes.iter().map(|ch| {
            let head = [
                crate::local_time::stamp(&ch.at),
                sessions_actor(&ch.by),
                ch.section.clone(),
            ]
            .into_iter()
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>()
            .join(" · ");
            v_flex()
                .gap(px(2.0))
                .text_size(px(12.0))
                .line_height(px(17.0))
                .child(div().text_color(c("f_muted")).child(head))
                .child(div().text_color(c("f_text")).child(ch.summary.clone()))
                .when(!ch.why.is_empty(), |d| {
                    d.child(div().text_color(c("f_muted")).child(ch.why.clone()))
                })
        }))
}

fn sessions_actor(value: &str) -> String {
    if value == "owner agent" {
        return t("main_owner_agent").to_string();
    }
    if let Some(person) = value.strip_prefix("human:") {
        return person.to_owned();
    }
    crate::sessions::agent_name(value.split('/').next().unwrap_or(value)).to_owned()
}


/// What the Knowledge page shows until its first load finishes: the filters,
/// the list and the reader in the same places as the real page, breathing
/// (FEN-398: the shared `skeleton` pulse, ~30 fps, not a per-frame
/// animation of the whole window).
fn knowledge_skeleton() -> impl IntoElement {
    crate::app::skeleton::pulse("knowledge-skeleton", "background", knowledge_bars()).flex_1().min_h_0()
}

/// The Knowledge page's bars, laid out as the page (`knowledge_skeleton`
/// makes them breathe).
fn knowledge_bars() -> Div {
    use crate::app::skeleton;
    let bar = |w: DefiniteLength, h: f32| skeleton::bar(w, h);
    const TITLES: [f32; 6] = [0.78, 0.62, 0.86, 0.54, 0.7, 0.6];
    let page = v_flex()
        .flex_1()
        .min_h_0()
        .gap(px(12.0))
        .child(
            h_flex()
                .justify_end()
                .gap(px(8.0))
                .child(bar(px(48.0).into(), 24.0))
                .child(bar(px(96.0).into(), 24.0)),
        )
        .child(
            h_flex()
                .flex_1()
                .min_h_0()
                .items_stretch()
                .sep_t()
                .child(
                    v_flex()
                        .w(px(300.0))
                        .flex_none()
                        .pr(px(10.0))
                        .sep_r()
                        .child(div().px(px(10.0)).pt(px(18.0)).pb(px(8.0)).child(bar(px(72.0).into(), 9.0)))
                        .children(TITLES.iter().map(|w| {
                            v_flex()
                                .px(px(10.0))
                                .py(px(9.0))
                                .gap(px(7.0))
                                .child(bar(relative(*w), 11.0))
                                .child(bar(relative(0.42), 8.0))
                        })),
                )
                .child(
                    v_flex()
                        .flex_1()
                        .min_w_0()
                        .pl(px(28.0))
                        .pt(px(22.0))
                        .gap(px(12.0))
                        .child(bar(px(320.0).into(), 16.0))
                        .child(bar(px(460.0).into(), 10.0))
                        .child(div().h(px(10.0)))
                        .children([0.92, 0.86, 0.95, 0.7, 0.88, 0.5].map(|w| {
                            div().w_full().max_w(px(760.0)).child(bar(relative(w), 10.0))
                        })),
                ),
        );
    page
}
