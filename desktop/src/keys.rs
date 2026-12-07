//! Native keymap with per-user overrides in ~/.config/fennec/desktop-keys.json.
//! The file uses Herdr's global/terminal map shape; unsupported actions are
//! ignored rather than intercepting keys for features Fennec does not provide.
use gpui::{App, KeyBinding};
use gpui_shell::action::ShellAction;
use std::collections::BTreeMap;
use std::sync::OnceLock;
static ACTIVE: OnceLock<BTreeMap<String, String>> = OnceLock::new();
/// Keys the window handles itself rather than through the keymap: ⌘K goes
/// to search from its key-down handler (app.rs), after a terminal had its
/// chance at it, so it is not rebindable and stays out of `DEFAULTS`.
/// FEN-677: Tab and ⇧Tab move focus (bound in `install`, not rebindable).
const FIXED: &[(&str, &str)] = &[("cmd-k", "mod.open:picker"), ("tab", "focus.next"), ("shift-tab", "focus.prev")];

/// FEN-677: actions whose keys a focused terminal keeps (shells and agents
/// read ⌥↑ / ⌥↓ themselves), bound only outside one.
const OUTSIDE_TERMINAL: &[&str] = &["workspace.next", "workspace.prev", "project.next", "project.prev", "focus.next", "focus.prev"];

/// How Settings › Keyboard shortcuts writes a key ("cmd-shift-[" → "⌘⇧[").
fn glyphs(key: &str) -> String {
    key.split('-')
        .map(|part| match part {
            "cmd" => "⌘".to_owned(),
            "ctrl" => "⌃".to_owned(),
            "alt" => "⌥".to_owned(),
            "shift" => "⇧".to_owned(),
            "tab" => "⇥".to_owned(),
            "up" => "↑".to_owned(),
            "down" => "↓".to_owned(),
            "left" => "←".to_owned(),
            "right" => "→".to_owned(),
            other => other.to_uppercase(),
        })
        .collect()
}

/// The keys bound to `action`, shipped defaults merged with the user's.
fn keys_for(action: &str) -> Vec<String> {
    let active = ACTIVE.get().into_iter().flat_map(|keys| keys.iter()).map(|(k, v)| (k.as_str(), v.as_str()));
    FIXED.iter().copied().chain(active).filter(|(_, v)| *v == action).map(|(k, _)| glyphs(k)).collect()
}

/// How Settings › Keyboard shortcuts writes the keys for `action`.
pub fn shortcut(action: &str) -> String {
    keys_for(action).join(" / ")
}

/// Two actions on one row ("⌥↑ / ⌥↓"), each with its first key.
pub fn shortcut_pair(first: &str, second: &str) -> String {
    [first, second].iter().filter_map(|a| keys_for(a).into_iter().next()).collect::<Vec<_>>().join(" / ")
}

/// A run of actions on one row ("⌘1 … ⌘9").
pub fn shortcut_range(first: &str, last: &str) -> String {
    [first, last].iter().filter_map(|a| keys_for(a).into_iter().next()).collect::<Vec<_>>().join(" … ")
}

fn supported(action: &str) -> bool {
    action.starts_with("send:")
        || action.starts_with("tab.select:")
        || action.starts_with("space.select:")
        || action.starts_with("workspace.select:")
        || action.starts_with("project.select:")
        || matches!(
            action,
            "app.settings"
                | "tab.new"
                | "tab.close"
                | "tab.next"
                | "tab.prev"
                | "space.next"
                | "space.prev"
                | "workspace.next"
                | "workspace.prev"
                | "project.next"
                | "project.prev"
                | "agent.next"
                | "agent.prev"
                | "request.new"
                | "history.back"
                | "history.forward"
                | "mod.open:picker"
                | "mod.open:tui-prefix"
                | "mod.open:tui-close-others"
                | "app.zoom_in"
                | "app.zoom_out"
                | "app.zoom_reset"
                | "terminal.copy"
                | "terminal.paste"
                | "terminal.paste_image"
                | "terminal.search"
                | "terminal.select_all"
        )
}
pub const DEFAULTS: &str = r#"{
    "global": {
        "cmd-,": "app.settings", "cmd-n": "request.new", "cmd-t": "tab.new", "cmd-w": "tab.close",
        "ctrl-tab": "tab.next", "ctrl-shift-tab": "tab.prev",
        "cmd-shift-]": "tab.next", "cmd-shift-[": "tab.prev", "cmd-p": "mod.open:picker",
        "cmd-[": "history.back", "cmd-]": "history.forward",
        "cmd-1": "workspace.select:1", "cmd-2": "workspace.select:2", "cmd-3": "workspace.select:3",
        "cmd-4": "workspace.select:4", "cmd-5": "workspace.select:5", "cmd-6": "workspace.select:6",
        "cmd-7": "workspace.select:7", "cmd-8": "workspace.select:8", "cmd-9": "workspace.select:9",
        "alt-up": "workspace.prev", "alt-down": "workspace.next"
    },
    "terminal": {
        "cmd-c": "terminal.copy", "cmd-v": "terminal.paste",
        "ctrl-v": "terminal.paste_image", "cmd-f": "terminal.search", "cmd-a": "terminal.select_all"
    }
}"#;

#[derive(serde::Deserialize)]
pub struct Bindings {
    global: BTreeMap<String, String>,
    terminal: BTreeMap<String, String>,
}

pub fn parse(source: &str) -> serde_json::Result<Bindings> {
    serde_json::from_str(source)
}

pub fn install_user(cx: &mut App) {
    let Bindings { mut global, mut terminal } = parse(DEFAULTS).expect("shipped keys parse");
    if let Some(home) = std::env::var_os("HOME") {
        let path = std::path::PathBuf::from(home).join(".config/fennec/desktop-keys.json");
        if let Ok(bytes) = std::fs::read(path) {
            if let Ok(config) = serde_json::from_slice::<serde_json::Value>(&bytes) {
                for (section, target) in [("global", &mut global), ("terminal", &mut terminal)] {
                    if let Some(map) = config[section].as_object() {
                        for (key, value) in map {
                            if let Some(action) = value.as_str().filter(|a| supported(a)) {
                                target.insert(key.clone(), action.to_owned());
                            }
                        }
                    }
                }
            }
        }
    }
    install(Bindings { global, terminal }, cx);
}

// Keep the upstream terminal tests on the same defaults and binding path as
// production, without reading the user's overrides in those tests.
pub fn install(bindings: Bindings, cx: &mut App) {
    let Bindings { global, terminal } = bindings;
    let _ = ACTIVE.set(global.clone());
    // Copy what is selected in thread text; terminals and inputs bind their own.
    cx.bind_keys([KeyBinding::new(
        if cfg!(target_os = "macos") { "cmd-c" } else { "ctrl-c" },
        gpui_base::input::Copy,
        Some("FennecWindow"),
    )]);
    // FEN-677: Tab and ⇧Tab move focus; a text field's own Tab (indent) is
    // turned into the same step in app.rs.
    let fixed = FIXED.iter().filter(|(key, _)| key.contains("tab")).map(|(k, a)| ((*k).to_owned(), (*a).to_owned()));
    cx.bind_keys(global.into_iter().chain(fixed).map(|(key, action)| {
        let context = if OUTSIDE_TERMINAL.contains(&action.as_str()) { "FennecWindow && !Terminal" } else { "FennecWindow" };
        KeyBinding::new(&key, ShellAction::new(action), Some(context))
    }));
    cx.bind_keys(
        terminal
            .into_iter()
            .map(|(key, action)| KeyBinding::new(&key, ShellAction::new(action), Some("Terminal"))),
    );
}

#[cfg(test)]
mod tests {
    /// FEN-675: Settings › Keyboard shortcuts named only ⌘P for search while
    /// the search field says ⌘K; both work.
    #[test]
    fn search_lists_the_key_its_field_shows() {
        assert!(super::shortcut("mod.open:picker").starts_with("⌘K"));
    }

    /// FEN-677: Settings writes arrows as arrows, and the project keys as
    /// one row each.
    #[test]
    fn shortcuts_write_arrows_and_ranges() {
        assert_eq!(super::glyphs("alt-up"), "⌥↑");
        assert_eq!(super::glyphs("cmd-shift-["), "⌘⇧[");
        assert_eq!(super::glyphs("ctrl-shift-tab"), "⌃⇧⇥");
        let parsed = super::parse(super::DEFAULTS).unwrap();
        assert_eq!(parsed.global.get("cmd-1").map(String::as_str), Some("workspace.select:1"));
        assert_eq!(parsed.global.get("cmd-9").map(String::as_str), Some("workspace.select:9"));
        assert_eq!(parsed.global.get("alt-down").map(String::as_str), Some("workspace.next"));
        assert!(parsed.global.values().all(|a| super::supported(a)), "every shipped key is honoured");
    }
}
