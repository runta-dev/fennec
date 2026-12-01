//! FEN-470: the Agenda tab beside the channel, next to Sessions and
//! Triggers: the project's AGENDA.md (what the project is for, what is in
//! focus, routines, loose ends, what is not now), kept by the agent that
//! runs the project, drawn as a document (headings, lists, checkboxes;
//! KEY-n opens that thread), then the threads done most recently and the
//! agenda's newest edits: when, by whom, which section, and why.
//!
//! #659: it is the pane's main view (first, and where the pane opens).
//! #669: it is read-only; the agent keeps it (knowledge tool), and the
//! person corrects a priority by saying so in the channel. With nothing on
//! it, one line under a thin icon, a compact block under the tabs (#693).
//! #667: times are relative ("5 min ago", "Yesterday"), in local time.
//!
//! The tab's name is the `desktop.agenda` string, the one place to rename
//! it; `board::AGENDA_DOC` is the note it shows.
//!
//! It is read when the tab opens and again when the channel moves while it
//! is shown (the agent edits it as it works), never on a timer.
use super::*;
use super::{skeleton, thread_refs};

/// How many recently done threads the tab lists.
const DONE_SHOWN: usize = 5;

/// How many of its newest edits the tab lists.
const CHANGES_SHOWN: usize = 5;

/// FEN-482 (#766): the document's text, one line of it, and how far each
/// level of a nested list steps in.
const TEXT_SIZE: f32 = 13.5;
const LINE: f32 = 20.0;
const INDENT: f32 = 20.0;

/// One project's agenda as last read.
#[derive(Default)]
pub(crate) struct Agenda {
    pub(crate) doc: Option<board::Concept>,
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
                        let same = state.doc.as_ref().is_some_and(|d| {
                            d.body == doc.body
                                && d.changes.len() == doc.changes.len()
                                && d.changes.first().map(|c| &c.at) == doc.changes.first().map(|c| &c.at)
                        });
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

    /// The tab's content: a skeleton until the first read, then the
    /// document, the threads done lately and its newest edits.
    pub(super) fn agenda_view(&self, p: &Project, cx: &mut Context<Self>) -> AnyElement {
        let state = self.agenda.get(&p.id);
        let content = state.and_then(|s| s.doc.as_ref().map(|doc| self.agenda_doc(p, doc, cx)));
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

    fn agenda_doc(&self, p: &Project, doc: &board::Concept, cx: &mut Context<Self>) -> AnyElement {
        let body = shown_body(&doc.body);
        let now = sessions::now_ms();
        let page = v_flex()
            .id("agenda")
            .debug_selector(|| "agenda".into())
            .w_full()
            .pt(px(super::SIDE_LIST_TOP))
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
                    None => cx.open_url(url),
                }
            };
            let text = |i: usize, md: &str, color: Hsla| {
                let on_link = on_link.clone();
                gpui_base::text::TextView::markdown(
                    SharedString::from(format!("agenda-{}-{i}", p.id)),
                    thread_refs::link_refs(md, &p.key, &known),
                )
                .style(ui::markdown_style().with_foreground(color).with_paragraph_gap(gpui::rems(0.)))
                .text_size(px(TEXT_SIZE))
                .line_height(px(LINE))
                .text_color(color)
                .on_link_click(move |url, _, window, cx| on_link(url, window, cx))
            };
            let mut doc_el = v_flex().id("agenda-doc").w_full().gap(px(5.0));
            for (i, block) in blocks(&body).into_iter().enumerate() {
                doc_el = doc_el.child(match block {
                    Block::Heading(h) => div()
                        .when(i > 0, |d| d.pt(px(14.0)))
                        .pb(px(2.0))
                        .text_size(px(15.0))
                        .line_height(px(22.0))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(c("f_text"))
                        .child(h)
                        .into_any_element(),
                    Block::Item { depth, check, text: md } => {
                        let (md, thread) = thread_link(&md);
                        let md = strip_refs(&md);
                        let request = thread.and_then(|n| self.requests.get(&p.id)?.iter().find(|r| r.number == n));
                        // #776: a thread's item is ticked once the thread is done.
                        let check = match (check, request) {
                            (Some(_), Some(r)) if r.resolved() => Some(true),
                            _ => check,
                        };
                        let color = if check == Some(true) { c("f_muted") } else { c("f_text") };
                        h_flex()
                            .id(SharedString::from(format!("agenda-item-{i}")))
                            .debug_selector(move || format!("agenda-item-{i}"))
                            .w_full()
                            .items_start()
                            .pl(px(depth as f32 * INDENT))
                            .gap(px(8.0))
                            .child(item_mark(i, check))
                            .child(
                                div()
                                    .id(SharedString::from(format!("agenda-text-{i}")))
                                    .debug_selector(move || format!("agenda-text-{i}"))
                                    .flex_1()
                                    .min_w_0()
                                    .child(text(i, &md, color)),
                            )
                            // #776: the whole row opens its thread; no number shown.
                            .when_some(thread, |row, n| {
                                let project = p.id.clone();
                                row.mx(px(-6.0))
                                    .px(px(6.0))
                                    .rounded(px(6.0))
                                    .cursor_pointer()
                                    .hover(|s| s.bg(c("f_line").opacity(0.5)))
                                    .active(|s| s.bg(c("f_line")))
                                    .on_click(cx.listener(move |this, _, window, cx| this.open_thread(project.clone(), n, window, cx)))
                            })
                            .into_any_element()
                    }
                    Block::Text(md) => text(i, &strip_refs(&thread_link(&md).0), c("f_text")).into_any_element(),
                });
            }
            page.child(doc_el)
        };
        page.children(self.recently_done(p, now, cx))
            .when(!doc.changes.is_empty(), |d| d.child(agenda_changes(&doc.changes, now)))
            .into_any_element()
    }

    /// #659: the threads done most recently, newest first, under the
    /// document: what was finished lately, big and small. A row opens its
    /// thread.
    fn recently_done(&self, p: &Project, now: u64, cx: &mut Context<Self>) -> Option<AnyElement> {
        let mut done: Vec<&Request> = self.requests.get(&p.id)?.iter().filter(|r| r.resolved()).collect();
        if done.is_empty() {
            return None;
        }
        done.sort_by(|a, b| sessions::rfc3339_ms(&b.updated).cmp(&sessions::rfc3339_ms(&a.updated)));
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
                .child(
                    div()
                        .flex_none()
                        .text_size(px(11.5))
                        .text_color(c("f_muted"))
                        .child(crate::local_time::relative(&r.updated, now)),
                )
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

/// #669: nothing on the agenda: a thin icon over one line, centred
/// across the pane. #693: a compact block right under the tabs (it filled
/// the pane down to Recently done, which read as a large blank), with
/// Recently done straight under it. No subtitle, no button.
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

/// An item's mark, in a gutter one line tall so it sits level with the
/// first line however far the text wraps: a thin read-only checkbox (#669:
/// the agenda isn't edited here), ticked and muted when done, or a small
/// dot for a plain bullet.
fn item_mark(i: usize, check: Option<bool>) -> impl IntoElement {
    let mark = match check {
        Some(done) => div()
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
        None => div().size(px(4.0)).rounded_full().bg(c("f_muted").opacity(0.8)).into_any_element(),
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
        .child(mark)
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

/// #775: the agenda shows no thread or message numbers: a group in
/// parentheses that holds only references ("(FEN-298, #53)", full-width
/// too) is left out, with the space before it.
pub(crate) fn strip_refs(text: &str) -> String {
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
    let mut rest = text;
    while let Some((at, open)) = rest.char_indices().find(|&(_, c)| c == '(' || c == '（') {
        let after = at + open.len_utf8();
        let close = rest[after..].char_indices().find(|&(_, c)| c == ')' || c == '）');
        let Some((len, close_char)) = close else { break };
        let inner = &rest[after..after + len];
        let end = after + len + close_char.len_utf8();
        if !inner.trim().is_empty() && inner.split([',', '，', '、', ';']).all(is_ref) {
            out.push_str(rest[..at].trim_end());
        } else {
            out.push_str(&rest[..end]);
        }
        rest = &rest[end..];
    }
    out.push_str(rest);
    out.trim_end().to_owned()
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

/// The newest edits under the document, set off by a hairline: when
/// (relative, local), who, which section on one muted line, why under it.
fn agenda_changes(changes: &[board::KnowledgeChange], now: u64) -> impl IntoElement {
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
            let head = [crate::local_time::relative(&ch.at, now), editor(&ch.by), ch.section.clone()]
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

/// The document's place until its first read: three sections of lines,
/// as `agenda_doc` lays them out.
fn agenda_bars() -> Div {
    v_flex()
        .w_full()
        .pt(px(super::SIDE_LIST_TOP))
        .px(px(6.0))
        .gap(px(18.0))
        .child(skeleton::section(13.5, 3, 0))
        .child(skeleton::section(13.5, 2, 1))
        .child(skeleton::section(13.5, 3, 2))
}

#[cfg(test)]
mod tests {
    use super::{blocks, shown_body, Block};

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
}
