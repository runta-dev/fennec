//! FEN-470: the Agenda tab beside the channel, next to Sessions and
//! Triggers: the project's AGENDA.md (what the project is for, what is in
//! focus, routines, loose ends, what is not now), kept by the agent that
//! runs the project, drawn as a document (headings, lists, checkboxes;
//! KEY-n opens that thread), then its newest edits: when, by whom, which
//! section, and why, in local time. The person edits it in place: the
//! whole text in a box, saved as one logged edit; the agent sees the new
//! text on its next turn and works from it.
//!
//! #659: it is the pane's main view (first, and where the pane opens), so
//! it also lists the threads done most recently, between the document and
//! its edits.
//!
//! The tab's name is the `desktop.agenda` string, the one place to rename
//! it; `AGENDA_DOC` is the note it shows.
//!
//! It is read when the tab opens and again when the channel moves while it
//! is shown (the agent edits it as it works), never on a timer.
use super::*;
use super::{skeleton, thread_refs};

/// The knowledge note the tab shows (board.AgendaDoc).
pub(crate) const AGENDA_DOC: &str = "AGENDA";

/// How many recently done threads the tab lists.
const DONE_SHOWN: usize = 5;

/// How many of its newest edits the tab lists.
const CHANGES_SHOWN: usize = 5;

/// One project's agenda as last read, and the edit in progress.
#[derive(Default)]
pub(crate) struct Agenda {
    pub(crate) doc: Option<board::Concept>,
    pub(crate) editing: Option<Entity<TextareaState>>,
    saving: bool,
    failed: bool,
}

impl FennecWindow {
    /// The tab was picked (or the channel moved while it is shown): read
    /// the agenda again; what was read before stays on screen meanwhile.
    pub(super) fn agenda_tab_opened(&mut self, cx: &mut Context<Self>) {
        if let Some(project) = self.channel_project().map(str::to_owned) {
            self.fetch_agenda(project, cx);
        }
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
                        let same = state.doc.as_ref().is_some_and(|d| d.body == doc.body && d.changes.len() == doc.changes.len()
                            && d.changes.first().map(|c| &c.at) == doc.changes.first().map(|c| &c.at));
                        if same {
                            return;
                        }
                        state.doc = Some(doc);
                        this.load_failed.remove(&format!("agenda:{project}"));
                    }
                    // A failed first read stops the skeleton (FEN-398).
                    Err(_) if state.doc.is_none() => {
                        if !this.load_failed.insert(format!("agenda:{project}")) {
                            return;
                        }
                    }
                    Err(_) => return,
                }
                cx.notify();
            });
        }));
    }

    /// Opens the agenda's text for editing.
    fn edit_agenda(&mut self, project: &str, window: &mut Window, cx: &mut Context<Self>) {
        let Some(state) = self.agenda.get_mut(project) else { return };
        let body = state.doc.as_ref().map(|d| d.body.trim().to_owned()).unwrap_or_default();
        let input = cx.new(|cx| {
            let mut s = TextareaState::new(window, cx).auto_grow(10, 2000);
            s.set_value(body, window, cx);
            s
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        state.editing = Some(input);
        state.failed = false;
        cx.notify();
    }

    /// Saves the edited text as one logged rewrite, then shows what the
    /// board kept.
    fn save_agenda(&mut self, project: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let by = format!("human:{}", self.me);
        let Some(state) = self.agenda.get_mut(&project) else { return };
        let Some(input) = state.editing.clone() else { return };
        if state.saving {
            return;
        }
        let text = input.read(cx).value().to_string();
        if state.doc.as_ref().is_some_and(|d| d.body.trim() == text.trim()) {
            state.editing = None;
            cx.notify();
            return;
        }
        state.saving = true;
        state.failed = false;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let p = project.clone();
            let saved = cx
                .background_spawn(async move {
                    scope.run(|| board::rewrite_knowledge(&p, AGENDA_DOC, &text, &by, &t("agenda_edited_why")))?;
                    scope.run(|| board::agenda(&p))
                })
                .await;
            let _ = this.update(cx, |this, cx| {
                let state = this.agenda.entry(project).or_default();
                state.saving = false;
                match saved {
                    Ok(doc) => {
                        state.doc = Some(doc);
                        state.editing = None;
                    }
                    Err(_) => state.failed = true,
                }
                cx.notify();
            });
        }));
    }

    /// The tab's content: a skeleton until the first read, then the
    /// document (or its editor) and its newest edits.
    pub(super) fn agenda_view(&self, p: &Project, cx: &mut Context<Self>) -> AnyElement {
        let state = self.agenda.get(&p.id);
        let content = state.and_then(|s| s.doc.as_ref().map(|doc| self.agenda_doc(p, s, doc, cx)));
        skeleton::reveal(
            format!("agenda-reveal-{}", p.id),
            content,
            self.load_failed.contains(&format!("agenda:{}", p.id)),
            || skeleton::pulse("agenda-skeleton", "background", agenda_bars()).into_any_element(),
            || agenda_bars().into_any_element(),
        )
        .w_full()
        .into_any_element()
    }

    fn agenda_doc(&self, p: &Project, state: &Agenda, doc: &board::Concept, cx: &mut Context<Self>) -> AnyElement {
        let project = p.id.clone();
        let edit = state.editing.as_ref();
        let body = shown_body(&doc.body);
        let page = v_flex()
            .id("agenda")
            .debug_selector(|| "agenda".into())
            .w_full()
            .pt(px(super::SIDE_LIST_TOP))
            .px(px(6.0))
            .gap(px(14.0));
        let page = match edit {
            Some(input) => page.child(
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
                            .child(Textarea::new(input)),
                    )
                    .child(
                        h_flex()
                            .gap(px(8.0))
                            .child({
                                let project = project.clone();
                                primary_button("agenda-save", t("save_changes").to_string())
                                    .when(state.saving, |d| d.opacity(0.6))
                                    .on_click(cx.listener(move |this, _, window, cx| this.save_agenda(project.clone(), window, cx)))
                            })
                            .child({
                                let project = project.clone();
                                secondary_button("agenda-cancel", t("cancel"), false).on_click(cx.listener(move |this, _, _, cx| {
                                    if let Some(s) = this.agenda.get_mut(&project) {
                                        s.editing = None;
                                        s.failed = false;
                                    }
                                    cx.notify();
                                }))
                            })
                            .when(state.failed, |d| {
                                d.child(div().text_size(px(12.0)).text_color(c("f_muted")).child(t("k_save_failed")))
                            }),
                    ),
            ),
            None => {
                let known: HashSet<u64> = self.requests.get(&p.id).map(|l| l.iter().map(|r| r.number).collect()).unwrap_or_default();
                let on_link = {
                    let project = project.clone();
                    let this = cx.weak_entity();
                    move |url: &SharedString, window: &mut Window, cx: &mut App| match thread_refs::request_link(url) {
                        Some(n) => {
                            let project = project.clone();
                            let _ = this.update(cx, |this, cx| this.open_thread(project, n, window, cx));
                        }
                        None => cx.open_url(url),
                    }
                };
                page.child(
                    h_flex().justify_end().child({
                        let project = project.clone();
                        secondary_button("agenda-edit", t("k_edit"), false)
                            .on_click(cx.listener(move |this, _, window, cx| this.edit_agenda(&project, window, cx)))
                    }),
                )
                .child(if body.is_empty() {
                    div()
                        .id("agenda-empty")
                        .debug_selector(|| "agenda-empty".into())
                        .py(px(28.0))
                        .text_size(px(13.0))
                        .text_color(c("f_muted"))
                        .child(t("agenda_empty"))
                        .into_any_element()
                } else {
                    gpui_base::text::TextView::markdown(
                        SharedString::from(format!("agenda-{}", p.id)),
                        thread_refs::link_refs(&body, &p.key, &known),
                    )
                    .style(ui::markdown_style())
                    .text_size(px(13.5))
                    .text_color(c("f_text"))
                    .on_link_click(move |url, _, window, cx| on_link(url, window, cx))
                    .into_any_element()
                })
            }
        };
        page.when(edit.is_none(), |d| d.children(self.recently_done(p, cx)))
            .when(!doc.changes.is_empty(), |d| d.child(agenda_changes(&doc.changes)))
            .into_any_element()
    }

    /// #659: the threads done most recently, newest first, under the
    /// document: what was finished lately, big and small. A row opens its
    /// thread.
    fn recently_done(&self, p: &Project, cx: &mut Context<Self>) -> Option<AnyElement> {
        let mut done: Vec<&Request> = self.requests.get(&p.id)?.iter().filter(|r| r.resolved()).collect();
        if done.is_empty() {
            return None;
        }
        done.sort_by(|a, b| b.updated.cmp(&a.updated));
        let rows = done.into_iter().take(DONE_SHOWN).map(|r| {
            let (project, n) = (p.id.clone(), r.number);
            h_flex()
                .id(SharedString::from(format!("agenda-done-{n}")))
                .debug_selector(move || format!("agenda-done-{n}"))
                .mx(px(-6.0))
                .px(px(6.0))
                .h(px(28.0))
                .gap(px(8.0))
                .rounded(px(6.0))
                .text_size(px(12.5))
                .hover(|s| s.bg(c("f_line").opacity(0.5)))
                .active(|s| s.bg(c("f_line")))
                .on_click(cx.listener(move |this, _, window, cx| this.open_thread(project.clone(), n, window, cx)))
                .child(div().flex_none().text_color(c("f_muted")).child(format!("{}-{n}", p.key)))
                .child(div().flex_1().min_w_0().truncate().text_color(c("f_text")).child(r.title.split_whitespace().collect::<Vec<_>>().join(" ")))
                .child(div().flex_none().text_size(px(11.5)).text_color(c("f_muted")).child(crate::local_time::day(&r.updated)))
        });
        Some(
            v_flex()
                .id("agenda-done")
                .debug_selector(|| "agenda-done".into())
                .mt(px(6.0))
                .pt(px(14.0))
                .gap(px(4.0))
                .sep_t()
                .child(
                    div()
                        .pb(px(2.0))
                        .text_size(px(11.0))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(c("f_muted"))
                        .child(t("agenda_done")),
                )
                .children(rows)
                .into_any_element(),
        )
    }
}

/// What the document shows: its text without the "# Agenda" title (the tab
/// already says it) and without sections that have nothing in them yet.
pub(crate) fn shown_body(body: &str) -> String {
    let mut lines: Vec<&str> = body.trim().lines().collect();
    if lines.first().is_some_and(|l| l.starts_with("# ")) {
        lines.remove(0);
    }
    // Sections: a heading and the lines under it, up to the next heading.
    let mut out: Vec<&str> = Vec::new();
    let mut pending: Vec<&str> = Vec::new();
    let mut fence = false;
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

/// Who made an edit, in the person's words: the agent that runs the
/// project is "Fennec", a person their name, a coding agent its name.
pub(crate) fn editor(by: &str) -> String {
    match by {
        "owner agent" | "fennec" | "" => t("agenda_agent").to_string(),
        _ => match by.strip_prefix("human:") {
            Some(person) => person.to_owned(),
            None => crate::sessions::agent_name(by.split('/').next().unwrap_or(by)).to_owned(),
        },
    }
}

/// The newest edits under the document, set off by a hairline: when (local
/// time), who, which section on one muted line, why under it.
fn agenda_changes(changes: &[board::KnowledgeChange]) -> impl IntoElement {
    v_flex()
        .id("agenda-changes")
        .debug_selector(|| "agenda-changes".into())
        .mt(px(6.0))
        .pt(px(14.0))
        .gap(px(10.0))
        .sep_t()
        .child(
            div()
                .text_size(px(11.0))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted"))
                .child(t("agenda_changes")),
        )
        .children(changes.iter().take(CHANGES_SHOWN).map(|ch| {
            let head = [crate::local_time::stamp(&ch.at), editor(&ch.by), ch.section.clone()]
                .into_iter()
                .filter(|s| !s.is_empty())
                .collect::<Vec<_>>()
                .join(" · ");
            let what = if ch.why.is_empty() { ch.summary.clone() } else { ch.why.clone() };
            v_flex()
                .gap(px(2.0))
                .text_size(px(12.0))
                .line_height(px(17.0))
                .child(div().text_color(c("f_muted")).truncate().child(head))
                .when(!what.is_empty(), |d| d.child(div().text_color(c("f_text")).line_clamp(2).text_ellipsis().child(what)))
        }))
}

/// The document's place until its first read: an Edit button's slot, then
/// three sections of lines, as `agenda_doc` lays them out.
fn agenda_bars() -> Div {
    v_flex()
        .w_full()
        .pt(px(super::SIDE_LIST_TOP))
        .px(px(6.0))
        .gap(px(18.0))
        .child(h_flex().justify_end().child(skeleton::bar(px(44.0), 24.0)))
        .child(skeleton::section(13.5, 3, 0))
        .child(skeleton::section(13.5, 2, 1))
        .child(skeleton::section(13.5, 3, 2))
}

#[cfg(test)]
mod tests {
    use super::shown_body;

    #[test]
    fn the_title_and_empty_sections_are_left_out() {
        let body = "\n# Agenda\n\n## Direction\n\n- Hand work to agents (FEN-298)\n\n## Focus\n\n## Routines\n\n- [ ] CI green\n\n## Dirty work\n\n## Not now\n";
        assert_eq!(shown_body(body), "## Direction\n\n- Hand work to agents (FEN-298)\n\n## Routines\n\n- [ ] CI green");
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
}
