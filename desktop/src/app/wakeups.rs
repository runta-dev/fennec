//! FEN-926: the Wakeups tab beside a project's channel shows the owner agent's
//! wake records: a 7-day × 24-hour heatmap at the top (with hover breakdown by
//! wake cause and a Less → More legend), and a day-grouped activity timeline
//! below with clickable thread references and lazy-loaded pages.
use super::*;
use crate::board::{WakeHeatmapHour, WakeRecord, WakeupsFeed};
use crate::ui::c;
use chrono::{Datelike, Local, NaiveDate};

const PAGE_LIMIT: usize = 30;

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
        let Some(project) = self.channel_project().map(str::to_owned) else {
            return;
        };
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
                        // Preserve any older lazy-loaded events already appended
                        // below the first page when refreshing in place.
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

    pub(super) fn wakeups_view(&self, project: &str, cx: &mut Context<Self>) -> AnyElement {
        let Some(feed) = self.wakeups_feeds.get(project) else {
            if self.load_failed.contains(&format!("wakeups:{project}")) {
                return self.wakeups_error(project, cx);
            }
            return self.wakeups_skeleton();
        };
        let dark = c("f_bg").l < 0.5;
        let loading_more = self.wakeups_loading_more.contains(project);
        let project_owned = project.to_owned();

        v_flex()
            .id("wakeups-view")
            .debug_selector(|| "wakeups-view".into())
            .w_full()
            .px(px(12.0))
            .pb(px(24.0))
            .gap(px(14.0))
            .child(self.wakeups_heatmap(feed, dark))
            .child(div().w_full().h(px(1.0)).bg(c("f_line")))
            .child(self.wakeups_timeline(&project_owned, feed, loading_more, cx))
            .into_any_element()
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
            .gap(px(12.0))
            .child(bar(160.0, 12.0))
            .child(div().w_full().h(px(96.0)).rounded(px(6.0)).bg(c("f_field")))
            .child(div().w_full().h(px(1.0)).bg(c("f_line")))
            .children((0..4).map(|_| {
                v_flex()
                    .w_full()
                    .py(px(8.0))
                    .gap(px(6.0))
                    .child(bar(220.0, 12.0))
                    .child(bar(120.0, 10.0))
            }))
            .into_any_element()
    }

    fn wakeups_heatmap(&self, feed: &WakeupsFeed, dark: bool) -> AnyElement {
        let total_label = if feed.total == 1 {
            t("wakeups_total_one")
        } else {
            tf("wakeups_total", &[("n", &feed.total.to_string())])
        };
        let max_hour = feed.max_hour.max(1);
        let today = Local::now().date_naive();

        let day_meta: Vec<(String, String, bool)> = feed
            .heatmap
            .iter()
            .map(|day| {
                let parsed = NaiveDate::parse_from_str(&day.date, "%Y-%m-%d").ok();
                let is_today = parsed == Some(today);
                let label = match parsed {
                    Some(_) if is_today => t("wakeups_today_short"),
                    Some(d) => d.format("%a").to_string(),
                    None => day.date.clone(),
                };
                let date_heading = match parsed {
                    Some(d) => d.format("%b %-d").to_string(),
                    None => day.date.clone(),
                };
                (label, date_heading, is_today)
            })
            .collect();

        // X-axis: 7 day columns (oldest → Today).
        let day_axis = h_flex()
            .w_full()
            .items_center()
            .gap(px(6.0))
            .pb(px(2.0))
            .child(div().w(px(20.0)).flex_none())
            .child(
                h_flex().flex_1().gap(px(3.0)).children(
                    day_meta.iter().map(|(label, _, is_today)| {
                        div()
                            .flex_1()
                            .flex()
                            .justify_center()
                            .whitespace_nowrap()
                            .text_size(px(10.0))
                            .font_weight(if *is_today { FontWeight::MEDIUM } else { FontWeight::NORMAL })
                            .text_color(if *is_today { c("f_text") } else { c("f_muted") })
                            .child(label.clone())
                    }),
                ),
            );

        // Y-axis: 24 hour rows (0–23) × 7 day columns.
        let rows = (0..24usize).map(|hour| {
            let hour_label = match hour {
                0 => "0",
                6 => "6",
                12 => "12",
                18 => "18",
                23 => "23",
                _ => "",
            };
            let cells = feed.heatmap.iter().enumerate().map(|(day_idx, day)| {
                let cell = day.hours.get(hour).cloned().unwrap_or_default();
                let level = heat_level(cell.count, max_hour);
                let fill = heat_color(level, dark);
                let tip_date = day_meta
                    .get(day_idx)
                    .map(|(_, d, _)| d.clone())
                    .unwrap_or_else(|| day.date.clone());
                let tip_cell = cell.clone();
                div()
                    .id(SharedString::from(format!("wake-cell-{day_idx}-{hour}")))
                    .debug_selector(move || format!("wake-cell-{day_idx}-{hour}"))
                    .flex_1()
                    .h(px(8.5))
                    .rounded(px(2.0))
                    .bg(fill)
                    .border_1()
                    .border_color(transparent_black())
                    .hover(|s| s.border_color(c("f_text").opacity(0.45)))
                    .tooltip(move |_, cx| {
                        let date = tip_date.clone();
                        let cell = tip_cell.clone();
                        cx.new(move |_| WakeCellTip { date, hour, cell }).into()
                    })
            });

            h_flex()
                .w_full()
                .items_center()
                .gap(px(6.0))
                .child(
                    div()
                        .w(px(20.0))
                        .flex_none()
                        .flex()
                        .justify_end()
                        .text_size(px(9.5))
                        .line_height(px(8.5))
                        .text_color(c("f_muted"))
                        .child(hour_label),
                )
                .child(h_flex().flex_1().gap(px(3.0)).children(cells))
        });

        // Less → More legend.
        let legend = h_flex()
            .w_full()
            .justify_end()
            .items_center()
            .gap(px(3.0))
            .pt(px(4.0))
            .child(
                div()
                    .text_size(px(10.0))
                    .text_color(c("f_muted"))
                    .pr(px(2.0))
                    .child(t("wakeups_less")),
            )
            .children((0..=4u8).map(|lvl| {
                div()
                    .size(px(10.0))
                    .rounded(px(2.0))
                    .bg(heat_color(lvl, dark))
            }))
            .child(
                div()
                    .text_size(px(10.0))
                    .text_color(c("f_muted"))
                    .pl(px(2.0))
                    .child(t("wakeups_more")),
            );

        v_flex()
            .id("wakeups-heatmap")
            .debug_selector(|| "wakeups-heatmap".into())
            .w_full()
            .gap(px(2.0))
            .child(
                div()
                    .text_size(px(12.5))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .pb(px(4.0))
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
            return div()
                .py(px(24.0))
                .w_full()
                .flex()
                .justify_center()
                .text_size(px(13.0))
                .text_color(c("f_muted"))
                .child(t("wakeups_none"))
                .into_any_element();
        }

        let today = Local::now().date_naive();
        let yesterday = today.pred_opt();

        // Group events by local calendar date, preserving newest-first order.
        let mut groups: Vec<(String, Vec<&WakeRecord>)> = Vec::new();
        for ev in &feed.events {
            let label = day_group_label(&ev.at, today, yesterday);
            if let Some(last) = groups.last_mut().filter(|(k, _)| k == &label) {
                last.1.push(ev);
            } else {
                groups.push((label, vec![ev]));
            }
        }

        let mut list = v_flex()
            .id("wakeups-timeline")
            .debug_selector(|| "wakeups-timeline".into())
            .w_full()
            .gap(px(12.0))
            .child(
                div()
                    .text_size(px(12.0))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_muted"))
                    .child(t("wakeups_activity")),
            );

        for (day_label, events) in groups {
            let mut section = v_flex().w_full().child(
                h_flex()
                    .w_full()
                    .items_center()
                    .gap(px(8.0))
                    .pb(px(4.0))
                    .child(
                        div()
                            .flex_none()
                            .text_size(px(11.5))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_muted"))
                            .child(day_label),
                    )
                    .child(div().flex_1().h(px(1.0)).bg(c("f_line"))),
            );

            let count = events.len();
            for (idx, ev) in events.into_iter().enumerate() {
                let row = self.wakeup_row(project, ev, cx);
                section = section.child(row);
                if idx + 1 < count {
                    section = section.child(div().w_full().h(px(1.0)).bg(c("f_line")));
                }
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

    fn wakeup_row(
        &self,
        project: &str,
        ev: &WakeRecord,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let time_str = format_local_time(&ev.at);
        let causes_str = ev
            .causes
            .iter()
            .map(|c| cause_label(c))
            .collect::<Vec<_>>()
            .join(" · ");

        let thread_links = ev.threads.iter().enumerate().map(|(i, tr)| {
            let p = project.to_owned();
            let n = tr.number;
            let ref_label = tr.ref_key.clone();
            let id = SharedString::from(format!("wake-thread-{}-{i}", ev.id));
            div()
                .id(id)
                .cursor_pointer()
                .px(px(4.0))
                .py(px(1.0))
                .rounded(px(4.0))
                .text_size(px(11.5))
                .font_weight(FontWeight::MEDIUM)
                .text_color(c("f_muted"))
                .hover(|s| s.bg(c("f_line")).text_color(c("f_text")))
                .active(|s| s.bg(ui::press_bg()))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.open_thread(p.clone(), n, window, cx);
                }))
                .child(ref_label)
        });

        let has_meta = !causes_str.is_empty() || !ev.threads.is_empty();
        v_flex()
            .w_full()
            .py(px(8.0))
            .gap(px(3.0))
            .child(
                h_flex()
                    .w_full()
                    .items_start()
                    .gap(px(8.0))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .text_size(px(13.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_text"))
                            .child(ev.summary.clone()),
                    )
                    .child(
                        div()
                            .flex_none()
                            .text_size(px(11.5))
                            .text_color(c("f_muted"))
                            .child(time_str),
                    ),
            )
            .when(has_meta, |d| {
                d.child(
                    h_flex()
                        .w_full()
                        .flex_wrap()
                        .items_center()
                        .gap(px(6.0))
                        .when(!causes_str.is_empty(), |r| {
                            r.child(
                                div()
                                    .text_size(px(11.5))
                                    .text_color(c("f_muted"))
                                    .child(causes_str),
                            )
                        })
                        .children(thread_links),
                )
            })
            .into_any_element()
    }
}

struct WakeCellTip {
    date: String,
    hour: usize,
    cell: WakeHeatmapHour,
}

impl Render for WakeCellTip {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        let next_hour = (self.hour + 1) % 24;
        let range = format!("{}, {:02}:00–{:02}:00", self.date, self.hour, next_hour);
        let header = if self.cell.count == 0 {
            format!("{} · {}", range, t("wakeups_cell_zero"))
        } else if self.cell.count == 1 {
            format!("{} · {}", range, t("wakeups_cell_one"))
        } else {
            format!("{} · {}", range, tf("wakeups_cell_many", &[("n", &self.cell.count.to_string())]))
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

fn heat_color(level: u8, dark: bool) -> Hsla {
    match (level, dark) {
        (0, _) => c("f_field"),
        (1, true) => rgb(0x0e4429).into(),
        (2, true) => rgb(0x006d32).into(),
        (3, true) => rgb(0x26a641).into(),
        (_, true) => rgb(0x39d353).into(),
        (1, false) => rgb(0x9be9a8).into(),
        (2, false) => rgb(0x40c463).into(),
        (3, false) => rgb(0x30a14e).into(),
        (_, false) => rgb(0x216e39).into(),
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

fn day_group_label(rfc3339: &str, today: NaiveDate, yesterday: Option<NaiveDate>) -> String {
    let Ok(dt) = chrono::DateTime::parse_from_rfc3339(rfc3339) else {
        return String::new();
    };
    let d = dt.with_timezone(&Local).date_naive();
    if d == today {
        t("wakeups_today")
    } else if Some(d) == yesterday {
        t("wakeups_yesterday")
    } else if d.year() == today.year() {
        d.format("%b %-d").to_string()
    } else {
        d.format("%b %-d, %Y").to_string()
    }
}

fn format_local_time(rfc3339: &str) -> String {
    let Ok(dt) = chrono::DateTime::parse_from_rfc3339(rfc3339) else {
        return String::new();
    };
    let local = dt.with_timezone(&Local);
    let secs = Local::now().signed_duration_since(local).num_seconds();
    if secs >= 0 && secs < 60 {
        t("wakeups_just_now")
    } else if secs >= 60 && secs < 3600 {
        tf("wakeups_min_ago", &[("n", &(secs / 60).to_string())])
    } else {
        local.format("%H:%M").to_string()
    }
}
