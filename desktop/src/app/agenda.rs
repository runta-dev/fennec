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
    /// FEN-764: first reads failed in a row, and whether a retry waits.
    failures: usize,
    retrying: bool,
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
        self._tasks.push(cx.spawn(async move |this, cx| {
            let p = project.clone();
            let read = cx.background_spawn(async move { scope.run(|| board::agenda(&p)) }).await;
            let _ = this.update(cx, |this, cx| {
                let state = this.agenda.entry(project.clone()).or_default();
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

    /// Opens every top-level item that has sub-items (the `agenda-open`
    /// shot request, preview only).
    pub(super) fn open_all_agenda_items(&mut self, project: &str, cx: &mut Context<Self>) {
        let Some(doc) = self.agenda.get(project).and_then(|a| a.doc.as_ref()).cloned() else { return };
        let blocks = blocks(&shown_body(&doc.body));
        let keys: Vec<String> = folds(&blocks).into_iter().filter_map(|f| f.key).collect();
        self.agenda_open.entry(project.to_owned()).or_default().extend(keys);
        cx.notify();
    }

    pub(super) fn open_agenda_item(&mut self, project: &str, index: usize, cx: &mut Context<Self>) {
        let Some(doc) = self.agenda.get(project).and_then(|a| a.doc.as_ref()) else { return };
        let blocks = blocks(&shown_body(&doc.body));
        let Some(key) = folds(&blocks).get(index).and_then(|fold| fold.key.clone()) else { return };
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
            let blocks = if !doc.sections.is_empty() {
                blocks_from_sections(&doc.sections)
            } else {
                blocks(&body)
            };
            let requests = self.requests.get(&p.id);
            let request_for = |md: &str| {
                let n = item_thread(md, &p.key).1?;
                requests?.iter().find(|r| r.number == n)
            };
            let marks = row_marks(&blocks, &request_for);
            let times = row_times(
                &blocks,
                |md| Some(sessions::rfc3339_ms(&request_for(md)?.updated)).filter(|&ms| ms > 0),
                |md| Some(sessions::rfc3339_ms(doc.line_times.get(md)?)).filter(|&ms| ms > 0),
            );
            let now = sessions::now_ms();
            let folds = folds(&blocks);
            // FEN-926 & FEN-934: display order is Goals → Working → Next (Shipped retired);
            // Working sorts running (spinner) items first, then newest last-updated time.
            let order = shown_order_with_sections(&blocks, &marks, &times, &doc.sections);
            let first_shown = order.first().copied();
            let mut blocks: Vec<Option<Block>> = blocks.into_iter().map(Some).collect();
            let open = self.agenda_open.get(&p.id);
            let mut doc_el = v_flex().id("agenda-doc").w_full()
                .child(super::glide::origin(&glide, p.id.clone()));
            for i in order {
                let Some(block) = blocks[i].take() else { continue };
                let fold = &folds[i];
                // #786: sub-items stay folded until their top-level item is opened.
                if fold.under.as_ref().is_some_and(|k| !open.is_some_and(|o| o.contains(k))) {
                    continue;
                }
                let lead = if fold.gutter { FOLD } else { 0.0 };
                let heading_gap = if first_shown == Some(i) { 0.0 } else { 14.0 };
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
                            .child(title))
                        .into_any_element()
                    }
                    Block::Item { depth, text: md, .. } => {
                        let (md, thread) = item_thread(&md, &p.key);
                        // #790: a sub-item shows its thread's number at its end; a top-level item doesn't.
                        let label = thread.filter(|_| depth > 0).map(|n| format!("{}-{n}", p.key));
                        let mark = marks[i];
                        let color = if mark == ItemMark::Checkbox(true) { c("f_muted") } else { c("f_text") };
                        // #796: sub-items step in under their parent's text, whether or not
                        // the row is clickable (its hover inset below keeps this indent).
                        let indent = depth as f32 * INDENT + if depth > 0 { lead } else { 0.0 };
                        let fold_key = if depth == 0 { fold.key.clone() } else { None };
                        let title = SharedString::from(super::context_menu::message_content(&md).0.replace('\n', " "));
                        let tip = title.clone();
                        let row = h_flex()
                            .id(SharedString::from(format!("agenda-item-{i}")))
                            .debug_selector(move || format!("agenda-item-{i}"))
                            .w_full()
                            .items_center()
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
                                    .items_center()
                                    .gap(px(8.0))
                                    .child(
                                        div()
                                            .id(SharedString::from(format!("agenda-text-{i}")))
                                            .debug_selector(move || format!("agenda-text-{i}"))
                                            .flex_1()
                                            .min_w_0()
                                            .h(px(LINE))
                                            .truncate()
                                            .text_size(px(TEXT_SIZE))
                                            .line_height(px(LINE))
                                            .text_color(color)
                                            .tooltip(move |_, cx| cx.new(|_| AgendaTip(tip.clone())).into())
                                            .child(title),
                                    )
                                    .when(label.is_some() || times[i].is_some(), |content| {
                                        content.child(
                                            h_flex()
                                                .flex_none()
                                                .items_center()
                                                .gap(px(8.0))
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
                let row = div().relative().w_full().pb(px(5.0)).child(row).into_any_element();
                let row = super::glide::glided(&glide, key, row).into_any_element();
                doc_el = doc_el.child(row);
            }
            page.child(doc_el)
        };
        page.into_any_element()
    }

}

/// FEN-934: tooltip showing the full Roadmap item title on hover when truncated.
struct AgendaTip(SharedString);

impl Render for AgendaTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .max_w(px(360.0))
            .px(px(8.0))
            .py(px(4.0))
            .rounded(px(6.0))
            .border_1()
            .border_color(c("f_line"))
            .bg(c("f_card"))
            .text_size(px(12.0))
            .line_height(px(17.0))
            .text_color(c("f_text"))
            .child(self.0.clone())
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
            Some(r) if ui::CardState::of(&r.status, &r.failure_code) == ui::CardState::Running => ItemMark::Running,
            _ => ItemMark::Checkbox(false),
        },
    }
}

/// FEN-630 & FEN-934: the leading mark for every block. A leaf item follows
/// `item_mark_kind`; an unchecked parent item whose descendants include any
/// running item (`ItemMark::Running`) also shows `ItemMark::Running`.
pub(crate) fn row_marks<'a>(
    blocks: &[Block],
    request: impl Fn(&str) -> Option<&'a Request>,
) -> Vec<ItemMark> {
    let mut out = vec![ItemMark::Bullet; blocks.len()];
    let mut stack: Vec<(usize, usize)> = Vec::new();
    for (i, b) in blocks.iter().enumerate() {
        match b {
            Block::Item { depth, check, text } => {
                while stack.last().is_some_and(|&(d, _)| d >= *depth) {
                    stack.pop();
                }
                let mark = item_mark_kind(*check, request(text));
                out[i] = mark;
                if mark == ItemMark::Running {
                    for &(_, ancestor) in &stack {
                        if out[ancestor] == ItemMark::Checkbox(false) {
                            out[ancestor] = ItemMark::Running;
                        }
                    }
                }
                stack.push((*depth, i));
            }
            _ => stack.clear(),
        }
    }
    out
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

/// FEN-919: canonical four-section roadmap roles (Goals, Working, Next, Shipped),
/// mapping current and legacy AGENDA.md headings to localized titles and display order.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum SectionRole {
    Goal,
    Working,
    Next,
    Done,
    Other,
}

impl SectionRole {
    pub(crate) fn from_role_str(role: &str) -> Self {
        match role.trim().to_ascii_lowercase().as_str() {
            "goal" => Self::Goal,
            "working" | "now" => Self::Working,
            "next" | "later" => Self::Next,
            "done" => Self::Done,
            _ => Self::Other,
        }
    }

    pub(crate) fn rank(self) -> usize {
        match self {
            Self::Goal => 0,
            Self::Working => 1,
            Self::Next => 2,
            Self::Done => 3,
            Self::Other => 4,
        }
    }

    pub(crate) fn display_title(self, raw: &str) -> String {
        match self {
            Self::Goal => t("agenda_section_goal"),
            Self::Working => t("agenda_section_working"),
            Self::Next => t("agenda_section_next"),
            Self::Done | Self::Other => raw.to_owned(),
        }
    }
}

pub(crate) fn blocks_from_sections(sections: &[board::AgendaSection]) -> Vec<Block> {
    let mut out = Vec::new();
    for section in sections {
        if section.body.trim().is_empty() || SectionRole::from_role_str(&section.role) == SectionRole::Done {
            continue;
        }
        out.push(Block::Heading(section.title.clone()));
        out.extend(blocks(&section.body));
    }
    out
}

pub(crate) fn section_role(heading: &str, sections: &[board::AgendaSection]) -> SectionRole {
    let trimmed = heading.trim();
    sections
        .iter()
        .find(|s| s.title.trim().eq_ignore_ascii_case(trimmed) && !s.role.is_empty())
        .map(|s| SectionRole::from_role_str(&s.role))
        .unwrap_or(SectionRole::Other)
}

/// FEN-926 & FEN-934: the order blocks are drawn in. Sections are ordered as
/// Goals → Working → Next (unknown headings after; retired Shipped / Done
/// sections are omitted). Inside Working, top-level items and each item's
/// direct children sort running (spinner) items first, then newest first by
/// the time each shows (`row_times`), with untimed items last; ties keep
/// written order. Goals and Next keep their written order.
pub(crate) fn shown_order_with_sections(
    blocks: &[Block],
    marks: &[ItemMark],
    times: &[Option<u64>],
    sections: &[board::AgendaSection],
) -> Vec<usize> {
    // A run of items: each item at `depth` with the deeper ones under it.
    fn sorted(run: &[usize], blocks: &[Block], marks: &[ItemMark], times: &[Option<u64>], depth: usize) -> Vec<usize> {
        let mut groups: Vec<Vec<usize>> = Vec::new();
        for &i in run {
            match &blocks[i] {
                Block::Item { depth: d, .. } if *d <= depth || groups.is_empty() => groups.push(vec![i]),
                _ => groups.last_mut().expect("a group").push(i),
            }
        }
        // Running (spinner) first, then newest last-updated time; stable sort keeps written order among equals.
        groups.sort_by_key(|g| (marks[g[0]] != ItemMark::Running, std::cmp::Reverse(times[g[0]])));
        groups
            .into_iter()
            .flat_map(|g| {
                let mut out = vec![g[0]];
                if depth == 0 {
                    out.extend(sorted(&g[1..], blocks, marks, times, 1));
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
            if role == SectionRole::Working && matches!(blocks[i], Block::Item { .. }) {
                let start = i;
                while i < blocks.len() && matches!(blocks[i], Block::Item { .. }) {
                    i += 1;
                }
                indices.extend(sorted(&(start..i).collect::<Vec<_>>(), blocks, marks, times, 0));
            } else {
                indices.push(i);
                i += 1;
            }
        }
        // FEN-926: Shipped / Done sections are retired and omitted from Roadmap.
        if role != SectionRole::Done {
            groups.push((role.rank(), indices));
        }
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

    /// FEN-926 & FEN-938: structured section roles from the server map to the
    /// three canonical roles (Goals -> Working -> Next); retired Done sections
    /// are omitted without guessing from heading text.
    #[test]
    fn structured_roles_map_to_roadmap_roles_and_order() {
        use super::{section_role, shown_order_with_sections, SectionRole};
        use crate::board::AgendaSection;
        for (raw, want) in [
            ("goal", SectionRole::Goal),
            ("working", SectionRole::Working),
            ("now", SectionRole::Working),
            ("next", SectionRole::Next),
            ("later", SectionRole::Next),
            ("done", SectionRole::Done),
            ("", SectionRole::Other),
            ("custom", SectionRole::Other),
        ] {
            assert_eq!(SectionRole::from_role_str(raw), want, "{raw}");
        }
        let sections = vec![
            AgendaSection { title: "Goals".into(), role: "goal".into(), body: "- g".into() },
            AgendaSection { title: "Shipped".into(), role: "done".into(), body: "- [x] d1\n- [x] d2".into() },
            AgendaSection { title: "Working".into(), role: "working".into(), body: "- [ ] w".into() },
            AgendaSection { title: "Next".into(), role: "next".into(), body: "- [ ] nx".into() },
        ];
        assert_eq!(section_role("Goals", &sections), SectionRole::Goal);
        assert_eq!(section_role("Direction", &sections), SectionRole::Other);
        let b = blocks("## Goals\n- g\n## Shipped\n- [x] d1\n- [x] d2\n## Working\n- [ ] w\n## Next\n- [ ] nx\n");
        // 0 Goal, 1 g, 2 Done (omitted), 3 d1, 4 d2, 5 Working, 6 w, 7 Next, 8 nx
        let m = vec![super::ItemMark::Checkbox(false); b.len()];
        let t = [None, None, None, Some(10), Some(50), None, None, None, None];
        assert_eq!(shown_order_with_sections(&b, &m, &t, &sections), vec![0, 1, 5, 6, 7, 8]);
        for (key, en) in [
            ("agenda", "Roadmap"),
            ("agenda_section_goal", "Goals"),
            ("agenda_section_working", "Working"),
            ("agenda_section_next", "Next"),
            ("agenda_empty", "No roadmap yet"),
        ] {
            assert_eq!(crate::i18n::text_in(key, "en-US"), en, "{key} en-US");
            assert!(
                crate::i18n::text_in(key, "zh-CN").chars().any(|c| ('\u{4e00}'..='\u{9fff}').contains(&c)),
                "{key} zh-CN"
            );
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
        use crate::board::Request;
        let req = |status: &str, failure_code: &str| Request {
            number: 1,
            status: status.into(),
            failure_code: failure_code.into(),
            ..Default::default()
        };
        let working = req("working", "");
        let running = req("running", "");
        // Legacy status from old boards (FEN-332).
        let queued = req("queued", "");
        let review = req("review", "");
        let needs_you = req("needs_you", "");
        let you = req("you", "");
        let stalled = req("needs_you", "stalled");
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

    /// FEN-934: an unchecked parent with any running descendant shows the spinner,
    /// while checked parents, plain bullets, and parents with only non-running
    /// children keep their own mark.
    #[test]
    fn parent_inherits_spinner_from_running_descendants() {
        use super::{item_thread, row_marks, ItemMark};
        use crate::board::Request;
        let body = "## Working\n\n- [ ] Has running child\n  - [ ] Done child (FEN-1)\n  - [ ] Active child (FEN-2)\n- [ ] Only review child\n  - [ ] Waiting (FEN-3)\n- [x] Checked parent\n  - [ ] Active under checked (FEN-2)\n- Plain parent\n  - [ ] Active under plain (FEN-2)\n- [ ] Grandparent\n  - [ ] Mid\n    - [ ] Deep active (FEN-2)\n";
        let b = blocks(body);
        let reqs = [
            Request { number: 1, status: "resolved".into(), ..Default::default() },
            Request { number: 2, status: "working".into(), ..Default::default() },
            Request { number: 3, status: "review".into(), ..Default::default() },
        ];
        let m = row_marks(&b, |md| {
            let n = item_thread(md, "FEN").1?;
            reqs.iter().find(|r| r.number == n)
        });
        // 0 Heading, 1 parent1, 2 FEN-1, 3 FEN-2, 4 parent2, 5 FEN-3, 6 checked, 7 FEN-2, 8 plain, 9 FEN-2, 10 grandparent, 11 mid, 12 deep
        assert_eq!(m[1], ItemMark::Running, "unchecked parent with running child shows spinner");
        assert_eq!(m[2], ItemMark::Checkbox(true));
        assert_eq!(m[3], ItemMark::Running);
        assert_eq!(m[4], ItemMark::Checkbox(false), "parent with only review child stays unchecked");
        assert_eq!(m[6], ItemMark::Checkbox(true), "checked parent stays ticked");
        assert_eq!(m[8], ItemMark::Bullet, "plain bullet parent stays a bullet");
        assert_eq!(m[10], ItemMark::Running, "grandparent inherits spinner from running grandchild");
        assert_eq!(m[11], ItemMark::Running, "intermediate parent inherits spinner");
    }

    /// FEN-934: Working sorts running (spinner) items first, then remaining items
    /// newest-first by last-updated time (untimed last, ties in written order),
    /// at both top-level and child levels. Goals and Next stay in written order.
    #[test]
    fn working_sorts_running_first_then_newest_at_both_levels() {
        use super::{shown_order_with_sections, ItemMark};
        use crate::board::AgendaSection;
        let sections = vec![
            AgendaSection { title: "Goals".into(), role: "goal".into(), body: String::new() },
            AgendaSection { title: "Working".into(), role: "working".into(), body: String::new() },
            AgendaSection { title: "Next".into(), role: "next".into(), body: String::new() },
        ];
        let body = "\
## Goals
- Goal older
- Goal newer

## Working
- [ ] Older idle
  - [ ] old child
- [ ] Newer idle
  - [x] done newer
  - [ ] open older
- [ ] Running parent
  - [x] done child
  - [ ] active child
  - [ ] review child
- [ ] Untimed idle

## Next
- [ ] Next first
- [ ] Next second
";
        let b = blocks(body);
        // 0 Goals, 1 Goal older, 2 Goal newer
        // 3 Working
        // 4 Older idle, 5 old child
        // 6 Newer idle, 7 done newer, 8 open older
        // 9 Running parent, 10 done child, 11 active child, 12 review child
        // 13 Untimed idle
        // 14 Next, 15 Next first, 16 Next second
        let mut m = vec![ItemMark::Checkbox(false); b.len()];
        m[7] = ItemMark::Checkbox(true);
        m[9] = ItemMark::Running;
        m[10] = ItemMark::Checkbox(true);
        m[11] = ItemMark::Running;
        let t = [
            None, Some(10), Some(90),
            None,
            Some(100), Some(100),
            Some(300), Some(300), Some(200),
            Some(50), Some(40), Some(50), Some(250),
            None,
            None, Some(10), Some(90),
        ];
        assert_eq!(
            shown_order_with_sections(&b, &m, &t, &sections),
            vec![
                0, 1, 2,
                3,
                9, 11, 12, 10,
                6, 7, 8,
                4, 5,
                13,
                14, 15, 16,
            ]
        );
    }
}
