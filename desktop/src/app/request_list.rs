use super::FennecWindow;
use crate::board::{self, Request};
use gpui::{AppContext, Context};

#[derive(Default)]
pub(super) struct State {
    at: Option<i64>,
    busy: bool,
    again: bool,
    generation: u64,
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
    let group = |status: &str| match status {
        "you" => 0, "failed" => 1, "review" => 2, "unknown" => 3, "working" => 4, _ => 5,
    };
    list.sort_by_cached_key(|request| (group(&request.status),
        std::cmp::Reverse(chrono::DateTime::parse_from_rfc3339(&request.updated).ok()),
        std::cmp::Reverse(request.number)));
}

impl FennecWindow {
    pub(super) fn sessions_tab_opened(&mut self, cx: &mut Context<Self>) {
        if let Some(project) = self.project_id() { self.refresh_request_list_now(project, cx); }
    }

    pub(super) fn refresh_request_list(&mut self, project: String, cx: &mut Context<Self>) {
        self.refresh_request_list_with(project, false, cx);
    }

    pub(super) fn refresh_request_list_now(&mut self, project: String, cx: &mut Context<Self>) {
        self.refresh_request_list_with(project, true, cx);
    }

    fn refresh_request_list_with(&mut self, project: String, foreground: bool, cx: &mut Context<Self>) {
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
                                if first && !state.fallback.is_empty() {
                                    this.requests.insert(project.clone(), state.fallback.clone());
                                }
                            }
                            this.load_failed.insert(format!("requests:{project}"));
                            tracing::debug!("request index of {project}: {error}");
                            cx.notify();
                        });
                        break;
                    }
                };
                if first { checkpoint = page.at; }
                merge(&mut list, &mut page, first && !delta, first && delta);
                let next = page.next;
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
                    this.requests.insert(project.clone(), shown);
                    crate::shot::measure_list_confirmed(&project, requested_at);
                    this.load_failed.remove(&format!("requests:{project}"));
                    let Some(state) = this.request_lists.get_mut(&project) else { return false; };
                    if next > 0 { state.at = None; }
                    if next == 0 {
                        state.at = Some(checkpoint);
                        state.busy = false;
                        let again = std::mem::take(&mut state.again);
                        if again { this.refresh_request_list(project.clone(), cx); }
                    }
                    cx.notify();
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
}
