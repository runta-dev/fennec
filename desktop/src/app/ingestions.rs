//! FEN-334: the Ingestions tab beside a channel lists the project's
//! ingestions, one card each.
//!
//! FEN-410: people see them as **Watchers** (Chinese keeps the word the
//! first pass used for "Senses"): each ingestion is a watcher that keeps an eye on
//! something for Fennec, which notices first, then acts. "Ingestion" stays
//! in code, APIs and logs; FEN-388's "Automations" was dropped. The list is
//! just the cards (no intro line, icon or "add" placeholder: the user found
//! them redundant). FEN-445 made each a plain list row like Sessions' cards:
//! the name with "Every 5 min · 1 min ago" at the right, then the latest
//! action as fields ("FEN-362 stuck · nudged · 12 min ago") or "No issues",
//! and a dot (grey, red when down); no sentence, arrow or check mark. A card
//! pulses for a second when its watcher acts (`motion_layer::flash`).
//!
//! FEN-388 (the user: people can't tell what this is): everything here is worded for
//! someone who doesn't know what an ingestion, the owner agent, health or
//! dependencies are. A card says what the sense does for them and how
//! it is doing in a sentence ("All good · checked 1 min ago", "Last catch:
//! FEN-362 was stuck; nudged it"), with no bare dot + "OK". Its modal has
//! two tabs:
//!   - Overview: how it is doing, what it does, what it recently handled,
//!     and a collapsed Advanced section with the supervisor's checks, logs
//!     and Check now / Test connection (the old Health tab);
//!   - Activity: the FEN-374 table, showing only what matters (problems,
//!     what Fennec did, health trouble) until "Show all" adds the routine
//!     rows (ok runs, review lists, start-ups).
//!
//! The board stores events with structured parts (code, minutes, verb...)
//! so they are worded here in the person's language; `text` is the English
//! fallback for anything this build doesn't know.
mod watcher_ledger;

use super::*;
use crate::board::{IngestionBeat, IngestionCatch, IngestionDetail, IngestionEvent, IngestionStatus, is_set};
use crate::ui::c;
use gpui::{ImageSource, ObjectFit, RenderImage};

/// Rows shown in the Events tab at most.
const SHOWN: usize = 120;
/// Events table columns (FEN-374).
const COL_TIME: f32 = 84.0;
const COL_KIND: f32 = 76.0;
const COL_THREAD: f32 = 68.0;
const COL_ACTION: f32 = 170.0;
const COL_GAP: f32 = 12.0;
/// An owner agent action at most this long after a finding about the same
/// thread is shown on the finding's row.
const MERGE_MS: u64 = 30 * 60_000;
/// Log lines shown under View implementation.
const LOG_LINES: usize = 15;
/// Recent catches the Overview lists.
const RECENT: usize = 5;
/// FEN-445: a watcher row's icon slot (Sessions' card slot, FEN-444) and
/// the gap to its text, so both lists' text starts at the same x.
const SLOT: f32 = super::CARD_SLOT;
const SLOT_GAP: f32 = 8.0;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum IngestionTab {
    Overview,
    /// "Activity": the events table.
    Events,
}

/// FEN-689: a login asked for from a routine's status, while the request is
/// on its way, or after it failed.
pub(crate) struct RoutineLogin {
    pub project: String,
    pub name: String,
    pub failed: bool,
}

pub(crate) struct IngestionModal {
    pub project: String,
    pub name: String,
    pub tab: IngestionTab,
    pub backdrop: Option<Arc<RenderImage>>,
    /// A restart or probe the person asked for, until the next read.
    pub asked: Option<&'static str>,
    /// Read when the modal opens (and every 3 s while it is open); the tab
    /// list never carries it.
    pub detail: Option<IngestionDetail>,
    pub group_details: Option<Vec<(String, Option<IngestionDetail>)>>,
    pub loading_older: bool,
    /// FEN-374: the Events row opened to its full text (`EventRow::key`).
    pub expanded: Option<String>,
    /// FEN-388: the Overview's Advanced section is open.
    pub advanced: bool,
    /// FEN-388: Activity shows routine rows too.
    pub show_all: bool,
    /// FEN-456: Stop asked to be confirmed, then sent.
    pub stop: StopStep,
    pub action_error: bool,
}

/// FEN-456: the detail page's Stop: one click asks, the second stops.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) enum StopStep {
    #[default]
    Idle,
    Confirm,
    Stopping,
}

impl FennecWindow {
    /// Keeps the shown project's ingestion list fresh while the Routines tab
    /// shows it (every 9 s), reads each project's once so the tab opens on it
    /// at once; and the open modal's ingestion every 3 s. The list is a
    /// few hundred bytes; the cost of a read is the trip to the cloud board
    /// (about 0.3 s from the Mac), so nothing waits on it on screen.
    pub(super) fn follow_ingestions(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let mut round = 0u64;
            // FEN-468: the list is read in the background only while the
            // Routines tab shows it, and once per project so the tab still
            // opens on it at once; trigger changes in the channel read it
            // too (triggers_changed). It was read every 9 s on any tab: a
            // trip to the cloud board through the Mac daemon each time.
            let mut prefetched: Option<String> = None;
            loop {
                let Ok((list, open, shown)) = this.update(cx, |this, _| {
                    (this.project_id(), this.ingestion_modal.is_some(), this.side_tab == SideTab::Ingestions || matches!(this.route, Some(Route::Integrations(_))))
                }) else {
                    return;
                };
                let alive = this.update(cx, |this, cx| {
                    if let Some(project) = list {
                        let first = prefetched.as_deref() != Some(project.as_str()) && !this.ingestion_feeds.contains_key(&project);
                        // FEN-764: a list still failing to load is read on
                        // every tick while shown, not every third.
                        let failing = this.load_failed.contains(&format!("ingestions:{project}"));
                        if first || shown && (round % 3 == 0 || failing) {
                            prefetched = Some(project.clone());
                            this.fetch_ingestion_list(project, cx);
                        }
                    }
                    if open {
                        this.fetch_ingestion_detail(cx);
                    }
                });
                if alive.is_err() {
                    return;
                }
                round += 1;
                cx.background_executor().timer(Duration::from_secs(3)).await;
            }
        }));
    }

    /// The person picked the Ingestions tab: it shows the prefetched list
    /// at once, and the list is read again.
    pub(super) fn ingestions_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.routine_builtins_project = None;
        let Some(project) = self.channel_project().map(str::to_owned) else {
            return;
        };
        let cached = self.ingestion_feeds.contains_key(&project);
        if cached {
            eprintln!("ingestions: tab opened, list on screen from the prefetched copy (0 ms)");
        }
        self.ingestions_opened = Some((std::time::Instant::now(), cached));
        self.fetch_ingestion_list(project, cx);
    }

    /// FEN-457: a trigger was added, stopped or changed (a trigger card
    /// came or changed in the channel, or the person decided one): the
    /// list is read again now, as the thread list follows its channel,
    /// instead of at the next background read.
    pub(super) fn triggers_changed(&mut self, project: String, cx: &mut Context<Self>) {
        self.fetch_ingestion_list(project, cx);
    }

    pub(super) fn fetch_ingestion_list(&mut self, project: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        self._tasks.push(cx.spawn(async move |this, cx| {
            let started = std::time::Instant::now();
            let p = project.clone();
            let feed = cx.background_spawn(async move { scope.run(|| board::ingestions(&p)) }).await;
            let took = started.elapsed();
            let _ = this.update(cx, |this, cx| {
                if let Some((clicked, cached)) = this.ingestions_opened.take() {
                    eprintln!(
                        "ingestions: list read in {} ms; on screen {} ms after the click",
                        took.as_millis(),
                        if cached { 0 } else { clicked.elapsed().as_millis() }
                    );
                }
                // FEN-398: a failed first read stops the skeleton.
                let Ok(feed) = feed else {
                    if !this.ingestion_feeds.contains_key(&project) && this.read_failed(format!("ingestions:{project}"), cx) {
                        cx.notify();
                    }
                    return;
                };
                this.load_failed.remove(&format!("ingestions:{project}"));
                // FEN-410: a watcher that acted since the last read lights
                // its card up (not on the first read).
                if let Some(old) = this.ingestion_feeds.get(&project) {
                    let now = std::time::Instant::now();
                    this.watcher_flash.retain(|_, at| now.duration_since(*at) < super::motion_layer::FLASH);
                    for name in acted(old, &feed) {
                        this.watcher_flash.insert(format!("{project}/{name}"), now);
                    }
                }
                if this.ingestion_feeds.get(&project) != Some(&feed) {
                    this.ingestion_feeds.insert(project, feed);
                    cx.notify();
                }
            });
        }));
    }

    /// Reads the open modal's ingestion: status, logs, runs and its newest
    /// events. Older events already loaded stay.
    fn fetch_ingestion_detail(&mut self, cx: &mut Context<Self>) {
        let (Some(m), Some(scope)) = (self.ingestion_modal.as_ref(), self.board_scope.clone()) else {
            return;
        };
        let (project, name) = (m.project.clone(), m.name.clone());
        if let Some(id) = name.strip_prefix("integration:") {
            let members = self.ingestion_feeds.get(&project)
                .and_then(|feed| feed.integrations.iter().find(|group| group.id == id))
                .map(|group| group.members.clone()).unwrap_or_default();
            self._tasks.push(cx.spawn(async move |this, cx| {
                let project_copy = project.clone();
                let results = cx.background_spawn(async move {
                    scope.run(|| members.into_iter().map(|member| {
                        let detail = board::ingestion_detail(&project_copy, &member, 0).ok();
                        (member, detail)
                    }).collect())
                }).await;
                let _ = this.update(cx, |this, cx| {
                    if let Some(modal) = this.ingestion_modal.as_mut().filter(|modal| modal.project == project && modal.name == name) {
                        modal.group_details = Some(results);
                        cx.notify();
                    }
                });
            }));
            return;
        }
        self._tasks.push(cx.spawn(async move |this, cx| {
            let started = std::time::Instant::now();
            let (p, n) = (project.clone(), name.clone());
            let got = cx.background_spawn(async move { scope.run(|| board::ingestion_detail(&p, &n, 0)) }).await;
            let took = started.elapsed();
            let _ = this.update(cx, |this, cx| {
                let Some(m) = this.ingestion_modal.as_mut().filter(|m| m.project == project && m.name == name) else {
                    return;
                };
                // FEN-398: a failed first read stops the skeleton.
                let Ok(mut d) = got else {
                    if m.detail.is_none() && this.read_failed(format!("ingestion:{project}/{name}"), cx) {
                        cx.notify();
                    }
                    return;
                };
                this.load_failed.remove(&format!("ingestion:{project}/{name}"));
                if m.detail.is_none() {
                    eprintln!("ingestions: {name} details read in {} ms", took.as_millis());
                }
                if let (Some(old), Some(first)) = (&m.detail, d.events.first().map(|e| e.id)) {
                    // Keep the older pages the person loaded.
                    let mut older: Vec<IngestionEvent> = old.events.iter().filter(|e| e.id < first).cloned().collect();
                    if !older.is_empty() {
                        d.more = old.more;
                        older.append(&mut d.events);
                        d.events = older;
                    }
                }
                if m.detail.as_ref() != Some(&d) {
                    m.detail = Some(d);
                    m.asked = None;
                    cx.notify();
                }
            });
        }));
    }

    /// The Events tab's "Older": the page before the oldest shown.
    fn load_older_ingestion_events(&mut self, cx: &mut Context<Self>) {
        let (Some(m), Some(scope)) = (self.ingestion_modal.as_mut(), self.board_scope.clone()) else {
            return;
        };
        let Some(before) = m.detail.as_ref().and_then(|d| d.events.first()).map(|e| e.id) else {
            return;
        };
        m.loading_older = true;
        let (project, name) = (m.project.clone(), m.name.clone());
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let (p, n) = (project.clone(), name.clone());
            let got = cx.background_spawn(async move { scope.run(|| board::ingestion_detail(&p, &n, before)) }).await;
            let _ = this.update(cx, |this, cx| {
                let Some(m) = this.ingestion_modal.as_mut().filter(|m| m.project == project && m.name == name) else {
                    return;
                };
                m.loading_older = false;
                if let (Ok(older), Some(d)) = (got, m.detail.as_mut()) {
                    let mut events = older.events;
                    events.append(&mut d.events);
                    d.events = events;
                    d.more = older.more;
                }
                cx.notify();
            });
        }));
    }

    /// The tab's content: one card per ingestion; before the first read its
    /// skeleton, crossfading into the cards (FEN-434).
    pub(super) fn ingestions_view(&self, project: &str, now: u64, cx: &mut Context<Self>) -> AnyElement {
        use super::skeleton;
        let content = self.ingestion_feeds.get(project).map(|feed| self.ingestions_list(project, feed, now, cx));
        v_flex()
        .child(skeleton::reveal(
            format!("senses-reveal-{project}"),
            content,
            self.load_failed.shown(&format!("ingestions:{project}")),
            || skeleton::pulse("ingestions-skeleton", "background", skeleton::ingestions()).into_any_element(),
            || skeleton::ingestions().into_any_element(),
        ))
        .w_full()
        .into_any_element()
    }

    fn compose_routine(&mut self, name: String, window: &mut Window, cx: &mut Context<Self>) {
        self.close_ingestion_modal(cx);
        let prompt = tf("routine_edit_prompt", &[("name", &name)]);
        self.main.input.update(cx, |input, cx| {
            let existing = input.value().to_string();
            input.set_value(if existing.trim().is_empty() { prompt } else { format!("{existing}\n{prompt}") }, window, cx);
        });
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    #[allow(clippy::too_many_arguments)]
    fn routine_card(
        &self,
        project: &str,
        st: &IngestionStatus,
        face: Option<&board::WatcherFace>,
        archived: bool,
        has_next: bool,
        is_integration: bool,
        login_target: Option<&str>,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let project_owned = project.to_owned();
        let name = st.name.clone();
        // FEN-730: an integration row is one line (icon, name, status
        // badge); what each member watches stays in the service detail.
        let description = (!is_integration).then(|| what_of(st, face));
        let badge_target = login_target.unwrap_or(&st.name);
        // FEN-445 (second pass, like Grok Bot's Routines): only its
        // icon, title and what it watches. How it is doing, its last
        // catch and its ledger are in its modal, not here.
        let flash = self
            .watcher_flash
            .get(&format!("{project}/{}", st.name))
            .and_then(|at| super::motion_layer::flash(c("f_text").opacity(0.12), 9.0, *at));
        let icon_color = if archived { c("f_muted") } else { c("f_text").opacity(ICON_ALPHA) };
        let row = h_flex()
            .id(SharedString::from(format!("ingestion-{}", st.name)))
            .debug_selector({
                let n = st.name.clone();
                move || format!("ingestion-card-{n}")
            })
            .relative()
            .w_full()
            .px(px(11.0))
            .py(px(7.0))
            .gap(px(SLOT_GAP))
            .rounded(px(9.0))
            // FEN-394: no fill at rest, like the Sessions rows; only
            // hover and press tint it.
            .cursor_pointer()
            .hover(|s| s.bg(c("f_line")))
            .active(|s| s.bg(ui::press_bg()))
            .on_click(cx.listener(move |this, _, window, cx| {
                this.open_ingestion(project_owned.clone(), name.clone(), window, cx)
            }))
            // The icon, centred on the row's lines like Grok's.
            .child(
                h_flex()
                    .debug_selector({
                        let n = st.name.clone();
                        move || format!("ingestion-icon-{n}")
                    })
                    .w(px(SLOT))
                    .flex_none()
                    .justify_center()
                    // FEN-445: Grok Bot's secondary text colour (its
                    // text at 68 %), not the muted grey: on light that
                    // grey read as weaker than the title beside it.
                    .child(watcher_icon(st, face, icon_color)),
            )
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(1.0))
                    .child(
                        h_flex()
                            .w_full()
                            .gap(px(6.0))
                            .items_center()
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .h(px(super::CARD_TITLE_LINE))
                                    .line_height(px(super::CARD_TITLE_LINE))
                                    .truncate()
                                    .text_size(px(13.5))
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(c(if archived { "f_muted" } else { "f_text" }))
                                    .child(title_of(st)),
                            )
                            .when_some((!archived).then(|| face.and_then(connection_badge)).flatten(), |d, badge| {
                                d.child(self.connection_badge_view(
                                    project,
                                    badge_target,
                                    format!("ingestion-connection-{}", st.name),
                                    badge,
                                    true,
                                    cx,
                                ))
                            }),
                    )
                    .when_some(description, |d, desc| {
                        d.child(
                            h_flex()
                                .gap(px(8.0))
                                .child(
                                    div()
                                        .debug_selector({
                                            let n = st.name.clone();
                                            move || format!("ingestion-what-{n}")
                                        })
                                        .flex_1()
                                        .min_w_0()
                                        .truncate()
                                        .text_size(px(12.0))
                                        .line_height(px(17.0))
                                        .text_color(c("f_muted"))
                                        .child(desc),
                                ),
                        )
                    }),
            )
            // FEN-410: the watcher just acted: a soft pulse, ~1 s.
            .children(flash);
        // FEN-445: rows parted by Sessions' hairline, not spaced cards.
        v_flex().w_full().child(row).when(has_next, |d| d.child(Self::card_hairline())).into_any_element()
    }

    fn ingestions_list(&self, project: &str, feed: &board::IngestionFeed, _now: u64, cx: &mut Context<Self>) -> AnyElement {
        // FEN-410: with no watcher, says so (FEN-453: one line, no
        // subtitle); with some, the list is just their cards (the user had an intro line, an ear on each card and a
        // "new sense" placeholder removed as noise).
        let builtins = self.routine_builtins_project.as_deref() == Some(project);
        let mut active = Vec::new();
        let mut archived = Vec::new();
        for st in &feed.ingestions {
            let is_builtin = st.builtin.unwrap_or_else(|| !feed.faces.contains_key(&st.name));
            if is_builtin != builtins {
                continue;
            }
            let face = feed.faces.get(&st.name);
            if !builtins && is_retired(st, face) {
                archived.push((st, face));
            } else {
                active.push((st, face));
            }
        }
        let integrations = if builtins { &[][..] } else { feed.integrations.as_slice() };
        active.retain(|(status, _)| !integrations.iter().any(|group| group.members.contains(&status.name)));
        let active_count = active.len();
        let archived_count = archived.len();
        let archived_open = !builtins && self.routine_archived_open.contains(project);
        let cards: Vec<_> = active
            .into_iter()
            .enumerate()
            .map(|(index, (st, face))| self.routine_card(project, st, face, false, index + 1 < active_count, false, None, cx))
            .collect();
        let archived_cards: Vec<_> = if archived_open {
            archived
                .into_iter()
                .enumerate()
                .map(|(index, (st, face))| self.routine_card(project, st, face, true, index + 1 < archived_count, false, None, cx))
                .collect()
        } else {
            Vec::new()
        };
        v_flex()
            .when(builtins, |view| view.child(
                self.routine_navigation(project, true, cx)
            ))
            .when(active_count == 0 && archived_count == 0, |view| view.child(
                div().px(px(11.0)).py(px(14.0)).text_size(px(13.0))
                    .text_color(c("f_muted")).child(t("ingestions_none"))
            ))
            .when(!builtins && active_count > 0, |view| view.child(Self::group_label("routines", active_count, None, 0.0)))
            .children(cards)
            .when(!builtins && archived_count > 0, |view| {
                view.child(self.routine_archived_header(project, archived_count, archived_open, cx))
                    .children(archived_cards)
            })
            .when(!builtins, |view| view.child(self.routine_navigation(project, false, cx)))
            .into_any_element()
    }

    pub(crate) fn integrations_view(&self, project: &str, cx: &mut Context<Self>) -> AnyElement {
        let content = self.ingestion_feeds.get(project).map(|feed| {
            let cards: Vec<_> = feed.integrations.iter().enumerate().filter_map(|(index, group)| {
                let mut status = feed.ingestions.iter().find(|status| group.members.first() == Some(&status.name))?.clone();
                status.title = group.title.clone();
                status.name = format!("integration:{}", group.id);
                let login_target = group
                    .members
                    .iter()
                    .find(|member| feed.faces.get(*member).is_some_and(|f| matches!(f.connection.as_str(), "reauth" | "disconnected" | "error")))
                    .or_else(|| group.members.first())
                    .map(String::as_str);
                Some(self.routine_card(project, &status, Some(&group.face), false, index + 1 < feed.integrations.len(), true, login_target, cx))
            }).collect();
            v_flex()
                .debug_selector(|| "integrations-list".into())
                .when(feed.integrations.is_empty(), |view| view.child(
                    div().py(px(14.0)).text_size(px(13.0)).text_color(c("f_muted")).child(t("integrations_none"))
                ))
                .children(cards)
                .into_any_element()
        });
        v_flex()
            .child(super::skeleton::reveal(
                format!("integrations-reveal-{project}"),
                content,
                self.load_failed.shown(&format!("ingestions:{project}")),
                || super::skeleton::pulse("integrations-skeleton", "background", super::skeleton::ingestions()).into_any_element(),
                || super::skeleton::ingestions().into_any_element(),
            ))
            .w_full()
            .into_any_element()
    }

    fn routine_archived_header(&self, project: &str, count: usize, open: bool, cx: &mut Context<Self>) -> AnyElement {
        let project = project.to_owned();
        let chevron = ui::icon("chevron", 13.0, c("f_muted"));
        let chevron = if open {
            chevron
        } else {
            chevron.with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2)))
        };
        h_flex()
            .id("routine-archived")
            .debug_selector(|| "routine-archived".into())
            .w_full()
            .items_center()
            .gap(px(6.0))
            .px(px(11.0))
            .py(px(9.0))
            .rounded(px(9.0))
            .text_size(px(13.0))
            .text_color(c("f_muted"))
            .cursor_pointer()
            .hover(|style| style.bg(c("f_line")))
            .active(|style| style.bg(ui::press_bg()))
            .child(div().flex_1().min_w_0().child(t("routine_archived")))
            .child(
                div()
                    .debug_selector(|| "routine-archived-count".into())
                    .flex_none()
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .child(count.to_string()),
            )
            .child(chevron)
            .on_click(cx.listener(move |this, _, _, cx| {
                if !this.routine_archived_open.remove(&project) {
                    this.routine_archived_open.insert(project.clone());
                }
                cx.notify();
            }))
            .into_any_element()
    }

    fn routine_navigation(&self, project: &str, back: bool, cx: &mut Context<Self>) -> AnyElement {
        let project = project.to_owned();
        let id = if back { "routine-builtins-back" } else { "routine-builtins" };
        h_flex().id(id).debug_selector(move || id.into()).w_full()
            .px(px(11.0)).py(px(9.0)).rounded(px(9.0))
            .text_size(px(13.0)).text_color(c("f_muted"))
            .cursor_pointer().hover(|style| style.bg(c("f_line")))
            .active(|style| style.bg(ui::press_bg()))
            .child(if back { format!("‹ {} / {}", t("ingestions"), t("routine_builtins")) } else { t("routine_builtins") })
            .on_click(cx.listener(move |this, _, _, cx| {
                this.routine_builtins_project = if back { None } else { Some(project.clone()) };
                cx.notify();
            })).into_any_element()
    }

    pub(crate) fn open_ingestion(&mut self, project: String, name: String, window: &mut Window, cx: &mut Context<Self>) {
        self.close_session_modal(window, cx);
        self.context_menu = None;
        let frame = window.render_to_image().ok();
        self.ingestion_modal = Some(IngestionModal {
            project: project.clone(),
            name: name.clone(),
            tab: IngestionTab::Overview,
            backdrop: None,
            asked: None,
            detail: None,
            group_details: None,
            loading_older: false,
            expanded: None,
            advanced: false,
            show_all: false,
            stop: StopStep::Idle,
            action_error: false,
        });
        self.fetch_ingestion_detail(cx);
        if let Some(frame) = frame {
            self._tasks.push(cx.spawn(async move |this, cx| {
                let image = cx.background_spawn(async move { session_modal::blurred(frame) }).await;
                let _ = this.update(cx, |this, cx| {
                    if let Some(m) = this.ingestion_modal.as_mut().filter(|m| m.name == name && m.project == project) {
                        m.backdrop = image;
                        cx.notify();
                    }
                });
            }));
        }
        self.focus.focus(window, cx);
        cx.notify();
    }

    pub(super) fn close_ingestion_modal(&mut self, cx: &mut Context<Self>) -> bool {
        let Some(modal) = self.ingestion_modal.take() else {
            return false;
        };
        self.leave(super::leaving::Ghost::Ingestion(modal), cx);
        true
    }

    /// FEN-374: a click on an Events row opens or closes its full text.
    fn toggle_ingestion_event(&mut self, key: String, cx: &mut Context<Self>) {
        if let Some(m) = self.ingestion_modal.as_mut() {
            m.expanded = if m.expanded.as_deref() == Some(key.as_str()) { None } else { Some(key) };
            cx.notify();
        }
    }

    /// FEN-374: the Thread cell of an Events row opens that thread.
    fn open_event_thread(&mut self, number: u64, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.ingestion_modal.as_ref().map(|m| m.project.clone()) else {
            return;
        };
        self.close_ingestion_modal(cx);
        self.open_thread(project, number, window, cx);
    }

    fn pick_ingestion_tab(&mut self, tab: IngestionTab, cx: &mut Context<Self>) {
        if let Some(m) = self.ingestion_modal.as_mut() {
            m.tab = tab;
            cx.notify();
        }
    }

    /// FEN-388: the Overview's Advanced section opens or closes.
    fn toggle_ingestion_advanced(&mut self, cx: &mut Context<Self>) {
        if let Some(m) = self.ingestion_modal.as_mut() {
            m.advanced = !m.advanced;
            cx.notify();
        }
    }

    /// FEN-388: Activity's "Show all" / "Only what matters".
    fn toggle_ingestion_show_all(&mut self, cx: &mut Context<Self>) {
        if let Some(m) = self.ingestion_modal.as_mut() {
            m.show_all = !m.show_all;
            m.expanded = None;
            cx.notify();
        }
    }

    /// The person's Restart / Probe now: queued on the board for the cloud's
    /// supervisor, then the feed is read again.
    fn ask_ingestion(&mut self, action: &'static str, cx: &mut Context<Self>) {
        let (Some(m), Some(scope)) = (self.ingestion_modal.as_mut(), self.board_scope.clone()) else {
            return;
        };
        m.asked = Some(action);
        let (project, name) = (m.project.clone(), m.name.clone());
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let _ = cx.background_spawn(async move { scope.run(|| board::ingestion_request(&project, &name, action)) }).await;
            // The thread service looks for requests every 3 s.
            cx.background_executor().timer(Duration::from_secs(4)).await;
            let _ = this.update(cx, |this, cx| this.fetch_ingestion_detail(cx));
        }));
    }

    /// FEN-456: Stop for a trigger the owner agent added (the built-in ones
    /// have none). It is the only place one is stopped: the channel notice
    /// has no button, people tapped it by accident. One click asks, the
    /// second stops it; then it reads "Stopped".
    fn stop_row(&self, st: &IngestionStatus, cx: &mut Context<Self>) -> Option<AnyElement> {
        let m = self.ingestion_modal.as_ref()?;
        let face = m.detail.as_ref().and_then(|detail| detail.face.as_ref())
            .or_else(|| self.ingestion_feeds.get(&m.project)?.faces.get(&st.name))?;
        let row = h_flex().debug_selector(|| "ingestion-stop-row".into()).gap(px(8.0)).items_center();
        let quiet = |text: String| div().text_size(px(12.5)).text_color(c("f_muted")).child(text);
        let row = match (face.state.as_str(), m.stop) {
            ("active", StopStep::Idle) => row.child(
                secondary_button("ingestion-stop", t("ingestion_stop"), false)
                    .debug_selector(|| "ingestion-stop".into())
                    .on_click(cx.listener(|this, _, _, cx| this.step_stop(StopStep::Confirm, cx))),
            ),
            ("active", StopStep::Confirm) => row
                .child(quiet(t("ingestion_stop_confirm")))
                .child(
                    secondary_button("ingestion-stop-cancel", t("cancel"), false)
                        .on_click(cx.listener(|this, _, _, cx| this.step_stop(StopStep::Idle, cx))),
                )
                .child(
                    secondary_button("ingestion-stop-yes", t("ingestion_stop_yes"), false)
                        .debug_selector(|| "ingestion-stop-yes".into())
                        .on_click(cx.listener(|this, _, _, cx| this.stop_trigger(cx))),
                ),
            ("active", StopStep::Stopping) => row.child(quiet(t("routine_stopping"))),
            ("retired", _) => row.child(quiet(t("ingestion_stopped"))),
            _ => return None,
        };
        Some(row.into_any_element())
    }

    fn step_stop(&mut self, step: StopStep, cx: &mut Context<Self>) {
        if let Some(m) = self.ingestion_modal.as_mut() {
            m.stop = step;
            cx.notify();
        }
    }

    /// FEN-456: stops the open trigger. It reads "Stopped" at once, and its
    /// channel notice too; a failure puts the Stop back.
    fn stop_trigger(&mut self, cx: &mut Context<Self>) {
        let (Some(m), Some(scope)) = (self.ingestion_modal.as_mut(), self.board_scope.clone()) else {
            return;
        };
        m.stop = StopStep::Stopping;
        m.action_error = false;
        let (project, name, me) = (m.project.clone(), m.name.clone(), self.author());
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let (p, n) = (project.clone(), name.clone());
            let answer = cx.background_spawn(async move { scope.run(|| board::stop_watcher(&p, &n, &me)) }).await;
            let _ = this.update(cx, |this, cx| {
                match answer {
                    Ok(()) => {
                        if let Some(face) = this.ingestion_feeds.get_mut(&project).and_then(|f| f.faces.get_mut(&name)) {
                            face.state = "retired".into();
                        }
                        this.mark_notice_stopped(&project, &name);
                        this.fetch_ingestion_list(project.clone(), cx);
                    }
                    Err(e) => {
                        tracing::warn!("trigger {name}: stop failed: {e:#}");
                        if let Some(m) = this.ingestion_modal.as_mut().filter(|m| m.name == name) {
                            m.stop = StopStep::Idle;
                            m.action_error = true;
                        }
                    }
                }
                cx.notify();
            });
        }));
    }

    /// FEN-689 / FEN-722: a service's connection status rendered as a right-aligned
    /// badge matching `ui::status_pill`. Actionable states (reauth, disconnected,
    /// error) ask Fennec for the service's login screen or authorization link and
    /// show the channel; Connected stays quiet and lets the row open detail.
    #[allow(clippy::too_many_arguments)]
    fn connection_badge_view(
        &self,
        project: &str,
        name: &str,
        selector: String,
        badge: ConnectionBadge,
        compact: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let state = badge.actionable.then(|| {
            self.routine_login.as_ref().filter(|l| l.project == project && l.name == name)
        }).flatten();
        let failed = state.is_some_and(|l| l.failed);
        let pending = state.is_some_and(|l| !l.failed);
        let label = if failed { t("connection_login_failed") } else { badge.label };
        // FEN-730: a healthy connection is quiet muted text (no fill,
        // border or padding), lighter than the service name; only states
        // that need the person (re-login, disconnected, error) get a badge.
        let quiet = connection_badge_quiet(badge.state, failed);
        let (fg, bg, border) = if failed {
            (c("f_muted"), c("f_line"), c("f_field"))
        } else {
            match badge.state {
                "connected" => (c("f_muted"), gpui::transparent_black(), gpui::transparent_black()),
                "error" => (c("bug"), gpui::transparent_black(), c("bug").opacity(0.6)),
                _ => (c("accent_text"), c("tint"), c("orange").opacity(0.35)),
            }
        };
        let (project, name) = (project.to_owned(), name.to_owned());
        let id = SharedString::from(selector.clone());
        let el = div()
            .id(id)
            .debug_selector(move || selector.clone())
            .when(compact, |d| d.flex_shrink(1.0).min_w_0().max_w(relative(0.65)))
            .when(!compact, |d| d.flex_none())
            .h(px(if compact { 19.0 } else { 22.0 }))
            .flex()
            .items_center()
            .text_size(px(if compact { 11.0 } else { 12.0 }))
            .text_color(fg)
            .when(!quiet, |d| {
                d.px(px(7.0))
                    .rounded(px(5.0))
                    .font_weight(FontWeight::MEDIUM)
                    .bg(bg)
                    .border_1()
                    .border_color(border)
            })
            .when(pending, |d| d.opacity(0.6))
            .child(div().min_w_0().when(compact, |d| d.truncate()).child(label));
        if badge.actionable {
            el.cursor_pointer()
                .hover(|s| s.bg(ui::secondary_fill(1.0)))
                .active(|s| s.bg(ui::secondary_press()))
                .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                .on_click(cx.listener(move |this, _, window, cx| {
                    cx.stop_propagation();
                    this.request_routine_login(project.clone(), name.clone(), window, cx);
                }))
                .into_any_element()
        } else {
            el.into_any_element()
        }
    }

    /// FEN-689: asks for a service's login in the channel, then shows the
    /// channel at its newest message (the detail, if open, closes). A
    /// failure says so on the status, which can be tapped again.
    pub(super) fn request_routine_login(&mut self, project: String, name: String, window: &mut Window, cx: &mut Context<Self>) {
        if self.routine_login.as_ref().is_some_and(|l| !l.failed && l.project == project && l.name == name) {
            return;
        }
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        self.routine_login = Some(RoutineLogin { project: project.clone(), name: name.clone(), failed: false });
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let (p, n) = (project.clone(), name.clone());
            let answer = cx.background_spawn(async move { scope.run(|| board::request_routine_login(&p, &n)) }).await;
            let _ = this.update_in(cx, |this, window, cx| {
                match answer {
                    Ok(()) => {
                        this.routine_login = None;
                        this.close_ingestion_modal(cx);
                        this.open_main(project.clone(), window, cx);
                    }
                    Err(e) => {
                        tracing::warn!("routine {name}: login request failed: {e:#}");
                        this.routine_login = Some(RoutineLogin { project, name, failed: true });
                    }
                }
                cx.notify();
            });
        }));
    }

    fn ingestion_tabs(&self, tab: IngestionTab, cx: &mut Context<Self>) -> impl IntoElement {
        let item = |id: &'static str, label: String, which: IngestionTab| {
            let on = tab == which;
            div()
                .id(id)
                .debug_selector(move || id.into())
                .flex_none()
                .h(px(24.0))
                .px(px(10.0))
                .flex()
                .items_center()
                .rounded(px(12.0))
                .when(on, |d| d.bg(c("f_field")))
                .text_size(px(12.5))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(!on, |d| d.hover(|s| s.text_color(c("f_text"))).active(|s| s.bg(c("f_line"))))
                .on_click(cx.listener(move |this, _, _, cx| this.pick_ingestion_tab(which, cx)))
                .child(label)
        };
        h_flex()
            .flex_none()
            .gap(px(2.0))
            .child(item("ingestion-tab-overview", t("ingestion_tab_overview"), IngestionTab::Overview))
            .child(item("ingestion-tab-events", t("ingestion_tab_events"), IngestionTab::Events))
    }

    pub(super) fn ingestion_modal_view(&mut self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let m = self.ingestion_modal.as_ref()?;
        let (tab, backdrop, asked, older) = (m.tab, m.backdrop.clone(), m.asked, m.loading_older);
        let (advanced, show_all) = (m.advanced, m.show_all);
        let expanded = m.expanded.clone();
        let detail = m.detail.clone();
        let integration = m.name.strip_prefix("integration:").and_then(|id| self.ingestion_feeds.get(&m.project)?.integrations.iter().find(|group| group.id == id)).cloned();
        let group_body = integration.as_ref().and_then(|group| m.group_details.as_ref().map(|details| (group, details))).map(|(group, details)| {
            let mut credentials = v_flex().gap(px(8.0));
            if let Some(badge) = connection_badge(&group.face) {
                let target = group.members.first().map(String::as_str).unwrap_or(&group.id);
                credentials = credentials.child(self.connection_badge_view(
                    &m.project,
                    target,
                    "integration-detail-credentials".into(),
                    badge,
                    false,
                    cx,
                ));
            }
            if !group.face.connection_note.trim().is_empty() {
                credentials = credentials.child(para(group.face.connection_note.clone()));
            }
            let events_label = match group.parts.events.state.as_str() {
                "connected" => "integration_active",
                "not_applicable" => "integration_not_applicable",
                _ => "integration_unavailable",
            };
            let mut events = v_flex().gap(px(14.0)).child(para(t(events_label)));
            for (member_index, (name, detail)) in details.iter().enumerate() {
                let Some(feed) = self.ingestion_feeds.get(&m.project) else { continue };
                let Some(status) = feed.ingestions.iter().find(|status| &status.name == name) else { continue };
                credentials = credentials.child(self.routine_card(&m.project, status, feed.faces.get(name), false, false, false, None, cx));
                if group.parts.events.state == "not_applicable" {
                    continue;
                }
                if let Some(detail) = detail {
                    let rows = event_rows(&detail.status, &detail.events);
                    if rows.is_empty() { events = events.child(para(t("ingestion_woke_none"))); }
                    for (index, row) in rows.iter().take(3).enumerate() {
                        events = events.child(self.catch_row(member_index * 3 + index, row, index + 1 == rows.len().min(3), sessions::now_ms(), cx));
                    }
                } else {
                    events = events.child(para(t("routine_failed")));
                }
            }
            let mut tools = v_flex().gap(px(6.0))
                .debug_selector(|| "integration-detail-tools".into())
                .child(para(t(if group.parts.tools.state == "connected" { "integration_tools_available" } else { "integration_unavailable" })));
            for tool in &group.parts.tools.items {
                tools = tools.child(div().text_size(px(12.5)).font_family(crate::settings::DEFAULT_FONT).child(tool.clone()));
            }
            v_flex()
                .gap(px(22.0))
                .child(section(t("integration_credentials"), credentials.into_any_element()))
                .child(section(t("integration_events"), events.into_any_element()))
                .child(section(t("integration_tools"), tools.into_any_element()))
                .into_any_element()
        });
        // The header shows at once from the tab's list; the body waits for
        // the details (logs, runs, events).
        let listed = self
            .ingestion_feeds
            .get(&m.project)
            .and_then(|f| f.ingestions.iter().find(|s| s.name == m.name).cloned());
        let st = detail.as_ref().map(|d| d.status.clone()).or(listed);
        let now = sessions::now_ms();
        // FEN-434: the skeleton crossfades into the body when it is read.
        let body = super::skeleton::reveal(
            format!("sense-body-{}", m.name),
            group_body.or_else(|| match (&detail, tab) {
                (None, _) => None,
                (Some(d), IngestionTab::Overview) => Some(self.ingestion_overview(d, advanced, asked, now, cx)),
                (Some(d), IngestionTab::Events) => Some(self.ingestion_events(d, older, expanded.as_deref(), show_all, now, cx)),
            }),
            self.load_failed.shown(&format!("ingestion:{}/{}", m.project, m.name)),
            || ingestion_body_bars(tab, true),
            move || ingestion_body_bars(tab, false),
        );
        // FEN-388: the header names it; how it is doing is the Overview's
        // first line, in words.
        let title = integration.as_ref().map(|group| group.title.clone()).unwrap_or_else(|| st
            .as_ref()
            .map(title_of)
            .unwrap_or_else(|| builtin_title(&m.name).unwrap_or_else(|| m.name.clone())));
        let header = h_flex()
            .h(px(44.0))
            .flex_none()
            .pl(px(14.0))
            .pr(px(8.0))
            .gap(px(8.0))
            .rounded_t(px(session_modal::INNER_RADIUS))
            .bg(c("f_bg"))
            .sep_b()
            .child(div().min_w_0().flex_1().truncate().text_size(px(13.0)).font_weight(FontWeight::MEDIUM).text_color(c("f_text")).child(title))
            .when(integration.is_none(), |header| header.child(self.ingestion_tabs(tab, cx)))
            .child(
                ui::icon_button("ingestion-modal-close", "close")
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.close_ingestion_modal(cx);
                    })),
            );
        let panel = v_flex()
            .id("ingestion-modal")
            .debug_selector(|| "ingestion-modal".into())
            .w(relative(0.88))
            .max_w(px(1360.0))
            .h(relative(0.86))
            .rounded(px(session_modal::RADIUS))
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
            .on_click(|_, _, cx| cx.stop_propagation())
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(header)
            .child(
                div()
                    .id("ingestion-modal-body")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .child(div().max_w(px(if tab == IngestionTab::Events { 1040.0 } else { 760.0 })).mx_auto().px(px(24.0)).py(px(20.0)).child(body)),
            );
        Some(
            div()
                .id("ingestion-modal-backdrop")
                .absolute()
                .inset_0()
                .occlude()
                .flex()
                .items_center()
                .justify_center()
                // FEN-372: backdrop fades in, the panel fades in rising 8 px.
                .child(super::motion::backdrop(
                    "ingestion-modal-backdrop-in",
                    div()
                        .absolute()
                        .inset_0()
                        .when_some(backdrop, |d, image| {
                            d.child(img(ImageSource::Render(image)).absolute().inset_0().size_full().object_fit(ObjectFit::Fill))
                        })
                        .child(div().absolute().inset_0().bg(hsla(0.0, 0.0, 0.0, 0.38))),
                ))
                .on_click(cx.listener(|this, _, _, cx| {
                    this.close_ingestion_modal(cx);
                }))
                .child(super::motion::dialog("ingestion-modal-in", panel))
                .into_any_element(),
        )
    }

    /// FEN-456 (#606–#608): by default only what it watches (one
    /// sentence) and what it recently fired on, with what each led to; a
    /// line only when it is in trouble or held back; its Stop. How it works
    /// is behind "View implementation" at the bottom: the script (or the
    /// command) read-only, and its recent logs. Nothing is edited here:
    /// changes go through the owner agent in the channel.
    fn ingestion_overview(
        &self,
        d: &IngestionDetail,
        advanced: bool,
        asked: Option<&'static str>,
        now: u64,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let st = &d.status;
        let face = d.face.as_ref().or_else(|| self.ingestion_modal.as_ref().and_then(|m| self.ingestion_feeds.get(&m.project)).and_then(|f| f.faces.get(&st.name)));
        let (fine, headline, sub) = hero_status(st, now);
        // Only trouble earns a line; "all good" is the quiet default.
        let trouble = (!fine && !face.is_some_and(|face| face.state == "retired")).then(|| {
            h_flex()
                .debug_selector(|| "ingestion-trouble".into())
                .items_start()
                .gap(px(8.0))
                .child(on_line(13.0, status_mark(false, 12.0)))
                .child(
                    v_flex()
                        .min_w_0()
                        .child(div().text_size(px(13.0)).font_weight(FontWeight::MEDIUM).text_color(c("f_text")).child(headline))
                        .child(div().text_size(px(12.5)).text_color(c("f_muted")).child(sub)),
                )
        });
        let rows = event_rows(st, &d.events);
        let caught: Vec<&EventRow> = rows.iter().take(RECENT).collect();
        let recent = if caught.is_empty() {
            para(t("ingestion_woke_none"))
        } else {
            let last = caught.len() - 1;
            let mut list = v_flex().rounded(px(10.0)).overflow_hidden().bg(c("f_card"));
            for (i, r) in caught.into_iter().enumerate() {
                list = list.child(self.catch_row(i, r, i == last, now, cx));
            }
            v_flex()
                .gap(px(8.0))
                .child(list)
                .child(
                    // FEN-466 (#661): a chevron, the thin one of "View
                    // implementation", not an arrow.
                    h_flex().child(
                        h_flex()
                            .id("ingestion-see-all")
                            .debug_selector(|| "ingestion-see-all".into())
                            .gap(px(4.0))
                            .text_size(px(12.5))
                            .text_color(c("f_muted"))
                            .cursor_pointer()
                            .hover(|s| s.text_color(c("f_text")))
                            .on_click(cx.listener(|this, _, _, cx| this.pick_ingestion_tab(IngestionTab::Events, cx)))
                            .child(t("ingestion_see_all"))
                            .child(ui::icon("chevron", 13.0, c("f_muted")).with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2)))),
                    ),
                )
                .into_any_element()
        };
        // FEN-442: a held-back trigger says so, and can be turned back on.
        let held = d.ledger.as_ref().is_some_and(|l| !l.level.is_empty());
        let ledger = held
            .then(|| {
                watcher_ledger::ledger_section(
                    d,
                    now,
                    Some(
                        secondary_button("ingestion-resume", t("ingestion_resume"), false)
                            .on_click(cx.listener(|this, _, _, cx| this.ask_ingestion("resume", cx)))
                            .into_any_element(),
                    ),
                )
            })
            .flatten();
        let implementation_head = h_flex()
            .id("ingestion-advanced")
            .debug_selector(|| "ingestion-advanced".into())
            .gap(px(6.0))
            .cursor_pointer()
            .text_color(c("f_muted"))
            .hover(|s| s.text_color(c("f_text")))
            .on_click(cx.listener(|this, _, _, cx| this.toggle_ingestion_advanced(cx)))
            .child({
                let chevron = ui::icon("chevron", 13.0, c("f_muted"));
                if advanced { chevron } else { chevron.with_transformation(Transformation::rotate(radians(-std::f32::consts::FRAC_PI_2))) }
            })
            .child(div().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).child(t("ingestion_implementation")));
        let modal_project = self.ingestion_modal.as_ref().map(|m| m.project.clone()).unwrap_or_default();
        let connection = face.and_then(connection_badge).map(|badge| {
            let note = face.map(|f| f.connection_note.trim()).unwrap_or("");
            section(
                t("connection_label"),
                v_flex()
                    .gap(px(4.0))
                    .items_start()
                    .child(self.connection_badge_view(
                        &modal_project,
                        &st.name,
                        "ingestion-detail-connection".into(),
                        badge,
                        false,
                        cx,
                    ))
                    .when(!note.is_empty(), |d| d.child(para(note.to_owned()))),
            )
        });
        let name = title_of(st);
        v_flex()
            .gap(px(22.0))
            .children(trouble)
            .children(connection)
            .child(section(t("ingestion_watches"), para(what_of(st, face))))
            .child(section(t("routine_when"), para(routine_schedule(st, face, now))))
            .child(section(t("ingestion_recent_catches"), recent))
            .children(ledger)
            .children(watcher_ledger::reviews_section(d, now))
            .child(h_flex().gap(px(8.0))
                .child(secondary_button("routine-edit", t("routine_edit"), false)
                    .on_click(cx.listener(move |this, _, window, cx| this.compose_routine(name.clone(), window, cx))))
                .children(self.stop_row(st, cx)))
            .when(self.ingestion_modal.as_ref().is_some_and(|modal| modal.action_error), |view| view.child(para(t("routine_action_failed"))))
            .child(
                v_flex()
                    .gap(px(14.0))
                    .pt(px(4.0))
                    .child(implementation_head)
                    .when(advanced, |d| d.child(self.ingestion_implementation(st, face, asked, cx))),
            )
            .into_any_element()
    }

    /// One line of "Recently handled for you": the thread (opens it), what
    /// was wrong, what Fennec did, when.
    fn catch_row(&self, i: usize, r: &EventRow, last: bool, now: u64, cx: &mut Context<Self>) -> AnyElement {
        let (reference, number) = r.thread.clone().unwrap_or_default();
        let did = r.action.clone();
        h_flex()
            .h(px(38.0))
            .px(px(12.0))
            .gap(px(10.0))
            .text_size(px(12.5))
            .when(!last, |d| d.sep_b())
            .when(number > 0, |row| row.child(
                div()
                    .id(("ingestion-catch-thread", i))
                    .flex_none()
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .cursor_pointer()
                    .hover(|s| s.underline())
                    .on_click(cx.listener(move |this, _, window, cx| this.open_event_thread(number, window, cx)))
                    .child(reference),
            ))
            .child(div().flex_1().min_w_0().truncate().text_color(c("f_text")).child(r.what.clone()))
            // FEN-466 (#661): no arrow, the words alone.
            .child(div().flex_none().text_color(c("f_muted")).child(did))
            .child(h_flex().w(px(84.0)).flex_none().justify_end().text_size(px(11.5)).text_color(c("f_muted")).child(ago(&r.at, now)))
            .into_any_element()
    }

    /// Events tab (FEN-374): a table, newest first, one line per row
    /// (Time | Kind | Thread | What happened | Action taken). A click opens a
    /// row's full text; the Thread cell opens the thread. "Older" reads the
    /// page before the oldest event shown.
    fn ingestion_events(
        &self,
        d: &IngestionDetail,
        loading: bool,
        expanded: Option<&str>,
        show_all: bool,
        now: u64,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let all = event_rows(&d.status, &d.events);
        if all.is_empty() {
            return para(t("ingestion_no_events"));
        }
        // FEN-388: routine rows (ok runs, review lists, start-ups, the
        // person's own checks) only with "Show all".
        let routine = all.iter().filter(|r| r.routine).count();
        let rows: Vec<EventRow> = if show_all { all } else { all.into_iter().filter(|r| !r.routine).collect() };
        let toggle = (routine > 0).then(|| {
            let label = if show_all {
                t("ingestion_show_important")
            } else {
                tf("ingestion_show_all", &[("n", &routine.to_string())])
            };
            secondary_button("ingestion-show-all", label, false)
                .flex_none()
                .on_click(cx.listener(|this, _, _, cx| this.toggle_ingestion_show_all(cx)))
        });
        let intro = h_flex()
            .gap(px(16.0))
            .child(div().flex_1().min_w_0().child(para(t("ingestion_events_explained"))))
            .children(toggle);
        if rows.is_empty() {
            return v_flex().gap(px(10.0)).child(intro).child(muted_note(t("ingestion_quiet"))).into_any_element();
        }
        let header = h_flex()
            .h(px(30.0))
            .px(px(12.0))
            .gap(px(COL_GAP))
            .sep_b()
            .text_size(px(11.5))
            .font_weight(FontWeight::SEMIBOLD)
            .text_color(c("f_muted"))
            .child(div().w(px(COL_TIME)).flex_none().truncate().child(t("ingestion_col_time")))
            .child(div().w(px(COL_KIND)).flex_none().truncate().child(t("ingestion_col_kind")))
            .child(div().w(px(COL_THREAD)).flex_none().truncate().child(t("ingestion_col_thread")))
            .child(div().flex_1().min_w_0().truncate().child(t("ingestion_col_what")))
            .child(div().w(px(COL_ACTION)).flex_none().truncate().child(t("ingestion_col_action")));
        let shown: Vec<EventRow> = rows.into_iter().take(SHOWN).collect();
        let last = shown.len().saturating_sub(1);
        let mut table = v_flex().rounded(px(10.0)).overflow_hidden().bg(c("f_card")).child(header);
        for (i, r) in shown.into_iter().enumerate() {
            let open = expanded == Some(r.key.as_str());
            table = table.child(self.event_row_view(i, r, open, i == last, now, cx));
        }
        v_flex()
            .gap(px(10.0))
            .child(intro)
            .child(table)
            .when(d.more, |el| {
                el.child(
                    h_flex().justify_center().child(
                        secondary_button("ingestion-older", t(if loading { "ingestions_loading" } else { "ingestion_older" }), false)
                            .on_click(cx.listener(|this, _, _, cx| this.load_older_ingestion_events(cx))),
                    ),
                )
            })
            .into_any_element()
    }

    fn event_row_view(&self, i: usize, r: EventRow, open: bool, last: bool, now: u64, cx: &mut Context<Self>) -> AnyElement {
        let key = r.key.clone();
        let no_action = r.action.is_empty();
        let thread = match &r.thread {
            Some((reference, number)) => {
                let number = *number;
                div()
                    .id(("ingestion-event-thread", i))
                    .w(px(COL_THREAD))
                    .flex_none()
                    .truncate()
                    .text_color(c("f_text"))
                    .cursor_pointer()
                    .hover(|s| s.underline())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.open_event_thread(number, window, cx);
                    }))
                    .child(reference.clone())
                    .into_any_element()
            }
            None => div().w(px(COL_THREAD)).flex_none().text_color(c("f_muted")).child("—").into_any_element(),
        };
        let line = div()
            .id(("ingestion-event", i))
            .h(px(34.0))
            .px(px(12.0))
            .flex()
            .items_center()
            .gap(px(COL_GAP))
            .text_size(px(12.5))
            .cursor_pointer()
            .when(open, |d| d.bg(c("f_expanded")))
            .hover(|s| s.bg(c("f_expanded")))
            .on_click(cx.listener(move |this, _, _, cx| this.toggle_ingestion_event(key.clone(), cx)))
            .child(div().w(px(COL_TIME)).flex_none().truncate().text_size(px(12.0)).text_color(c("f_muted")).child(ago(&r.at, now)))
            .child(
                h_flex()
                    .w(px(COL_KIND))
                    .flex_none()
                    .gap(px(7.0))
                    .child(div().size(px(6.0)).flex_none().rounded_full().bg(c(r.tone)))
                    .child(div().min_w_0().truncate().text_size(px(12.0)).text_color(c("f_text")).child(r.kind.clone())),
            )
            .child(thread)
            .child(div().flex_1().min_w_0().truncate().text_color(c("f_text")).child(r.what.clone()))
            .child(
                div()
                    .w(px(COL_ACTION))
                    .flex_none()
                    .truncate()
                    .text_size(px(12.0))
                    .text_color(if no_action { c("f_muted") } else { c("f_text") })
                    .child(if no_action { "—".to_owned() } else { r.action.clone() }),
            );
        let mut out = v_flex().when(!last || open, |d| d.sep_b()).child(line);
        if open {
            let mut facts = vec![(t("ingestion_x_time"), crate::local_time::stamp(&r.at))];
            if !r.acted_at.is_empty() {
                facts.push((t("ingestion_x_acted"), crate::local_time::stamp(&r.acted_at)));
            }
            facts.push((t("ingestion_x_what"), r.what.clone()));
            facts.extend(r.more.iter().cloned());
            out = out.child(
                v_flex()
                    .px(px(12.0))
                    .py(px(10.0))
                    .gap(px(6.0))
                    .bg(c("f_expanded"))
                    .children(facts.into_iter().map(|(k, v)| {
                        h_flex()
                            .items_start()
                            .gap(px(12.0))
                            .child(div().w(px(COL_TIME + COL_GAP + COL_KIND)).flex_none().text_size(px(12.0)).text_color(c("f_muted")).child(k))
                            .child(div().flex_1().min_w_0().text_size(px(12.5)).line_height(relative(1.5)).text_color(c("f_text")).child(v))
                    })),
            );
        }
        out.into_any_element()
    }

    /// FEN-456: "View implementation": what it runs, read-only (a script
    /// or command as plain monospace; for a built-in, how it judges in
    /// words), its recent logs, and Check now / Test connection.
    fn ingestion_implementation(&self, st: &IngestionStatus, face: Option<&board::WatcherFace>, asked: Option<&'static str>, cx: &mut Context<Self>) -> AnyElement {
        let code = |text: String, selector: &'static str| {
            div()
                .debug_selector(move || selector.into())
                .p(px(10.0))
                .rounded(px(8.0))
                .bg(c("f_card"))
                .font_family(crate::settings::DEFAULT_FONT)
                .text_size(px(11.5))
                .line_height(relative(1.5))
                .text_color(c("f_text"))
                .child(text)
                .into_any_element()
        };
        let script = face.map(|f| f.script.trim()).filter(|s| !s.is_empty()).map(str::to_owned);
        let runs = match script {
            Some(source) => code(source, "ingestion-script"),
            None => para(about_of(st)),
        };
        let logs: Vec<String> = st.logs.iter().rev().take(LOG_LINES).rev().cloned().collect();
        let logs = if logs.is_empty() {
            para(t("ingestion_no_logs"))
        } else {
            v_flex()
                .debug_selector(|| "ingestion-logs".into())
                .p(px(10.0))
                .rounded(px(8.0))
                .bg(c("f_card"))
                .font_family(crate::settings::DEFAULT_FONT)
                .text_size(px(11.5))
                .text_color(c("f_muted"))
                .children(logs.into_iter().map(|l| div().child(l)))
                .into_any_element()
        };
        let buttons = h_flex()
            .gap(px(8.0))
            .child(
                secondary_button("ingestion-restart", t("ingestion_restart"), false)
                    .on_click(cx.listener(|this, _, _, cx| this.ask_ingestion("restart", cx))),
            )
            .child(
                secondary_button("ingestion-probe", t("ingestion_probe_now"), false)
                    .on_click(cx.listener(|this, _, _, cx| this.ask_ingestion("probe", cx))),
            )
            .when_some(asked, |d, a| {
                d.child(div().text_size(px(12.0)).text_color(c("f_muted")).child(t(if a == "restart" { "ingestion_restarting" } else { "ingestion_probing" })))
            });
        v_flex()
            .gap(px(18.0))
            .child(runs)
            .child(section(t("ingestion_logs"), logs))
            .child(buttons)
            .into_any_element()
    }
}

fn section(label: String, body: impl IntoElement) -> Div {
    v_flex()
        .gap(px(8.0))
        .child(div().text_size(px(12.0)).font_weight(FontWeight::MEDIUM).text_color(c("f_muted")).child(label))
        .child(body)
}

fn para(text: String) -> AnyElement {
    div().text_size(px(13.0)).line_height(relative(1.55)).text_color(c("f_text")).child(text).into_any_element()
}

fn muted_note(text: String) -> AnyElement {
    div().py(px(40.0)).flex().justify_center().text_size(px(12.5)).text_color(c("f_muted")).child(text).into_any_element()
}

fn health_word(health: &str) -> String {
    match health {
        "ok" | "down" | "degraded" | "suspicious" | "starting" => t(&format!("ingestion_{health}")),
        other => other.to_owned(),
    }
}

pub(in crate::app) fn builtin_title_in(name: &str, language: &str) -> Option<String> {
    let key = match name {
        "board-patrol" => "ingestion_title_board_patrol",
        watcher_ledger::REVIEW => "ingestion_title_watcher_review",
        watcher_ledger::DEMAND => "ingestion_title_demand_review",
        "agenda" => "ingestion_title_agenda",
        "agenda-align" => "ingestion_title_agenda_align",
        _ => return None,
    };
    Some(crate::i18n::text_in(key, language))
}

pub(in crate::app) fn builtin_title(name: &str) -> Option<String> {
    builtin_title_in(name, crate::i18n::language())
}

fn title_of(st: &IngestionStatus) -> String {
    if let Some(title) = builtin_title(&st.name) {
        return title;
    }
    if !st.title.is_empty() { st.title.clone() } else { st.name.clone() }
}

fn about_of(st: &IngestionStatus) -> String {
    match st.name.as_str() {
        "board-patrol" => tf(
            "ingestion_about_board_patrol",
            &[("every", &span(st.cadence_ms()))],
        ),
        watcher_ledger::REVIEW => tf("ingestion_about_watcher_review", &[("every", &span(st.cadence_ms()))]),
        watcher_ledger::DEMAND => tf("ingestion_about_demand_review", &[("every", &span(st.cadence_ms()))]),
        "agenda" => t("ingestion_about_agenda"),
        "agenda-align" => t("ingestion_about_agenda_align"),
        _ => tf("ingestion_about", &[("every", &span(st.cadence_ms()))]),
    }
}

/// A duration in minutes or hours, e.g. "5 min".
fn span(ms: u64) -> String {
    let m = ms / 60_000;
    // FEN-639: a whole number of hours reads as hours ("every 1 h", not
    // "every 60 min"); other spans under two hours stay in minutes.
    if m >= 120 || (m >= 60 && m % 60 == 0) {
        tf("ingestion_hours", &[("n", &(m / 60).to_string())])
    } else if m >= 1 {
        tf("ingestion_minutes", &[("n", &m.to_string())])
    } else {
        tf("ingestion_seconds", &[("n", &(ms / 1000).to_string())])
    }
}

/// "2 min ago", "just now".
fn ago(at: &str, now: u64) -> String {
    if !is_set(at) {
        return String::new();
    }
    let ms = sessions::rfc3339_ms(at);
    if now.saturating_sub(ms) < 60_000 {
        return t("ingestion_just_now");
    }
    tf("ingestion_ago", &[("d", &span(now.saturating_sub(ms)))])
}

/// One run in plain words.
fn run_text(st: &IngestionStatus, b: &IngestionBeat) -> String {
    if !b.ok {
        return tf("ingestion_run_failed", &[("error", &b.error)]);
    }
    let n = |k: &str| b.counts.get(k).copied().unwrap_or(0).to_string();
    match st.name.as_str() {
        "board-patrol" if b.counts.get("running").copied().unwrap_or(0) == 0 => {
            tf("ingestion_run_patrol_idle", &[("threads", &n("threads"))])
        }
        "board-patrol" if b.counts.get("abnormal").copied().unwrap_or(0) == 0 => {
            tf("ingestion_run_patrol_ok", &[("threads", &n("threads")), ("running", &n("running"))])
        }
        "board-patrol" => tf(
            "ingestion_run_patrol_found",
            &[("threads", &n("threads")), ("running", &n("running")), ("abnormal", &n("abnormal"))],
        ),
        // FEN-466: in words, not "got 0 items".
        _ if b.items == 0 => t("ingestion_run_clear"),
        _ => tf("ingestion_run_found", &[("n", &b.items.to_string())]),
    }
}

/// A finding about a thread, e.g. "FEN-318 had no output for 25 min".
fn finding_text(e: &IngestionEvent) -> Option<String> {
    let args = [
        ("ref", e.reference.as_str()),
        ("n", &e.minutes.to_string()),
        ("count", &e.count.to_string()),
        ("other", e.other.as_str()),
    ];
    let key = match e.code.as_str() {
        "stuck" => "ingestion_f_stuck",
        "gone" => "ingestion_f_gone",
        "permission" => "ingestion_f_permission",
        "looping" => "ingestion_f_looping",
        "conflict" => "ingestion_f_conflict",
        _ => return None,
    };
    Some(args.iter().fold(t(key), |s, (k, v)| s.replace(&format!("{{{k}}}"), v)))
}

/// A feed event in plain words. Never empty: an event this build doesn't
/// know (an older or newer board, a missing field) falls back to its stored
/// English text, then to its kind.
fn event_text(e: &IngestionEvent) -> String {
    let words = event_words(e);
    if !words.trim().is_empty() {
        return words;
    }
    if !e.text.trim().is_empty() {
        return e.text.clone();
    }
    if e.kind.is_empty() { t("ingestion_event_unknown") } else { e.kind.clone() }
}

fn event_words(e: &IngestionEvent) -> String {
    match e.kind.as_str() {
        "finding" => finding_text(e).unwrap_or_else(|| e.text.clone()),
        "review" if e.code == "review_list" => tf("ingestion_review_list", &[("n", &e.count.to_string())]),
        "health" => {
            let mut s = health_what(e);
            if !e.detail.is_empty() {
                s = format!("{s} — {}", e.detail);
            }
            s
        }
        "action" => {
            let detail = e.detail.as_str();
            let did = match e.verb.as_str() {
                "create" => tf("ingestion_v_create", &[("text", detail)]),
                "stop" => t("ingestion_v_stop"),
                "follow_up" => tf("ingestion_v_follow_up", &[("text", detail)]),
                "retry" => t("ingestion_v_retry"),
                "done" => t("ingestion_v_done"),
                "reopen" => t("ingestion_v_reopen"),
                "answer" => t("ingestion_v_answer"),
                "note" => tf("ingestion_v_note", &[("text", detail)]),
                // The person's own Restart / Probe now.
                "restart" => return t("ingestion_v_restart"),
                "probe" => return tf("ingestion_v_probe", &[("result", detail)]),
                _ => return e.text.clone(),
            };
            match finding_text(e) {
                Some(f) => tf("ingestion_finding_did", &[("finding", &f), ("did", &did)]),
                None => did,
            }
        }
        _ => e.text.clone(),
    }
}

/// "Health: Starting → OK", or "Health → OK" when the event doesn't say
/// what it was before (FEN-374: events stored before `from` existed showed
/// "Health changed from  to OK"). Older events keep it only in their
/// English text, "Board patrol starting → ok".
fn health_what(e: &IngestionEvent) -> String {
    let from = health_from(e);
    let to = if e.health.trim().is_empty() { t("ingestion_event_unknown") } else { health_word(&e.health) };
    if from.is_empty() || from == e.health {
        tf("ingestion_health_to", &[("to", &to)])
    } else {
        tf("ingestion_health_change", &[("from", &health_word(&from)), ("to", &to)])
    }
}

/// Why the health changed. FEN-467: a watcher's end time comes as a
/// timestamp and shows in the local time zone, not as the server's UTC text.
fn health_reason(e: &IngestionEvent) -> Option<String> {
    if e.code == "retired" && is_set(&e.until) {
        return Some(tf("ingestion_retired_until", &[("time", &crate::local_time::stamp(&e.until))]));
    }
    Some(e.detail.trim().to_owned()).filter(|d| !d.is_empty())
}

/// The health a health event changed from; older events keep it only in
/// their English text. Empty when unknown.
fn health_from(e: &IngestionEvent) -> String {
    if !e.from.trim().is_empty() {
        return e.from.trim().to_owned();
    }
    e.text
        .split_once(" → ")
        .and_then(|(before, _)| before.split_whitespace().last())
        .map(str::to_lowercase)
        .filter(|w| matches!(w.as_str(), "ok" | "down" | "degraded" | "suspicious" | "starting"))
        .unwrap_or_default()
}

fn trouble(health: &str) -> bool {
    matches!(health, "down" | "degraded" | "suspicious")
}

/// FEN-410: `mark` centred on one line of `font` px text (the window's
/// 1.45 line height), so an icon at the start of a text row sits on the
/// line's middle, not its top, however many lines the text wraps to.
fn on_line(font: f32, mark: impl IntoElement) -> Div {
    h_flex().h(px(font * 1.45)).flex_none().items_center().child(mark)
}

/// FEN-388: a check mark when all is well, else an exclamation mark, in the
/// card's status line and the Overview's first line.
fn status_mark(fine: bool, size: f32) -> AnyElement {
    if fine {
        // FEN-410 (the user): white on dark, the primary text colour on light.
        ui::icon("check", size, c("f_text")).flex_none().into_any_element()
    } else {
        div()
            .size(px(size))
            .flex_none()
            .flex()
            .items_center()
            .justify_center()
            .text_size(px(size * 0.9))
            .font_weight(FontWeight::BOLD)
            .text_color(c("orange"))
            .child("!")
            .into_any_element()
    }
}

/// FEN-445: a watcher's icon in its row: the one the owner agent drew,
/// else the built-in one's, else the default glyph.
fn watcher_icon(st: &IngestionStatus, face: Option<&board::WatcherFace>, color: Hsla) -> Svg {
    let builtin = match st.name.as_str() {
        "board-patrol" => "routine-recovery",
        watcher_ledger::REVIEW => "routine-upkeep",
        "agenda" | watcher_ledger::DEMAND => "routine-progress",
        "agenda-align" => "routine-alignment",
        _ => "watcher-default",
    };
    ui::watcher_icon(face.map(|f| f.icon.as_str()).unwrap_or(""), builtin, WATCHER_ICON, color)
}

/// The icon's size in a row (24-grid drawings at 16 px, like our icons
/// and Grok Bot's Routines icons).
const WATCHER_ICON: f32 = 16.0;
/// FEN-445: the icon's ink, as a share of the text colour (Grok Bot's
/// `--sand-text-secondary`: #1c1c1c at 68 % light, #f5f5f5 at 66 % dark).
const ICON_ALPHA: f32 = 0.68;

fn is_retired(st: &IngestionStatus, face: Option<&board::WatcherFace>) -> bool {
    face.is_some_and(|face| face.state == "retired") || st.health == "retired"
}

/// The connection status a routine shows while its service needs the
/// person (FEN-563: only then; connected shows nothing). FEN-689: a service
/// whose parts connect separately says which part works and which waits,
/// e.g. "Bot online, Personal DMs awaiting login".
#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct ConnectionBadge {
    pub label: String,
    pub state: &'static str,
    pub actionable: bool,
}

/// FEN-689 / FEN-722: connection status shown as a right-aligned badge.
/// Connected shows a quiet badge; actionable states (reauth, disconnected,
/// error) show each part when a service splits its login, else the state copy.
/// FEN-730: whether a connection status is drawn as plain muted text
/// rather than a badge: only a healthy connection, never a failed login.
pub(super) fn connection_badge_quiet(state: &str, failed: bool) -> bool {
    state == "connected" && !failed
}

pub(super) fn connection_badge(face: &board::WatcherFace) -> Option<ConnectionBadge> {
    if face.connection == "connected" {
        return Some(ConnectionBadge {
            label: t("connection_connected"),
            state: "connected",
            actionable: false,
        });
    }
    let (state, fallback) = match face.connection.as_str() {
        "reauth" => ("reauth", "connection_reauth"),
        "disconnected" => ("disconnected", "connection_disconnected"),
        "error" => ("error", "connection_error"),
        _ => return None,
    };
    let parts: Vec<(&str, String)> = face
        .connection_parts
        .iter()
        .filter(|part| !part.name.trim().is_empty())
        .filter_map(|part| {
            let key = match part.state.as_str() {
                "connected" => "connection_part_connected",
                "reauth" => "connection_part_reauth",
                "disconnected" => "connection_part_disconnected",
                "error" => "connection_part_error",
                _ => return None,
            };
            let name = part.name.trim();
            Some((name, tf(key, &[("name", name)])))
        })
        .collect();
    let label = if parts.len() > 1 || (parts.len() == 1 && !parts[0].0.eq_ignore_ascii_case(face.service_title.trim())) {
        parts.into_iter().map(|(_, text)| text).collect::<Vec<_>>().join(&t("connection_part_separator"))
    } else {
        t(fallback)
    };
    Some(ConnectionBadge { label, state, actionable: true })
}

/// FEN-445: when a watcher last woke Fennec, as a Sessions card says an
/// age ("5m", "2h", "3d"); None when it never did.
fn last_fired(ledger: Option<&board::WatcherLedger>, now: u64) -> Option<String> {
    let at = ledger.map(|l| l.last_fired.as_str()).filter(|at| is_set(at))?;
    Some(sessions::age(sessions::rfc3339_ms(at), now))
}

/// FEN-466: the row's time: when it last fired, else when it last checked
/// (a trigger that only ever handed its fires to a task, or never fired,
/// showed nothing).
fn last_seen(st: &IngestionStatus, ledger: Option<&board::WatcherLedger>, now: u64) -> Option<String> {
    last_fired(ledger, now).or_else(|| {
        let at = st.last.as_ref().map(|b| b.at.as_str()).or_else(|| st.runs.last().map(|b| b.at.as_str())).filter(|at| is_set(at))?;
        Some(sessions::age(sessions::rfc3339_ms(at), now))
    })
}

/// FEN-445: a watcher's row line: what it watches, in one plain sentence
/// (the owner agent's `what`; built-in ones are worded here).
fn what_of(st: &IngestionStatus, face: Option<&board::WatcherFace>) -> String {
    match st.name.as_str() {
        "board-patrol" => t("ingestion_line_board_patrol"),
        watcher_ledger::REVIEW => t("ingestion_line_watcher_review"),
        watcher_ledger::DEMAND => t("ingestion_line_demand_review"),
        "agenda" => t("ingestion_line_agenda"),
        "agenda-align" => t("ingestion_line_agenda_align"),
        _ => face.map(|f| f.what.trim()).filter(|w| !w.is_empty()).map(str::to_owned).unwrap_or_else(|| t("ingestion_line_other")),
    }
}

/// FEN-410: the watchers whose latest catch (the finding, or what Fennec
/// did about it) changed from `old` to `new`.
fn acted(old: &crate::board::IngestionFeed, new: &crate::board::IngestionFeed) -> Vec<String> {
    let mark = |c: &IngestionCatch| (c.finding.id, c.action.as_ref().map(|a| a.id));
    new.caught
        .iter()
        .filter(|(name, c)| old.caught.get(*name).map(mark) != Some(mark(c)))
        .map(|(name, _)| name.clone())
        .collect()
}

/// FEN-388: the Overview's first line: (all well, headline, what it last
/// saw or what is being done about it).
fn hero_status(st: &IngestionStatus, now: u64) -> (bool, String, String) {
    match st.health.as_str() {
        h if trouble(h) => (false, t(&format!("ingestion_s_{h}")), t("ingestion_s_fixing_sub")),
        // FEN-457: a trigger whose first check is a while off says so,
        // quietly, rather than "starting" for hours.
        "starting" if st.last.is_none() => match first_check_in(st, now) {
            Some(wait) => (true, t("ingestion_not_checked"), tf("ingestion_first_check", &[("d", &span(wait))])),
            None => (true, t("ingestion_card_starting"), t("ingestion_s_starting_sub")),
        },
        _ => match &st.last {
            Some(b) => (true, t("ingestion_all_good"), format!("{} · {}", ago(&b.at, now), run_text(st, b))),
            None => (true, t("ingestion_all_good"), String::new()),
        },
    }
}

/// How long until a trigger's first check, when it is a minute or more off.
fn first_check_in(st: &IngestionStatus, now: u64) -> Option<u64> {
    if !is_set(&st.next) {
        return None;
    }
    let wait = sessions::rfc3339_ms(&st.next).saturating_sub(now);
    (wait >= 60_000).then_some(wait)
}

fn routine_schedule(st: &IngestionStatus, face: Option<&board::WatcherFace>, now: u64) -> String {
    if face.is_some_and(|face| face.state == "retired") {
        return t("ingestion_stopped");
    }
    match st.name.as_str() {
        "agenda" => return t("routine_schedule_agenda"),
        "agenda-align" => return t("routine_schedule_agenda_align"),
        watcher_ledger::REVIEW => return t("routine_schedule_watcher_review"),
        _ => {}
    }
    let mut text = if st.cadence_ms() > 0 {
        tf("routine_every", &[("every", &span(st.cadence_ms()))])
    } else if is_set(&st.running) {
        t("routine_continuous")
    } else {
        t("routine_condition")
    };
    if let Some(wait) = first_check_in(st, now) {
        text.push_str("\n");
        text.push_str(&tf("routine_next", &[("when", &span(wait))]));
    }
    text
}

/// One line of the Events table (FEN-374).
#[derive(Clone, Debug)]
struct EventRow {
    /// Stable across reads, for the opened row.
    key: String,
    at: String,
    /// When the owner agent acted on it, if its action is on this row.
    acted_at: String,
    kind: String,
    /// A palette key for the dot.
    tone: &'static str,
    /// e.g. ("FEN-334", 334).
    thread: Option<(String, u64)>,
    /// One line in the table; whole when opened.
    what: String,
    /// Empty: nothing was done ("—").
    action: String,
    /// Shown only when the row is opened: (label, full text).
    more: Vec<(String, String)>,
    /// FEN-388: nothing the person needs (an ok run, a review list, a
    /// start-up, their own check): Activity hides it until "Show all".
    routine: bool,
}

/// Runs and events as table rows, newest first. An owner agent action
/// about a thread goes on the row of the finding it answers (same thread
/// and finding, within `MERGE_MS`) instead of a second row saying the same.
/// FEN-642: a script run that found items is merged into the concrete finding
/// row(s) emitted by that same run, and duplicate review-list events within
/// the same minute are collapsed to one row.
fn event_rows(st: &IngestionStatus, events: &[IngestionEvent]) -> Vec<EventRow> {
    const RUN_FINDING_WINDOW_MS: u64 = 10_000;
    const REVIEW_DEDUP_MS: u64 = 60_000;
    let finding_times: Vec<u64> = events
        .iter()
        .filter(|e| e.kind == "finding")
        .map(|e| sessions::rfc3339_ms(&e.at))
        .filter(|&at| at > 0)
        .collect();
    let mut rows: Vec<(u64, EventRow)> = st
        .runs
        .iter()
        .filter_map(|b| {
            let at = sessions::rfc3339_ms(&b.at);
            let redundant_script_run = st.name != "board-patrol"
                && b.ok
                && b.items > 0
                && at > 0
                && finding_times.iter().any(|&f_at| at.abs_diff(f_at) <= RUN_FINDING_WINDOW_MS);
            (!redundant_script_run).then(|| (at, run_row(st, b)))
        })
        .collect();
    let mut sorted: Vec<&IngestionEvent> = events.iter().collect();
    sorted.sort_by_key(|e| (sessions::rfc3339_ms(&e.at), e.id));
    // Findings an action may still land on: (row index, ref, code, at).
    let mut findings: Vec<(usize, &str, &str, u64)> = Vec::new();
    let mut last_review: Option<(u64, Option<u64>)> = None;
    for e in sorted {
        let at = sessions::rfc3339_ms(&e.at);
        if e.kind == "review" {
            let count = review_count(e);
            if let Some((prev_at, prev_count)) = last_review {
                if count == prev_count && at.saturating_sub(prev_at) <= REVIEW_DEDUP_MS {
                    continue;
                }
            }
            last_review = Some((at, count));
        }
        if e.kind == "action" && !e.reference.is_empty() {
            let found = findings
                .iter()
                .rev()
                .find(|(_, r, code, f)| *r == e.reference && *code == e.code && at >= *f && at - f <= MERGE_MS)
                .map(|f| f.0);
            if let (Some(i), Some(did)) = (found, action_word(e)) {
                let row = &mut rows[i].1;
                row.action = if row.action.is_empty() || row.action == t("ingestion_a_woken") {
                    did
                } else {
                    format!("{}, {did}", row.action)
                };
                row.acted_at = e.at.clone();
                row.more.extend(action_more(e));
                continue;
            }
        }
        if e.kind == "finding" && !e.reference.is_empty() {
            findings.push((rows.len(), e.reference.as_str(), e.code.as_str(), at));
        }
        rows.push((at, event_row(e)));
    }
    rows.sort_by(|a, b| b.0.cmp(&a.0));
    rows.into_iter().map(|(_, r)| r).collect()
}

fn run_row(st: &IngestionStatus, b: &IngestionBeat) -> EventRow {
    EventRow {
        key: format!("run-{}", b.at),
        at: b.at.clone(),
        acted_at: String::new(),
        kind: t("ingestion_k_run"),
        tone: if b.ok { "f_muted" } else { "orange" },
        thread: None,
        what: run_text(st, b),
        action: String::new(),
        more: Vec::new(),
        routine: b.ok,
    }
}

fn event_row(e: &IngestionEvent) -> EventRow {
    let mut row = EventRow {
        key: format!("event-{}", e.id),
        at: e.at.clone(),
        acted_at: String::new(),
        kind: if e.kind.trim().is_empty() { t("ingestion_event_unknown") } else { e.kind.clone() },
        tone: "f_muted",
        thread: thread_of(e),
        what: event_text(e),
        action: String::new(),
        more: Vec::new(),
        routine: false,
    };
    match e.kind.as_str() {
        "finding" => {
            row.kind = t("ingestion_k_finding");
            row.tone = "orange";
            if let Some(w) = finding_what(e) {
                row.what = w;
            }
            row.action = t("ingestion_a_woken");
            if matches!(e.code.as_str(), "fix" | "watcher") {
                fire_row(e, &mut row);
            }
        }
        "review" => {
            row.kind = t("ingestion_k_review");
            row.tone = "accent";
            row.routine = true;
            if let Some(n) = review_count(e) {
                row.what = tf("ingestion_w_review", &[("n", &n.to_string())]);
                row.action = t("ingestion_a_review");
            }
        }
        "health" => {
            row.kind = t("ingestion_k_health");
            row.tone = health_tone(&e.health);
            row.what = health_what(e);
            // Starting → OK is routine; trouble, and getting out of it, isn't.
            row.routine = !trouble(&e.health) && !trouble(&health_from(e));
            if matches!(e.health.as_str(), "down" | "suspicious") {
                row.action = t("ingestion_a_woken");
            }
            if let Some(reason) = health_reason(e) {
                row.more.push((t("ingestion_x_reason"), reason));
            }
        }
        "action" if matches!(e.verb.as_str(), "restart" | "probe") => {
            row.kind = t("ingestion_k_you");
            row.tone = "ok";
            row.routine = true;
        }
        "action" => {
            row.kind = t("ingestion_k_action");
            row.tone = "ok";
            if let Some(did) = action_word(e) {
                row.action = did;
                if let Some(w) = finding_what(e) {
                    row.what = w;
                } else if !e.detail.trim().is_empty() {
                    row.what = e.detail.trim().to_owned();
                }
                row.more.extend(action_more(e));
            }
        }
        _ => {}
    }
    if row.what.trim().is_empty() {
        row.what = event_text(e);
    }
    row
}

/// FEN-466: a trigger's fire: what fired it (the script's own line, then
/// each failure when opened) and, for a standing fix, what came of it.
fn fire_row(e: &IngestionEvent, row: &mut EventRow) {
    let mut lines = e.detail.lines().map(str::trim).filter(|l| !l.is_empty());
    if let Some(first) = lines.next() {
        // Its text also says what Fennec did (and, before FEN-466, only
        // "Title: FEN-12"); the detail starts with what fired it.
        row.what = first.to_owned();
        let rest: Vec<&str> = if e.verb.is_empty() { Vec::new() } else { lines.collect() };
        if !rest.is_empty() {
            row.more.push((t("ingestion_x_failures"), rest.join("\n")));
        }
    }
    if e.code != "fix" {
        return;
    }
    let reference = e.reference.trim();
    row.action = match e.verb.as_str() {
        "handed" if !reference.is_empty() => tf("ingestion_a_handed", &[("ref", reference)]),
        "root" => t("ingestion_a_root"),
        "held" => t("ingestion_a_held"),
        _ if !reference.is_empty() => tf("ingestion_a_filed", &[("ref", reference)]),
        _ => t("ingestion_a_woken"),
    };
}

/// "FEN-334" → ("FEN-334", 334); None when the event names no thread.
fn thread_of(e: &IngestionEvent) -> Option<(String, u64)> {
    let r = e.reference.trim();
    let n = r.rsplit('-').next()?.parse::<u64>().ok()?;
    Some((r.to_owned(), n))
}

/// A finding without its thread (that is the Thread column), e.g. "No
/// output for 21 min".
fn finding_what(e: &IngestionEvent) -> Option<String> {
    let key = match e.code.as_str() {
        "stuck" => "ingestion_w_stuck",
        "gone" => "ingestion_w_gone",
        "permission" => "ingestion_w_permission",
        "looping" => "ingestion_w_looping",
        "conflict" => "ingestion_w_conflict",
        "ended" => "ingestion_w_ended",
        _ => return None,
    };
    Some(tf(key, &[("n", &e.minutes.to_string()), ("count", &e.count.to_string()), ("other", &e.other)]))
}

/// How many threads a review event was about; older events only say it in
/// their text ("6 threads in review (cap 5) → list for the person").
fn review_count(e: &IngestionEvent) -> Option<u64> {
    if e.code == "review_list" && e.count > 0 {
        return Some(e.count);
    }
    if !e.text.contains("review") {
        return None;
    }
    let digits: String = e.text.trim_start().chars().take_while(char::is_ascii_digit).collect();
    digits.parse().ok()
}

/// The owner agent's action in a few words, for the Action column.
fn action_word(e: &IngestionEvent) -> Option<String> {
    let key = match e.verb.as_str() {
        "create" => "ingestion_a_create",
        "stop" => "ingestion_a_stop",
        "follow_up" => "ingestion_a_follow_up",
        "retry" => "ingestion_a_retry",
        "done" => "ingestion_a_done",
        "reopen" => "ingestion_a_reopen",
        "answer" => "ingestion_a_answer",
        "note" => "ingestion_a_note",
        _ => return None,
    };
    Some(t(key))
}

/// What an opened row shows of an action: the whole follow-up or note.
fn action_more(e: &IngestionEvent) -> Option<(String, String)> {
    if e.detail.trim().is_empty() {
        return None;
    }
    match e.verb.as_str() {
        "follow_up" => Some((t("ingestion_x_sent"), e.detail.clone())),
        "note" => Some((t("ingestion_x_note"), e.detail.clone())),
        _ => Some((t("ingestion_x_detail"), e.detail.clone())),
    }
}

fn health_tone(health: &str) -> &'static str {
    match health {
        "ok" => "ok",
        "down" => "blocked",
        "degraded" | "suspicious" => "orange",
        _ => "f_muted",
    }
}

/// The supervisor's checks: (passes, name, what it found).
#[cfg(test)]
mod tests {
    /// FEN-639: an hourly routine said "Checks every 60 min".
    #[test]
    fn whole_hours_read_as_hours() {
        use crate::i18n::tf;
        let min = 60_000;
        assert_eq!(super::span(60 * min), tf("ingestion_hours", &[("n", "1")]));
        assert_eq!(super::span(90 * min), tf("ingestion_minutes", &[("n", "90")]));
        assert_eq!(super::span(59 * min), tf("ingestion_minutes", &[("n", "59")]));
        assert_eq!(super::span(6 * 60 * min), tf("ingestion_hours", &[("n", "6")]));
    }

    /// FEN-639: a fire Fennec was woken for showed "Handling it" (and the
    /// Chinese "in progress" wording) hours after the work was done. The
    /// label must not claim it is ongoing.
    #[test]
    fn a_woken_fire_does_not_read_as_still_in_progress() {
        for (lang, ongoing) in [("en-US", "Handling"), ("zh-CN", "\u{4e2d}")] {
            let text = crate::i18n::text_in("ingestion_a_woken", lang);
            assert!(!text.is_empty() && !text.contains(ongoing), "{lang}: {text}");
        }
    }

    #[test]
    fn builtin_copy_and_schedules_follow_the_catalog() {
        let han = |s: &str| s.chars().any(|ch| ('\u{4E00}'..='\u{9FFF}').contains(&ch));
        let names = ["agenda", "agenda-align", "board-patrol", "watcher-review", "demand-review"];
        let keys = ["agenda", "agenda_align", "board_patrol", "watcher_review", "demand_review"];
        for (name, key) in names.into_iter().zip(keys) {
            let status = crate::board::IngestionStatus { name: name.into(), cadence: 600_000_000_000, ..Default::default() };
            assert_eq!(super::title_of(&status), crate::i18n::t(&format!("ingestion_title_{key}")));
            let en = super::builtin_title_in(name, "en-US").unwrap();
            let zh = super::builtin_title_in(name, "zh-CN").unwrap();
            assert!(!han(&en) && en != name && en != "Board patrol", "{name}: {en}");
            assert!(han(&zh) && zh != name && zh != "Board patrol", "{name}: {zh}");
            if !matches!(name, "board-patrol" | "demand-review") {
                assert_eq!(super::routine_schedule(&status, None, 0), crate::i18n::t(&format!("routine_schedule_{key}")));
            }
        }
        assert_eq!(super::builtin_title_in("ci-main-standing-fix", "zh-CN"), None);
    }

    // Explicit imports: `use super::*` brings gpui's `test` attribute in
    // (FEN-304).
    use super::{acted, event_rows, event_text, hero_status, last_seen, run_text};
    use crate::board::{IngestionDetail, IngestionEvent, IngestionFeed};

    /// FEN-467: a watcher's end time shows in the local time zone; the
    /// server's English text (and any "UTC") is only the fallback.
    #[test]
    fn retired_end_time_is_local() {
        let e: IngestionEvent = serde_json::from_str(
            r#"{"kind": "health", "health": "retired", "code": "retired",
                "detail": "reached 2026-12-01T06:00:00Z", "until": "2026-12-01T06:00:00Z"}"#,
        )
        .unwrap();
        let reason = super::health_reason(&e).unwrap();
        assert!(reason.contains(&crate::local_time::stamp("2026-12-01T06:00:00Z")), "{reason}");
        assert!(!reason.contains("UTC") && !reason.contains("T06"), "{reason}");
        let other = IngestionEvent { code: "down".into(), detail: " missed 3 checks ".into(), ..Default::default() };
        assert_eq!(super::health_reason(&other).as_deref(), Some("missed 3 checks"));
        assert_eq!(super::health_reason(&IngestionEvent::default()), None);
    }

    /// FEN-334: the Events tab with the board's real data: events stored
    /// before they had structured parts (no code, from, verb), unknown
    /// kinds and verbs, empty text, a finding without its thread, a failed
    /// run without counts. Every row reads as text; nothing panics.
    #[test]
    fn events_of_any_shape_render_as_text() {
        let raw = r#"{
          "status": {"name": "board-patrol", "health": "ok", "cadence": 300000000000, "max_run": 120000000000,
            "running": "0001-01-01T00:00:00Z",
            "runs": [
              {"at": "2026-12-01T06:30:48.879493105Z", "ok": true, "items": 195,
               "counts": {"threads": 195, "running": 8, "abnormal": 0}},
              {"at": "2026-12-01T06:35:48Z", "ok": false, "error": "killed after 2m0s (max 2m0s)"},
              {"at": "", "ok": true}
            ]},
          "events": [
            {"id": 1, "at": "2026-12-01T06:09:01.535600146Z", "ingestion": "board-patrol", "kind": "health", "text": "Board patrol starting → ok", "health": "ok"},
            {"id": 2, "at": "2026-12-01T06:10:02.706377204Z", "ingestion": "board-patrol", "kind": "review", "text": "6 threads in review (cap 5) → list for the person"},
            {"id": 3, "at": "not a time", "ingestion": "board-patrol", "kind": "finding", "code": "stuck", "minutes": 12},
            {"id": 4, "ingestion": "owner-agent", "kind": "action", "verb": "teleport"},
            {"id": 5, "kind": "mystery"},
            {"id": 6},
            {"id": 7, "kind": "action", "verb": "follow_up", "code": "looping", "ref": "FEN-1", "count": 3, "detail": "try the other port"}
          ],
          "more": true,
          "unknown_field": [1, 2, 3]
        }"#;
        let d: IngestionDetail = serde_json::from_str(raw).expect("the real shapes parse");
        for e in &d.events {
            assert!(!event_text(e).trim().is_empty(), "event {} has no words", e.id);
        }
        assert!(event_text(&d.events[0]).contains('→') || !event_text(&d.events[0]).is_empty());
        assert!(event_text(&d.events[6]).contains("FEN-1"));
        for b in &d.status.runs {
            assert!(!run_text(&d.status, b).trim().is_empty());
        }
        // A status with nothing in it parses too.
        let _: IngestionDetail = serde_json::from_str("{}").unwrap();
    }

    /// FEN-374: the Events table from the board's real events of
    /// 2026-12-01: a finding and the owner agent's follow-up about it are
    /// one row; old health events without `from` don't read "from  to";
    /// old review events still get their count; every cell has words.
    #[test]
    fn events_table_rows() {
        let raw = r#"{
          "status": {"name": "board-patrol", "health": "ok", "running": "0001-01-01T00:00:00Z", "runs": []},
          "events": [
            {"id": 1, "at": "2026-12-01T06:09:01Z", "ingestion": "board-patrol", "kind": "health", "text": "Board patrol starting → ok", "health": "ok"},
            {"id": 2, "at": "2026-12-01T06:10:02Z", "kind": "review", "text": "6 threads in review (cap 5) → list for the person"},
            {"id": 3, "at": "2026-12-01T06:42:09Z", "kind": "review", "code": "review_list", "count": 3},
            {"id": 4, "at": "2026-12-01T06:56:45Z", "kind": "finding", "ref": "FEN-354", "code": "stuck", "minutes": 21},
            {"id": 5, "at": "2026-12-01T06:56:53Z", "ingestion": "owner-agent", "kind": "action", "ref": "FEN-354", "code": "stuck", "minutes": 21, "verb": "follow_up", "detail": "Where are you?"},
            {"id": 6, "at": "2026-12-01T07:09:15Z", "kind": "action", "text": "board-patrol probed by the person: ok", "verb": "probe", "detail": "ok"},
            {"id": 7, "at": "2026-12-01T07:10:00Z", "kind": "health", "health": "down", "from": "ok", "detail": "no run for 11 min"},
            {"id": 8, "at": "2026-12-01T07:11:00Z", "kind": "action", "ref": "FEN-9", "verb": "retry"},
            {"id": 9, "kind": "mystery", "text": "something new"},
            {"id": 10}
          ]
        }"#;
        let d: IngestionDetail = serde_json::from_str(raw).unwrap();
        let rows = event_rows(&d.status, &d.events);
        // 10 events, the follow-up merged into its finding.
        assert_eq!(rows.len(), 9);
        let stuck = rows.iter().find(|r| r.key == "event-4").unwrap();
        assert_eq!(stuck.thread, Some(("FEN-354".into(), 354)));
        assert!(!stuck.what.contains("FEN-354") && stuck.what.contains("21"));
        assert_eq!(stuck.action, crate::i18n::t("ingestion_a_follow_up"));
        assert!(stuck.more.iter().any(|(_, v)| v == "Where are you?"));
        assert!(rows.iter().all(|r| r.key != "event-5"));
        // Old health event: "Health: Starting → OK", never "from  to".
        let health = &rows.iter().find(|r| r.key == "event-1").unwrap().what;
        assert!(health.contains(&crate::i18n::t("ingestion_starting")), "{health}");
        assert!(!health.contains("  "), "{health}");
        let down = rows.iter().find(|r| r.key == "event-7").unwrap();
        assert_eq!(down.action, crate::i18n::t("ingestion_a_woken"));
        assert!(rows.iter().find(|r| r.key == "event-2").unwrap().what.contains('6'));
        assert!(rows.iter().find(|r| r.key == "event-3").unwrap().what.contains('3'));
        // An action with no finding before it keeps its own row.
        let retry = rows.iter().find(|r| r.key == "event-8").unwrap();
        assert_eq!(retry.thread, Some(("FEN-9".into(), 9)));
        assert_eq!(retry.action, crate::i18n::t("ingestion_a_retry"));
        assert_eq!(rows.iter().find(|r| r.key == "event-9").unwrap().what, "something new");
        for r in &rows {
            assert!(!r.what.trim().is_empty() && !r.kind.trim().is_empty(), "{r:?}");
        }
        // Newest first; events without a time last.
        assert_eq!(rows[0].key, "event-8");
        // FEN-388: what Activity hides until "Show all": review lists,
        // Starting → OK, the person's own probe. Problems, what Fennec did,
        // trouble and unknown events stay.
        let routine: Vec<&str> = rows.iter().filter(|r| r.routine).map(|r| r.key.as_str()).collect();
        assert_eq!(routine, vec!["event-6", "event-3", "event-2", "event-1"]);
    }

    /// FEN-445: a watcher row is its icon, title and what it watches:
    /// built-in ones worded here, declared ones in the owner agent's words,
    /// and nothing about how it is doing (that is in its modal).
    #[test]
    fn card_and_overview_status_in_words() {
        let now = crate::sessions::rfc3339_ms("2026-12-01T07:40:00Z");
        let raw = r#"{
          "ingestions": [
            {"name": "board-patrol", "health": "ok", "cadence": 300000000000,
             "last": {"at": "2026-12-01T07:39:00Z", "ok": true, "counts": {"threads": 210, "running": 8, "abnormal": 0}}},
            {"name": "ci-main", "health": "down", "last": {"at": "2026-12-01T07:00:00Z", "ok": true}},
            {"name": "new", "health": "starting"}
          ],
          "faces": {"ci-main": {"what": "Checks that main's CI is green", "icon": "<svg/>"}}
        }"#;
        let feed: IngestionFeed = serde_json::from_str(raw).unwrap();
        let t = crate::i18n::t;
        let what = |i: usize| super::what_of(&feed.ingestions[i], feed.faces.get(&feed.ingestions[i].name));
        assert_eq!(what(0), t("ingestion_line_board_patrol"));
        assert_eq!(what(1), "Checks that main's CI is green");
        assert_eq!(what(2), t("ingestion_line_other"));
        for i in 0..3 {
            assert!(!what(i).contains('·') && !what(i).contains('→'), "{}", what(i));
        }
        // FEN-445: the time it last woke Fennec, only once it did.
        let ledger: crate::board::WatcherLedger = serde_json::from_str(r#"{"fired": 3, "last_fired": "2026-12-01T05:40:00Z"}"#).unwrap();
        assert_eq!(super::last_fired(Some(&ledger), now), Some(crate::sessions::age(crate::sessions::rfc3339_ms("2026-12-01T05:40:00Z"), now)));
        assert_eq!(super::last_fired(Some(&crate::board::WatcherLedger::default()), now), None);
        assert_eq!(super::last_fired(None, now), None);
        // A drawing the board didn't sanitize is not drawn.
        assert!(!crate::ui::drawn_icon_ok(&feed.faces["ci-main"].icon));
        assert!(crate::ui::drawn_icon_ok(
            r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10.5"/></svg>"#
        ));
        // An older card's copy (stroke 2.25) is still drawn, in today's stroke.
        assert!(crate::ui::drawn_icon_ok(
            r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/></svg>"#
        ));
        assert!(!crate::ui::drawn_icon_ok(
            r#"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" onload="x" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/></svg>"#
        ));
        assert!(!crate::ui::drawn_icon_ok(
            r##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"><use href="#x"/></svg>"##
        ));
        let (fine, head, sub) = hero_status(&feed.ingestions[0], now);
        assert!(fine && head == t("ingestion_all_good") && sub.contains('8'), "{sub}");
        // An older cloud sends no "caught".
        let old: IngestionFeed = serde_json::from_str(r#"{"ingestions": []}"#).unwrap();
        assert!(old.caught.is_empty());
    }

    /// FEN-410: a card lights up when its watcher's latest catch changes
    /// (a new finding, or Fennec acting on it), not when nothing did.
    #[test]
    fn a_watcher_that_acted_is_found() {
        let feed = |caught: &str| -> IngestionFeed {
            serde_json::from_str(&format!(r#"{{"ingestions": [{{"name": "board-patrol"}}], "caught": {caught}}}"#)).unwrap()
        };
        let none = feed("{}");
        let found = feed(r#"{"board-patrol": {"finding": {"id": 9}}}"#);
        let handled = feed(r#"{"board-patrol": {"finding": {"id": 9}, "action": {"id": 10}}}"#);
        assert_eq!(acted(&none, &found), vec!["board-patrol".to_string()]);
        assert_eq!(acted(&found, &handled), vec!["board-patrol".to_string()]);
        assert!(acted(&handled, &handled).is_empty());
        assert!(acted(&handled, &none).is_empty());
        // The pulse: up fast, gone after a second.
        use crate::app::motion_layer::{flash_level, FLASH};
        use std::time::Duration;
        assert!(flash_level(Duration::from_millis(120)).unwrap() > 0.95);
        assert!(flash_level(Duration::from_millis(900)).unwrap() < 0.05);
        assert!(flash_level(FLASH).is_none());
    }

    /// FEN-410/FEN-453: people see Triggers (zh-CN translated), never
    /// "ingestion", FEN-388's "Automation", or the dropped "Senses" and
    /// "Watchers" (and their zh-CN word), in any language.
    #[test]
    fn senses_vocabulary() {
        let all: serde_json::Value = serde_json::from_str(include_str!("../../../native/macos/UI/translations.json")).unwrap();
        let mut checked = 0;
        for (key, langs) in all["messages"].as_object().unwrap() {
            let ours = key.starts_with("desktop.ingestion") || key.starts_with("desktop.watcher_");
            if !ours {
                continue;
            }
            for (lang, text) in langs.as_object().unwrap() {
                let text = text.as_str().unwrap().to_lowercase();
                // The Chinese for "automation", FEN-388's "auto patrol" and FEN-410's "senses".
                for banned in ["ingestion", "automation", "routine", "\u{81ea}\u{52a8}\u{5316}", "\u{81ea}\u{52a8}\u{5de1}\u{68c0}", "\u{611f}\u{77e5}", "\u{4f8b}\u{884c}", "owner agent", "thread", "watcher"] {
                    assert!(!text.contains(banned), "{key} ({lang}) says {banned:?}: {text}");
                }
                // FEN-466 (#661): no arrows (TASTE: restrained, no decoration).
                assert!(!text.contains('\u{2192}'), "{key} ({lang}) has an arrow: {text}");
                if lang.starts_with("en") {
                    assert!(!text.contains(" sense") && !text.starts_with("sense"), "{key} ({lang}) still says sense: {text}");
                }
                checked += 1;
            }
        }
        assert!(checked > 300, "only {checked} strings checked");
        let t = crate::i18n::t;
        assert!(!t("ingestions").is_empty() && t("ingestions") != "desktop.ingestions");
        if t("ingestion_line_other").starts_with("When") {
            assert_eq!(t("ingestions"), "Monitors");
        }
    }

    /// FEN-466 with ci-main-standing-fix's real day: two fires handed to
    /// the open FEN-455, one filed, an event from before FEN-466, and the
    /// checks. A fire says what fired it and what Fennec did; it shows in
    /// "Only what matters"; a clear check reads in words; the row's time
    /// falls back to the last check.
    #[test]
    fn trigger_fires_and_checks() {
        let raw = r#"{
          "status": {"name": "ci-main-standing-fix", "title": "CI", "health": "ok", "running": "0001-01-01T00:00:00Z",
            "last": {"at": "2026-12-01T14:17:00Z", "ok": true, "items": 0},
            "runs": [
              {"at": "2026-12-01T12:34:46Z", "ok": true, "items": 1},
              {"at": "2026-12-01T14:17:00Z", "ok": true, "items": 0}
            ]},
          "events": [
            {"id": 1, "at": "2026-12-01T12:34:45Z", "ingestion": "ci-main-standing-fix", "kind": "finding", "code": "fix", "verb": "handed",
             "ref": "FEN-455", "number": 455, "count": 1, "text": "CI failed on main: Check (check): handed to FEN-455, already on it",
             "detail": "CI failed on main: Check (check)\nCheck / check: internal/board/trigger_test.go:14: move translated copy"},
            {"id": 2, "at": "2026-12-01T15:00:00Z", "ingestion": "ci-main-standing-fix", "kind": "finding", "code": "fix", "verb": "filed",
             "ref": "FEN-470", "number": 470, "count": 1, "text": "CI failed on main: Check: filed FEN-470", "detail": "CI failed on main: Check"},
            {"id": 3, "at": "2026-11-30T10:00:00Z", "ingestion": "ci-main-standing-fix", "kind": "finding", "code": "fix",
             "ref": "FEN-400", "number": 400, "text": "CI: FEN-400", "detail": "make check: gofmt"}
          ]
        }"#;
        let d: crate::board::IngestionDetail = serde_json::from_str(raw).unwrap();
        let t = crate::i18n::t;
        let tf = crate::i18n::tf;
        let rows = event_rows(&d.status, &d.events);
        let important: Vec<_> = rows.iter().filter(|r| !r.routine).collect();
        assert_eq!(important.len(), 3, "{rows:#?}");
        let handed = rows.iter().find(|r| r.key == "event-1").unwrap();
        assert_eq!(handed.what, "CI failed on main: Check (check)");
        assert_eq!(handed.action, tf("ingestion_a_handed", &[("ref", "FEN-455")]));
        assert_eq!(handed.thread, Some(("FEN-455".into(), 455)));
        assert!(handed.more.iter().any(|(_, v)| v.contains("trigger_test.go:14")));
        let filed = rows.iter().find(|r| r.key == "event-2").unwrap();
        assert_eq!(filed.action, tf("ingestion_a_filed", &[("ref", "FEN-470")]));
        assert!(filed.more.is_empty());
        let old = rows.iter().find(|r| r.key == "event-3").unwrap();
        assert_eq!((old.what.as_str(), old.action.clone()), ("make check: gofmt", tf("ingestion_a_filed", &[("ref", "FEN-400")])));
        // Checks: in words, never "items".
        let clear = &d.status.runs[1];
        assert_eq!(run_text(&d.status, clear), t("ingestion_run_clear"));
        assert!(!run_text(&d.status, &d.status.runs[0]).to_lowercase().contains("item"));
        assert!(rows.iter().filter(|r| r.routine).all(|r| r.kind == t("ingestion_k_run")));
        // The row's time: never fired (no ledger) → its last check.
        let now = crate::sessions::rfc3339_ms("2026-12-01T14:20:00Z");
        assert_eq!(last_seen(&d.status, None, now), Some(crate::sessions::age(crate::sessions::rfc3339_ms("2026-12-01T14:17:00Z"), now)));
        let ledger: crate::board::WatcherLedger = serde_json::from_str(r#"{"fired": 2, "last_fired": "2026-12-01T12:45:01Z"}"#).unwrap();
        assert_eq!(last_seen(&d.status, Some(&ledger), now), Some(crate::sessions::age(crate::sessions::rfc3339_ms("2026-12-01T12:45:01Z"), now)));
        let fresh: crate::board::IngestionDetail = serde_json::from_str(r#"{"status": {"name": "new", "health": "starting"}}"#).unwrap();
        assert_eq!(last_seen(&fresh.status, None, now), None);
    }

    /// FEN-642: script routine runs with findings merge into the concrete
    /// finding row; duplicate review-list events in the same minute collapse;
    /// Work progress actions display their detail and localized verb; schedule
    /// copy accurately reflects actual behavior without internal terms.
    #[test]
    fn fen642_routine_results_are_accurate_and_deduplicated() {
        // 1. Script routine: redundant "Checked; found 1" run is omitted when
        //    the concrete finding from that same run is present.
        let script_raw = r#"{
          "status": {"name": "daily-e2e-ux", "title": "Daily UX", "health": "ok", "cadence": 3600000000000,
            "runs": [
              {"at": "2026-12-02T17:16:06.440Z", "ok": true, "items": 1},
              {"at": "2026-12-02T16:16:06.440Z", "ok": true, "items": 0},
              {"at": "2026-12-02T15:16:06.440Z", "ok": false, "error": "exit 1"}
            ]},
          "events": [
            {"id": 1, "at": "2026-12-02T17:16:06.436Z", "ingestion": "daily-e2e-ux", "kind": "finding",
             "code": "fix", "verb": "filed", "ref": "FEN-639", "number": 639,
             "text": "2026-12-03-01 UX patrol: filed FEN-639",
             "detail": "2026-12-03-01 UX patrol"}
          ]
        }"#;
        let script: crate::board::IngestionDetail = serde_json::from_str(script_raw).unwrap();
        let rows = event_rows(&script.status, &script.events);
        assert_eq!(rows.len(), 3, "{rows:#?}");
        assert_eq!(rows[0].key, "event-1");
        assert_eq!(rows[0].what, "2026-12-03-01 UX patrol");
        assert!(rows.iter().all(|r| r.key != "run-2026-12-02T17:16:06.440Z"));
        assert!(rows.iter().any(|r| r.key == "run-2026-12-02T16:16:06.440Z"));
        assert!(rows.iter().any(|r| r.key == "run-2026-12-02T15:16:06.440Z"));

        // 2. Task recovery: duplicate review_list events in the same minute collapse.
        let patrol_raw = r#"{
          "status": {"name": "board-patrol", "health": "ok", "runs": []},
          "events": [
            {"id": 399, "at": "2026-12-02T17:00:25.405Z", "ingestion": "board-patrol", "kind": "review", "code": "review_list", "count": 10},
            {"id": 400, "at": "2026-12-02T17:00:25.415Z", "ingestion": "board-patrol", "kind": "review", "code": "review_list", "count": 10},
            {"id": 401, "at": "2026-12-02T17:05:25.000Z", "ingestion": "board-patrol", "kind": "review", "code": "review_list", "count": 10}
          ]
        }"#;
        let patrol: crate::board::IngestionDetail = serde_json::from_str(patrol_raw).unwrap();
        let patrol_rows = event_rows(&patrol.status, &patrol.events);
        assert_eq!(patrol_rows.len(), 2, "{patrol_rows:#?}");

        // 3. Work progress actions: create, follow_up, done show their detail and localized verb.
        let agenda_raw = r#"{
          "status": {"name": "agenda", "health": "ok", "runs": []},
          "events": [
            {"id": 1, "at": "2026-12-02T17:10:00Z", "ingestion": "agenda", "kind": "action", "ref": "FEN-642", "number": 642, "verb": "create", "detail": "Fix routine results"},
            {"id": 2, "at": "2026-12-02T17:12:00Z", "ingestion": "agenda", "kind": "action", "ref": "FEN-642", "number": 642, "verb": "follow_up", "detail": "Add tests"},
            {"id": 3, "at": "2026-12-02T17:20:00Z", "ingestion": "agenda", "kind": "action", "ref": "FEN-642", "number": 642, "verb": "done", "detail": "Fix routine results"}
          ]
        }"#;
        let agenda: crate::board::IngestionDetail = serde_json::from_str(agenda_raw).unwrap();
        let agenda_rows = event_rows(&agenda.status, &agenda.events);
        assert_eq!(agenda_rows.len(), 3);
        assert_eq!(agenda_rows[0].what, "Fix routine results");
        assert_eq!(agenda_rows[0].action, crate::i18n::t("ingestion_a_done"));
        assert_eq!(agenda_rows[1].what, "Add tests");
        assert_eq!(agenda_rows[1].action, crate::i18n::t("ingestion_a_follow_up"));
        assert_eq!(agenda_rows[2].what, "Fix routine results");
        assert_eq!(agenda_rows[2].action, crate::i18n::t("ingestion_a_create"));

        // 4. Schedule copy: no "conditions are met" wording in en-US or zh-CN.
        for key in ["routine_every", "routine_continuous", "routine_condition", "routine_next"] {
            for (lang, banned) in [("en-US", "conditions are met"), ("zh-CN", "\u{6ee1}\u{8db3}\u{6761}\u{4ef6}")] {
                let text = crate::i18n::text_in(key, lang);
                assert!(!text.is_empty() && !text.to_lowercase().contains(banned), "{key} ({lang}): {text}");
            }
        }
    }
}

/// FEN-398: the modal's body before its first read (`skeleton.rs`):
/// breathing when `live`, else the bars alone (FEN-434's crossfade).
fn ingestion_body_bars(tab: IngestionTab, live: bool) -> AnyElement {
    use super::skeleton;
    let pulse = |selector: &'static str, surface: &str, radius: f32, bars: Div| {
        if live { skeleton::pulse_rounded(selector, surface, radius, bars) } else { bars }
    };
    match tab {
        IngestionTab::Events => v_flex()
            .gap(px(10.0))
            .child(pulse("ingestion-skeleton", "background", 0.0, skeleton::line(13.0, relative(0.62))))
            .child(pulse(
                "ingestion-table-skeleton",
                "f_card",
                10.0,
                skeleton::table(&[Some(COL_TIME), Some(COL_KIND), Some(COL_THREAD), None, Some(COL_ACTION)], COL_GAP, 8),
            ))
            .into_any_element(),
        _ => pulse("ingestion-skeleton", "background", 0.0, skeleton::sections()).into_any_element(),
    }
}
