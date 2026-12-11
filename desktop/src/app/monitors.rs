//! FEN-1322: the Monitors tab beside a project's channel: the monitors the
//! owner agent keeps running for this workspace, one plain row each (its
//! title and state, what it watches, how often it checks, and when it last
//! checked and last woke Fennec, in local time), under thin separators. A
//! row's "…" button (quiet until the row is hovered) or a right-click opens
//! a menu whose Delete removes its monitor after asking: the cloud stops it
//! at once and it leaves the list.
//!
//! Read when the tab opens, when the channel moves (the owner agent says so
//! there when it starts or stops one) and once a minute while the tab is
//! shown (`side_tick`). Built-in routines are not listed: they are not the
//! workspace's own and cannot be deleted.
use super::*;
use super::skeleton;
use crate::board::{MonitorFace, MonitorFeed, MonitorStatus};
use chrono::{Datelike as _, Local};

/// One project's monitors as last read.
#[derive(Default)]
pub(crate) struct Monitors {
    pub(crate) feed: Option<MonitorFeed>,
    /// FEN-764: first reads failed in a row, and whether a retry waits.
    failures: usize,
    retrying: bool,
    /// The monitors being deleted, by name: their button is off meanwhile.
    deleting: HashSet<String>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Status {
    Running,
    Starting,
    Failing,
    Stopped,
}

/// A monitor's state for its row: stopped once its declaration is no longer
/// active, failing while the supervisor can't run it or its last check
/// failed, otherwise running. Starting is only for one that has never
/// checked: after the cloud restarts, the supervisor calls every monitor
/// `starting` until its next check, hours away for a slow one, though it
/// has checked before and is simply waiting. A check under way that began
/// after the last one ended (a long-running monitor started again) makes
/// that last failure history.
fn status_of(monitor: &MonitorStatus, face: &MonitorFace) -> Status {
    if !face.state.is_empty() && face.state != "active" {
        return Status::Stopped;
    }
    if matches!(monitor.health.as_str(), "down" | "degraded") {
        return Status::Failing;
    }
    let Some(last) = monitor.last.as_ref() else {
        return if matches!(monitor.health.as_str(), "starting" | "") { Status::Starting } else { Status::Running };
    };
    if last.ok || began_after(&monitor.running, &last.at) {
        Status::Running
    } else {
        Status::Failing
    }
}

/// Whether a check is under way (`running` is set) that began after `at`.
fn began_after(running: &str, at: &str) -> bool {
    let time = |s: &str| chrono::DateTime::parse_from_rfc3339(s).ok();
    board::is_set(running) && matches!((time(running), time(at)), (Some(running), Some(at)) if running > at)
}

/// How often it checks, in the largest unit that says it exactly: (key, n).
fn interval(cadence_ns: u64) -> Option<(&'static str, u64)> {
    let seconds = cadence_ns / 1_000_000_000;
    match seconds {
        0 => None,
        s if s % 3600 == 0 => Some(("ingestion_hours", s / 3600)),
        s if s % 60 == 0 || s >= 600 => Some(("ingestion_minutes", (s + 30) / 60)),
        s => Some(("ingestion_seconds", s)),
    }
}

/// A time in the person's zone, as short as it stays clear: the clock for
/// today, with the day this year, the full date before that.
fn local_moment(at: &str) -> Option<String> {
    if !board::is_set(at) {
        return None;
    }
    let local = chrono::DateTime::parse_from_rfc3339(at).ok()?.with_timezone(&Local);
    let now = Local::now();
    Some(if local.date_naive() == now.date_naive() {
        local.format("%H:%M").to_string()
    } else if local.year() == now.year() {
        format!("{} {}", crate::local_time::month_day(&local), local.format("%H:%M"))
    } else {
        local.format("%Y-%m-%d %H:%M").to_string()
    })
}

impl FennecWindow {
    /// The tab was picked (or the channel moved while it is shown): read
    /// the monitors again; what was read before stays on screen meanwhile.
    pub(super) fn monitors_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.side_tick(cx);
        if let Some(project) = self.channel_project().map(str::to_owned) {
            self.fetch_monitors(project, cx);
        }
    }

    /// FEN-764: reads failed monitors again after `wait`, while the tab
    /// still shows that project and it still has nothing read.
    fn retry_monitors(&mut self, project: String, wait: Duration, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(wait).await;
            let _ = this.update(cx, |this, cx| {
                if let Some(state) = this.monitors.get_mut(&project) {
                    state.retrying = false;
                }
                let shown = this.side_tab == SideTab::Monitors
                    && !this.side_hidden
                    && this.channel_project() == Some(project.as_str());
                if shown && this.load_failed.contains(&format!("monitors:{project}")) {
                    this.fetch_monitors(project, cx);
                }
            });
        }));
    }

    pub(super) fn fetch_monitors(&mut self, project: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        self._tasks.push(cx.spawn(async move |this, cx| {
            let reading = project.clone();
            let worker = scope.clone();
            let read = cx.background_spawn(async move { worker.run(|| board::monitors(&reading)) }).await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let key = format!("monitors:{project}");
                let state = this.monitors.entry(project.clone()).or_default();
                match read {
                    Ok(feed) => {
                        state.failures = 0;
                        if state.feed.as_ref() == Some(&feed) {
                            return;
                        }
                        state.feed = Some(feed);
                        this.load_failed.remove(&key);
                    }
                    // FEN-764: a failed first read is tried again by itself,
                    // and only a long failure stops the skeleton.
                    Err(_) if state.feed.is_none() => {
                        if !std::mem::replace(&mut state.retrying, true) {
                            let wait = super::usage_panel::retry_after(state.failures);
                            state.failures += 1;
                            this.retry_monitors(project.clone(), wait, cx);
                        }
                        if !this.read_failed(key, cx) {
                            return;
                        }
                    }
                    Err(_) => return,
                }
                // FEN-658: the side panel only, not the channel's list.
                this.notify_list_pane(cx);
            });
        }));
    }

    /// Delete in a row's menu: asks, then deletes the monitor.
    pub(super) fn delete_monitor(&mut self, project: String, name: String, title: String, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let answer = window.prompt(
            PromptLevel::Warning,
            &tf("monitor_delete_title", &[("name", &title)]),
            Some(&t("monitor_delete_detail")),
            &[t("cancel").as_str(), t("monitor_delete").as_str()],
            cx,
        );
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            if answer.await.ok() != Some(1) {
                return;
            }
            let _ = this.update(cx, |this, cx| this.remove_monitor(project, name, cx));
        }));
    }

    /// Stops the monitor in the cloud for good. Its button is off while
    /// that runs; then it leaves the list at once, and the list is read
    /// again.
    pub(super) fn remove_monitor(&mut self, project: String, name: String, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        if !self.monitors.entry(project.clone()).or_default().deleting.insert(name.clone()) {
            return;
        }
        self.notify_list_pane(cx);
        let author = self.author();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let (deleted_in, deleted, worker) = (project.clone(), name.clone(), scope.clone());
            let result = cx
                .background_spawn(async move { worker.run(|| board::delete_monitor(&deleted_in, &deleted, &author)) })
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                let state = this.monitors.entry(project.clone()).or_default();
                state.deleting.remove(&name);
                match result {
                    Ok(()) => {
                        if let Some(feed) = state.feed.as_mut() {
                            feed.monitors.retain(|monitor| monitor.name != name);
                        }
                        this.fetch_monitors(project, cx);
                    }
                    Err(_) => this.say(t("monitor_delete_failed"), cx),
                }
                this.notify_list_pane(cx);
            });
        }));
    }

    /// The tab's content: a skeleton until the first read, then the list.
    pub(super) fn monitors_view(&self, p: &Project, cx: &mut Context<Self>) -> AnyElement {
        let content = self
            .monitors
            .get(&p.id)
            .and_then(|state| state.feed.as_ref().map(|feed| self.monitors_list(p, state, feed, cx)));
        skeleton::reveal(
            format!("monitors-reveal-{}", p.id),
            content,
            self.load_failed.shown(&format!("monitors:{}", p.id)),
            || skeleton::pulse("monitors-skeleton", "background", monitor_bars()).into_any_element(),
            || monitor_bars().into_any_element(),
        )
        .w_full()
        .into_any_element()
    }

    fn monitors_list(&self, p: &Project, state: &Monitors, feed: &MonitorFeed, cx: &mut Context<Self>) -> AnyElement {
        let page = v_flex().id("monitors").debug_selector(|| "monitors".into()).w_full().px(px(12.0));
        // Only what the owner agent declared: a built-in routine has no face.
        let rows: Vec<AnyElement> = feed
            .monitors
            .iter()
            .filter_map(|monitor| feed.faces.get(&monitor.name).map(|face| (monitor, face)))
            .enumerate()
            .map(|(i, (monitor, face))| {
                let fired = feed.ledger.get(&monitor.name).map_or("", |ledger| ledger.last_fired.as_str());
                self.monitor_row(&p.id, i, monitor, face, fired, state.deleting.contains(&monitor.name), cx)
            })
            .collect();
        if rows.is_empty() {
            return page.child(monitors_empty()).into_any_element();
        }
        page.children(rows).into_any_element()
    }

    #[allow(clippy::too_many_arguments)]
    fn monitor_row(
        &self,
        project: &str,
        i: usize,
        monitor: &MonitorStatus,
        face: &MonitorFace,
        fired: &str,
        deleting: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let title = if monitor.title.trim().is_empty() { monitor.name.clone() } else { monitor.title.clone() };
        let status = status_of(monitor, face);
        let (label, color) = match status {
            Status::Running => (t("monitor_running"), c("f_muted")),
            Status::Starting => (t("ingestion_starting"), c("f_muted")),
            Status::Failing => (t("monitor_failing"), c("bug")),
            Status::Stopped => (t("ingestion_stopped"), c("f_muted")),
        };
        // Why it is failing, in the supervisor's or the check's own words.
        let why = (status == Status::Failing)
            .then(|| {
                let error = monitor.last.as_ref().map_or("", |last| last.error.as_str());
                if monitor.reason.trim().is_empty() { error.trim().to_owned() } else { monitor.reason.trim().to_owned() }
            })
            .filter(|why| !why.is_empty());
        let mut meta = Vec::new();
        if let Some((key, n)) = interval(monitor.cadence) {
            meta.push(tf("monitor_every", &[("every", &tf(key, &[("n", &n.to_string())]))]));
        }
        meta.push(match monitor.last.as_ref().and_then(|last| local_moment(&last.at)) {
            Some(time) => tf("monitor_last_run", &[("time", &time)]),
            None => t("ingestion_not_checked"),
        });
        meta.push(match local_moment(fired) {
            Some(time) => tf("monitor_last_fired", &[("time", &time)]),
            None => t("monitor_never_fired"),
        });
        let target = || super::context_menu::Target::Monitor {
            project: project.to_owned(),
            name: monitor.name.clone(),
            title: title.clone(),
        };
        // The row's "…": faint until the row is hovered, off while its
        // monitor is being deleted. Its menu opens under the pointer.
        let group = SharedString::from(format!("monitor-row-{i}"));
        let more = {
            let target = target();
            div()
                .flex_none()
                .opacity(if deleting { 0.2 } else { 0.35 })
                .when(!deleting, |d| d.group_hover(group.clone(), |s| s.opacity(1.0)))
                .child(
                    ui::compact_icon_button(SharedString::from(format!("monitor-more-{i}")), "more")
                        .debug_selector(move || format!("monitor-more-{i}"))
                        .when(!deleting, |d| {
                            d.cursor_pointer().on_mouse_down(
                                MouseButton::Left,
                                cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                                    cx.stop_propagation();
                                    this.open_context_menu(target.clone(), event.position, window, cx);
                                }),
                            )
                        }),
                )
        };
        let row = v_flex()
            .id(SharedString::from(format!("monitor-row-{i}")))
            .group(group)
            .debug_selector(move || format!("monitor-row-{i}"));
        let row = if deleting { row } else { self.context_row(row, target(), cx) };
        row
            .w_full()
            .py(px(10.0))
            .gap(px(3.0))
            .when(i > 0, |d| d.sep_t())
            .child(
                h_flex()
                    .w_full()
                    .items_center()
                    .gap(px(8.0))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .overflow_hidden()
                            .text_ellipsis()
                            .whitespace_nowrap()
                            .text_size(px(13.5))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_text"))
                            .child(title),
                    )
                    .child(
                        div()
                            .debug_selector(move || format!("monitor-status-{i}"))
                            .flex_none()
                            .text_size(px(12.0))
                            .text_color(color)
                            .child(label),
                    )
                    .child(more),
            )
            .when(!face.what.trim().is_empty(), |d| {
                d.child(
                    div()
                        .w_full()
                        .pr(px(36.0))
                        .text_size(px(12.5))
                        .line_height(px(18.0))
                        .text_color(c("f_muted"))
                        .child(face.what.trim().to_owned()),
                )
            })
            .when_some(why, |d, why| {
                d.child(
                    div()
                        .w_full()
                        .pr(px(36.0))
                        .text_size(px(12.0))
                        .line_height(px(17.0))
                        .text_color(c("bug"))
                        .child(why),
                )
            })
            .child(
                div()
                    .w_full()
                    .pr(px(36.0))
                    .text_size(px(11.5))
                    .line_height(px(16.0))
                    .text_color(c("f_muted").opacity(0.8))
                    .child(meta.join(" · ")),
            )
            .into_any_element()
    }
}

/// No monitors: one light line right under the tabs, nothing else.
fn monitors_empty() -> impl IntoElement {
    div()
        .id("monitors-empty")
        .debug_selector(|| "monitors-empty".into())
        .w_full()
        .py(px(40.0))
        .text_center()
        .text_size(px(12.5))
        .text_color(c("f_muted"))
        .child(t("ingestions_none"))
}

/// The list's place until its first read: three rows of lines.
fn monitor_bars() -> Div {
    v_flex()
        .w_full()
        .px(px(12.0))
        .pt(px(10.0))
        .gap(px(20.0))
        .child(skeleton::section(12.5, 2, 0))
        .child(skeleton::section(12.5, 2, 1))
        .child(skeleton::section(12.5, 2, 2))
}

#[cfg(test)]
mod tests {
    use super::{began_after, interval, status_of, Status};
    use crate::board::{MonitorBeat, MonitorFace, MonitorStatus};

    fn monitor(health: &str, last_ok: Option<bool>) -> MonitorStatus {
        MonitorStatus {
            health: health.into(),
            last: last_ok.map(|ok| MonitorBeat { ok, ..Default::default() }),
            ..Default::default()
        }
    }

    #[test]
    fn a_row_says_running_stopped_or_failing() {
        let active = MonitorFace { state: "active".into(), ..Default::default() };
        let retired = MonitorFace { state: "retired".into(), ..Default::default() };
        assert_eq!(status_of(&monitor("ok", Some(true)), &active), Status::Running);
        assert_eq!(status_of(&monitor("suspicious", Some(true)), &active), Status::Running);
        assert_eq!(status_of(&monitor("starting", None), &active), Status::Starting);
        assert_eq!(status_of(&monitor("down", Some(true)), &active), Status::Failing);
        assert_eq!(status_of(&monitor("degraded", None), &active), Status::Failing);
        assert_eq!(status_of(&monitor("ok", Some(false)), &active), Status::Failing);
        assert_eq!(status_of(&monitor("ok", Some(true)), &retired), Status::Stopped);
        assert_eq!(status_of(&monitor("down", Some(false)), &retired), Status::Stopped);
    }

    /// After the cloud restarts the supervisor says `starting` until each
    /// monitor's next check; one that has checked before is running.
    #[test]
    fn a_monitor_waiting_for_its_next_check_is_running_not_starting() {
        let active = MonitorFace { state: "active".into(), ..Default::default() };
        assert_eq!(status_of(&monitor("starting", Some(true)), &active), Status::Running);
        assert_eq!(status_of(&monitor("starting", Some(false)), &active), Status::Failing);
        assert_eq!(status_of(&monitor("starting", None), &active), Status::Starting);
        // A long-running monitor with no check finished yet is its own heartbeat.
        assert_eq!(status_of(&monitor("ok", None), &active), Status::Running);
    }

    /// A long-running monitor that exited yesterday and was started again
    /// is running: the failure belongs to the run before.
    #[test]
    fn a_run_under_way_since_the_last_failure_is_running() {
        let active = MonitorFace { state: "active".into(), ..Default::default() };
        let mut restarted = monitor("ok", Some(false));
        restarted.last.as_mut().unwrap().at = "2026-12-10T11:16:45.8Z".into();
        restarted.running = "2026-12-11T02:59:13Z".into();
        assert_eq!(status_of(&restarted, &active), Status::Running);
        restarted.running = "0001-01-01T00:00:00Z".into();
        assert_eq!(status_of(&restarted, &active), Status::Failing);
        assert!(!began_after("", "2026-12-10T11:16:45Z"));
        assert!(!began_after("2026-12-10T11:00:00Z", "2026-12-10T11:16:45Z"));
    }

    #[test]
    fn the_interval_reads_in_its_largest_exact_unit() {
        const S: u64 = 1_000_000_000;
        assert_eq!(interval(0), None);
        assert_eq!(interval(45 * S), Some(("ingestion_seconds", 45)));
        assert_eq!(interval(90 * S), Some(("ingestion_seconds", 90)));
        assert_eq!(interval(600 * S), Some(("ingestion_minutes", 10)));
        assert_eq!(interval(5400 * S), Some(("ingestion_minutes", 90)));
        assert_eq!(interval(6 * 3600 * S), Some(("ingestion_hours", 6)));
    }
}
