//! What the window keeps across restarts (THI-121): the last project shown and
//! the text not yet sent from each channel's box, isolated by cloud computer
//! in desktop-board-state.json. The old unscoped desktop-state.json is
//! preserved, never assigned to a new computer. FEN-316 removed the New
//! Request box and the thread reply box, and with them their saved drafts
//! and agent picks; older files still load (unknown keys are ignored).
use super::{attachment_audio, FennecWindow, Route};
use gpui::*;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, BTreeSet};
use std::time::Duration;

#[derive(Clone, Default, Deserialize, PartialEq, Serialize)]
#[serde(default)]
pub(crate) struct Saved {
    /// The project (id) last shown. FEN-879: saved as `last_queue` before.
    #[serde(alias = "last_queue")]
    pub last_project: Option<String>,
    pub images: BTreeMap<String, Vec<crate::board::Attachment>>,
    /// FEN-294: the main channel box's unsent text, by channel key (see
    /// `MainState::key`); empty ones left out. Its images are in `images`
    /// under the same key.
    pub main: BTreeMap<String, String>,
    /// FEN-296: the tab last picked in the channel page's right column.
    /// FEN-470 (#659): saved under a new key, so everyone opens on Agenda,
    /// the pane's main view, once; the old `side_tab` key is ignored.
    /// FEN-489: Sessions is first again and the default; a new key again,
    /// so everyone opens on Sessions once (`side_view` is ignored), and the
    /// pick is remembered from then on.
    #[serde(rename = "side_pane")]
    pub side_tab: SideTab,
    /// FEN-318: the project details panel (right) is closed.
    pub side_hidden: bool,
    /// FEN-312: per project, the newest owner-agent message the person saw
    /// in its channel (the sidebar's unread dot).
    pub main_read: BTreeMap<String, u64>,
    /// FEN-482 (#786): per project, the agenda items opened to show their
    /// sub-items (folded by default).
    pub agenda_open: BTreeMap<String, BTreeSet<String>>,
}

/// FEN-296: the tabs of the column beside a project's channel.
#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub(crate) enum SideTab {
    /// FEN-489: first, and where the pane opens.
    #[default]
    Sessions,
    /// FEN-470 (#659): the project's agenda (AGENDA.md), right of Sessions
    /// since FEN-489.
    Agenda,
    /// What it lists is still to be decided by the user; a placeholder.
    Ingestions,
    /// FEN-472 (#699): what is left of the agents' subscriptions.
    Usage,
}

fn path() -> Option<std::path::PathBuf> {
    std::env::var_os("HOME")
        .map(|home| std::path::PathBuf::from(home).join(".config/fennec/desktop-board-state.json"))
}

pub(crate) fn load() -> BTreeMap<String, Saved> {
    path()
        .and_then(|p| std::fs::read(p).ok())
        .and_then(|bytes| serde_json::from_slice(&bytes).ok())
        .unwrap_or_default()
}

/// Write through a temporary file so a crash mid-write keeps the old state.
fn store(saved: &BTreeMap<String, Saved>) -> anyhow::Result<()> {
    if crate::shot::background() { return Ok(()); }
    let Some(path) = path() else { return Ok(()) };
    if let Some(dir) = path.parent() {
        std::fs::create_dir_all(dir)?;
    }
    let tmp = path.with_extension("json.tmp");
    std::fs::write(&tmp, serde_json::to_vec_pretty(saved)?)?;
    std::fs::rename(&tmp, &path)?;
    Ok(())
}

impl FennecWindow {
    /// The state as it stands now, including the shown channel's box.
    fn local_snapshot(&self, cx: &App) -> Saved {
        let last_project = match &self.route {
            Some(Route::Project(id) | Route::Settings(id, _) | Route::Knowledge(id) | Route::Integrations(id)) => Some(id.clone()),
            _ => self.local_state.last_project.clone(),
        };
        Saved {
            last_project,
            images: self
                .request_images
                .by_project
                .iter()
                .map(|(k, v)| (k.clone(), v.clone()))
                .collect(),
            main: self.main.drafts_with_current(cx),
            side_tab: self.side_tab,
            side_hidden: self.side_hidden,
            main_read: self.main.read.clone(),
            agenda_open: self.agenda_open.clone(),
        }
    }

    /// Restore the saved state into a window being built: open the last project
    /// with the cursor in its channel's box, and put the drafts back.
    pub(super) fn restore_local_state(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.local_profiles = load();
        let _ = (window, cx);
    }

    pub(super) fn switch_board_scope(
        &mut self,
        scope: crate::board::Scope,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if self.board_scope.as_ref() == Some(&scope) {
            return;
        }
        if let Some(old) = &self.board_scope {
            self.local_profiles
                .insert(old.0.clone(), self.local_snapshot(cx));
            self.local_profiles_dirty = true;
        }
        let saved = self
            .local_profiles
            .get(&scope.0)
            .cloned()
            .unwrap_or_default();
        attachment_audio::stop();
        self.board_scope = Some(scope.clone());
        self.side_tab = saved.side_tab;
        self.side_hidden = saved.side_hidden;
        self.agenda_open = saved.agenda_open.clone();
        self.main.reset_unread(saved.main_read.clone());
        self.preload_main_disk_cache(scope, window, cx);
        self.projects.clear();
        self.deleted_projects.clear();
        self.requests.clear();
        self.request_lists.clear();
        self.status_override.clear();
        self.history.clear();
        self.new_project = None;
        self.settings = Default::default();
        self.request_images = Default::default();
        self.request_images.by_project.extend(saved.images.clone());
        self.image_viewer = None;
        self.context_menu = None;
        self.opening_thread_session = false;
        self.main.restore_drafts(saved.main.clone(), window, cx);
        if matches!(self.route, Some(Route::Project(_) | Route::Settings(_, _) | Route::Knowledge(_) | Route::Integrations(_))) {
            self.route = None;
        }
        self.restored_project = None;
        if let Some(id) = &saved.last_project {
            self.route = Some(Route::Project(id.clone()));
            self.restored_project = Some(id.clone());
            // gpui keeps focus on a handle whose element is not drawn yet.
            self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        }
        self.local_state = saved;
    }

    /// Save the state shortly after it changes, off the UI thread.
    pub(super) fn start_local_state(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                cx.background_executor()
                    .timer(Duration::from_millis(400))
                    .await;
                let Ok(changed) = this.update(cx, |this, cx| {
                    let Some(scope) = this.board_scope.clone() else {
                        return None;
                    };
                    let now = this.local_snapshot(cx);
                    (now != this.local_state || this.local_profiles_dirty).then(|| {
                        this.local_state = now.clone();
                        this.local_profiles.insert(scope.0, now);
                        this.local_profiles_dirty = false;
                        this.local_profiles.clone()
                    })
                }) else {
                    break;
                };
                if let Some(saved) = changed {
                    let result = cx.background_spawn(async move { store(&saved) }).await;
                    if let Err(e) = result {
                        tracing::warn!("saving desktop state failed: {e:#}");
                    }
                }
            }
        }));
    }

    /// The restored project may be gone: once the board lists its projects, fall
    /// back to the first one.
    pub(super) fn check_restored_project(&mut self) {
        let Some(id) = self.restored_project.take() else {
            return;
        };
        if self.route == Some(Route::Project(id.clone()))
            && !self.projects.iter().any(|p| p.id == id && !p.archived)
        {
            self.route = self
                .visible_projects()
                .first()
                .map(|p| Route::Project(p.id.clone()));
        }
    }
}
