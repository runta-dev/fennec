//! FEN-470: the Agenda tab beside the channel, next to Sessions and
//! Triggers: the project's AGENDA.md (what the project is for, what is in
//! focus, routines, loose ends, what is not now), kept by the agent that
//! runs the project, drawn as a document (headings, lists, checkboxes;
//! a row that stands for a thread opens it), and nothing else: #782
//! dropped the automatic list of threads done lately and the log of its
//! edits under it ("no one goes back to look at it"). A "Recently done"
//! the agent writes into AGENDA.md is a section like any other.
//!
//! #659: it is the pane's main view (first, and where the pane opens).
//! #669: it is read-only; the agent keeps it (knowledge tool), and the
//! person corrects a priority by saying so in the channel. With nothing on
//! it, one line under a thin icon, a compact block under the tabs (#693).
//!
//! The tab's name is the `desktop.agenda` string, the one place to rename
//! it; `board::AGENDA_DOC` is the note it shows.
//!
//! It is read when the tab opens and again when the channel moves while it
//! is shown (the agent edits it as it works), never on a timer.
//!
//! FEN-492 (#847): each row ends with how long ago it moved: a thread's row
//! when the thread was done (or last moved, while open), a top-level item
//! its newest thread's, and a row without a thread when its line last
//! changed in AGENDA.md (`line_times`, from the edit history). While the tab
//! is shown it is drawn again once a minute (`side_tick`), not otherwise.
use super::*;
use super::{skeleton, thread_refs};


/// FEN-482 (#766): the document's text, one line of it, and how far each
/// level of a nested list steps in.
const TEXT_SIZE: f32 = 13.5;
const LINE: f32 = 20.0;
/// A sub-item's mark starts where its parent's text does: the mark's
/// column (14) and the gap after it (8) (#796).
const INDENT: f32 = 22.0;

fn key_result_label(result: &board::AgendaKeyResult) -> &str {
    result.id.rsplit('·').next().unwrap_or(&result.id)
}

fn key_result_text(result: &board::AgendaKeyResult) -> &str {
    result.line.strip_prefix(key_result_label(result)).map(str::trim_start).unwrap_or(&result.line)
}

fn okr_fold_key(section: &str) -> String {
    format!("{section}\u{1f}OKR")
}

fn outline_label(label: String) -> impl IntoElement {
    div().flex_none().h(px(18.0)).px(px(4.0)).rounded(px(4.0))
        .border_1().border_color(c("f_line"))
        .text_size(px(10.0)).line_height(px(16.0)).font_weight(FontWeight::MEDIUM)
        .text_color(c("f_muted")).child(label)
}

/// #786: the fold control's column before a top-level item (a 20 px round
/// button, one line tall, #794, and the gap after it), kept by every item of
/// a section that has one.
const FOLD: f32 = 28.0;

/// One project's agenda as last read.
#[derive(Default)]
pub(crate) struct Agenda {
    pub(crate) doc: Option<board::Concept>,
    glide: super::glide::Shared,
    text: std::cell::RefCell<AgendaText>,
    archiving: bool,
    archive_generation: u64,
    archive_failed: bool,
    /// FEN-764: first reads failed in a row, and whether a retry waits.
    failures: usize,
    retrying: bool,
    collapse: Option<std::time::Instant>,
    heights: std::rc::Rc<std::cell::RefCell<HashMap<usize, f32>>>,
}

#[derive(Default)]
struct AgendaText {
    body: String,
    states: HashMap<(usize, String), Entity<gpui_base::text::TextViewState>>,
}

#[cfg(test)]
impl Agenda {
    pub(super) fn text_states(&self) -> Vec<(usize, Entity<gpui_base::text::TextViewState>)> {
        self.text.borrow().states.iter().map(|((i, _), state)| (*i, state.clone())).collect()
    }
}

impl FennecWindow {
    fn agenda_objectives(&self, p: &Project, section: &board::AgendaSection, cx: &mut Context<Self>) -> AnyElement {
        let fold = okr_fold_key(&section.title);
        let shown = self.agenda_open.get(&p.id).is_some_and(|open| open.contains(&fold));
        let (project, key) = (p.id.clone(), fold.clone());
        let chevron = ui::icon("chevron", 13.0, c("f_muted"));
        let heading = h_flex().w_full().items_center().gap(px(8.0))
            .child(ui::round_button("agenda-okr-fold", FOLD - 8.0)
                .debug_selector(|| "agenda-okr-fold".into())
                .on_click(cx.listener(move |this, _, _, cx| {
                    cx.stop_propagation();
                    this.toggle_agenda_item(&project, &key, cx);
                }))
                .child(if shown { chevron } else {
                    chevron.with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2)))
                }))
            .child(div().text_size(px(15.0)).font_weight(FontWeight::MEDIUM)
                .text_color(c("f_text")).child(SectionRole::Now.display_title(&section.title)));
        let mut content = v_flex().w_full().gap(px(16.0)).child(heading);
        if shown {
            for objective in &section.objectives {
                let quoted = format!("{} {}", objective.id, objective.title);
                let title = h_flex().w_full().items_center().gap(px(8.0))
                    .mx(px(-6.0)).px(px(6.0)).rounded(px(6.0))
                    .hover(|row| row.bg(c("f_line").opacity(0.5)))
                    .capture_any_mouse_down(self.roadmap_menu_handler(&quoted, cx))
                    .child(outline_label(objective.id.clone()))
                    .child(div().flex_1().min_w_0().text_size(px(14.0)).font_weight(FontWeight::MEDIUM)
                        .text_color(c("f_text")).child(objective.title.clone()));
                let mut group = v_flex().w_full().gap(px(12.0)).pb(px(16.0))
                    .border_b_1().border_color(c("f_line")).child(title);
                for result in &objective.results {
                    let text = key_result_text(result).to_owned();
                    let quoted = format!("{} {}", result.id, text);
                    let selector = format!("agenda-kr-{}", result.id);
                    let done_selector = format!("agenda-kr-done-{}", result.id);
                    let color = if result.done { c("f_muted") } else { c("f_text") };
                    let row = h_flex().id(SharedString::from(format!("agenda-kr-{}", result.id)))
                        .debug_selector(move || selector.clone())
                        .w_full().items_center().gap(px(8.0))
                        .mx(px(-6.0)).pl(px(28.0)).pr(px(6.0)).rounded(px(6.0))
                        .hover(|row| row.bg(c("f_line").opacity(0.5)))
                        .capture_any_mouse_down(self.roadmap_menu_handler(&quoted, cx))
                        .when(result.done, |row| {
                            row.child(div().id(SharedString::from(format!("agenda-kr-done-{}", result.id)))
                                .debug_selector(move || done_selector.clone())
                                .child(ui::icon("check", 12.0, c("f_muted"))))
                        })
                        .child(outline_label(key_result_label(result).to_owned()))
                        .child(div().flex_1().min_w_0().text_size(px(13.0)).line_height(px(LINE))
                            .text_color(color).child(text));
                    group = group.child(row);
                }
                content = content.child(group);
            }
        }
        content.into_any_element()
    }

    fn archive_agenda(&mut self, project: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let state = self.agenda.entry(project.clone()).or_default();
        if state.archiving { return; }
        state.archiving = true;
        state.archive_generation += 1;
        state.archive_failed = false;
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let target = project.clone();
            let result = cx.background_spawn(async move { scope.run(|| board::archive_agenda(&target)) }).await;
            match result {
                Ok(doc) => {
                    let _ = this.update(cx, |this, cx| {
                        let state = this.agenda.entry(project.clone()).or_default();
                        state.collapse = Some(std::time::Instant::now());
                        cx.notify();
                    });
                    cx.background_executor().timer(Duration::from_secs_f32(super::glide::SECONDS)).await;
                    let _ = this.update(cx, |this, cx| {
                        let state = this.agenda.entry(project.clone()).or_default();
                        state.doc = Some(doc);
                        state.archiving = false;
                        state.collapse = None;
                        state.glide = Default::default();
                        state.heights.borrow_mut().clear();
                        cx.notify();
                        this.fetch_agenda(project.clone(), cx);
                    });
                }
                Err(_) => {
                    let _ = this.update(cx, |this, cx| {
                        let state = this.agenda.entry(project).or_default();
                        state.archiving = false;
                        state.archive_failed = true;
                        cx.notify();
                    });
                }
            }
        }));
    }

    /// The tab was picked (or the channel moved while it is shown): read
    /// the agenda again; what was read before stays on screen meanwhile.
    pub(super) fn agenda_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.side_tick(cx);
        if let Some(project) = self.channel_project().map(str::to_owned) {
            self.fetch_agenda(project, cx);
        }
    }

    /// FEN-764: reads a failed agenda again after `wait`, while the tab
    /// still shows that project and it still has nothing read.
    fn retry_agenda(&mut self, project: String, wait: Duration, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(wait).await;
            let _ = this.update(cx, |this, cx| {
                if let Some(state) = this.agenda.get_mut(&project) {
                    state.retrying = false;
                }
                let shown = this.side_tab == SideTab::Agenda && !this.side_hidden && this.channel_project() == Some(project.as_str());
                if shown && this.load_failed.contains(&format!("agenda:{project}")) {
                    this.fetch_agenda(project, cx);
                }
            });
        }));
    }

    fn fetch_agenda(&mut self, project: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let generation = self.agenda.get(&project).map_or(0, |state| state.archive_generation);
        self._tasks.push(cx.spawn(async move |this, cx| {
            let p = project.clone();
            let read = cx.background_spawn(async move { scope.run(|| board::agenda(&p)) }).await;
            let _ = this.update(cx, |this, cx| {
                let state = this.agenda.entry(project.clone()).or_default();
                if state.archiving || state.archive_generation != generation { return; }
                match read {
                    Ok(doc) => {
                        state.failures = 0;
                        if state.doc.as_ref().is_some_and(|d| d.body == doc.body && d.line_times == doc.line_times) {
                            return;
                        }
                        state.doc = Some(doc);
                        this.load_failed.remove(&format!("agenda:{project}"));
                    }
                    // FEN-398 / FEN-764: a failed first read is tried again
                    // by itself (nothing else may read it again), and only
                    // a long failure stops the skeleton.
                    Err(_) if state.doc.is_none() => {
                        if !std::mem::replace(&mut state.retrying, true) {
                            let wait = super::usage_panel::retry_after(state.failures);
                            state.failures += 1;
                            this.retry_agenda(project.clone(), wait, cx);
                        }
                        if !this.read_failed(format!("agenda:{project}"), cx) {
                            return;
                        }
                    }
                    Err(_) => return,
                }
                cx.notify();
            });
        }));
    }

    /// #786: opens or folds a top-level agenda item's sub-items; kept with
    /// the window's local state.
    fn toggle_agenda_item(&mut self, project: &str, key: &str, cx: &mut Context<Self>) {
        let open = self.agenda_open.entry(project.to_owned()).or_default();
        if !open.remove(key) {
            open.insert(key.to_owned());
        }
        cx.notify();
    }

    /// Opens OKR and every top-level item that has sub-items (the `agenda-open`
    /// shot request, preview only).
    pub(super) fn open_all_agenda_items(&mut self, project: &str, cx: &mut Context<Self>) {
        let Some(doc) = self.agenda.get(project).and_then(|a| a.doc.as_ref()) else { return };
        let mut keys: Vec<String> = folds(&blocks(&shown_body(&doc.body))).into_iter().filter_map(|f| f.key).collect();
        keys.extend(doc.sections.iter().filter(|section| !section.objectives.is_empty())
            .map(|section| okr_fold_key(&section.title)));
        self.agenda_open.entry(project.to_owned()).or_default().extend(keys);
        cx.notify();
    }

    pub(super) fn open_agenda_item(&mut self, project: &str, index: usize, cx: &mut Context<Self>) {
        let Some(doc) = self.agenda.get(project).and_then(|a| a.doc.as_ref()) else { return };
        let blocks = blocks(&shown_body(&doc.body));
        let key = match blocks.get(index) {
            Some(Block::Heading(title)) if title.to_lowercase().starts_with("okr") => Some(okr_fold_key(title)),
            _ => folds(&blocks).get(index).and_then(|fold| fold.key.clone()),
        };
        let Some(key) = key else { return };
        self.agenda_open.entry(project.to_owned()).or_default().insert(key);
        cx.notify();
    }

    /// Plain markdown text of Roadmap block `index` (for preview shot requests).
    pub(super) fn agenda_item_text(&self, project: &str, index: usize) -> Option<String> {
        let doc = self.agenda.get(project)?.doc.as_ref()?;
        let key = self.projects.iter().find(|p| p.id == project).map_or("", |p| p.key.as_str());
        let blocks = blocks(&shown_body(&doc.body));
        match blocks.get(index)? {
            Block::Item { text, .. } => Some(item_thread(text, key).0),
            _ => None,
        }
    }

    /// The tab's content: a skeleton until the first read, then the
    /// document, the threads done lately and its newest edits.
    pub(super) fn agenda_view(&self, p: &Project, cx: &mut Context<Self>) -> AnyElement {
        let state = self.agenda.get(&p.id);
        let content = state.and_then(|s| s.doc.as_ref().map(|doc| self.agenda_doc(p, doc, cx)));
        skeleton::reveal(
            format!("agenda-reveal-{}", p.id),
            content,
            self.load_failed.shown(&format!("agenda:{}", p.id)),
            || skeleton::pulse("agenda-skeleton", "background", agenda_bars()).into_any_element(),
            || agenda_bars().into_any_element(),
        )
        .w_full()
        .into_any_element()
    }

    fn agenda_doc(&self, p: &Project, doc: &board::Concept, cx: &mut Context<Self>) -> AnyElement {
        let glide = self.agenda.get(&p.id).map(|state| state.glide.clone()).unwrap_or_default();
        glide.borrow_mut().frame(ui::reduce_motion() || cfg!(test), false);
        let body = shown_body(&doc.body);
        let state = self.agenda.get(&p.id);
        let archiving = state.is_some_and(|state| state.archiving);
        let archive_failed = state.is_some_and(|state| state.archive_failed);
        let collapse = state.and_then(|state| state.collapse).map(|start| {
            if ui::reduce_motion() { 1.0 } else { super::glide::CURVE.at((start.elapsed().as_secs_f32() / super::glide::SECONDS).min(1.0)) }
        });
        let heights = state.map(|state| state.heights.clone()).unwrap_or_default();
        let mut text_cache = self.agenda.get(&p.id).map(|state| state.text.borrow_mut());
        if let Some(cache) = text_cache.as_mut() {
            if cache.body != body {
                cache.body = body.clone();
                cache.states.clear();
            }
        }
        let page = v_flex()
            .id("agenda")
            .debug_selector(|| "agenda".into())
            .w_full()
            .cursor_default()
            .px(px(6.0))
            .gap(px(14.0));
        let page = if body.is_empty() {
            page.child(agenda_empty())
        } else {
            let known: HashSet<u64> = self.requests.get(&p.id).map(|l| l.iter().map(|r| r.number).collect()).unwrap_or_default();
            let on_link = {
                let project = p.id.clone();
                let this = cx.weak_entity();
                move |url: &SharedString, window: &mut Window, cx: &mut App| match thread_refs::request_link(url) {
                    Some(n) => {
                        let project = project.clone();
                        let _ = this.update(cx, |this, cx| this.open_thread(project, n, window, cx));
                    }
                    None => {
                        let handled = this.update(cx, |this, cx| this.open_file_preview(url, window, cx)).unwrap_or(false);
                        if !handled { cx.open_url(url); }
                    },
                }
            };
            let mut text = |i: usize, md: &str, color: Hsla, cx: &mut Context<Self>| {
                let on_link = on_link.clone();
                let markdown = thread_refs::link_refs(md, &p.key, &known);
                let state = text_cache.as_mut().map(|cache| {
                    cache.states.entry((i, markdown.clone())).or_insert_with(|| cx.new(|cx| gpui_base::text::TextViewState::markdown(&markdown, cx))).clone()
                }).unwrap_or_else(|| cx.new(|cx| gpui_base::text::TextViewState::markdown(&markdown, cx)));
                gpui_base::text::TextView::new(&state)
                .selectable(false)
                .style(ui::markdown_style().with_foreground(color).with_paragraph_gap(gpui::rems(0.)))
                .text_size(px(TEXT_SIZE))
                .line_height(px(LINE))
                .text_color(color)
                .on_link_click(move |url, _, window, cx| on_link(url, window, cx))
            };
            let blocks = blocks(&body);
            let mut structured = None;
            let mut structured_rows = HashMap::new();
            for (index, block) in blocks.iter().enumerate() {
                if let Block::Heading(title) = block {
                    structured = doc.sections.iter().find(|section| section.title == *title && !section.objectives.is_empty());
                }
                if let Some(section) = structured { structured_rows.insert(index, section); }
            }
            let folds = folds(&blocks);
            let requests = self.requests.get(&p.id);
            let times = row_times(
                &blocks,
                |md| {
                    let n = item_thread(md, &p.key).1?;
                    let r = requests?.iter().find(|r| r.number == n)?;
                    Some(sessions::rfc3339_ms(&r.updated)).filter(|&ms| ms > 0)
                },
                |md| Some(sessions::rfc3339_ms(doc.line_times.get(md)?)).filter(|&ms| ms > 0),
            );
            let now = sessions::now_ms();
            // #868, FEN-557 & FEN-628: display order is OKR → Working → Next → Backlog → Shipped,
            // with Shipped items sorted newest first by the times shown.
            let order = shown_order_with_sections(&blocks, &times, &doc.sections);
            let mut done = false;
            let done_rows: HashSet<usize> = blocks.iter().enumerate().filter_map(|(index, block)| {
                if let Block::Heading(title) = block {
                    done = section_role(title, &doc.sections) == SectionRole::Done;
                }
                done.then_some(index)
            }).collect();
            let first_shown = order.first().copied();
            let first_remaining = order.iter().copied().find(|index| !done_rows.contains(index));
            let mut blocks: Vec<Option<Block>> = blocks.into_iter().map(Some).collect();
            let open = self.agenda_open.get(&p.id);
            let mut doc_el = v_flex().id("agenda-doc").w_full()
                .child(super::glide::origin(&glide, p.id.clone()));
            for i in order {
                let Some(block) = blocks[i].take() else { continue };
                if let Some(section) = structured_rows.get(&i) {
                    if matches!(block, Block::Heading(_)) {
                        doc_el = doc_el.child(self.agenda_objectives(p, section, cx));
                        if !section.remainder.is_empty() {
                            doc_el = doc_el.child(text(i, &section.remainder, c("f_text"), cx));
                        }
                    }
                    continue;
                }
                let fold = &folds[i];
                // #786: sub-items stay folded until their top-level item is opened.
                if fold.under.as_ref().is_some_and(|k| !open.is_some_and(|o| o.contains(k))) {
                    continue;
                }
                let lead = if fold.gutter { FOLD } else { 0.0 };
                let heading_gap = if first_shown == Some(i) { 0.0 } else if first_remaining == Some(i) {
                    14.0 * (1.0 - collapse.unwrap_or(0.0))
                } else { 14.0 };
                let row = match block {
                    Block::Heading(h) => {
                        let title = section_role(&h, &doc.sections).display_title(&h);
                        v_flex()
                        .id(SharedString::from(format!("agenda-heading-{i}")))
                        .debug_selector(move || format!("agenda-heading-{i}"))
                        .child(div().h(px(heading_gap)).flex_none())
                        .child(h_flex()
                            .justify_between()
                            .w_full()
                            .pb(px(2.0))
                            .text_size(px(15.0))
                            .line_height(px(22.0))
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(c("f_text"))
                            .child(title)
                            .when(done_rows.contains(&i), |row| {
                                let project = p.id.clone();
                                row.child(ui::icon_button("agenda-archive", "archive")
                                    .debug_selector(|| "agenda-archive".into())
                                    .opacity(if archiving { 0.4 } else { 1.0 })
                                    .tooltip(|_, cx| cx.new(|_| ArchiveTip).into())
                                    .on_click(cx.listener(move |this, _, _, cx| this.archive_agenda(project.clone(), cx))))
                                    .when(archive_failed, |row| row.child(div().text_size(px(11.0)).text_color(c("f_muted")).child(t("agenda_archive_failed"))))
                            }))
                        .into_any_element()
                    }
                    Block::Item { depth, check, text: md } => {
                        let (md, thread) = item_thread(&md, &p.key);
                        let kr = md.strip_prefix('[').and_then(|rest| rest.split_once("] "))
                            .filter(|(tag, _)| tag.starts_with('O') && tag.contains("·KR"));
                        // #790: a sub-item shows its thread's number at its end; a top-level item doesn't.
                        let label = thread.filter(|_| depth > 0).map(|n| format!("{}-{n}", p.key));
                        let request = thread.and_then(|n| self.requests.get(&p.id)?.iter().find(|r| r.number == n));
                        let mark = item_mark_kind(check, request);
                        let color = if mark == ItemMark::Checkbox(true) { c("f_muted") } else { c("f_text") };
                        // #796: sub-items step in under their parent's text, whether or not
                        // the row is clickable (its hover inset below keeps this indent).
                        let indent = depth as f32 * INDENT + if depth > 0 { lead } else { 0.0 };
                        let fold_key = if depth == 0 { fold.key.clone() } else { None };
                        let row = h_flex()
                            .id(SharedString::from(format!("agenda-item-{i}")))
                            .debug_selector(move || format!("agenda-item-{i}"))
                            .w_full()
                            .items_start()
                            .mx(px(-6.0))
                            .pl(px(indent + 6.0))
                            .pr(px(6.0))
                            .rounded(px(6.0))
                            .gap(px(8.0))
                            .hover(|s| s.bg(c("f_line").opacity(0.5)))
                            .capture_any_mouse_down(self.roadmap_menu_handler(&md, cx))
                            .when(depth == 0 && fold.gutter, |row| {
                                row.child(match &fold.key {
                                    Some(key) => {
                                        let shown = open.is_some_and(|o| o.contains(key));
                                        let (project, key) = (p.id.clone(), key.clone());
                                        let chevron = ui::icon("chevron", 13.0, c("f_muted"));
                                        // #794: square like the app's other icon buttons (round,
                                        // one line tall), the chevron in its middle.
                                        ui::round_button(SharedString::from(format!("agenda-fold-{i}")), FOLD - 8.0)
                                            .debug_selector(move || format!("agenda-fold-{i}"))
                                            .on_click(cx.listener(move |this, _, _, cx| {
                                                cx.stop_propagation();
                                                this.toggle_agenda_item(&project, &key, cx);
                                            }))
                                            .child(if shown {
                                                chevron
                                            } else {
                                                chevron.with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2)))
                                            })
                                            .into_any_element()
                                    }
                                    None => div().flex_none().size(px(FOLD - 8.0)).into_any_element(),
                                })
                            })
                            .child(item_mark(i, mark))
                            .child(
                                h_flex()
                                    .flex_1()
                                    .min_w_0()
                                    .items_start()
                                    .flex_wrap()
                                    .gap_x(px(8.0))
                                    .child(
                                        div()
                                            .id(SharedString::from(format!("agenda-text-{i}")))
                                            .debug_selector(move || format!("agenda-text-{i}"))
                                            .flex_1()
                                            .flex_basis(px(180.0))
                                            .min_w_0()
                                            .child(h_flex().w_full().items_start().gap(px(8.0))
                                                .when_some(kr, |row, (tag, _)| row.child(div().flex_none().pt(px(2.0)).text_size(px(11.0))
                                                    .font_weight(FontWeight::MEDIUM).text_color(c("f_muted")).child(tag.to_owned())))
                                                .child(div().flex_1().min_w_0()
                                                    .child(text(i, kr.map_or(md.as_str(), |(_, title)| title), color, cx)))),
                                    )
                                    .when(label.is_some() || times[i].is_some(), |content| {
                                        content.child(
                                            h_flex()
                                                .ml_auto()
                                                .flex_none()
                                                .flex_wrap()
                                                .gap_x(px(8.0))
                                                .when_some(label, |row, label| {
                                                    row.child(
                                                        div()
                                                            .id(SharedString::from(format!("agenda-ref-{i}")))
                                                            .debug_selector(move || format!("agenda-ref-{i}"))
                                                            .flex_none()
                                                            .h(px(LINE))
                                                            .flex()
                                                            .items_center()
                                                            .whitespace_nowrap()
                                                            .text_size(px(12.5))
                                                            .text_color(c("f_muted"))
                                                            .child(label),
                                                    )
                                                })
                                                .when_some(times[i], |row, ms| {
                                                    row.child(
                                                        div()
                                                            .id(SharedString::from(format!("agenda-time-{i}")))
                                                            .debug_selector(move || format!("agenda-time-{i}"))
                                                            .flex_none()
                                                            .h(px(LINE))
                                                            .flex()
                                                            .items_center()
                                                            .whitespace_nowrap()
                                                            .text_size(px(12.0))
                                                            .text_color(c("f_muted"))
                                                            .child(crate::local_time::relative(ms, now)),
                                                    )
                                                }),
                                        )
                                    }),
                            );
                        // #776 / FEN-728: a thread row opens its thread; a foldable top-level row
                        // toggles expand/collapse with matching hover & press feedback and default cursor.
                        let row = if let Some(n) = thread {
                            let project = p.id.clone();
                            row.active(|s| s.bg(c("f_line")))
                                .on_click(cx.listener(move |this, _, window, cx| this.open_thread(project.clone(), n, window, cx)))
                        } else if let Some(key) = fold_key {
                            let project = p.id.clone();
                            row.active(|s| s.bg(c("f_line")))
                                .on_click(cx.listener(move |this, _, _, cx| this.toggle_agenda_item(&project, &key, cx)))
                        } else {
                            row
                        };
                        row.into_any_element()
                    }
                    Block::Text(md) => div()
                        .id(SharedString::from(format!("agenda-block-text-{i}")))
                        .debug_selector(move || format!("agenda-block-text-{i}"))
                        .w_full()
                        .child(text(i, &strip_refs(&thread_link(&md).0), c("f_text"), cx))
                        .into_any_element(),
                };
                let key = format!("agenda-row-{i}");
                let opacity = glide.borrow_mut().appear(&p.id, &key, super::glide::now());
                let row = div().w_full().opacity(opacity).child(row)
                    .when(opacity < 1.0, |row| row.child(canvas(|_, window, _| window.request_animation_frame(), |_, _, _, _| {}).absolute()));
                let row = row.into_any_element();
                let measured = heights.clone();
                let row = div().relative().w_full().pb(px(5.0)).child(row)
                    .when(collapse.is_none(), |row| row.child(canvas(move |bounds, _, _| {
                        measured.borrow_mut().insert(i, f32::from(bounds.size.height));
                    }, |_, _, _, _| {}).absolute().inset_0()));
                let row = if let Some(progress) = collapse.filter(|_| done_rows.contains(&i)) {
                    let height = heights.borrow().get(&i).copied().unwrap_or(25.0);
                    div().w_full().h(px(height * (1.0 - progress))).overflow_hidden().opacity(1.0 - progress)
                        .child(row.h(px(height)).flex_none())
                        .child(canvas(|_, window, _| window.request_animation_frame(), |_, _, _, _| {}).absolute())
                        .into_any_element()
                } else { row.into_any_element() };
                let row = if collapse.is_none() { super::glide::glided(&glide, key, row).into_any_element() } else { row };
                doc_el = doc_el.child(row);
            }
            page.child(doc_el)
        };
        page.into_any_element()
    }

}

struct ArchiveTip;

impl Render for ArchiveTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div().px(px(8.0)).py(px(4.0)).bg(c("f_card")).text_size(px(12.0)).child(t("agenda_archive"))
    }
}

/// #669: nothing on the agenda: a thin icon over one line, centred
/// across the pane. #693: a compact block right under the tabs (filling
/// the pane read as a large blank). No subtitle, no button.
fn agenda_empty() -> impl IntoElement {
    v_flex()
        .id("agenda-empty")
        .debug_selector(|| "agenda-empty".into())
        .w_full()
        .py(px(28.0))
        .items_center()
        .gap(px(10.0))
        .child(ui::icon("agenda", 22.0, c("f_muted").opacity(0.7)))
        .child(div().text_size(px(13.0)).text_color(c("f_muted")).child(t("agenda_empty")))
}

/// What the document shows: its text without the "# Agenda" title (the tab
/// already says it) and without sections that have nothing in them yet.
pub(crate) fn shown_body(body: &str) -> String {
    let mut lines: Vec<&str> = body.trim().lines().collect();
    if lines.first().is_some_and(|l| l.starts_with("# ")) {
        lines.remove(0);
    }
    fn heading(l: &str) -> bool {
        l.starts_with("## ") || l.starts_with("### ")
    }
    fn flush<'a>(pending: &mut Vec<&'a str>, out: &mut Vec<&'a str>) {
        let has = pending.iter().skip(1).any(|l| !l.trim().is_empty());
        if has || pending.first().is_some_and(|h| !heading(h)) {
            out.append(pending);
        }
        pending.clear();
    }
    // Sections: a heading and the lines under it, up to the next heading.
    let mut out: Vec<&str> = Vec::new();
    let mut pending: Vec<&str> = Vec::new();
    let mut fence = false;
    for l in lines {
        if l.trim_start().starts_with("```") {
            fence = !fence;
        }
        if !fence && heading(l) {
            flush(&mut pending, &mut out);
        }
        pending.push(l);
    }
    flush(&mut pending, &mut out);
    out.join("\n").trim().to_owned()
}

/// FEN-482 (#766): what the document is drawn from: section headings, list
/// items as a tree (depth, and a checkbox when the item has one), and any
/// other text as it is.
#[derive(Debug, PartialEq)]
pub(crate) enum Block {
    Heading(String),
    Item { depth: usize, check: Option<bool>, text: String },
    Text(String),
}

/// Splits what `shown_body` keeps into blocks. A list item's depth follows
/// its indent (two spaces a level by convention, any deeper indent one level
/// in); a line indented under an item without a marker continues it.
pub(crate) fn blocks(shown: &str) -> Vec<Block> {
    let mut out: Vec<Block> = Vec::new();
    let mut indents: Vec<usize> = Vec::new();
    let mut fence = false;
    let mut text_open = false;
    for line in shown.lines() {
        let trimmed = line.trim_start();
        let indent = line[..line.len() - trimmed.len()].chars().map(|c| if c == '\t' { 4 } else { 1 }).sum::<usize>();
        let starts_fence = trimmed.starts_with("```");
        if fence || starts_fence {
            if starts_fence {
                fence = !fence;
            }
            match out.last_mut() {
                Some(Block::Text(t)) if text_open => {
                    t.push('\n');
                    t.push_str(line);
                }
                _ => out.push(Block::Text(line.to_owned())),
            }
            text_open = true;
            indents.clear();
            continue;
        }
        if trimmed.is_empty() {
            text_open = false;
            continue;
        }
        if let Some(h) = line.strip_prefix("### ").or_else(|| line.strip_prefix("## ")) {
            out.push(Block::Heading(h.trim().to_owned()));
            indents.clear();
            text_open = false;
            continue;
        }
        let marker = ["- ", "* ", "+ "].iter().find_map(|m| trimmed.strip_prefix(m)).or(match trimmed {
            "-" | "*" | "+" => Some(""),
            _ => None,
        });
        if let Some(rest) = marker {
            while indents.last().is_some_and(|&top| top > indent) {
                indents.pop();
            }
            if indents.last() != Some(&indent) {
                indents.push(indent);
            }
            let (check, text) = match rest.get(..3) {
                Some("[ ]") if rest.len() == 3 || rest[3..].starts_with(' ') => (Some(false), rest[3..].trim()),
                Some("[x]" | "[X]") if rest.len() == 3 || rest[3..].starts_with(' ') => (Some(true), rest[3..].trim()),
                _ => (None, rest.trim()),
            };
            out.push(Block::Item { depth: indents.len() - 1, check, text: text.to_owned() });
            text_open = false;
            continue;
        }
        match out.last_mut() {
            Some(Block::Item { text, .. }) if indent > 0 && !indents.is_empty() => {
                text.push(' ');
                text.push_str(trimmed);
            }
            Some(Block::Text(t)) if text_open => {
                t.push('\n');
                t.push_str(line);
            }
            _ => {
                out.push(Block::Text(line.to_owned()));
                text_open = true;
                indents.clear();
            }
        }
    }
    out
}

/// FEN-630: what an agenda item's leading mark shows.
///
/// An unchecked item whose linked thread is running (`CardState::Running`)
/// shows the shared activity spinner in place of the checkbox; a checked item
/// stays ticked, a resolved thread ticks its checkbox, non-running states keep
/// the unchecked box, and plain bullets keep their dot.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum ItemMark {
    Bullet,
    Checkbox(bool),
    Running,
}

pub(crate) fn item_mark_kind(check: Option<bool>, request: Option<&Request>) -> ItemMark {
    match check {
        None => ItemMark::Bullet,
        Some(true) => ItemMark::Checkbox(true),
        Some(false) => match request {
            Some(r) if r.resolved() => ItemMark::Checkbox(true),
            Some(r) if ui::CardState::of(&r.status, &r.failure) == ui::CardState::Running => ItemMark::Running,
            _ => ItemMark::Checkbox(false),
        },
    }
}

/// An item's mark, in a gutter one line tall so it sits level with the
/// first line however far the text wraps: a thin read-only checkbox (#669:
/// the agenda isn't edited here), ticked and muted when done, the shared
/// activity spinner when its linked thread is running (FEN-630), or a small
/// dot for a plain bullet.
fn item_mark(i: usize, mark: ItemMark) -> impl IntoElement {
    let glyph = match mark {
        ItemMark::Running => div()
            .id(SharedString::from(format!("agenda-running-{i}")))
            .debug_selector(move || format!("agenda-running-{i}"))
            .size(px(ui::SPINNER_SIZE))
            .flex()
            .items_center()
            .justify_center()
            .child(super::motion_layer::spinner(SharedString::from(format!("agenda-spinner-{i}"))))
            .into_any_element(),
        ItemMark::Checkbox(done) => div()
            .size(px(12.0))
            .rounded(px(3.0))
            .border_1()
            .border_color(c("f_muted").opacity(if done { 0.0 } else { 0.7 }))
            .flex()
            .items_center()
            .justify_center()
            .when(done, |d| {
                d.bg(c("f_muted").opacity(0.55)).child(
                    div()
                        .id(SharedString::from(format!("agenda-ticked-{i}")))
                        .debug_selector(move || format!("agenda-ticked-{i}"))
                        .flex()
                        .child(ui::icon("check", 10.0, c("f_bg"))),
                )
            })
            .into_any_element(),
        ItemMark::Bullet => div().size(px(4.0)).rounded_full().bg(c("f_muted").opacity(0.8)).into_any_element(),
    };
    div()
        .id(SharedString::from(format!("agenda-mark-{i}")))
        .debug_selector(move || format!("agenda-mark-{i}"))
        .flex_none()
        .w(px(14.0))
        .h(px(LINE))
        .flex()
        .items_center()
        .justify_center()
        .child(glyph)
}

/// #786: how each block folds. `key` names a top-level item that has
/// sub-items (see `fold_key`); `under` is the top-level item a sub-item
/// belongs to; `gutter` is set on the items of a section where some
/// top-level item folds, so their marks stay in one column.
#[derive(Clone, Debug, Default, PartialEq)]
pub(crate) struct Fold {
    pub(crate) key: Option<String>,
    pub(crate) under: Option<String>,
    pub(crate) gutter: bool,
}

/// What remembers that an item is open: its section and its words (without
/// numbers or link targets), so it holds while the agent edits elsewhere.
pub(crate) fn fold_key(section: &str, md: &str) -> String {
    format!("{section}\u{1f}{}", strip_refs(&thread_link(md).0))
}

pub(crate) fn folds(blocks: &[Block]) -> Vec<Fold> {
    let mut out = vec![Fold::default(); blocks.len()];
    let mut section = "";
    let mut start = 0;
    let mut top: Option<(usize, String)> = None;
    fn finish(out: &mut [Fold], start: usize, end: usize) {
        if out[start..end].iter().any(|f| f.key.is_some()) {
            for f in &mut out[start..end] {
                f.gutter = true;
            }
        }
    }
    for (i, b) in blocks.iter().enumerate() {
        match b {
            Block::Heading(h) => {
                finish(&mut out, start, i);
                section = h.as_str();
                start = i;
                top = None;
            }
            Block::Item { depth: 0, text, .. } => top = Some((i, fold_key(section, text))),
            Block::Item { .. } => {
                if let Some((t, key)) = &top {
                    out[*t].key = Some(key.clone());
                    out[i].under = Some(key.clone());
                }
            }
            Block::Text(_) => top = None,
        }
    }
    finish(&mut out, start, blocks.len());
    out
}

/// #790: the thread an item stands for: its `thread:` link's, else the
/// first of its own KEY-n references; and its text without either.
pub(crate) fn item_thread(md: &str, key: &str) -> (String, Option<u64>) {
    let (md, link) = thread_link(md);
    let (md, refs) = split_refs(&md);
    let own = format!("{key}-");
    let thread = link.or_else(|| refs.iter().find_map(|r| r.strip_prefix(own.as_str())?.parse().ok()));
    (md, thread)
}

/// FEN-492 (#847): the time (ms) each block shows. A row with a thread
/// shows the thread's (`thread`: when it was done, or last moved), any other
/// row when its line last changed (`line`). A top-level item shows the
/// newest of its own and its sub-items' thread times, or, with no thread
/// among them, the newest of their lines' times.
pub(crate) fn row_times(
    blocks: &[Block],
    thread: impl Fn(&str) -> Option<u64>,
    line: impl Fn(&str) -> Option<u64>,
) -> Vec<Option<u64>> {
    let mut out = vec![None; blocks.len()];
    // The open top-level item: its index, newest thread time, newest line time.
    let mut top: Option<(usize, Option<u64>, Option<u64>)> = None;
    fn close(top: &mut Option<(usize, Option<u64>, Option<u64>)>, out: &mut [Option<u64>]) {
        if let Some((i, threads, lines)) = top.take() {
            out[i] = threads.or(lines);
        }
    }
    for (i, b) in blocks.iter().enumerate() {
        match b {
            Block::Item { depth: 0, text, .. } => {
                close(&mut top, &mut out);
                top = Some((i, thread(text), line(text)));
            }
            Block::Item { text, .. } => {
                let (t, l) = (thread(text), line(text));
                out[i] = t.or(l);
                if let Some((_, threads, lines)) = &mut top {
                    *threads = (*threads).max(t);
                    *lines = (*lines).max(l);
                }
            }
            _ => close(&mut top, &mut out),
        }
    }
    close(&mut top, &mut out);
    out
}

/// FEN-557: canonical roadmap section roles, mapping both current and legacy
/// AGENDA.md headings (Chinese and English) to localized titles and display order.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum SectionRole {
    Goal,
    Now,
    Working,
    Next,
    Later,
    Done,
    Other,
}

impl SectionRole {
    pub(crate) fn from_role_str(role: &str) -> Self {
        match role.trim().to_ascii_lowercase().as_str() {
            "goal" => Self::Goal,
            "now" => Self::Now,
            "working" => Self::Working,
            "next" => Self::Next,
            "later" => Self::Later,
            "done" => Self::Done,
            _ => Self::Other,
        }
    }

    pub(crate) fn from_heading(heading: &str) -> Self {
        let h = heading.trim().to_lowercase();
        if h == "okr" || h.starts_with("okr (") || h.starts_with("okr（") { return Self::Now; }
        match h.as_str() {
            "goals" | "goal" | "目标" => return Self::Goal,
            "priorities" | "当前优先级" | "now" | "现在" => return Self::Now,
            "working" | "进行中" => return Self::Working,
            "upcoming milestones" | "后续里程碑" | "next" | "接下来" => return Self::Next,
            "backlog" | "deferred" | "暂缓" | "later" | "以后" => return Self::Later,
            "shipped" | "已交付" | "recently done" | "最近完成" | "done" => return Self::Done,
            _ => {}
        }
        const LEGACY: [(&str, SectionRole); 11] = [
            ("direction", SectionRole::Goal),
            ("方向", SectionRole::Goal),
            ("what the project is for", SectionRole::Goal),
            ("focus", SectionRole::Now),
            ("重点", SectionRole::Now),
            ("焦点", SectionRole::Now),
            ("current priorities", SectionRole::Now),
            ("routines", SectionRole::Working),
            ("dirty work", SectionRole::Working),
            ("not now", SectionRole::Later),
            ("parking lot", SectionRole::Later),
        ];
        if let Some((_, role)) = LEGACY.iter().find(|(name, _)| h == *name) {
            return *role;
        }
        if let Some((_, role)) = LEGACY.iter().find(|(name, _)| h.contains(name)) {
            return *role;
        }
        Self::Other
    }

    pub(crate) fn rank(self) -> usize {
        match self {
            Self::Goal => 1,
            Self::Now => 0,
            Self::Working => 2,
            Self::Next => 3,
            Self::Later => 4,
            Self::Done => 5,
            Self::Other => 6,
        }
    }

    pub(crate) fn display_title(self, raw: &str) -> String {
        if self == Self::Now && raw.to_lowercase().starts_with("okr") { return t("agenda_section_now"); }
        match self {
            Self::Goal => t("agenda_section_goal"),
            Self::Now => t("agenda_section_now"),
            Self::Working => t("agenda_section_working"),
            Self::Next => t("agenda_section_next"),
            Self::Later => t("agenda_section_later"),
            Self::Done => t("agenda_section_done"),
            Self::Other => raw.to_owned(),
        }
    }
}

pub(crate) fn section_role(heading: &str, sections: &[board::AgendaSection]) -> SectionRole {
    let trimmed = heading.trim();
    if let Some(section) = sections.iter().find(|s| s.title.trim().eq_ignore_ascii_case(trimmed) && !s.role.is_empty()) {
        let role = SectionRole::from_role_str(&section.role);
        if role != SectionRole::Other {
            return role;
        }
    }
    SectionRole::from_heading(trimmed)
}

/// #868, FEN-557 & FEN-628: the order blocks are drawn in. Sections are ordered as
/// Goals → Priorities → Working → Next → Backlog → Shipped (unknown
/// headings after). Inside Shipped (done), top-level items go newest first by
/// the time each shows (`row_times`), and the sub-items under each too, each
/// carrying its own sub-items along; items without a time go last, keeping
/// their order. Every other section keeps the order it is written in.
pub(crate) fn shown_order(blocks: &[Block], times: &[Option<u64>]) -> Vec<usize> {
    shown_order_with_sections(blocks, times, &[])
}

pub(crate) fn shown_order_with_sections(
    blocks: &[Block],
    times: &[Option<u64>],
    sections: &[board::AgendaSection],
) -> Vec<usize> {
    // A run of items: each item at `depth` with the deeper ones under it.
    fn sorted(run: &[usize], blocks: &[Block], times: &[Option<u64>], depth: usize) -> Vec<usize> {
        let mut groups: Vec<Vec<usize>> = Vec::new();
        for &i in run {
            match &blocks[i] {
                Block::Item { depth: d, .. } if *d <= depth || groups.is_empty() => groups.push(vec![i]),
                _ => groups.last_mut().expect("a group").push(i),
            }
        }
        // Newest first; a stable sort keeps the written order among equals.
        groups.sort_by_key(|g| std::cmp::Reverse(times[g[0]]));
        groups
            .into_iter()
            .flat_map(|g| {
                let mut out = vec![g[0]];
                if depth == 0 {
                    out.extend(sorted(&g[1..], blocks, times, 1));
                } else {
                    out.extend_from_slice(&g[1..]);
                }
                out
            })
            .collect()
    }
    let mut leading: Vec<usize> = Vec::new();
    let mut groups: Vec<(usize, Vec<usize>)> = Vec::new();
    let mut i = 0;
    while i < blocks.len() && !matches!(blocks[i], Block::Heading(_)) {
        leading.push(i);
        i += 1;
    }
    while i < blocks.len() {
        let role = match &blocks[i] {
            Block::Heading(h) => section_role(h, sections),
            _ => SectionRole::Other,
        };
        let mut indices = vec![i];
        i += 1;
        while i < blocks.len() && !matches!(blocks[i], Block::Heading(_)) {
            if role == SectionRole::Done && matches!(blocks[i], Block::Item { .. }) {
                let start = i;
                while i < blocks.len() && matches!(blocks[i], Block::Item { .. }) {
                    i += 1;
                }
                indices.extend(sorted(&(start..i).collect::<Vec<_>>(), blocks, times, 0));
            } else {
                indices.push(i);
                i += 1;
            }
        }
        groups.push((role.rank(), indices));
    }
    groups.sort_by_key(|(rank, _)| *rank);
    let mut out = Vec::with_capacity(blocks.len());
    out.extend(leading);
    for (_, indices) in groups {
        out.extend(indices);
    }
    out
}

/// #776: the thread an item stands for, written `[what](thread:FEN-482)`
/// (or `thread:482`): the text with every such link left as its words, and
/// the first one's number.
pub(crate) fn thread_link(md: &str) -> (String, Option<u64>) {
    let mut out = String::with_capacity(md.len());
    let mut number = None;
    let mut rest = md;
    while let Some(at) = rest.find("](thread:") {
        let Some(open) = rest[..at].rfind('[') else { break };
        let url_start = at + "](thread:".len();
        let Some(close) = rest[url_start..].find(')') else { break };
        let target = &rest[url_start..url_start + close];
        let n = target.rsplit('-').next().and_then(|d| d.trim().parse::<u64>().ok());
        out.push_str(&rest[..open]);
        out.push_str(&rest[open + 1..at]);
        number = number.or(n);
        rest = &rest[url_start + close + 1..];
    }
    out.push_str(rest);
    (out, number)
}

/// #775: the agenda's text shows no thread or message numbers: a group in
/// parentheses that holds only references ("(FEN-298, #53)", full-width
/// too) is left out, with the space before it.
pub(crate) fn strip_refs(text: &str) -> String {
    split_refs(text).0
}

/// `strip_refs`, and the references it left out, in order (#790: a
/// sub-item's thread is one of them).
pub(crate) fn split_refs(text: &str) -> (String, Vec<String>) {
    fn is_ref(part: &str) -> bool {
        let part = part.trim();
        let digits = |d: &str| !d.is_empty() && d.chars().all(|c| c.is_ascii_digit());
        if let Some(n) = part.strip_prefix('#') {
            return digits(n);
        }
        match part.rsplit_once('-') {
            Some((key, n)) => {
                digits(n)
                    && key.chars().next().is_some_and(|c| c.is_ascii_uppercase())
                    && key.chars().all(|c| c.is_ascii_uppercase() || c.is_ascii_digit())
            }
            None => false,
        }
    }
    let mut out = String::with_capacity(text.len());
    let mut refs = Vec::new();
    let mut rest = text;
    while let Some((at, open)) = rest.char_indices().find(|&(_, c)| c == '(' || c == '（') {
        let after = at + open.len_utf8();
        let close = rest[after..].char_indices().find(|&(_, c)| c == ')' || c == '）');
        let Some((len, close_char)) = close else { break };
        let inner = &rest[after..after + len];
        let end = after + len + close_char.len_utf8();
        if !inner.trim().is_empty() && inner.split([',', '，', '、', ';']).all(is_ref) {
            out.push_str(rest[..at].trim_end());
            refs.extend(inner.split([',', '，', '、', ';']).map(|r| r.trim().to_owned()));
        } else {
            out.push_str(&rest[..end]);
        }
        rest = &rest[end..];
    }
    out.push_str(rest);
    (out.trim_end().to_owned(), refs)
}

/// The document's place until its first read: three sections of lines,
/// as `agenda_doc` lays them out.
fn agenda_bars() -> Div {
    v_flex()
        .w_full()
        .px(px(6.0))
        .gap(px(18.0))
        .child(skeleton::section(13.5, 3, 0))
        .child(skeleton::section(13.5, 2, 1))
        .child(skeleton::section(13.5, 3, 2))
}

#[cfg(test)]
mod tests {
    use super::{blocks, shown_body, Block};
    use crate::board;

    #[gpui::test]
    fn archive_collapse_endpoint_matches_the_committed_layout(cx: &mut gpui::TestAppContext) {
        archive_endpoint(cx, "fen528-collapse-first", "", 0);
    }

    #[gpui::test]
    fn archive_collapse_keeps_spacing_after_an_earlier_section(cx: &mut gpui::TestAppContext) {
        archive_endpoint(cx, "fen528-collapse-middle", "## Goal\n\n- [ ] A lasting goal\n\n", 2);
    }

    fn archive_endpoint(cx: &mut gpui::TestAppContext, project: &'static str, prefix: &str, offset: usize) {
        let before = serde_json::json!({"id":"AGENDA", "body":format!("{prefix}## Recently done\n\n- [x] Shipped\n\n## Now\n\n- [ ] Keep working\n")});
        let after = serde_json::json!({"id":"AGENDA", "body":format!("{prefix}## Recently done\n\n## Now\n\n- [ ] Keep working\n")});
        let (app, cx) = super::super::agenda_live_tests::window_with(cx, project, before);
        app.update(cx, |app, cx| {
            app.agenda.get_mut(project).unwrap().collapse = Some(std::time::Instant::now() - std::time::Duration::from_secs(1));
            cx.notify();
        });
        cx.run_until_parked();
        let endpoint = cx.debug_bounds(if offset == 0 { "agenda-item-3" } else { "agenda-item-5" }).unwrap();
        app.update(cx, |app, cx| {
            let state = app.agenda.get_mut(project).unwrap();
            assert!(state.doc.as_ref().unwrap().body.contains("Shipped"));
            state.doc = Some(serde_json::from_value(after).unwrap());
            state.collapse = None;
            state.glide = Default::default();
            state.heights.borrow_mut().clear();
            cx.notify();
        });
        cx.run_until_parked();
        let committed = cx.debug_bounds(if offset == 0 { "agenda-item-1" } else { "agenda-item-3" }).unwrap();
        assert_eq!(endpoint, committed, "removing the collapsed section must not shift the surviving row");
    }

    fn item(depth: usize, check: Option<bool>, text: &str) -> Block {
        Block::Item { depth, check, text: text.into() }
    }

    /// FEN-482 (#766): nested task lists, three levels, done and open mixed,
    /// a plain bullet, and a line that continues the item above it.
    #[test]
    fn nested_task_lists_become_a_tree() {
        let body = "## Direction\n\n- [ ] Hand work to agents (FEN-298)\n  - [x] One channel per project\n    - [ ] Its owner agent\n      follows up\n  - [ ] Review costs less\n- [X] Done at the top\n\n## Not now\n\n- Another model (#85)\n- [link](https://x)\n";
        assert_eq!(
            blocks(body),
            vec![
                Block::Heading("Direction".into()),
                item(0, Some(false), "Hand work to agents (FEN-298)"),
                item(1, Some(true), "One channel per project"),
                item(2, Some(false), "Its owner agent follows up"),
                item(1, Some(false), "Review costs less"),
                item(0, Some(true), "Done at the top"),
                Block::Heading("Not now".into()),
                item(0, None, "Another model (#85)"),
                item(0, None, "[link](https://x)"),
            ]
        );
    }

    /// #775/#776: numbers are left out and a thread link keeps its words.
    #[test]
    fn references_are_hidden_and_thread_links_read() {
        use super::{strip_refs, thread_link};
        assert_eq!(strip_refs("Hand work to agents (FEN-298, FEN-312, #53)"), "Hand work to agents");
        assert_eq!(strip_refs("Agenda\u{ff08}#648\u{3001}#650\u{ff09} view"), "Agenda view");
        assert_eq!(strip_refs("Idle CPU (about 5%) (#287)"), "Idle CPU (about 5%)");
        assert_eq!(strip_refs("Grow (FEN-263, #421, agent-native-os)"), "Grow (FEN-263, #421, agent-native-os)");
        assert_eq!(strip_refs("No refs (here"), "No refs (here");
        assert_eq!(thread_link("[Agenda shows content](thread:FEN-482)"), ("Agenda shows content".into(), Some(482)));
        assert_eq!(thread_link("Fix [it](thread:7) and [that](thread:FEN-8)"), ("Fix it and that".into(), Some(7)));
        assert_eq!(thread_link("[site](https://x) stays"), ("[site](https://x) stays".into(), None));
    }

    /// #786: a top-level item with sub-items folds them; its section keeps
    /// a column for the control, other sections don't.
    #[test]
    fn top_level_items_with_sub_items_fold() {
        use super::{fold_key, folds};
        let b = blocks("## Now\n\n- [ ] Milestone (FEN-1)\n  - [ ] Part\n    - [ ] Detail\n- [ ] Alone\n\n## Goal\n\n- Plain\n");
        let f = folds(&b);
        let key = fold_key("Now", "Milestone (FEN-1)");
        assert_eq!(key, fold_key("Now", "Milestone"), "numbers don't change the key");
        assert_eq!(f[1].key.as_deref(), Some(key.as_str()));
        assert_eq!((f[2].under.as_deref(), f[3].under.as_deref()), (Some(key.as_str()), Some(key.as_str())));
        assert_eq!(f[4].key, None, "a lone item has nothing to fold");
        assert!(f[1..5].iter().all(|f| f.gutter));
        assert!(!f[6].gutter && f[6].key.is_none(), "a plain list keeps no column");
    }

    /// FEN-492 (#847): a thread's row shows the thread's time, a top-level
    /// item its newest thread's, and rows without threads their line's.
    #[test]
    fn rows_show_their_threads_or_lines_times() {
        use super::{item_thread, row_times};
        let b = blocks("## Done\n\n- [x] Milestone\n  - [x] Part (FEN-1)\n  - [x] Other (FEN-2)\n  - [x] No thread\n- [ ] Plain\n  - [ ] Sub\n- [ ] Alone (FEN-3)\n- [ ] Unknown\n");
        let thread = |md: &str| match item_thread(md, "FEN").1? {
            1 => Some(100),
            2 => Some(300),
            3 => Some(50),
            _ => None,
        };
        let line = |md: &str| match md {
            "Milestone" => Some(900),
            "No thread" => Some(800),
            "Plain" => Some(10),
            "Sub" => Some(20),
            "Alone (FEN-3)" => Some(999),
            _ => None,
        };
        assert_eq!(
            row_times(&b, thread, line),
            vec![None, Some(300), Some(100), Some(300), Some(800), Some(20), Some(20), Some(50), None]
        );
    }

    /// #868 & FEN-557: Shipped (Recently done) moves to the bottom and reads
    /// newest first by the times shown, groups and the tickets in them alike;
    /// other sections keep their priority order.
    #[test]
    fn recently_done_reads_newest_first() {
        use super::shown_order;
        let b = blocks("## 最近完成\n\n- [x] A\n  - [x] a1\n  - [x] a2\n    - [x] a2 detail\n- [x] B\n- [x] C\n  - [x] c1\n\n## Now\n\n- [ ] Old\n- [ ] New\n");
        // 0 heading, 1 A, 2 a1, 3 a2, 4 a2 detail, 5 B, 6 C, 7 c1, 8 Now, 9 Old, 10 New
        let t = [None, Some(10), Some(5), Some(10), None, None, Some(60), Some(60), None, Some(1), Some(99)];
        assert_eq!(shown_order(&b, &t), vec![8, 9, 10, 0, 6, 7, 1, 3, 4, 2, 5]);
    }

    #[test]
    fn key_result_lines_keep_their_complete_text() {
        let result = board::AgendaKeyResult {
            id: "O3·KR2".into(),
            title: "Rescues".into(),
            line: "KR2 Rescues: 21 → at most 1, review within half a day".into(),
            current: "21".into(),
            target: "at most 1, review within half a day".into(),
            ..Default::default()
        };
        assert_eq!(super::key_result_label(&result), "KR2");
        assert_eq!(super::key_result_text(&result), "Rescues: 21 → at most 1, review within half a day");
    }

    /// FEN-557, FEN-628 & FEN-788: old and new headings in both languages map to the canonical
    /// roles, render in OKR → Working → Next → Backlog → Shipped order, and carry localized titles.
    #[test]
    fn old_and_new_headings_map_to_roadmap_roles_and_order() {
        use super::{shown_order, SectionRole};
        for (heading, want) in [
            ("目标", SectionRole::Goal), ("Goal", SectionRole::Goal), ("Goals", SectionRole::Goal), ("Direction", SectionRole::Goal),
            ("现在", SectionRole::Now), ("Now", SectionRole::Now), ("当前优先级", SectionRole::Now), ("Priorities", SectionRole::Now), ("Focus", SectionRole::Now),
            ("进行中", SectionRole::Working), ("Working", SectionRole::Working), ("Routines", SectionRole::Working), ("Dirty work", SectionRole::Working),
            ("接下来", SectionRole::Next), ("Next", SectionRole::Next), ("后续里程碑", SectionRole::Next), ("Upcoming milestones", SectionRole::Next),
            ("以后", SectionRole::Later), ("Later", SectionRole::Later), ("暂缓", SectionRole::Later), ("Backlog", SectionRole::Later), ("Deferred", SectionRole::Later), ("Not now", SectionRole::Later),
            ("最近完成", SectionRole::Done), ("Recently done", SectionRole::Done), ("已交付", SectionRole::Done), ("Shipped", SectionRole::Done),
            ("Custom", SectionRole::Other),
        ] {
            assert_eq!(SectionRole::from_heading(heading), want, "{heading}");
        }
        assert_eq!(SectionRole::from_role_str("working"), SectionRole::Working);
        assert_eq!(SectionRole::Now.display_title("OKR (12-04 → 12-17)"), "OKR");
        let b = blocks("## 目标\n- g\n## 最近完成\n- [x] d1\n- [x] d2\n## 进行中\n- [ ] w\n## 现在\n- [ ] n\n## 接下来\n- [ ] nx\n## 以后\n- l\n");
        // 0 Goal, 1 g, 2 Done, 3 d1, 4 d2, 5 Working, 6 w, 7 Now, 8 n, 9 Next, 10 nx, 11 Later, 12 l
        let t = [None, None, None, Some(10), Some(50), None, None, None, None, None, None, None, None];
        assert_eq!(shown_order(&b, &t), vec![7, 8, 0, 1, 5, 6, 9, 10, 11, 12, 2, 4, 3]);
        for (key, en, zh) in [
            ("agenda", "Roadmap", "路线图"),
            ("agenda_section_goal", "Objective drafts", "目标草案"),
            ("agenda_section_now", "OKR", "OKR"),
            ("agenda_section_working", "Working", "进行中"),
            ("agenda_section_next", "Next", "接下来"),
            ("agenda_section_later", "Backlog", "暂缓"),
            ("agenda_section_done", "Shipped", "已交付"),
            ("agenda_metrics", "Roadmap alignment", "Roadmap 对齐"),
            ("agenda_week", "This week", "本周 Roadmap"),
        ] {
            assert_eq!(crate::i18n::text_in(key, "en-US"), en, "{key} en-US");
            assert_eq!(crate::i18n::text_in(key, "zh-CN"), zh, "{key} zh-CN");
        }
    }

    /// Four-space and uneven indents still nest one level at a time, and
    /// text that is not a list stays text (code untouched).
    #[test]
    fn indents_paragraphs_and_code() {
        let body = "Intro line\nstill intro\n\n- a\n    - b\n        - c\n  - d\n\n```\n- not an item\n```";
        assert_eq!(
            blocks(body),
            vec![
                Block::Text("Intro line\nstill intro".into()),
                item(0, None, "a"),
                item(1, None, "b"),
                item(2, None, "c"),
                item(1, None, "d"),
                Block::Text("```\n- not an item\n```".into()),
            ]
        );
    }

    #[test]
    fn the_title_and_empty_sections_are_left_out() {
        let body = "\n# Agenda\n\n## Direction\n\n- Hand work to agents (FEN-298)\n\n## Focus\n\n## Routines\n\n- [ ] CI green\n\n## Dirty work\n\n## Not now\n";
        assert_eq!(shown_body(body), "## Direction\n\n- Hand work to agents (FEN-298)\n\n## Routines\n\n- [ ] CI green");
    }

    /// FEN-482: the Fennec project's agenda then: Direction, Dirty work
    /// and Not now with entries, Focus and Routines empty.
    #[test]
    fn an_agenda_without_focus_keeps_its_other_sections() {
        let body = "\n# Agenda\n\n## Direction\n\n- Lower the cost of review (#53, #150)\n\n## Focus\n\n## Routines\n\n## Dirty work\n\n- [ ] TestOverheadUnderTenMilliseconds times out at times (FEN-471)\n\n## Not now\n\n- Keep the owner agent's model (#85)\n";
        assert_eq!(
            shown_body(body),
            "## Direction\n\n- Lower the cost of review (#53, #150)\n\n## Dirty work\n\n- [ ] TestOverheadUnderTenMilliseconds times out at times (FEN-471)\n\n## Not now\n\n- Keep the owner agent's model (#85)"
        );
    }

    #[test]
    fn an_empty_agenda_shows_nothing() {
        assert_eq!(shown_body("# Agenda\n\n## Direction\n\n## Focus\n"), "");
    }

    #[test]
    fn headings_in_code_are_text() {
        let body = "## Focus\n\n```\n## not a heading\n```\n\n## Not now\n";
        assert_eq!(shown_body(body), "## Focus\n\n```\n## not a heading\n```");
    }

    /// FEN-630: unchecked items linked to a running thread show the spinner;
    /// checked items stay ticked, resolved threads tick, non-running states
    /// keep the unchecked box, and plain bullets keep their dot.
    #[test]
    fn item_mark_kind_follows_thread_status() {
        use super::{item_mark_kind, ItemMark};
        use crate::board::{Request, STALLED_FAILURE};
        let req = |status: &str, failure: &str| Request {
            number: 1,
            status: status.into(),
            failure: failure.into(),
            ..Default::default()
        };
        let working = req("working", "");
        let running = req("running", "");
        let queued = req("queued", "");
        let review = req("review", "");
        let needs_you = req("needs_you", "");
        let you = req("you", "");
        let stalled = req("needs_you", STALLED_FAILURE);
        let failed = req("failed", "");
        let resolved = req("resolved", "");

        assert_eq!(item_mark_kind(None, Some(&working)), ItemMark::Bullet);
        assert_eq!(item_mark_kind(Some(true), Some(&working)), ItemMark::Checkbox(true));
        assert_eq!(item_mark_kind(Some(false), Some(&working)), ItemMark::Running);
        assert_eq!(item_mark_kind(Some(false), Some(&running)), ItemMark::Running);
        assert_eq!(item_mark_kind(Some(false), Some(&queued)), ItemMark::Running);
        assert_eq!(item_mark_kind(Some(false), Some(&review)), ItemMark::Checkbox(false));
        assert_eq!(item_mark_kind(Some(false), Some(&needs_you)), ItemMark::Checkbox(false));
        assert_eq!(item_mark_kind(Some(false), Some(&you)), ItemMark::Checkbox(false));
        assert_eq!(item_mark_kind(Some(false), Some(&stalled)), ItemMark::Checkbox(false));
        assert_eq!(item_mark_kind(Some(false), Some(&failed)), ItemMark::Checkbox(false));
        assert_eq!(item_mark_kind(Some(false), Some(&resolved)), ItemMark::Checkbox(true));
        assert_eq!(item_mark_kind(Some(false), None), ItemMark::Checkbox(false));
    }
}
