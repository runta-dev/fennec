use super::*;
use std::collections::HashMap;

const DURATION: Duration = Duration::from_secs(4);

pub(super) struct Focus {
    rows: HashSet<usize>,
    first: Option<usize>,
    anchor: ScrollAnchor,
    generation: u64,
    ready: bool,
    pub(super) notice: Option<&'static str>,
}

fn changed_rows(before: &[Block], after: &[Block]) -> Vec<usize> {
    if before.len().saturating_mul(after.len()) > 1_000_000 {
        let before: HashSet<_> = before.iter().map(|block| format!("{block:?}")).collect();
        return after.iter().enumerate().filter_map(|(index, block)| (!before.contains(&format!("{block:?}"))).then_some(index)).collect();
    }
    let width = after.len() + 1;
    let mut lengths = vec![0u32; (before.len() + 1) * width];
    for old in (0..before.len()).rev() {
        for new in (0..after.len()).rev() {
            lengths[old * width + new] = if before[old] == after[new] {
                lengths[(old + 1) * width + new + 1] + 1
            } else {
                lengths[(old + 1) * width + new].max(lengths[old * width + new + 1])
            };
        }
    }
    let (mut old, mut new) = (0, 0);
    let mut changed = Vec::new();
    while new < after.len() {
        if old < before.len() && before[old] == after[new] {
            old += 1;
            new += 1;
        } else if old < before.len() && lengths[(old + 1) * width + new] >= lengths[old * width + new + 1] {
            old += 1;
        } else {
            changed.push(new);
            new += 1;
        }
    }
    changed
}

fn row_keys(rows: &[Block]) -> Vec<String> {
    let mut section = String::new();
    let mut parents = Vec::new();
    rows.iter().map(|block| {
        match block {
            Block::Heading(heading) => {
                section = heading.clone();
                parents.clear();
            }
            Block::Item { depth, .. } => parents.truncate(*depth),
            Block::Text(_) => parents.clear(),
        }
        let key = format!("{section:?}/{parents:?}/{block:?}");
        if let Block::Item { text, .. } = block {
            parents.push(text.clone());
        }
        key
    }).collect()
}

fn targets(update: &board::AgendaUpdate, current: &[Block]) -> HashSet<usize> {
    if !update.available {
        return HashSet::new();
    }
    let before = blocks(&shown_body(&update.before));
    let after = blocks(&shown_body(&update.after));
    let after_keys = row_keys(&after);
    let current_keys = row_keys(current);
    let mut counts = HashMap::<&str, usize>::new();
    for key in &after_keys {
        *counts.entry(key).or_default() += 1;
    }
    let changed: HashSet<_> = changed_rows(&before, &after).into_iter()
        .filter_map(|index| (counts[after_keys[index].as_str()] == 1).then_some(after_keys[index].as_str())).collect();
    let mut current_counts = HashMap::<&str, usize>::new();
    for key in &current_keys {
        *current_counts.entry(key).or_default() += 1;
    }
    current_keys.iter().enumerate().filter_map(|(index, key)| {
        (changed.contains(key.as_str()) && current_counts[key.as_str()] == 1).then_some(index)
    }).collect()
}

impl FennecWindow {
    pub(in crate::app) fn open_agenda_update(&mut self, project: String, message: u64, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        self.side_tab = SideTab::Agenda;
        self.side_tick(cx);
        let state = self.agenda.entry(project.clone()).or_default();
        state.focus_generation += 1;
        state.focus = None;
        let generation = state.focus_generation;
        let messages = super::super::main_channel::agenda_group(&self.main.channel.messages, message);
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let reading = project.clone();
            let (doc, updates) = cx.background_spawn(async move {
                scope.run(|| (board::agenda(&reading), messages.into_iter().map(|message| board::agenda_update(&reading, message).unwrap_or_default()).collect::<Vec<_>>()))
            }).await;
            let _ = this.update_in(cx, |this, window, cx| {
                if this.channel_project() != Some(project.as_str()) || this.side_tab != SideTab::Agenda {
                    return;
                }
                let state = this.agenda.entry(project.clone()).or_default();
                if state.focus_generation != generation {
                    return;
                }
                if let Ok(doc) = doc {
                    state.doc = Some(doc);
                }
                let current = blocks(&shown_body(&state.doc.as_ref().map(|doc| doc.body.as_str()).unwrap_or_default()));
                let rows: HashSet<_> = updates.iter().flat_map(|update| targets(update, &current)).collect();
                let folds = folds(&current);
                this.agenda_open.entry(project.clone()).or_default().extend(rows.iter().filter_map(|index| folds[*index].under.clone()));
                let first = rows.iter().copied().min();
                let anchor = ScrollAnchor::for_handle(this.queue_scroll.clone());
                let unavailable = updates.iter().any(|update| !update.available);
                let notice = if unavailable { Some("agenda_update_unavailable") } else if rows.is_empty() { Some("agenda_update_missing") } else { None };
                state.focus = Some(Focus { rows, first, anchor: anchor.clone(), generation, ready: false, notice });
                let entity = cx.weak_entity();
                let project = project.clone();
                window.on_next_frame(move |window, cx| {
                    if first.is_some() {
                        anchor.scroll_to(window, cx);
                    }
                    window.on_next_frame(move |_, cx| {
                        let _ = entity.update(cx, |this, cx| {
                            if let Some(focus) = this.agenda.get_mut(&project).and_then(|state| state.focus.as_mut()).filter(|focus| focus.generation == generation) {
                                focus.ready = true;
                                cx.notify();
                            }
                            cx.spawn(async move |this, cx| {
                                cx.background_executor().timer(DURATION).await;
                                let _ = this.update(cx, |this, cx| {
                                    if let Some(state) = this.agenda.get_mut(&project) {
                                        if state.focus_generation == generation {
                                            state.focus = None;
                                            cx.notify();
                                        }
                                    }
                                });
                            }).detach();
                        });
                    });
                    window.refresh();
                });
                cx.notify();
            });
        }));
    }
}

pub(super) fn decorate(row: AnyElement, index: usize, focus: Option<&Focus>) -> AnyElement {
    let Some(focus) = focus.filter(|focus| focus.rows.contains(&index)) else { return row };
    let row = div().id(SharedString::from(format!("agenda-change-{index}")))
        .debug_selector(move || format!("agenda-change-{index}"))
        .w_full().rounded(px(4.0))
        .anchor_scroll((focus.first == Some(index)).then(|| focus.anchor.clone()))
        .child(row);
    if !focus.ready {
        return row.into_any_element();
    }
    if ui::reduce_motion() {
        return row.bg(c("f_text").opacity(0.10)).into_any_element();
    }
    row.with_animation(SharedString::from(format!("agenda-flash-{index}-{}", focus.generation)),
        Animation::new(DURATION), |row, progress| {
            row.bg(c("f_text").opacity(0.10 * (1.0 - ((progress - 0.75) * 4.0).clamp(0.0, 1.0))))
        }).into_any_element()
}

#[cfg(test)]
mod tests {
    use super::{blocks, board, targets, HashSet};

    fn update(before: &str, after: &str) -> board::AgendaUpdate {
        board::AgendaUpdate { available: true, before: before.into(), after: after.into() }
    }

    #[test]
    fn each_event_keeps_its_own_change() {
        let first = update("- [ ] Parent\n  - [ ] Old", "- [ ] Parent\n  - [ ] First");
        let second = update(&first.after, "- [ ] Parent\n  - [ ] First\n  - [ ] Second");
        let current = blocks(&second.after);
        assert_eq!(targets(&first, &current), HashSet::from([1]));
        assert_eq!(targets(&second, &current), HashSet::from([2]));
        assert!(targets(&first, &blocks("- [ ] Parent\n  - [ ] Replaced")).is_empty());
    }

    #[test]
    fn repeated_text_is_matched_by_parent_and_ambiguous_rows_are_skipped() {
        let event = update("- [ ] First\n  - [ ] Old\n- [ ] Second\n  - [ ] New", "- [ ] First\n  - [ ] New\n- [ ] Second\n  - [ ] New");
        assert_eq!(targets(&event, &blocks(&event.after)), HashSet::from([1]));
        let duplicate = update("", "- [ ] Same\n- [ ] Same");
        assert!(targets(&duplicate, &blocks(&duplicate.after)).is_empty());
        assert!(targets(&board::AgendaUpdate::default(), &blocks(&event.after)).is_empty());
    }
}
