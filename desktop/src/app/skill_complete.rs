//! FEN-260: `$` completion in the New Request box. Typing `$` lists the
//! skills the picked agent can load on the cloud computer (`GET /v1/skills`),
//! the project's own included. Text after it narrows by name, then by
//! description. ↑/↓ choose, Enter or Tab insert `$name `, and Esc hides the
//! list until the next `$`. Codex reads `$name` itself; the board's prompt
//! asks every other agent to load the skills named this way.
//!
//! FEN-271: the thread's Reply box ("Message the agent") offers the same
//! list, for the agent that works on the request, opening above the box.
//! The cloud asks Claude Code and Codex for their own lists, so
//! built-in, personal, plugin and project skills all show, labelled by where
//! they come from. While the list loads, or when the agent has none, a note
//! row says so instead of `$` doing nothing.
use super::*;
use super::ref_complete::RefKey;
use crate::board::SkillOption;
use std::ops::Range;
use std::time::{Duration, Instant};

/// Suggestions shown at once.
const SHOWN: usize = 8;
/// Skill names are short; a longer run after `$` is something else.
const MAX_QUERY: usize = 60;
/// A list is read again from the cloud after this long.
const STALE: Duration = Duration::from_secs(60);

/// The `$query` the caret is in: the byte offset of its `$` and the text
/// typed after it. None when the `$` follows an ASCII word, `$`, `\` or `/`
/// (`a$b`, `$$`, `\$`), or the text after it can't be part of a skill name
/// (`$5`, `$ `, `${`).
pub(super) fn skill_query(text: &str, cursor: usize) -> Option<(usize, &str)> {
    let before = text.get(..cursor)?;
    let dollar = before.rfind('$')?;
    let query = &before[dollar + 1..];
    if query.chars().count() > MAX_QUERY
        || !query
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | ':' | '.'))
        || query.starts_with(|c: char| !c.is_ascii_alphabetic())
    {
        return None;
    }
    match before[..dollar].chars().next_back() {
        Some(c) if c.is_ascii_alphanumeric() || matches!(c, '_' | '$' | '\\' | '/' | '-') => None,
        _ => Some((dollar, query)),
    }
}

/// The skills matching `query`: names starting with it, then names
/// containing it, then descriptions containing it, alphabetical in each
/// group (the cloud sends them sorted).
pub(super) fn skill_candidates<'a>(list: &'a [SkillOption], query: &str) -> Vec<&'a SkillOption> {
    let q = query.to_lowercase();
    let rank = |s: &SkillOption| -> Option<u8> {
        let name = s.name.to_lowercase();
        if name.starts_with(&q) {
            Some(0)
        } else if name.contains(&q) {
            Some(1)
        } else if s.description.to_lowercase().contains(&q) {
            Some(2)
        } else {
            None
        }
    };
    let mut rows: Vec<(u8, &SkillOption)> = list.iter().filter_map(|s| Some((rank(s)?, s))).collect();
    rows.sort_by_key(|r| r.0);
    rows.truncate(SHOWN);
    rows.into_iter().map(|(_, s)| s).collect()
}

/// What a picked skill becomes: `$name`, plus a space unless one follows.
pub(super) fn skill_insert(name: &str, after: &str) -> String {
    let space = if after.starts_with(char::is_whitespace) { "" } else { " " };
    format!("${name}{space}")
}

/// The text box a `$` list belongs to.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum SkillBox {
    /// The New Request box.
    Composer,
    /// The open thread's Reply box.
    Reply,
}

/// Skills read from the cloud, per (agent, project).
#[derive(Default)]
pub(crate) struct SkillLists {
    lists: HashMap<(String, String), (Instant, Vec<SkillOption>)>,
    loading: std::collections::HashSet<(String, String)>,
    /// Lists that could not be read: said so, not shown as "no skills".
    failed: std::collections::HashSet<(String, String)>,
    /// The highlighted suggestion.
    pub pick: usize,
    /// The `$` whose suggestions Esc hid, and its box.
    pub closed: Option<(SkillBox, usize)>,
}

/// The open suggestion list.
pub(super) struct SkillMenu {
    which: SkillBox,
    /// The `$query` text to replace.
    range: Range<usize>,
    rows: Vec<SkillOption>,
    /// Shown instead of rows: the list is loading, or the agent has none.
    note: Option<&'static str>,
}

/// The label after a skill: where it comes from.
fn source_label(source: &str) -> Option<&'static str> {
    match source {
        "project" => Some("skill_project"),
        "built-in" => Some("skill_builtin"),
        "plugin" => Some("skill_plugin"),
        "user" => Some("skill_user"),
        _ => None,
    }
}

impl FennecWindow {
    fn skill_input(&self, which: SkillBox) -> &Entity<TextareaState> {
        match which {
            SkillBox::Composer => &self.composer,
            SkillBox::Reply => &self.reply,
        }
    }

    /// The focused box and the (agent, project) its skills are read for:
    /// the picked agent in the New Request box, the request's own agent in
    /// the Reply box.
    fn skill_target(&self, window: &Window, cx: &App) -> Option<(SkillBox, (String, String))> {
        let project = self.project_id()?;
        if self.composer.read(cx).focus_handle(cx).is_focused(window) {
            return Some((SkillBox::Composer, (self.agent_choice().agent, project)));
        }
        if self.reply.read(cx).focus_handle(cx).is_focused(window) {
            let n = self.open?;
            let agent = self
                .requests
                .get(&project)
                .and_then(|list| list.iter().find(|r| r.number == n))
                .map(|r| r.agent.clone())
                .filter(|a| !a.is_empty())
                .unwrap_or_else(|| self.agent_choice().agent);
            return Some((SkillBox::Reply, (agent, project)));
        }
        None
    }

    /// The list for the caret's `$query` in the focused box.
    pub(super) fn skill_menu(&self, window: &Window, cx: &App) -> Option<SkillMenu> {
        let (which, key) = self.skill_target(window, cx)?;
        let state = self.skill_input(which).read(cx);
        let range = state.selected_range();
        if !range.is_empty() {
            return None;
        }
        let text = state.value();
        let (dollar, query) = skill_query(&text, range.end)?;
        if self.skills.closed == Some((which, dollar)) {
            return None;
        }
        let range = dollar..range.end;
        let Some((_, list)) = self.skills.lists.get(&key) else {
            return self
                .skills
                .loading
                .contains(&key)
                .then(|| SkillMenu { which, range, rows: Vec::new(), note: Some("skill_loading") });
        };
        if list.is_empty() {
            let note = if self.skills.failed.contains(&key) { "skill_failed" } else { "skill_none" };
            return Some(SkillMenu { which, range, rows: Vec::new(), note: Some(note) });
        }
        let rows: Vec<_> = skill_candidates(list, query).into_iter().cloned().collect();
        if rows.is_empty() {
            return None;
        }
        Some(SkillMenu { which, range, rows, note: None })
    }

    /// After the New Request or Reply box changed: read the agent's skills
    /// when the caret is in a `$query` and no recent list is at hand.
    pub(super) fn skills_on_change(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.skills.pick = 0;
        let Some((which, key)) = self.skill_target(window, cx) else {
            return;
        };
        let state = self.skill_input(which).read(cx);
        let range = state.selected_range();
        if skill_query(&state.value(), range.end).is_none() {
            return;
        }
        let fresh = self
            .skills
            .lists
            .get(&key)
            .is_some_and(|(at, _)| at.elapsed() < STALE);
        if fresh || self.skills.loading.contains(&key) {
            return;
        }
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        self.skills.loading.insert(key.clone());
        let (agent, project) = key.clone();
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let listed = cx
                .background_spawn(async move { worker_scope.run(|| board::skills(&agent, &project)) })
                .await;
            let _ = this.update(cx, |this, cx| {
                this.skills.loading.remove(&key);
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let list = match listed {
                    Ok(list) => {
                        this.skills.failed.remove(&key);
                        list
                    }
                    Err(e) => {
                        tracing::warn!("skill list unavailable: {e:#}");
                        this.skills.failed.insert(key.clone());
                        Vec::new()
                    }
                };
                this.skills.lists.insert(key, (Instant::now(), list));
                cx.notify();
            });
        }));
    }

    /// Replaces the `$query` with `$name `.
    fn skill_pick_row(&mut self, ix: usize, window: &mut Window, cx: &mut Context<Self>) {
        let Some(menu) = self.skill_menu(window, cx) else {
            return;
        };
        let Some(skill) = menu.rows.get(ix.min(menu.rows.len().saturating_sub(1))) else {
            return;
        };
        let input = self.skill_input(menu.which).clone();
        let after = input.read(cx).value()[menu.range.end..].to_string();
        let text = skill_insert(&skill.name, &after);
        input.update(cx, |s, cx| {
            s.set_selected_range(menu.range.clone(), cx);
            s.replace(text, window, cx);
        });
        self.skills.pick = 0;
        cx.notify();
    }

    /// Keys while the list is open; false leaves them to the `#` list and
    /// the box.
    pub(super) fn skill_key(&mut self, key: RefKey, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let Some(menu) = self.skill_menu(window, cx) else {
            return false;
        };
        if self
            .skill_input(menu.which)
            .clone()
            .update(cx, |s, cx| s.marked_text_range(window, cx).is_some())
        {
            return false;
        }
        let n = menu.rows.len();
        if n == 0 {
            // A note row: only Esc is for it; Enter still sends the request.
            if !matches!(key, RefKey::Close) {
                return false;
            }
            self.skills.closed = Some((menu.which, menu.range.start));
            cx.notify();
            return true;
        }
        match key {
            RefKey::Up => self.skills.pick = (self.skills.pick.min(n - 1) + n - 1) % n,
            RefKey::Down => self.skills.pick = (self.skills.pick.min(n - 1) + 1) % n,
            RefKey::Pick => self.skill_pick_row(self.skills.pick, window, cx),
            RefKey::Close => self.skills.closed = Some((menu.which, menu.range.start)),
        }
        cx.notify();
        true
    }

    /// The Reply box's text, with the keys the `$` list takes first.
    pub(super) fn reply_box(&self, cx: &mut Context<Self>) -> Div {
        use gpui_base::input::{Enter, Escape, IndentInline, MoveDown, MoveUp};
        let this = cx.entity().downgrade();
        let on = move |key: RefKey| {
            let this = this.clone();
            move |window: &mut Window, cx: &mut App| {
                let taken = this
                    .upgrade()
                    .is_some_and(|this| this.update(cx, |this, cx| this.skill_key(key, window, cx)));
                if taken {
                    cx.stop_propagation();
                }
            }
        };
        let (up, down, tab, esc, enter) =
            (on(RefKey::Up), on(RefKey::Down), on(RefKey::Pick), on(RefKey::Close), on(RefKey::Pick));
        div()
            .w_full()
            .flex_none()
            .capture_action(move |_: &MoveUp, w, cx| up(w, cx))
            .capture_action(move |_: &MoveDown, w, cx| down(w, cx))
            .capture_action(move |_: &IndentInline, w, cx| tab(w, cx))
            .capture_action(move |_: &Escape, w, cx| esc(w, cx))
            .capture_action(move |e: &Enter, w, cx| {
                if !e.shift && !e.secondary {
                    enter(w, cx)
                }
            })
            .child(Textarea::new(&self.reply))
    }

    /// The suggestions for `which`: under the New Request box, above the
    /// Reply box (it sits at the bottom of the window).
    pub(super) fn skill_list(&self, which: SkillBox, window: &Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        let menu = self.skill_menu(window, cx).filter(|m| m.which == which)?;
        let pick = self.skills.pick.min(menu.rows.len().saturating_sub(1));
        let note = menu.note.map(|key| {
            div()
                .h(px(30.0))
                .px(px(8.0))
                .flex()
                .items_center()
                .text_size(px(12.0))
                .text_color(c("f_muted"))
                .child(t(key))
        });
        Some(
            deferred(
                v_flex()
                    .absolute()
                    .when(which == SkillBox::Composer, |d| d.top(relative(1.0)).mt(px(4.0)))
                    .when(which == SkillBox::Reply, |d| d.bottom(relative(1.0)).mb(px(4.0)))
                    .left(px(0.0))
                    .w(px(460.0))
                    .max_w(relative(1.0))
                    .p(px(4.0))
                    .rounded(px(9.0))
                    .bg(c("f_card"))
                    .border_1()
                    .border_color(c("f_field"))
                    .shadow_lg()
                    .occlude()
                    .children(note)
                    .children(menu.rows.into_iter().enumerate().map(|(ix, s)| {
                        h_flex()
                            .id(SharedString::from(format!("skill-option-{}", s.name)))
                            .h(px(30.0))
                            .px(px(8.0))
                            .gap(px(8.0))
                            .rounded(px(5.0))
                            .when(ix == pick, |d| d.bg(c("f_expanded")))
                            .hover(|st| st.bg(c("f_expanded")))
                            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.composer.read(cx).focus_handle(cx).focus(window, cx);
                                this.skill_pick_row(ix, window, cx)
                            }))
                            .child(
                                div()
                                    .flex_none()
                                    .max_w(px(200.0))
                                    .truncate()
                                    .text_size(px(12.5))
                                    .text_color(c("f_text"))
                                    .child(format!("${}", s.name)),
                            )
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .truncate()
                                    .text_size(px(12.0))
                                    .text_color(c("f_muted"))
                                    .child(s.description),
                            )
                            .when_some(source_label(&s.source), |d, label| {
                                d.child(
                                    div()
                                        .flex_none()
                                        .text_size(px(11.0))
                                        .text_color(c("f_muted"))
                                        .child(t(label)),
                                )
                            })
                    })),
            )
            .with_priority(1)
            .into_any_element(),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::{skill_candidates, skill_insert, skill_query};
    use crate::board::SkillOption;
    use std::prelude::v1::test;

    fn skill(name: &str, description: &str) -> SkillOption {
        SkillOption { name: name.into(), description: description.into(), ..Default::default() }
    }

    #[test]
    fn query_starts_at_a_free_dollar() {
        assert_eq!(skill_query("$", 1), Some((0, "")));
        assert_eq!(skill_query("use $pd", 7), Some((4, "pd")));
        assert_eq!(skill_query("\u{7528}$pdf", "\u{7528}$pdf".len()), Some(("\u{7528}".len(), "pdf")));
        assert_eq!(skill_query("($tools:li", 10), Some((1, "tools:li")));
        assert_eq!(skill_query("a$b", 3), None);
        assert_eq!(skill_query("$$", 2), None);
        assert_eq!(skill_query("\\$x", 3), None);
        assert_eq!(skill_query("costs $5", 8), None);
        assert_eq!(skill_query("$pdf now", 8), None);
        assert_eq!(skill_query("$pdf now", 4), Some((0, "pdf")));
        assert_eq!(skill_query("${HOME}", 3), None);
        assert_eq!(skill_query("no dollar", 9), None);
    }

    #[test]
    fn names_first_then_descriptions() {
        let list = [
            skill("deploy", "Ship a release"),
            skill("pdf", "Read PDFs"),
            skill("release-notes", "Write notes"),
            skill("tools:lint", "Lint code"),
        ];
        let names = |q: &str| skill_candidates(&list, q).iter().map(|s| s.name.clone()).collect::<Vec<_>>();
        assert_eq!(names("re"), vec!["release-notes", "deploy", "pdf"]);
        assert_eq!(names("lint"), vec!["tools:lint"]);
        assert_eq!(names("PDF"), vec!["pdf"]);
        assert_eq!(names("").len(), 4);
        assert!(names("zzz").is_empty());
    }

    #[test]
    fn notes_and_labels_have_copy() {
        let keys = ["project", "built-in", "plugin", "user"].map(|s| super::source_label(s).unwrap());
        for key in keys.into_iter().chain(["skill_loading", "skill_none", "skill_failed"]) {
            for language in ["en-US", "zh-CN"] {
                assert_ne!(crate::i18n::text_in(key, language), key, "{key} {language}");
            }
        }
        assert_eq!(super::source_label("other"), None);
    }

    #[test]
    fn insert_adds_one_space() {
        assert_eq!(skill_insert("pdf", ""), "$pdf ");
        assert_eq!(skill_insert("pdf", " x"), "$pdf");
    }
}
