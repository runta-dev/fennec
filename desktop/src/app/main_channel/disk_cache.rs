//! FEN-582: persistent per-scope disk cache for each project's main channel.
//!
//! `MainState.kept` keeps channels across project switches within one desktop
//! session, but starts empty after every launch or upgrade. Persisting the
//! newest bare page of each project's channel under
//! `~/Library/Caches/Fennec/main-channels/<scope>/<project>.json` lets desktop
//! render cached messages immediately on project switch without waiting for a
//! cross-ocean round trip or showing "Loading messages...".
use crate::board;
use std::path::PathBuf;

pub(super) fn new_message_id() -> anyhow::Result<String> {
    use std::io::Read;
    let mut bytes = [0u8; 16];
    std::fs::File::open("/dev/urandom")?.read_exact(&mut bytes)?;
    Ok(bytes.iter().map(|byte| format!("{byte:02x}")).collect())
}

fn pending_path(scope: &str, project: &str) -> Option<PathBuf> {
    if !valid_scope(scope) || !valid_project(project) {
        return None;
    }
    let home = std::env::var_os("HOME")?;
    Some(PathBuf::from(home).join(".config/fennec/pending-messages").join(scope).join(format!("{project}.json")))
}

pub(super) fn load_pending(scope: &str, project: &str) -> Vec<super::PendingMain> {
    if crate::shot::background() || crate::preview::active() {
        return Vec::new();
    }
    pending_path(scope, project)
        .and_then(|path| std::fs::read(path).ok())
        .and_then(|bytes| serde_json::from_slice(&bytes).ok())
        .unwrap_or_default()
}

pub(super) fn save_pending(scope: &str, project: &str, pending: &[super::PendingMain]) -> anyhow::Result<()> {
    use std::io::Write;
    if crate::shot::background() || crate::preview::active() {
        return Ok(());
    }
    let path = pending_path(scope, project).ok_or_else(|| anyhow::anyhow!("Invalid pending message location"))?;
    std::fs::create_dir_all(path.parent().unwrap())?;
    let temporary = path.with_extension(format!("{}.tmp", new_message_id()?));
    let result = (|| -> anyhow::Result<()> {
        use std::os::unix::fs::OpenOptionsExt;
        let mut file = std::fs::OpenOptions::new().write(true).create_new(true).mode(0o600).open(&temporary)?;
        file.write_all(&serde_json::to_vec(pending)?)?;
        file.sync_all()?;
        std::fs::rename(&temporary, &path)?;
        Ok(())
    })();
    if result.is_err() {
        let _ = std::fs::remove_file(temporary);
    }
    result
}

/// Maximum number of newest messages kept on disk per project channel.
const MAX_CACHED_MESSAGES: usize = 60;

/// Tests that point `FENNEC_DESKTOP_CHANNEL_CACHE_DIR` somewhere hold this,
/// so one test's directory never goes away under another's.
#[cfg(test)]
pub(crate) static TEST_ENV: std::sync::Mutex<()> = std::sync::Mutex::new(());

fn valid_scope(scope: &str) -> bool {
    scope == "local" || (scope.len() == 64 && scope.bytes().all(|b| b.is_ascii_hexdigit()))
}

fn valid_project(project: &str) -> bool {
    !project.is_empty()
        && project.len() <= 64
        && project.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
}

fn base_dir() -> Option<PathBuf> {
    if let Some(dir) = std::env::var_os("FENNEC_DESKTOP_CHANNEL_CACHE_DIR").filter(|v| !v.is_empty()) {
        return Some(PathBuf::from(dir));
    }
    let home = std::env::var_os("HOME")?;
    Some(PathBuf::from(home).join("Library/Caches/Fennec/main-channels"))
}

fn scope_dir(scope: &str) -> Option<PathBuf> {
    if !valid_scope(scope) {
        return None;
    }
    Some(base_dir()?.join(scope))
}

fn project_path(scope: &str, project: &str) -> Option<PathBuf> {
    if !valid_project(project) {
        return None;
    }
    Some(scope_dir(scope)?.join(format!("{project}.json")))
}

/// Returns a compact, bare copy of `channel` suitable for disk persistence:
/// newest `MAX_CACHED_MESSAGES` messages, with inline thumbnails stripped
/// (thumbnails live in `thumbs.rs`'s dedicated disk cache).
fn prepare_for_disk(channel: &board::MainChannel) -> board::MainChannel {
    let mut compact = channel.clone();
    if compact.messages.len() > MAX_CACHED_MESSAGES {
        let drop = compact.messages.len() - MAX_CACHED_MESSAGES;
        compact.messages.drain(..drop);
        compact.older = true;
    }
    for message in &mut compact.messages {
        for attachment in &mut message.attachments {
            attachment.thumbnail.clear();
        }
    }
    compact
}

/// Returns whether a cached channel file exists on disk for `(scope, project)`.
pub(crate) fn has_project(scope: &str, project: &str) -> bool {
    project_path(scope, project).is_some_and(|p| p.is_file())
}

/// Loads one project's cached channel for `scope`, if present and valid.
pub(crate) fn load_project(scope: &str, project: &str) -> Option<board::MainChannel> {
    let path = project_path(scope, project)?;
    let bytes = std::fs::read(path).ok()?;
    serde_json::from_slice(&bytes).ok()
}

/// Loads every cached project channel for `scope`.
pub(super) fn load_scope(scope: &str) -> Vec<(String, board::MainChannel)> {
    let Some(dir) = scope_dir(scope) else {
        return Vec::new();
    };
    let Ok(entries) = std::fs::read_dir(dir) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for entry in entries.flatten() {
        let path = entry.path();
        if path.extension().and_then(|e| e.to_str()) != Some("json") {
            continue;
        }
        let Some(project) = path.file_stem().and_then(|s| s.to_str()) else {
            continue;
        };
        if !valid_project(project) {
            continue;
        }
        let Ok(bytes) = std::fs::read(&path) else {
            continue;
        };
        if let Ok(channel) = serde_json::from_slice::<board::MainChannel>(&bytes) {
            out.push((project.to_owned(), channel));
        }
    }
    out
}

/// Saves `channel` atomically to disk for `(scope, project)`.
/// Skipped in background-shot and preview modes so test runs do not overwrite
/// the user's cache.
pub(crate) fn save_project(scope: &str, project: &str, channel: &board::MainChannel) {
    if crate::shot::background() || crate::preview::active() {
        return;
    }
    let Some(path) = project_path(scope, project) else {
        return;
    };
    let Some(dir) = path.parent() else {
        return;
    };
    if std::fs::create_dir_all(dir).is_err() {
        return;
    }
    let compact = prepare_for_disk(channel);
    let Ok(bytes) = serde_json::to_vec(&compact) else {
        return;
    };
    let tmp = dir.join(format!(".{project}.{}.tmp", std::process::id()));
    if std::fs::write(&tmp, bytes).is_ok() {
        let _ = std::fs::rename(&tmp, &path);
    }
}
