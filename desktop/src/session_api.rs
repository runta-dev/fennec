use anyhow::Result;
use serde_json::json;
/// Starts a session on the cloud computer (no Mac folder); its name.
pub fn start_session(agent: &str) -> Result<String> {
    let r = crate::control::call("sessions.start", json!({"agent": agent}))?;
    Ok(r["session_id"].as_str().unwrap_or_default().to_owned())
}

/// The working directory for an agent session started on this Mac: a folder
/// Fennec made and Claude Code trusts, so it doesn't stop at "Quick safety
/// check" (it never remembers trust for the home folder). None keeps the home
/// folder, also when the daemon can't be asked.
pub fn local_folder(agent: &str, name: &str) -> Option<String> {
    let r = crate::control::call(
        "sessions.local_folder",
        json!({"agent": agent, "name": name}),
    )
    .ok()?;
    r["directory"]
        .as_str()
        .filter(|d| !d.is_empty())
        .map(str::to_owned)
}

pub fn ready_agents() -> Result<Vec<String>> {
    let value = crate::control::call("sessions.agents", json!({}))?;
    let ids = [
        "codex", "claude", "agy", "pi", "kimi", "zcode", "cursor", "grok", "opencode",
    ];
    Ok(ids
        .into_iter()
        .filter(|id| value[*id]["ready"] == true)
        .map(str::to_owned)
        .collect())
}
