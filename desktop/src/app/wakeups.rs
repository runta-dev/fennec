//! FEN-926: the Wakeups tab beside a project's channel shows:
//! - Top: a 30-day × 24-hour wake heatmap (x = days oldest → Today, y = 0–23 h)
//!   with hover breakdown by wake cause and a Less → More legend.
//! - Below: an event-style Activities timeline grouped by local day (FEN-1135) with a vertical
//!   rail, icons per event, expandable aggregated routine summaries, and
//!   embedded cards for highlighted events.
use super::*;
use crate::board::{WakeHeatmapHour, WakeRecord, WakeupsFeed};
use crate::ui::c;
use chrono::{Datelike as _, Local, NaiveDate};
use gpui::{Animation, AnimationExt as _, Transformation, radians};

const PAGE_LIMIT: usize = 50;

enum ActiveThreads {
    Loading(AnyElement),
    Ready {
        glide_scope: String,
        section: Option<AnyElement>,
        ghosts: Vec<AnyElement>,
    },
}

impl FennecWindow {
    /// Prefetches the active project's wakeups once and refreshes every 15 s
    /// while the Wakeups tab is open.
    pub(super) fn follow_wakeups(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let mut round = 0u64;
            let mut prefetched: Option<String> = None;
            loop {
                let Ok((project, shown)) = this.update(cx, |this, _| {
                    (this.project_id(), this.side_tab == SideTab::Wakeups && !this.side_hidden)
                }) else {
                    return;
                };
                let alive = this.update(cx, |this, cx| {
                    if let Some(project) = project {
                        let first = prefetched.as_deref() != Some(project.as_str())
                            && !this.wakeups_feeds.contains_key(&project);
                        let failing = this.load_failed.contains(&format!("wakeups:{project}"));
                        if first || (shown && (round % 5 == 0 || failing)) {
                            prefetched = Some(project.clone());
                            this.fetch_wakeups(project, cx);
                        }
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

    pub(super) fn wakeups_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.side_tick(cx);
        let Some(project) = self.channel_project().map(str::to_owned) else {
            return;
        };
        self.refresh_request_list_now(project.clone(), cx);
        self.fetch_wakeups(project, cx);
    }

    pub(super) fn fetch_wakeups(&mut self, project: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        let tz = local_tz_offset_minutes();
        cx.spawn(async move |this, cx| {
            let p = project.clone();
            let run_scope = scope.clone();
            let res = cx
                .background_executor()
                .spawn(async move { run_scope.run(|| board::wakeups(&p, tz, None, PAGE_LIMIT)) })
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let key = format!("wakeups:{project}");
                match res {
                    Ok(mut feed) => {
                        if let Some(prev) = this.wakeups_feeds.get(&project) {
                            if prev.events.len() > feed.events.len() {
                                let mut seen: HashSet<String> =
                                    feed.events.iter().map(|e| e.id.clone()).collect();
                                for old in &prev.events {
                                    if seen.insert(old.id.clone()) {
                                        feed.events.push(old.clone());
                                    }
                                }
                                feed.next_before = prev.next_before.clone();
                                feed.has_more = prev.has_more;
                            }
                        }
                        this.wakeups_feeds.insert(project.clone(), feed);
                        this.wakeups_errors.remove(&project);
                        this.load_failed.remove(&key);
                        cx.notify();
                    }
                    Err(err) => {
                        let detail = err.to_string();
                        eprintln!("wakeups: fetch {project} failed: {detail}");
                        this.wakeups_errors.insert(project, detail);
                        this.load_failed.insert(key);
                        cx.notify();
                    }
                }
            });
        })
        .detach();
    }

    pub(super) fn fetch_more_wakeups(&mut self, project: String, cx: &mut Context<Self>) {
        if self.wakeups_loading_more.contains(&project) {
            return;
        }
        let cursor = match self.wakeups_feeds.get(&project) {
            Some(f) if f.has_more && !f.next_before.is_empty() => f.next_before.clone(),
            _ => return,
        };
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        let tz = local_tz_offset_minutes();
        self.wakeups_loading_more.insert(project.clone());
        cx.notify();
        cx.spawn(async move |this, cx| {
            let p = project.clone();
            let c = cursor.clone();
            let run_scope = scope.clone();
            let res = cx
                .background_executor()
                .spawn(async move { run_scope.run(|| board::wakeups(&p, tz, Some(&c), PAGE_LIMIT)) })
                .await;
            let _ = this.update(cx, |this, cx| {
                this.wakeups_loading_more.remove(&project);
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Ok(page) = res {
                    if let Some(feed) = this.wakeups_feeds.get_mut(&project) {
                        let mut seen: HashSet<String> =
                            feed.events.iter().map(|e| e.id.clone()).collect();
                        for ev in page.events {
                            if seen.insert(ev.id.clone()) {
                                feed.events.push(ev);
                            }
                        }
                        feed.next_before = page.next_before;
                        feed.has_more = page.has_more;
                    }
                }
                cx.notify();
            });
        })
        .detach();
    }

    pub(super) fn wakeups_view(&self, p: &Project, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let project = p.id.as_str();
        let feed = self.wakeups_feeds.get(project);
        let has_timeline = feed.is_some_and(|f| !f.events.is_empty());
        let active = self.wakeups_active_threads(p, has_timeline, window, cx);
        let Some(feed) = feed else {
            let tail = if self.load_failed.contains(&format!("wakeups:{project}")) {
                self.wakeups_error(project, cx)
            } else {
                self.wakeups_skeleton()
            };
            let active = match active {
                ActiveThreads::Loading(el) => Some(el),
                ActiveThreads::Ready { glide_scope, section, ghosts } => {
                    if section.is_none() && ghosts.is_empty() {
                        None
                    } else {
                        Some(
                            v_flex()
                                .relative()
                                .w_full()
                                .children(ghosts)
                                .child(glide::origin(&self.list_glide, glide_scope))
                                .when_some(section, |d, el| d.child(el))
                                .into_any_element(),
                        )
                    }
                }
            };
            let Some(active) = active else {
                return tail;
            };
            return v_flex()
                .id("wakeups-view")
                .debug_selector(|| "wakeups-view".into())
                .w_full()
                .pb(px(24.0))
                .gap(px(14.0))
                .child(active)
                .child(tail)
                .into_any_element();
        };
        let no_activity = feed_has_no_activity(feed);
        let has_active_or_ghost = match &active {
            ActiveThreads::Loading(_) => true,
            ActiveThreads::Ready { section, ghosts, .. } => section.is_some() || !ghosts.is_empty(),
        };
        if no_activity && !has_active_or_ghost {
            return wakeups_empty();
        }
        let dark = c("f_bg").l < 0.5;
        let loading_more = self.wakeups_loading_more.contains(project);
        let project_owned = project.to_owned();
        let timeline = (!feed.events.is_empty())
            .then(|| self.wakeups_timeline(&project_owned, feed, loading_more, cx));

        let mut view = v_flex()
            .id("wakeups-view")
            .debug_selector(|| "wakeups-view".into())
            .w_full()
            .pb(px(24.0))
            .gap(px(14.0))
            .when(!no_activity, |d| {
                d.child(div().w_full().px(px(12.0)).child(self.wakeups_heatmap(feed, dark)))
            });

        match active {
            ActiveThreads::Loading(el) => {
                view = view.child(el).when_some(timeline, |d, el| {
                    d.child(div().w_full().px(px(12.0)).child(el))
                });
            }
            ActiveThreads::Ready { glide_scope, section, ghosts } => {
                let has_active = section.is_some();
                if has_active || !ghosts.is_empty() || timeline.is_some() {
                    view = view.child(
                        v_flex()
                            .relative()
                            .w_full()
                            .children(ghosts)
                            .child(glide::origin(&self.list_glide, glide_scope))
                            .when_some(section, |d, el| d.child(el))
                            .when_some(timeline, |d, el| {
                                d.child(glide::glided(
                                    &self.list_glide,
                                    "wakeups-timeline".to_owned(),
                                    div()
                                        .w_full()
                                        .when(has_active, |d| d.pt(px(14.0)))
                                        .px(px(12.0))
                                        .child(el),
                                ))
                            }),
                    );
                }
            }
        }

        view.into_any_element()
    }

    /// FEN-1121 / FEN-1131: show threads that need the user (Needs you / review / failed)
    /// and currently running threads above the Activities history timeline,
    /// reusing the Threads tab's data, row look, and glide/fade-out motion.
    fn wakeups_active_threads(
        &self,
        p: &Project,
        has_timeline: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> ActiveThreads {
        let key = format!("requests:{}", p.id);
        let unread = !self.requests.contains_key(&p.id);
        let failed_empty = self.load_failed.contains(&key)
            && self.requests.get(&p.id).is_none_or(Vec::is_empty);
        if unread || failed_empty {
            return ActiveThreads::Loading(
                skeleton::reveal(
                    format!("activities-threads-reveal-{}", p.id),
                    None,
                    self.load_failed.shown(&key),
                    || skeleton::pulse("activities-threads-skeleton", "background", skeleton::sessions()).into_any_element(),
                    || skeleton::sessions().into_any_element(),
                )
                .w_full()
                .into_any_element(),
            );
        }
        let mut all = self.requests.get(&p.id).cloned().unwrap_or_default();
        for r in all.iter_mut().filter(|r| self.is_just_done(&p.id, r.number)) {
            r.status = "review".to_owned();
        }
        let needs_you: Vec<&Request> = all
            .iter()
            .filter(|r| !r.resolved() && Self::can_mark_done(&r.status))
            .collect();
        let running: Vec<&Request> = all
            .iter()
            .filter(|r| !r.resolved() && r.status == "working")
            .collect();
        let glide_scope = p.id.clone();
        let frame_at = glide::now();
        // FEN-430 / FEN-1131: Reduce motion switches at once; a card changing
        // group is lifted over the others unless something covers the list.
        self.list_glide
            .borrow_mut()
            .frame(ui::reduce_motion(), !self.covers_panes());
        let appear = |key: &str| self.list_glide.borrow_mut().appear(&glide_scope, key, frame_at);
        if crate::shot::measuring_list() {
            let shown: Vec<&Request> = needs_you.iter().chain(running.iter()).copied().collect();
            let visible = !self.side_hidden
                && !self.covers_panes()
                && shown.iter().take(3).all(|r| appear(&format!("req-{}", r.number)) >= 0.99);
            crate::shot::measure_list_rows(&p.id, &shown, visible);
        }
        let now = sessions::now_ms();
        let mut live: HashSet<String> = HashSet::new();
        if has_timeline {
            live.insert("wakeups-timeline".to_owned());
        }
        let mut snapshots: HashMap<String, ListGhost> = HashMap::new();

        let section = if !needs_you.is_empty() || !running.is_empty() {
            let mut section = v_flex()
                .id("wakeups-active-threads")
                .debug_selector(|| "wakeups-active-threads".into())
                .w_full();

            if !needs_you.is_empty() {
                let count = needs_you.len();
                let header_key = "group-you".to_owned();
                let roll = self.list_glide.borrow_mut().count(&glide_scope, &header_key, count, frame_at);
                live.insert(header_key.clone());
                snapshots.insert(
                    header_key.clone(),
                    ListGhost::Label { status: "you".to_owned(), count, top: 0.0 },
                );
                let header = glide::glided(
                    &self.list_glide,
                    header_key.clone(),
                    Self::group_label("you", count, roll, 0.0).opacity(appear(&header_key)),
                );
                let rows: Vec<AnyElement> = needs_you
                    .iter()
                    .enumerate()
                    .map(|(idx, r)| {
                        let card_key = format!("req-{}", r.number);
                        let just_done = self.is_just_done(&p.id, r.number);
                        let card = self.session_card(p, r, appear(&card_key), just_done, true, now, cx);
                        let is_last = idx + 1 == count;
                        let row = v_flex()
                            .w_full()
                            .child(card)
                            .when(!is_last, |d| d.child(Self::card_hairline()));
                        live.insert(card_key.clone());
                        snapshots.insert(
                            card_key.clone(),
                            ListGhost::Card { request: (*r).clone(), done: just_done },
                        );
                        glide::glided(&self.list_glide, card_key, row)
                            .group("you")
                            .into_any_element()
                    })
                    .collect();
                section = section.child(
                    v_flex()
                        .id("wakeups-needs-you")
                        .debug_selector(|| "wakeups-needs-you".into())
                        .w_full()
                        .child(header)
                        .child(v_flex().w_full().px(px(CARD_INSET)).children(rows)),
                );
            }

            if !running.is_empty() {
                let count = running.len();
                let top = if needs_you.is_empty() { 0.0 } else { 10.0 };
                let header_key = "group-working".to_owned();
                let roll = self.list_glide.borrow_mut().count(&glide_scope, &header_key, count, frame_at);
                live.insert(header_key.clone());
                snapshots.insert(
                    header_key.clone(),
                    ListGhost::Label { status: "working".to_owned(), count, top },
                );
                let header = glide::glided(
                    &self.list_glide,
                    header_key.clone(),
                    Self::group_label("working", count, roll, top).opacity(appear(&header_key)),
                );
                let rows: Vec<AnyElement> = running
                    .iter()
                    .enumerate()
                    .map(|(idx, r)| {
                        let card_key = format!("req-{}", r.number);
                        let card = self.session_card(p, r, appear(&card_key), false, true, now, cx);
                        let is_last = idx + 1 == count;
                        let row = v_flex()
                            .w_full()
                            .child(card)
                            .when(!is_last, |d| d.child(Self::card_hairline()));
                        live.insert(card_key.clone());
                        snapshots.insert(
                            card_key.clone(),
                            ListGhost::Card { request: (*r).clone(), done: false },
                        );
                        glide::glided(&self.list_glide, card_key, row)
                            .group("working")
                            .into_any_element()
                    })
                    .collect();
                section = section.child(
                    v_flex()
                        .id("wakeups-running")
                        .debug_selector(|| "wakeups-running".into())
                        .w_full()
                        .child(header)
                        .child(v_flex().w_full().px(px(CARD_INSET)).children(rows)),
                );
            }

            Some(section.into_any_element())
        } else {
            None
        };

        // FEN-430 / FEN-1131: what left the list (a thread done or gone, a
        // group emptied) fades out where it was, under the cards and timeline
        // gliding into its slot.
        let leaving = self.list_glide.borrow_mut().leaving(&glide_scope, &live, frame_at);
        let ghosts = {
            let mut kept = self.list_ghosts.borrow_mut();
            let ghosts: Vec<AnyElement> = leaving
                .iter()
                .filter_map(|l| {
                    let ghost = kept.get(&l.key)?;
                    let inset = if matches!(ghost, ListGhost::Card { .. }) { CARD_INSET } else { 0.0 };
                    let content = match ghost {
                        ListGhost::Card { request, done: true } => self.done_row(&p.key, request).into_any_element(),
                        ListGhost::Card { request, done: false } => {
                            self.session_card(p, request, 1.0, false, false, now, cx)
                        }
                        ListGhost::Label { status, count, top } => {
                            Self::group_label(status, *count, None, *top).into_any_element()
                        }
                    };
                    Some(
                        div()
                            .absolute()
                            .left(px(inset))
                            .right(px(inset))
                            .top(px(l.y - glide::LEAVE_RISE * l.progress))
                            .opacity(1.0 - l.progress)
                            .child(content)
                            .into_any_element(),
                    )
                })
                .collect();
            kept.retain(|key, _| leaving.iter().any(|l| &l.key == key));
            kept.extend(snapshots);
            ghosts
        };
        if self.list_glide.borrow().fading() {
            window.request_animation_frame();
        }
        ActiveThreads::Ready { glide_scope, section, ghosts }
    }

    fn wakeups_error(&self, project: &str, cx: &mut Context<Self>) -> AnyElement {
        let p = project.to_owned();
        let detail = self.wakeups_errors.get(project).cloned();
        v_flex()
            .id("wakeups-error")
            .debug_selector(|| "wakeups-error".into())
            .w_full()
            .py(px(36.0))
            .px(px(16.0))
            .items_center()
            .gap(px(8.0))
            .child(
                div()
                    .text_size(px(13.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .child(t("load_failed")),
            )
            .when_some(detail.filter(|s| !s.is_empty()), |d, msg| {
                d.child(
                    div()
                        .max_w(px(300.0))
                        .text_center()
                        .text_size(px(11.5))
                        .text_color(c("f_muted"))
                        .child(msg),
                )
            })
            .child(
                div()
                    .id("wakeups-retry")
                    .debug_selector(|| "wakeups-retry".into())
                    .mt(px(4.0))
                    .px(px(12.0))
                    .py(px(5.0))
                    .rounded(px(6.0))
                    .border_1()
                    .border_color(c("f_line"))
                    .bg(c("f_card"))
                    .cursor_pointer()
                    .text_size(px(12.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .hover(|s| s.bg(c("f_line")))
                    .active(|s| s.bg(ui::press_bg()))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.load_failed.remove(&format!("wakeups:{p}"));
                        this.wakeups_errors.remove(&p);
                        this.fetch_wakeups(p.clone(), cx);
                        cx.notify();
                    }))
                    .child(t("k_retry")),
            )
            .into_any_element()
    }

    fn wakeups_skeleton(&self) -> AnyElement {
        let bar = |w: f32, h: f32| div().w(px(w)).h(px(h)).rounded(px(4.0)).bg(c("f_field"));
        v_flex()
            .id("wakeups-skeleton")
            .w_full()
            .px(px(12.0))
            .gap(px(10.0))
            .child(bar(150.0, 10.0))
            .child(div().w_full().h(px(74.0)).rounded(px(6.0)).bg(c("f_field")))
            .children((0..4).map(|_| {
                v_flex()
                    .w_full()
                    .py(px(6.0))
                    .gap(px(5.0))
                    .child(bar(210.0, 11.0))
                    .child(bar(120.0, 9.5))
            }))
            .into_any_element()
    }

    fn wakeups_heatmap(&self, feed: &WakeupsFeed, dark: bool) -> AnyElement {
        let total_24h = feed
            .total_24h
            .unwrap_or_else(|| heatmap_last_24h_total(&feed.heatmap));
        let total_label = if total_24h == 1 {
            t("wakeups_total_one")
        } else {
            tf("wakeups_total", &[("n", &total_24h.to_string())])
        };
        let today = Local::now().date_naive();
        let day_count = feed.heatmap.len();

        // Merge 24 hourly cells into 6 four-hour buckets (0–4, 4–8, …, 20–24).
        let mut max_bucket: u32 = 1;
        let buckets: Vec<Vec<WakeHeatmapHour>> = feed
            .heatmap
            .iter()
            .map(|day| {
                (0..6usize)
                    .map(|slot| {
                        let start = slot * 4;
                        let merged = merge_hour_range(&day.hours, start, start + 4);
                        if merged.count > max_bucket {
                            max_bucket = merged.count;
                        }
                        merged
                    })
                    .collect()
            })
            .collect();

        let date_headings: Vec<String> = feed
            .heatmap
            .iter()
            .map(|day| {
                NaiveDate::parse_from_str(&day.date, "%Y-%m-%d")
                    .map(|d| crate::local_time::month_day(&d))
                    .unwrap_or_else(|_| day.date.clone())
            })
            .collect();

        // X-axis date labels spaced across the 30 columns (first, ~1/3, ~2/3, Today).
        let label_indices: [usize; 4] = if day_count >= 4 {
            [0, day_count / 3, (day_count * 2) / 3, day_count - 1]
        } else {
            [0, 0, 0, day_count.saturating_sub(1)]
        };
        let axis_labels: Vec<(String, bool)> = label_indices
            .iter()
            .copied()
            .enumerate()
            .filter(|(idx, col)| *idx == 0 || *col != label_indices[*idx - 1])
            .filter_map(|(_, col)| {
                let day = feed.heatmap.get(col)?;
                let parsed = NaiveDate::parse_from_str(&day.date, "%Y-%m-%d").ok();
                let is_today = parsed == Some(today);
                let text = if is_today {
                    t("wakeups_today_short")
                } else {
                    date_headings.get(col).cloned().unwrap_or_default()
                };
                Some((text, is_today))
            })
            .collect();

        let day_axis = h_flex()
            .w_full()
            .items_center()
            .gap(px(5.0))
            .pb(px(1.0))
            .child(div().w(px(16.0)).flex_none())
            .child(
                h_flex()
                    .flex_1()
                    .justify_between()
                    .children(axis_labels.into_iter().map(|(label, is_today)| {
                        div()
                            .whitespace_nowrap()
                            .text_size(px(9.5))
                            .font_weight(FontWeight::NORMAL)
                            .text_color(if is_today {
                                c("f_muted")
                            } else {
                                c("f_muted").opacity(0.7)
                            })
                            .child(label)
                    })),
            );

        // Y-axis: 6 four-hour rows (0–4, 4–8, 8–12, 12–16, 16–20, 20–24) × 30 day columns.
        let rows = (0..6usize).map(|slot| {
            let start_hour = slot * 4;
            // Label every other row. Rows are 6 px apart and the labels are
            // 9 px tall, so labelling two adjacent rows ("16" and "20") made
            // them overlap (FEN-982).
            let hour_label = match slot {
                0 => "0",
                2 => "8",
                4 => "16",
                _ => "",
            };
            let cells = feed.heatmap.iter().enumerate().map(|(day_idx, day)| {
                let cell = buckets
                    .get(day_idx)
                    .and_then(|d| d.get(slot))
                    .cloned()
                    .unwrap_or_default();
                let level = heat_level(cell.count, max_bucket);
                let fill = heat_color(level, dark);
                let tip_date = date_headings
                    .get(day_idx)
                    .cloned()
                    .unwrap_or_else(|| day.date.clone());
                let tip_cell = cell.clone();
                div()
                    .id(SharedString::from(format!("wake-cell-{day_idx}-{slot}")))
                    .debug_selector(move || format!("wake-cell-{day_idx}-{slot}"))
                    .flex_1()
                    .h(px(6.0))
                    .rounded(px(1.5))
                    .bg(fill)
                    .border_1()
                    .border_color(transparent_black())
                    .hover(|s| s.border_color(c("f_muted").opacity(0.6)))
                    .tooltip(move |_, cx| {
                        let date = tip_date.clone();
                        let cell = tip_cell.clone();
                        cx.new(move |_| WakeCellTip { date, start_hour, cell }).into()
                    })
            });

            h_flex()
                .w_full()
                .items_center()
                .gap(px(5.0))
                .child(
                    div()
                        .w(px(16.0))
                        .flex_none()
                        .flex()
                        .justify_end()
                        .text_size(px(9.0))
                        .line_height(px(6.0))
                        .text_color(c("f_muted").opacity(0.65))
                        .child(hour_label),
                )
                .child(h_flex().flex_1().gap(px(1.5)).children(cells))
        });

        // Less → More legend.
        let legend = h_flex()
            .w_full()
            .justify_end()
            .items_center()
            .gap(px(2.5))
            .pt(px(2.0))
            .child(
                div()
                    .text_size(px(9.5))
                    .text_color(c("f_muted").opacity(0.75))
                    .pr(px(2.0))
                    .child(t("wakeups_less")),
            )
            .children((0..=4u8).map(|lvl| {
                div()
                    .size(px(7.0))
                    .rounded(px(1.5))
                    .bg(heat_color(lvl, dark))
            }))
            .child(
                div()
                    .text_size(px(9.5))
                    .text_color(c("f_muted").opacity(0.75))
                    .pl(px(2.0))
                    .child(t("wakeups_more")),
            );

        v_flex()
            .id("wakeups-heatmap")
            .debug_selector(|| "wakeups-heatmap".into())
            .w_full()
            .gap(px(1.5))
            .child(
                div()
                    .text_size(px(11.0))
                    .font_weight(FontWeight::NORMAL)
                    .text_color(c("f_muted").opacity(0.85))
                    .pb(px(2.0))
                    .child(total_label),
            )
            .child(day_axis)
            .children(rows)
            .child(legend)
            .into_any_element()
    }

    fn wakeups_timeline(
        &self,
        project: &str,
        feed: &WakeupsFeed,
        loading_more: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if feed.events.is_empty() {
            return div().into_any_element();
        }

        // FEN-1135: group events by local calendar day ("Mon Dec 7"), newest first.
        let this_year = Local::now().year();
        let mut months: Vec<(String, Vec<&WakeRecord>)> = Vec::new();
        for ev in &feed.events {
            let label = day_group_label(&ev.at, this_year);
            if let Some(last) = months.last_mut().filter(|(k, _)| k == &label) {
                last.1.push(ev);
            } else {
                months.push((label, vec![ev]));
            }
        }

        let mut list = v_flex()
            .id("wakeups-timeline")
            .debug_selector(|| "wakeups-timeline".into())
            .w_full()
            .gap(px(14.0));

        for (month_idx, (month_label, events)) in months.into_iter().enumerate() {
            let nodes = build_month_nodes(month_idx, &events);
            let node_count = nodes.len();

            let mut section = v_flex().w_full().child(
                h_flex()
                    .w_full()
                    .items_center()
                    .gap(px(8.0))
                    .pb(px(8.0))
                    .child(
                        div()
                            .flex_none()
                            .text_size(px(11.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_muted").opacity(0.85))
                            .child(month_label),
                    )
                    .child(div().flex_1().h(px(ui::HAIRLINE)).bg(c("f_sep"))),
            );

            for (idx, node) in nodes.into_iter().enumerate() {
                let is_last = idx + 1 == node_count;
                section = section.child(self.timeline_node(project, node, is_last, cx));
            }
            list = list.child(section);
        }

        if feed.has_more {
            let p = project.to_owned();
            list = list.child(
                div().w_full().pt(px(4.0)).flex().justify_center().child(
                    div()
                        .id("wakeups-load-more")
                        .debug_selector(|| "wakeups-load-more".into())
                        .px(px(10.0))
                        .py(px(5.0))
                        .rounded(px(6.0))
                        .cursor_pointer()
                        .text_size(px(12.0))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(c("f_muted"))
                        .hover(|s| s.bg(c("f_line")).text_color(c("f_text")))
                        .active(|s| s.bg(ui::press_bg()))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.fetch_more_wakeups(p.clone(), cx);
                        }))
                        .child(if loading_more {
                            t("ingestions_loading")
                        } else {
                            t("wakeups_load_more")
                        }),
                ),
            );
        }

        list.into_any_element()
    }

    fn timeline_node<'a>(
        &self,
        project: &str,
        node: TimelineNode<'a>,
        is_last: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let rail = v_flex()
            .w(px(10.0))
            .flex_none()
            .items_center()
            .child(
                div()
                    .mt(px(6.5))
                    .size(px(4.5))
                    .flex_none()
                    .rounded_full()
                    .bg(c("f_muted").opacity(0.45)),
            )
            .when(!is_last, |d| {
                d.child(
                    div()
                        .mt(px(4.0))
                        .w(px(1.0))
                        .flex_1()
                        .min_h(px(10.0))
                        .bg(c("f_sep")),
                )
            });

        let content: AnyElement = match node {
            TimelineNode::Highlight(ev) => self.highlight_node_body(project, ev, cx),
            TimelineNode::Aggregate { key, kind, items } => {
                self.aggregate_node_body(project, key, kind, items, cx)
            }
        };

        h_flex()
            .w_full()
            .items_stretch()
            .gap(px(8.0))
            .child(rail)
            .child(div().flex_1().min_w_0().pb(px(if is_last { 4.0 } else { 18.0 })).child(content))
            .into_any_element()
    }

    fn highlight_node_body(
        &self,
        project: &str,
        ev: &WakeRecord,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let rel_time = format_relative_time(&ev.at);
        let full_time = format_full_local_time(&ev.at);
        let primary_thread = ev.threads.first();

        let mut body = v_flex().w_full().gap(px(4.0)).child(
            h_flex()
                .w_full()
                .items_start()
                .gap(px(8.0))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .text_size(px(12.5))
                        .font_weight(FontWeight::NORMAL)
                        .text_color(c("f_text").opacity(0.82))
                        .child(ev.summary.clone()),
                )
                .child(
                    div()
                        .id(SharedString::from(format!("wake-time-{}", ev.id)))
                        .flex_none()
                        .whitespace_nowrap()
                        .pt(px(1.0))
                        .text_size(px(10.5))
                        .text_color(c("f_muted").opacity(0.65))
                        .tooltip(move |_, cx| {
                            let label = full_time.clone();
                            cx.new(move |_| WakeTimeTip(label)).into()
                        })
                        .child(rel_time),
                ),
        );

        if let Some(tr) = primary_thread {
            let p = project.to_owned();
            let n = tr.number;
            let title_text = if tr.title.is_empty() {
                tr.ref_key.clone()
            } else {
                format!("{} · {}", tr.ref_key, tr.title)
            };
            body = body.child(
                div()
                    .id(SharedString::from(format!("wake-card-thread-{}", ev.id)))
                    .cursor_pointer()
                    .truncate()
                    .text_size(px(11.0))
                    .font_weight(FontWeight::NORMAL)
                    .text_color(c("f_muted").opacity(0.7))
                    .hover(|s| s.text_color(c("f_text")).underline())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.open_thread(p.clone(), n, window, cx);
                    }))
                    .child(title_text),
            );
        }

        if !ev.detail.is_empty() {
            body = body.child(
                div()
                    .text_size(px(11.0))
                    .text_color(c("f_muted").opacity(0.65))
                    .child(ev.detail.clone()),
            );
        }

        if ev.threads.len() > 1 {
            let extra = ev.threads.iter().skip(1).enumerate().map(|(i, tr)| {
                let p = project.to_owned();
                let n = tr.number;
                let ref_label = tr.ref_key.clone();
                div()
                    .id(SharedString::from(format!("wake-card-extra-{}-{i}", ev.id)))
                    .cursor_pointer()
                    .text_size(px(11.0))
                    .font_weight(FontWeight::NORMAL)
                    .text_color(c("f_muted").opacity(0.6))
                    .hover(|s| s.text_color(c("f_text")).underline())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.open_thread(p.clone(), n, window, cx);
                    }))
                    .child(ref_label)
            });
            body = body.child(h_flex().flex_wrap().gap(px(10.0)).children(extra));
        }

        body.into_any_element()
    }

    fn aggregate_node_body(
        &self,
        project: &str,
        key: String,
        kind: RoutineGroupKind,
        items: Vec<&WakeRecord>,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let count = items.len();
        let expanded = self.wakeups_expanded.contains(&key);
        let toggle_gen = self.wakeups_toggle_gen.get(&key).copied().unwrap_or(0);
        let headline = if count == 1 {
            items[0].summary.clone()
        } else {
            match kind {
                RoutineGroupKind::Accepted => tf("wakeups_agg_accepted", &[("n", &count.to_string())]),
                RoutineGroupKind::Filed => tf("wakeups_agg_filed", &[("n", &count.to_string())]),
                RoutineGroupKind::Updated => tf("wakeups_agg_updated", &[("n", &count.to_string())]),
            }
        };
        let rel_time = items.first().map(|e| format_relative_time(&e.at)).unwrap_or_default();
        let full_time = items.first().map(|e| format_full_local_time(&e.at)).unwrap_or_default();
        let toggle_key = key.clone();
        let chevron_key = key.clone();

        let header = h_flex()
            .id(SharedString::from(format!("wake-agg-{key}")))
            .w_full()
            .items_center()
            .gap(px(6.0))
            .cursor_pointer()
            .on_click(cx.listener(move |this, _, _, cx| {
                if !this.wakeups_expanded.remove(&toggle_key) {
                    this.wakeups_expanded.insert(toggle_key.clone());
                }
                let entry = this.wakeups_toggle_gen.entry(toggle_key.clone()).or_insert(0);
                *entry = entry.wrapping_add(1).max(1);
                cx.notify();
            }))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .text_size(px(12.5))
                    .font_weight(FontWeight::NORMAL)
                    .text_color(c("f_text").opacity(0.78))
                    .child(headline),
            )
            .child(
                div()
                    .id(SharedString::from(format!("wake-agg-time-{key}")))
                    .flex_none()
                    .whitespace_nowrap()
                    .text_size(px(10.5))
                    .text_color(c("f_muted").opacity(0.65))
                    .tooltip(move |_, cx| {
                        let label = full_time.clone();
                        cx.new(move |_| WakeTimeTip(label)).into()
                    })
                    .child(rel_time),
            )
            .when(count > 1, |row| {
                let icon = ui::icon("chevron", 10.0, c("f_muted").opacity(0.6));
                let collapsed_angle = -std::f32::consts::FRAC_PI_2;
                let chevron: AnyElement = if toggle_gen == 0 || ui::reduce_motion() {
                    if expanded {
                        icon.into_any_element()
                    } else {
                        icon.with_transformation(Transformation::rotate(radians(collapsed_angle)))
                            .into_any_element()
                    }
                } else {
                    icon.with_animation(
                        SharedString::from(format!("wake-agg-chev-{chevron_key}-{toggle_gen}")),
                        Animation::new(Duration::from_millis(180))
                            .with_easing(|t| motion::EASE_IN_OUT.at(t)),
                        move |el, t| {
                            let angle = if expanded {
                                collapsed_angle * (1.0 - t)
                            } else {
                                collapsed_angle * t
                            };
                            el.with_transformation(Transformation::rotate(radians(angle)))
                        },
                    )
                    .into_any_element()
                };
                row.child(chevron)
            });

        let mut body = v_flex().w_full().gap(px(4.0)).child(header);

        // When collapsed with >1 items, show compact inline thread refs preview (up to 4).
        if !expanded && count > 1 {
            let mut preview_refs: Vec<(u64, String)> = Vec::new();
            for ev in &items {
                for tr in &ev.threads {
                    if !preview_refs.iter().any(|(_, r)| r == &tr.ref_key) {
                        preview_refs.push((tr.number, tr.ref_key.clone()));
                    }
                    if preview_refs.len() >= 5 {
                        break;
                    }
                }
                if preview_refs.len() >= 5 {
                    break;
                }
            }
            if !preview_refs.is_empty() {
                let preview = h_flex().flex_wrap().gap(px(10.0)).children(
                    preview_refs.into_iter().enumerate().map(|(i, (num, ref_key))| {
                        let p = project.to_owned();
                        div()
                            .id(SharedString::from(format!("wake-agg-ref-{key}-{i}")))
                            .cursor_pointer()
                            .text_size(px(11.0))
                            .text_color(c("f_muted").opacity(0.7))
                            .hover(|s| s.text_color(c("f_text")).underline())
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.open_thread(p.clone(), num, window, cx);
                            }))
                            .child(ref_key)
                    }),
                );
                let preview_el: AnyElement = if toggle_gen == 0 {
                    preview.into_any_element()
                } else {
                    let reduced = ui::reduce_motion();
                    let dur = if reduced { motion::REDUCED } else { Duration::from_millis(180) };
                    preview
                        .with_animation(
                            SharedString::from(format!("wake-agg-close-{key}-{toggle_gen}")),
                            Animation::new(dur).with_easing(|t| motion::EASE_IN_OUT.at(t)),
                            move |el, t| {
                                let el = if reduced { el } else { el.relative().top(px(3.0 * (1.0 - t))) };
                                el.opacity(t)
                            },
                        )
                        .into_any_element()
                };
                body = body.child(preview_el);
            }
        } else if expanded || count == 1 {
            let rows = items.into_iter().enumerate().map(|(idx, ev)| {
                let d = format_relative_time(&ev.at);
                let full_d = format_full_local_time(&ev.at);
                let links = ev.threads.iter().enumerate().map(|(ti, tr)| {
                    let p = project.to_owned();
                    let n = tr.number;
                    let ref_label = tr.ref_key.clone();
                    div()
                        .id(SharedString::from(format!("wake-agg-item-{key}-{idx}-{ti}")))
                        .cursor_pointer()
                        .text_size(px(11.5))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(c("f_muted"))
                        .hover(|s| s.text_color(c("f_text")).underline())
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.open_thread(p.clone(), n, window, cx);
                        }))
                        .child(ref_label)
                });
                h_flex()
                    .w_full()
                    .items_start()
                    .gap(px(6.0))
                    .py(px(2.0))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .text_size(px(12.0))
                            .text_color(c("f_muted"))
                            .child(ev.summary.clone()),
                    )
                    .children(links)
                    .child(
                        div()
                            .id(SharedString::from(format!("wake-agg-item-time-{key}-{idx}")))
                            .flex_none()
                            .whitespace_nowrap()
                            .text_size(px(11.0))
                            .text_color(c("f_muted"))
                            .tooltip(move |_, cx| {
                                let label = full_d.clone();
                                cx.new(move |_| WakeTimeTip(label)).into()
                            })
                            .child(d),
                    )
            });
            if count > 1 {
                let detail = v_flex()
                    .w_full()
                    .pt(px(2.0))
                    .pl(px(2.0))
                    .gap(px(4.0))
                    .children(rows);
                let detail_el: AnyElement = if toggle_gen == 0 {
                    detail.into_any_element()
                } else {
                    let reduced = ui::reduce_motion();
                    let dur = if reduced { motion::REDUCED } else { Duration::from_millis(180) };
                    detail
                        .with_animation(
                            SharedString::from(format!("wake-agg-open-{key}-{toggle_gen}")),
                            Animation::new(dur).with_easing(|t| motion::EASE_IN_OUT.at(t)),
                            move |el, t| {
                                let el = if reduced { el } else { el.relative().top(px(-4.0 * (1.0 - t))) };
                                el.opacity(t)
                            },
                        )
                        .into_any_element()
                };
                body = body.child(detail_el);
            }
        }

        body.into_any_element()
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum RoutineGroupKind {
    Accepted,
    Filed,
    Updated,
}

enum TimelineNode<'a> {
    Highlight(&'a WakeRecord),
    Aggregate {
        key: String,
        kind: RoutineGroupKind,
        items: Vec<&'a WakeRecord>,
    },
}

fn classify_record(ev: &WakeRecord) -> Option<RoutineGroupKind> {
    if ev.highlight || !ev.detail.is_empty() {
        return None;
    }
    match ev.kind.as_str() {
        "accepted" => Some(RoutineGroupKind::Accepted),
        "filed" => Some(RoutineGroupKind::Filed),
        "update" => Some(RoutineGroupKind::Updated),
        // Highlights ("highlight", "decision", "fix", "answered") and any
        // custom or untyped summary render as individual timeline items.
        _ => None,
    }
}

fn build_month_nodes<'a>(month_idx: usize, events: &[&'a WakeRecord]) -> Vec<TimelineNode<'a>> {
    let mut nodes: Vec<TimelineNode<'a>> = Vec::new();
    let mut accepted: Vec<&'a WakeRecord> = Vec::new();
    let mut filed: Vec<&'a WakeRecord> = Vec::new();
    let mut updated: Vec<&'a WakeRecord> = Vec::new();
    let mut highlights: Vec<&'a WakeRecord> = Vec::new();

    for &ev in events {
        match classify_record(ev) {
            Some(RoutineGroupKind::Accepted) => accepted.push(ev),
            Some(RoutineGroupKind::Filed) => filed.push(ev),
            Some(RoutineGroupKind::Updated) => updated.push(ev),
            None => highlights.push(ev),
        }
    }

    // Place highlights interleaved or leading, with aggregated routine summaries cleanly grouped.
    if !filed.is_empty() {
        nodes.push(TimelineNode::Aggregate {
            key: format!("m{month_idx}-filed"),
            kind: RoutineGroupKind::Filed,
            items: filed,
        });
    }
    for ev in highlights {
        nodes.push(TimelineNode::Highlight(ev));
    }
    if !accepted.is_empty() {
        nodes.push(TimelineNode::Aggregate {
            key: format!("m{month_idx}-accepted"),
            kind: RoutineGroupKind::Accepted,
            items: accepted,
        });
    }
    if !updated.is_empty() {
        nodes.push(TimelineNode::Aggregate {
            key: format!("m{month_idx}-updated"),
            kind: RoutineGroupKind::Updated,
            items: updated,
        });
    }
    nodes
}

struct WakeCellTip {
    date: String,
    start_hour: usize,
    cell: WakeHeatmapHour,
}

impl Render for WakeCellTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        let range = wake_cell_range(&self.date, self.start_hour, crate::i18n::language());
        let header = if self.cell.count == 0 {
            format!("{} · {}", range, t("wakeups_cell_zero"))
        } else if self.cell.count == 1 {
            format!("{} · {}", range, t("wakeups_cell_one"))
        } else {
            format!(
                "{} · {}",
                range,
                tf("wakeups_cell_many", &[("n", &self.cell.count.to_string())])
            )
        };

        let mut breakdown: Vec<(&String, u32)> = self
            .cell
            .causes
            .iter()
            .filter(|(_, count)| **count > 0)
            .map(|(k, v)| (k, *v))
            .collect();
        breakdown.sort_by(|a, b| b.1.cmp(&a.1).then_with(|| a.0.cmp(b.0)));

        v_flex()
            .px(px(10.0))
            .py(px(7.0))
            .rounded(px(7.0))
            .border_1()
            .border_color(c("f_line"))
            .bg(c("f_card"))
            .gap(px(4.0))
            .min_w(px(170.0))
            .child(
                div()
                    .text_size(px(11.5))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .child(header),
            )
            .children(breakdown.into_iter().map(|(cause, count)| {
                h_flex()
                    .w_full()
                    .justify_between()
                    .gap(px(12.0))
                    .text_size(px(11.0))
                    .child(div().text_color(c("f_muted")).child(cause_label(cause)))
                    .child(
                        div()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_text"))
                            .child(count.to_string()),
                    )
            }))
    }
}

fn local_tz_offset_minutes() -> i32 {
    Local::now().offset().local_minus_utc() / 60
}

fn heat_level(count: u32, max_hour: u32) -> u8 {
    if count == 0 {
        return 0;
    }
    let ratio = count as f32 / max_hour.max(1) as f32;
    if ratio <= 0.25 {
        1
    } else if ratio <= 0.50 {
        2
    } else if ratio <= 0.75 {
        3
    } else {
        4
    }
}

fn heatmap_last_24h_total(heatmap: &[crate::board::WakeHeatmapDay]) -> u32 {
    use chrono::Timelike;
    let current_hour = Local::now().hour() as usize;
    let mut sum = 0u32;
    if let Some(today) = heatmap.last() {
        for h in 0..=current_hour.min(23) {
            if let Some(cell) = today.hours.get(h) {
                sum += cell.count;
            }
        }
    }
    if heatmap.len() >= 2 && current_hour < 23 {
        let yesterday = &heatmap[heatmap.len() - 2];
        for h in (current_hour + 1)..24 {
            if let Some(cell) = yesterday.hours.get(h) {
                sum += cell.count;
            }
        }
    }
    sum
}

fn heat_color(level: u8, dark: bool) -> Hsla {
    // Single amber-orange hue with rising opacity for low levels (receding into
    // the background), then full-strength amber and deepest burnt amber for the
    // highest wake counts.
    let mid: Hsla = if dark {
        rgb(0xD67916).into()
    } else {
        rgb(0xE6841A).into()
    };
    let deep: Hsla = if dark {
        rgb(0x9C460B).into()
    } else {
        rgb(0xA84A08).into()
    };
    match (level, dark) {
        (0, true) => c("f_text").opacity(0.045),
        (1, true) => mid.opacity(0.30),
        (2, true) => mid.opacity(0.50),
        (3, true) => mid,
        (_, true) => deep,
        (0, false) => c("f_text").opacity(0.05),
        (1, false) => mid.opacity(0.28),
        (2, false) => mid.opacity(0.50),
        (3, false) => mid,
        (_, false) => deep,
    }
}

fn cause_label(cause: &str) -> String {
    match cause {
        "person" => t("wakeup_cause_person"),
        "thread" => t("wakeup_cause_thread"),
        "monitor" => t("wakeup_cause_monitor"),
        "external" => t("wakeup_cause_external"),
        "work_session" => t("wakeup_cause_work_session"),
        "scheduled" => t("wakeup_cause_scheduled"),
        _ => t("wakeup_cause_scheduled"),
    }
}

fn day_group_label(rfc3339: &str, this_year: i32) -> String {
    let Ok(dt) = chrono::DateTime::parse_from_rfc3339(rfc3339) else {
        return String::new();
    };
    crate::local_time::day_heading(&dt.with_timezone(&Local), this_year)
}

struct WakeTimeTip(String);

impl Render for WakeTimeTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .px(px(8.0))
            .py(px(4.0))
            .rounded(px(6.0))
            .border_1()
            .border_color(c("f_line"))
            .bg(c("f_card"))
            .text_size(px(11.0))
            .text_color(c("f_text"))
            .child(self.0.clone())
    }
}

fn merge_hour_range(hours: &[WakeHeatmapHour], start: usize, end: usize) -> WakeHeatmapHour {
    let mut out = WakeHeatmapHour::default();
    for h in start..end {
        if let Some(cell) = hours.get(h) {
            out.count += cell.count;
            for (cause, &n) in &cell.causes {
                *out.causes.entry(cause.clone()).or_insert(0) += n;
            }
        }
    }
    out
}

fn format_relative_time(rfc3339: &str) -> String {
    let Ok(dt) = chrono::DateTime::parse_from_rfc3339(rfc3339) else {
        return String::new();
    };
    let local = dt.with_timezone(&Local);
    let secs = Local::now().signed_duration_since(local).num_seconds();
    if secs < 60 {
        t("ago_now")
    } else if secs < 3600 {
        tf("ago_minutes", &[("n", &(secs / 60).to_string())])
    } else if secs < 48 * 3600 {
        tf("ago_hours", &[("n", &(secs / 3600).to_string())])
    } else if secs < 14 * 86400 {
        tf("ago_days", &[("n", &(secs / 86400).to_string())])
    } else {
        crate::local_time::month_day(&local)
    }
}

fn format_full_local_time(rfc3339: &str) -> String {
    let Ok(dt) = chrono::DateTime::parse_from_rfc3339(rfc3339) else {
        return String::new();
    };
    let local = dt.with_timezone(&Local);
    let offset_min = local.offset().local_minus_utc() / 60;
    let sign = if offset_min >= 0 { "+" } else { "-" };
    let abs_min = offset_min.abs();
    let tz = if abs_min % 60 == 0 {
        format!("UTC{sign}{}", abs_min / 60)
    } else {
        format!("UTC{sign}{}:{:02}", abs_min / 60, abs_min % 60)
    };
    format!("{} ({tz})", local.format("%Y-%m-%d %H:%M"))
}

fn feed_has_no_activity(feed: &WakeupsFeed) -> bool {
    let heatmap_total: u32 = feed
        .heatmap
        .iter()
        .flat_map(|day| day.hours.iter())
        .map(|h| h.count)
        .sum();
    feed.events.is_empty()
        && feed.total == 0
        && feed.total_24h.unwrap_or(0) == 0
        && heatmap_total == 0
}

fn wakeups_empty() -> AnyElement {
    v_flex()
        .id("wakeups-empty")
        .debug_selector(|| "wakeups-empty".into())
        .w_full()
        .py(px(32.0))
        .items_center()
        .gap(px(10.0))
        .child(ui::icon("clock", 20.0, c("f_muted").opacity(0.65)))
        .child(
            div()
                .text_size(px(13.0))
                .text_color(c("f_muted"))
                .child(t("wakeups_none")),
        )
        .into_any_element()
}

fn wake_cell_range(date: &str, start_hour: usize, language: &str) -> String {
    let end_hour = start_hour + 4;
    if language == "zh-CN" {
        format!("{date} {start_hour:02}:00–{end_hour:02}:00")
    } else {
        format!("{date}, {start_hour:02}:00–{end_hour:02}:00")
    }
}

#[cfg(test)]
mod tests {
    use super::{feed_has_no_activity, wake_cell_range};
    use crate::board::WakeupsFeed;
    use serde_json::json;

    #[test]
    fn wake_cell_range_uses_space_in_chinese_and_comma_in_english() {
        assert_eq!(
            wake_cell_range("11\u{6708}17\u{65e5}", 8, "zh-CN"),
            "11\u{6708}17\u{65e5} 08:00\u{2013}12:00"
        );
        assert_eq!(
            wake_cell_range("Nov 17", 8, "en-US"),
            "Nov 17, 08:00\u{2013}12:00"
        );
    }

    #[test]
    fn feed_has_no_activity_detects_empty_and_active_feeds() {
        let empty: WakeupsFeed = serde_json::from_value(json!({
            "days": 30,
            "total": 0,
            "total_24h": 0,
            "max_hour": 0,
            "tz_offset": 480,
            "heatmap": [{"date": "2026-12-06", "hours": [{"count": 0}]}],
            "events": [],
            "next_before": "",
            "has_more": false
        }))
        .unwrap();
        assert!(feed_has_no_activity(&empty));

        let with_heat: WakeupsFeed = serde_json::from_value(json!({
            "days": 30,
            "total": 1,
            "total_24h": 1,
            "max_hour": 1,
            "tz_offset": 480,
            "heatmap": [{"date": "2026-12-06", "hours": [{"count": 1}]}],
            "events": [],
            "next_before": "",
            "has_more": false
        }))
        .unwrap();
        assert!(!feed_has_no_activity(&with_heat));
    }
}
