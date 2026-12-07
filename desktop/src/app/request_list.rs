use super::FennecWindow;
use crate::board::{self, Request};
use gpui::{AppContext, Context};

#[derive(Default)]
pub(super) struct State {
    pub(super) at: Option<i64>,
    busy: bool,
    again: bool,
    generation: u64,
    /// Failed reads in a row; the next try waits longer (FEN-549).
    failures: usize,
    pub legacy: bool,
    pub fallback: Vec<Request>,
}

#[derive(Default, serde::Deserialize)]
#[serde(default)]
struct Page {
    items: Vec<Request>,
    ids: Vec<u64>,
    next: usize,
    revision: String,
    at: i64,
    reset: bool,
}

fn merge(list: &mut Vec<Request>, page: &mut Page, replace: bool, delta: bool) {
    if replace || page.reset { list.clear(); }
    if delta && !page.reset { list.retain(|request| page.ids.contains(&request.number)); }
    for request in page.items.drain(..) {
        if let Some(previous) = list.iter_mut().find(|previous| previous.number == request.number) {
            *previous = request;
        } else {
            list.push(request);
        }
    }
    sort(list);
}

/// The Sessions list's order: by group (Needs you, Failed, In review,
/// Running), then newest first.
pub(super) fn sort(list: &mut [Request]) {
    let group = |status: &str| match status {
        "you" => 0, "failed" => 1, "review" => 2, "unknown" => 3, "working" => 4, _ => 5,
    };
    list.sort_by_cached_key(|request| (group(&request.status),
        std::cmp::Reverse(chrono::DateTime::parse_from_rfc3339(order_time(request)).ok()),
        std::cmp::Reverse(request.number)));
}

/// FEN-693: what orders a request within its group. A running thread's
/// `updated` moves with every bit of output it reports, so ordering Running
/// by it swapped the cards every few seconds; Running keeps the order the
/// threads were filed in. The other groups change only when a thread enters
/// them, so the newest change comes first there.
fn order_time(request: &Request) -> &str {
    if request.status == "working" && !request.created.is_empty() { &request.created } else { &request.updated }
}

enum Notify { None, List, Window }

/// FEN-693: what the channel takes from the request list: which threads
/// exist (links), their status (event lines, Mark done, Done) and which a
/// Routine opened (their event lines are hidden). Not their order, titles,
/// times or latest output, which only the Sessions list shows.
fn channel_view(list: &[Request]) -> Vec<(u64, &str, &str)> {
    let mut view: Vec<(u64, &str, &str)> =
        list.iter().map(|r| (r.number, r.status.as_str(), r.trigger.as_str())).collect();
    view.sort_unstable();
    view
}

impl FennecWindow {
    pub(super) fn sessions_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.side_tick(cx);
        if let Some(project) = self.project_id() { self.refresh_request_list_now(project, cx); }
    }

    pub(super) fn refresh_request_list(&mut self, project: String, cx: &mut Context<Self>) {
        self.refresh_request_list_with(project, false, cx);
    }

    pub(super) fn refresh_request_list_now(&mut self, project: String, cx: &mut Context<Self>) {
        self.refresh_request_list_with(project, true, cx);
    }

    /// FEN-549: a failed read is tried again by itself, sooner first.
    /// The board's own refresh only reads again when the board
    /// changes, so a quiet board would otherwise keep the failure. Skipped when
    /// a newer read started, the read recovered, or another project is shown.
    fn retry_request_list(&mut self, project: String, generation: u64, cx: &mut Context<Self>) {
        let Some(state) = self.request_lists.get_mut(&project) else { return; };
        if state.legacy { return; }
        let wait = super::usage_panel::retry_after(state.failures);
        state.failures += 1;
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(wait).await;
            let _ = this.update(cx, |this, cx| {
                let current = this.request_lists.get(&project).is_some_and(|state| state.generation == generation && !state.busy);
                if current && this.load_failed.contains(&format!("requests:{project}")) {
                    this.refresh_request_list(project, cx);
                }
            });
        }));
    }

    fn refresh_request_list_with(&mut self, project: String, foreground: bool, cx: &mut Context<Self>) {
        if matches!(self.side_tab, super::local_state::SideTab::Sessions | super::local_state::SideTab::Wakeups) && !self.side_hidden { self.side_tick(cx); }
        if crate::preview::active() || self.project_id().as_ref() != Some(&project) { return; }
        let Some(scope) = self.board_scope.clone() else { return; };
        let state = self.request_lists.entry(project.clone()).or_default();
        if state.legacy { return; }
        if state.busy && !foreground { state.again = true; return; }
        state.busy = true;
        state.again = false;
        static GENERATION: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(1);
        let generation = GENERATION.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        state.generation = generation;
        let since = state.at;
        let mut list = self.requests.get(&project).cloned().unwrap_or_default();
        self._tasks.push(cx.spawn(async move |this, cx| {
            let mut path = match since {
                Some(at) => format!("/v1/projects/{project}/requests/changes/{at}"),
                None => format!("/v1/projects/{project}/requests/index"),
            };
            let mut first = true;
            let mut delta = since.is_some();
            let mut checkpoint = 0;
            let mut restarts = 0;
            // FEN-693: a whole read (first load, a reset or a conflict) comes
            // a page at a time. Its pages go over what is shown, and only the
            // last one replaces it, so the list never shrinks to one page and
            // grows back while it reads (with ~25 pages and running threads
            // changing the order, it used to do that again and again).
            let mut whole: Option<Vec<Request>> = None;
            loop {
                let worker_scope = scope.clone();
                let read_path = path.clone();
                let requested_at = std::time::Instant::now();
                let fetched = cx.background_spawn(async move {
                    worker_scope.run(|| -> anyhow::Result<Page> {
                        Ok(serde_json::from_value(board::call("GET", &read_path, None)?)?)
                    })
                }).await;
                let mut page = match fetched {
                    Ok(page) if page.at > 0 && !page.revision.is_empty() => page,
                    result => {
                        let error = result.err().map(|error| format!("{error:#}")).unwrap_or_else(|| "Invalid request page".into());
                        if error.to_lowercase().contains("conflict") && restarts < 2 {
                            restarts += 1;
                            first = true;
                            delta = false;
                            path = format!("/v1/projects/{project}/requests/index");
                            continue;
                        }
                        let _ = this.update(cx, |this, cx| {
                            if this.board_scope.as_ref() != Some(&scope) || this.request_lists.get(&project).is_none_or(|state| state.generation != generation) { return; }
                            if let Some(state) = this.request_lists.get_mut(&project) {
                                state.busy = false;
                                state.at = None;
                                state.legacy = error.to_lowercase().contains("not found") || error.contains("No preview fixture");
                                if first && state.legacy && !state.fallback.is_empty() {
                                    this.requests.insert(project.clone(), state.fallback.clone());
                                }
                            }
                            this.read_failed(format!("requests:{project}"), cx);
                            tracing::debug!("request index of {project}: {error}");
                            this.retry_request_list(project.clone(), generation, cx);
                            cx.notify();
                        });
                        break;
                    }
                };
                if first { checkpoint = page.at; }
                let next = page.next;
                if (first && !delta) || page.reset {
                    whole = Some(Vec::new());
                }
                match whole.as_mut() {
                    Some(read) => {
                        let mut copy = Page { items: page.items.clone(), ..Page::default() };
                        merge(read, &mut copy, false, false);
                        if next == 0 {
                            list = std::mem::take(read);
                            whole = None;
                        } else {
                            page.reset = false;
                            merge(&mut list, &mut page, false, false);
                        }
                    }
                    None => merge(&mut list, &mut page, false, first && delta),
                }
                let shown = list.clone();
                let keep_reading = this.update(cx, |this, cx| {
                    if this.board_scope.as_ref() != Some(&scope) || this.request_lists.get(&project).is_none_or(|state| state.generation != generation) { return false; }
                    if this.project_id().as_ref() != Some(&project) {
                        if let Some(state) = this.request_lists.get_mut(&project) {
                            state.busy = false;
                            state.at = None;
                        }
                        return false;
                    }
                    let mut shown = shown;
                    for request in &mut shown { this.apply_status_override(&project, request); }
                    // FEN-693: a read that changes nothing redraws nothing,
                    // and one that changes only what the Sessions list shows
                    // (a running thread's latest output and time) redraws only
                    // that pane. A notify of the window builds every message
                    // of the channel again, several times a second while
                    // threads run.
                    // A list measured for perf-guard waits for a paint, and a
                    // read after a failure clears "Unavailable".
                    let recovered = this.load_failed.remove(&format!("requests:{project}"));
                    let notify = match this.requests.get(&project) {
                        _ if recovered => Notify::Window,
                        Some(old) if *old == shown && !crate::shot::measuring_list() => Notify::None,
                        Some(old) if !this.covers_panes() && channel_view(old) == channel_view(&shown) => Notify::List,
                        _ => Notify::Window,
                    };
                    this.requests.insert(project.clone(), shown);
                    crate::shot::measure_list_confirmed(&project, requested_at);
                    let Some(state) = this.request_lists.get_mut(&project) else { return false; };
                    if next > 0 { state.at = None; }
                    if next == 0 {
                        state.at = Some(checkpoint);
                        state.busy = false;
                        state.failures = 0;
                        let again = std::mem::take(&mut state.again);
                        if again { this.refresh_request_list(project.clone(), cx); }
                    }
                    match notify {
                        Notify::None => {}
                        Notify::List => this.notify_list_pane(cx),
                        Notify::Window => cx.notify(),
                    }
                    true
                }).unwrap_or(false);
                if !keep_reading || next == 0 { break; }
                first = false;
                path = format!("/v1/projects/{project}/requests/index/{next}/{}", page.revision);
            }
        }));
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::board::test_board;
    use crate::board::Project;
    use crate::app::Route;
    use gpui::{AppContext, TestAppContext};
    use serde_json::json;

    #[test]
    fn changes_remove_deleted_rows_and_replace_status_without_duplicates() {
        let request = |number, status: &str| Request { number, status: status.into(), ..Default::default() };
        let mut list = vec![request(1, "working"), request(2, "working")];
        let mut page = Page { items: vec![request(1, "review"), request(3, "you")], ids: vec![1, 3], ..Default::default() };
        merge(&mut list, &mut page, false, true);
        assert_eq!(list.iter().map(|row| (row.number, row.status.as_str())).collect::<Vec<_>>(), vec![(3, "you"), (1, "review")]);
        let mut page = Page { items: vec![request(4, "working")], reset: true, ..Default::default() };
        merge(&mut list, &mut page, false, true);
        assert_eq!(list.len(), 1);
        assert_eq!(list[0].number, 4);
    }

    #[gpui::test]
    fn replica_never_flashes_before_index_or_after_a_transient_failure(cx: &mut TestAppContext) {
        let project = "fen590-startup";
        let first = format!("/v1/projects/{project}/requests/index");
        test_board::set(&first, json!({"test_error":"Offline"}));
        cx.update(gpui_base::init);
        let replica = || vec![Request { number: 1, title: "Five days old".into(), status: "working".into(), ..Default::default() }];
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.projects = vec![Project { id:project.into(), name:"Fennec".into(), ..Default::default() }];
            app.route = Some(Route::Project(project.into()));
            app.board_loaded((Ok(app.projects.clone()), Some((project.into(), Ok(replica())))), cx);
            assert!(!app.requests.contains_key(project), "first paint must wait for the authoritative index");
            app
        });
        cx.run_until_parked();
        cx.update(|_, cx| assert!(!app.read(cx).requests.contains_key(project), "offline must not expose the stale replica"));
        test_board::set(&first, json!({"at":100,"revision":"fresh","items":[{"number":2,"title":"Current","status":"review"}]}));
        cx.update(|_, cx| app.update(cx, |app, cx| app.refresh_request_list_now(project.into(), cx)));
        cx.run_until_parked();
        cx.update(|_, cx| app.update(cx, |app, cx| {
            assert_eq!(app.requests[project][0].title, "Current");
            app.board_loaded((Ok(app.projects.clone()), Some((project.into(), Ok(replica())))), cx);
            assert_eq!(app.requests[project][0].title, "Current", "late replicas must not replace a confirmed list");
        }));
        test_board::set(&format!("/v1/projects/{project}/requests/changes/100"), json!({"test_error":"Offline"}));
        cx.run_until_parked();
        cx.update(|_, cx| assert_eq!(app.read(cx).requests[project][0].title, "Current"));
    }

    #[gpui::test]
    fn first_page_survives_later_page_failure_and_reopening_retries(cx: &mut TestAppContext) {
        let project = "fen501-pages";
        let first = format!("/v1/projects/{project}/requests/index");
        let rest = format!("/v1/projects/{project}/requests/index/20/one");
        test_board::set(&first, json!({"at":100, "revision":"one", "next":20, "items":[{"number":1,"title":"Fresh first row","status":"working"}]}));
        test_board::set(&rest, json!({"test_error":"Offline"}));
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.projects = vec![Project { id:project.into(), name:"Fennec".into(), ..Default::default() }];
            app.route = Some(Route::Project(project.into()));
            app.refresh_request_list(project.into(), cx);
            app
        });
        cx.run_until_parked();
        cx.update(|_, cx| {
            assert_eq!(app.read(cx).requests[project][0].title, "Fresh first row");
            assert_eq!(app.read(cx).request_lists[project].at, None);
        });
        test_board::set(&rest, json!({"at":101,"revision":"one","items":[{"number":2,"status":"working"}]}));
        cx.update(|_, cx| app.update(cx, |app, cx| app.refresh_request_list(project.into(), cx)));
        cx.run_until_parked();
        cx.update(|_, cx| {
            assert_eq!(app.read(cx).requests[project].len(), 2);
            assert_eq!(app.read(cx).request_lists[project].at, Some(100));
        });
        test_board::set(&format!("/v1/projects/{project}/requests/changes/100"), json!({"at":200,"revision":"two","ids":[2],"items":[{"number":2,"status":"review","title":"Updated"}]}));
        cx.update(|_, cx| app.update(cx, |app, cx| app.refresh_request_list(project.into(), cx)));
        cx.run_until_parked();
        cx.update(|_, cx| {
            assert_eq!(app.read(cx).requests[project].len(), 1);
            assert_eq!(app.read(cx).requests[project][0].title, "Updated");
        });
    }

    /// FEN-549: a failed read is tried again with no button to press, and
    /// the success clears the failure.
    #[gpui::test]
    fn failed_read_is_tried_again_by_itself(cx: &mut TestAppContext) {
        let project = "fen549-retry";
        let first = format!("/v1/projects/{project}/requests/index");
        test_board::set(&first, json!({"test_error":"Offline"}));
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.projects = vec![Project { id:project.into(), name:"Fennec".into(), ..Default::default() }];
            app.route = Some(Route::Project(project.into()));
            app.refresh_request_list(project.into(), cx);
            app
        });
        cx.run_until_parked();
        cx.update(|_, cx| assert!(app.read(cx).load_failed.contains(&format!("requests:{project}"))));
        test_board::set(&first, json!({"at":100, "revision":"one", "items":[{"number":1,"title":"Back","status":"working"}]}));
        cx.executor().advance_clock(std::time::Duration::from_secs(3));
        cx.run_until_parked();
        cx.update(|_, cx| {
            assert_eq!(app.read(cx).requests[project][0].title, "Back");
            assert!(!app.read(cx).load_failed.contains(&format!("requests:{project}")));
        });
    }

    /// FEN-549: no Retry button under Sessions, loaded or not, and a failed
    /// read with nothing to show doesn't claim "Nothing in progress".
    #[gpui::test]
    fn sessions_have_no_retry_button_and_failure_is_not_empty(cx: &mut TestAppContext) {
        let project = "fen549-pane";
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.side_tab = super::super::SideTab::Sessions;
            app.projects = vec![Project { id:project.into(), name:"Fennec".into(), key:"FEN".into(), ..Default::default() }];
            app.requests.insert(project.into(), vec![Request { number: 1, title: "Running".into(), status: "working".into(), ..Default::default() }]);
            app.load_failed.insert(format!("requests:{project}"));
            app.route = Some(Route::Project(project.into()));
            app
        });
        cx.simulate_resize(gpui::size(gpui::px(1200.0), gpui::px(800.0)));
        cx.run_until_parked();
        assert!(cx.debug_bounds("request-list-retry").is_none(), "no Retry under a loaded list");
        assert!(cx.debug_bounds("load-failed").is_none(), "a shown list stays as it is");
        cx.update(|_, cx| app.update(cx, |app, cx| { app.requests.insert(project.into(), Vec::new()); cx.notify(); }));
        cx.run_until_parked();
        assert!(cx.debug_bounds("request-list-retry").is_none(), "no Retry when nothing loaded");
        assert!(cx.debug_bounds("no-sessions").is_none(), "a failed read is not an empty list");
        assert!(cx.debug_bounds("load-failed").is_none(), "FEN-764: a fresh failure keeps the skeleton");
        assert!(cx.debug_bounds("sessions-skeleton").is_some());
        cx.update(|_, cx| app.update(cx, |app, cx| {
            app.load_failed.backdate(&format!("requests:{project}"), super::super::skeleton::FAILED_AFTER);
            cx.notify();
        }));
        cx.run_until_parked();
        assert!(cx.debug_bounds("no-sessions").is_none(), "a failed read is not an empty list");
        assert!(cx.debug_bounds("load-failed").is_some(), "a long failure shows one quiet line");
        cx.update(|_, cx| app.update(cx, |app, cx| { app.load_failed.clear(); cx.notify(); }));
        cx.run_until_parked();
        assert!(cx.debug_bounds("no-sessions").is_some(), "a read that succeeded empty is empty");
        assert!(cx.debug_bounds("request-list-retry").is_none());
    }
}
