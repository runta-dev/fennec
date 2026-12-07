//! FEN-1084: the window opens on the last project list instead of "Loading…".
//!
//! After a restart or upgrade the daemon answers `board.context` only once it
//! is up, and its board only once the cloud has verified the account, so the
//! window used to sit on "Loading…" until the network came back. The project
//! list of each board scope is kept in
//! `~/Library/Caches/Fennec/projects/<scope>.json`; at launch the window shows
//! the list of the scope the daemon last verified for the signed-in
//! credential (`~/.config/fennec/board-scope.json`, FEN-231), plus that
//! scope's cached channels (FEN-582), and refreshes in the background.
//!
//! The scope is a hash of the account and its cloud computer, so another
//! account never sees this list. Signing out (the daemon's `account.logout`)
//! removes the remembered scope and these caches. The window does not clear
//! them on an `account.status` of `signed_out`: a starting daemon says that
//! before it has read the Keychain.
use super::{FennecWindow, Route};
use crate::board::{self, Project};
use gpui::{Context, Window};
use std::path::PathBuf;
use std::sync::OnceLock;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

static LAUNCHED: OnceLock<(SystemTime, Instant)> = OnceLock::new();

/// When this process started, for `profile_once`.
pub(crate) fn mark_launch() {
    LAUNCHED.get_or_init(|| (SystemTime::now(), Instant::now()));
}

/// The first time `stage` happens in this process, adds it to the opt-in
/// launch profile (`~/.config/fennec/launch-profile.jsonl`, written only while
/// `launch-profile.enabled` exists; the daemon's `prepare.*` stages go there
/// too) as the time since launch: `desktop.projects_cached` when the list
/// cached on disk shows, `desktop.projects_read` when the daemon's list
/// arrives (all a window could show before FEN-1084).
pub(crate) fn profile_once(stage: &'static str) {
    static DONE: std::sync::Mutex<Vec<&'static str>> = std::sync::Mutex::new(Vec::new());
    let Some((started, at)) = LAUNCHED.get().copied() else { return };
    let elapsed = at.elapsed();
    {
        let Ok(mut done) = DONE.lock() else { return };
        if done.contains(&stage) {
            return;
        }
        done.push(stage);
    }
    let Some(dir) = home().map(|h| h.join(".config/fennec")) else { return };
    if !dir.join("launch-profile.enabled").exists() {
        return;
    }
    let line = serde_json::json!({
        "pid": std::process::id(),
        "stage": stage,
        "started_unix_ms": started.duration_since(UNIX_EPOCH).map(|d| d.as_millis() as u64).unwrap_or(0),
        "elapsed_ms": elapsed.as_secs_f64() * 1000.0,
    });
    use std::io::Write;
    if let Ok(mut file) = std::fs::OpenOptions::new().create(true).append(true).open(dir.join("launch-profile.jsonl")) {
        let _ = writeln!(file, "{line}");
    }
}

impl FennecWindow {
    /// At launch, before the daemon answers: the signed-in account's board as
    /// it was last read (its projects, the last project shown, its cached
    /// channels), refreshed by `follow_board` in the background.
    pub(super) fn show_cached_board(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.board_scope.is_some() {
            return;
        }
        let Some(scope) = remembered_scope() else { return };
        let Some(projects) = load(&scope.0) else { return };
        self.show_cached_board_from(scope, projects, window, cx);
    }

    /// `show_cached_board` with the scope and list read from disk.
    pub(super) fn show_cached_board_from(&mut self, scope: board::Scope, projects: Vec<Project>, window: &mut Window, cx: &mut Context<Self>) {
        self.switch_board_scope(scope, window, cx);
        self.projects = projects;
        self.projects_cached = true;
        profile_once("desktop.projects_cached");
        // Keeps the last project open while the cached list has it; the
        // first read from the daemon checks it again.
        let restored = self.restored_project.clone();
        self.check_restored_project();
        self.restored_project = restored;
        if self.route.is_none() {
            self.route = self.visible_projects().first().map(|p| Route::Project(p.id.clone()));
        }
        cx.notify();
    }
}

fn valid_scope(scope: &str) -> bool {
    scope.len() == 64 && scope.bytes().all(|b| b.is_ascii_hexdigit())
}

fn home() -> Option<PathBuf> {
    std::env::var_os("HOME").filter(|h| !h.is_empty()).map(PathBuf::from)
}

fn caches() -> Option<PathBuf> {
    if let Some(dir) = std::env::var_os("FENNEC_DESKTOP_WORKSPACE_CACHE_DIR")
        .or_else(|| std::env::var_os("FENNEC_DESKTOP_PROJECT_CACHE_DIR"))
        .filter(|v| !v.is_empty())
    {
        return Some(PathBuf::from(dir));
    }
    Some(home()?.join("Library/Caches/Fennec/workspaces"))
}

fn legacy_path(scope: &str) -> Option<PathBuf> {
    valid_scope(scope).then_some(())?;
    Some(home()?.join("Library/Caches/Fennec/projects").join(format!("{scope}.json")))
}

fn path(scope: &str) -> Option<PathBuf> {
    valid_scope(scope).then_some(())?;
    Some(caches()?.join(format!("{scope}.json")))
}

fn off() -> bool {
    crate::shot::background() || crate::preview::active()
}

/// The board the daemon last verified for the signed-in credential, if any.
/// The daemon removes the file on sign-out.
pub(super) fn remembered_scope() -> Option<board::Scope> {
    if off() {
        return None;
    }
    #[derive(serde::Deserialize)]
    struct Remembered {
        namespace: String,
    }
    let bytes = std::fs::read(home()?.join(".config/fennec/board-scope.json")).ok()?;
    let saved: Remembered = serde_json::from_slice(&bytes).ok()?;
    valid_scope(&saved.namespace).then(|| board::Scope(saved.namespace))
}

/// The workspace list last read for `scope`; falls back to the legacy
/// `projects` cache dir on the first launch after upgrade (FEN-1133).
pub(super) fn load(scope: &str) -> Option<Vec<Project>> {
    if off() {
        return None;
    }
    let bytes = std::fs::read(path(scope)?)
        .ok()
        .or_else(|| legacy_path(scope).and_then(|p| std::fs::read(p).ok()))?;
    let projects: Vec<Project> = serde_json::from_slice(&bytes).ok()?;
    (!projects.is_empty()).then_some(projects)
}

/// Keeps `projects` for `scope`, through a temporary file so a crash
/// mid-write keeps the old list.
pub(super) fn save(scope: &str, projects: &[Project]) {
    if off() || projects.is_empty() {
        return;
    }
    let Some(path) = path(scope) else { return };
    let Some(dir) = path.parent() else { return };
    if std::fs::create_dir_all(dir).is_err() {
        return;
    }
    let Ok(bytes) = serde_json::to_vec(projects) else { return };
    let tmp = dir.join(format!(".{scope}.{}.tmp", std::process::id()));
    if std::fs::write(&tmp, bytes).is_ok() && std::fs::rename(&tmp, &path).is_err() {
        let _ = std::fs::remove_file(&tmp);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_each_scope_apart_and_clears() {
        let dir = std::env::temp_dir().join(format!("fen1084-{}", std::process::id()));
        // SAFETY: tests touching this variable live only in this module.
        unsafe { std::env::set_var("FENNEC_DESKTOP_PROJECT_CACHE_DIR", &dir) };
        let a = "a".repeat(64);
        let b = "b".repeat(64);
        let list = vec![Project { id: "fennec".into(), name: "Fennec".into(), ..Default::default() }];
        save(&a, &list);
        assert_eq!(load(&a), Some(list));
        assert_eq!(load(&b), None, "another account's board has nothing");
        assert_eq!(load("local"), None, "the unverified board is never kept");
        save(&b, &[]);
        assert_eq!(load(&b), None, "an empty list is not kept");
        let _ = std::fs::remove_dir_all(&dir);
        assert_eq!(load(&a), None);
        unsafe { std::env::remove_var("FENNEC_DESKTOP_PROJECT_CACHE_DIR") };
    }
}
