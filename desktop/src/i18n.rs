//! The window's copy: the `desktop.*` messages of the panel's catalog
//! (native/macos/UI/translations.json), using the shared language setting
//! or macOS's first preferred language, with English as the fallback.

use serde_json::Value;
use std::sync::LazyLock;
use std::sync::atomic::{AtomicU8, Ordering};
static OVERRIDE: AtomicU8 = AtomicU8::new(0);
pub fn set_language(language: &str) {
    OVERRIDE.store(override_for(language), Ordering::Relaxed);
}
/// FEN-588: the shared setting may hold any panel language ("zh-TW", "ja",
/// ...); this window's copy is English or Simplified Chinese.
fn override_for(language: &str) -> u8 {
    if language == "system" {
        0
    } else if language_for(language) == "zh-CN" {
        2
    } else {
        1
    }
}
pub fn language() -> &'static str {
    match OVERRIDE.load(Ordering::Relaxed) {
        1 => "en-US",
        2 => "zh-CN",
        _ => *LANGUAGE,
    }
}

static CATALOG: LazyLock<Value> = LazyLock::new(|| {
    serde_json::from_str::<Value>(include_str!("../../native/macos/UI/translations.json"))
        .map(|v| v["messages"].clone())
        .unwrap_or_default()
});

static LANGUAGE: LazyLock<&'static str> = LazyLock::new(|| language_for(&system_language()));

fn language_for(tag: &str) -> &'static str {
    let normalized = tag.to_ascii_lowercase().replace('_', "-");
    let mut subtags = normalized.split('-');
    if subtags.next() == Some("zh")
        && subtags.all(|part| {
            !part.is_empty()
                && part.len() <= 8
                && part.bytes().all(|byte| byte.is_ascii_alphanumeric())
        })
    {
        "zh-CN"
    } else {
        "en-US"
    }
}

#[cfg(target_os = "macos")]
fn system_language() -> String {
    objc2_foundation::NSLocale::preferredLanguages()
        .firstObject()
        .map(|language| language.to_string())
        .unwrap_or_default()
}

#[cfg(not(target_os = "macos"))]
fn system_language() -> String {
    std::env::var("FENNEC_LANGUAGE")
        .or_else(|_| std::env::var("LANG"))
        .unwrap_or_default()
}

/// `desktop.<key>` in the current language (English when missing).
pub fn t(key: &str) -> String {
	text_in(key, language())
}

pub fn text_in(key: &str, language: &str) -> String {
    let m = &CATALOG[format!("desktop.{key}")];
    m[language]
        .as_str()
        .or_else(|| m["en-US"].as_str())
        .unwrap_or(key)
        .to_owned()
}

/// Default copy shipped before a rewording, still stored on existing boards
/// (FEN-207 renamed the container to "project" in the UI). Translated retired copy
/// lives in the catalog as `desktop.<key>_retired` (FEN-231 dropped "delete
/// it if you don't need it": the last project can't be deleted).
const RETIRED_DEFAULTS: &[(&str, &str)] = &[(
    "starter_project_description",
    "Send what you need here. Agents take it in turn and reply to you. Delete this queue if you don't need it.",
)];

/// Existing starter projects may hold any shipped translation. Localize their
/// defaults at display time without rewriting shared data or custom copy.
pub fn default_copy(key: &str, stored: &str, language: &str) -> String {
    let row = &CATALOG[format!("desktop.{key}")];
    let holds = |row: &serde_json::Value| row.as_object().is_some_and(|row| row.values().any(|v| v.as_str() == Some(stored)));
    let retired = RETIRED_DEFAULTS.iter().any(|(k, v)| *k == key && *v == stored)
        || holds(&CATALOG[format!("desktop.{key}_retired")]);
    if retired || holds(row) {
        text_in(key, language)
    } else {
        stored.to_owned()
    }
}

/// With `{name}` placeholders filled.
pub fn tf(key: &str, args: &[(&str, &str)]) -> String {
    args.iter()
        .fold(t(key), |s, (k, v)| s.replace(&format!("{{{k}}}"), v))
}

#[cfg(test)]
mod tests {
    use super::{CATALOG, override_for};

    /// FEN-588: any language the shared setting holds picks this window's
    /// English or Simplified Chinese copy; "system" follows the Mac.
    #[test]
    fn shared_languages_map_to_the_window_copy() {
        for (language, want) in [("system", 0), ("zh-CN", 2), ("zh-TW", 2), ("en-US", 1), ("en-GB", 1), ("ja", 1), ("ko", 1)] {
            assert_eq!(override_for(language), want, "{language}");
        }
    }

    /// Every literal `t("…")` / `tf("…")` key in the window's source names a
    /// catalog row. `t` adds the `desktop.` prefix itself, so a key written
    /// with it (FEN-265: `t("desktop.owner_badge")`) showed the raw key.
    #[test]
    fn literal_keys_exist() {
        fn collect_rs(dir: &std::path::Path, out: &mut Vec<std::path::PathBuf>) {
            for entry in std::fs::read_dir(dir).unwrap() {
                let path = entry.unwrap().path();
                if path.is_dir() {
                    collect_rs(&path, out);
                } else if path.extension().is_some_and(|e| e == "rs") {
                    out.push(path);
                }
            }
        }
        let mut files = Vec::new();
        collect_rs(std::path::Path::new(concat!(env!("CARGO_MANIFEST_DIR"), "/src")), &mut files);
        let mut missing = Vec::new();
        for path in files {
            let source = std::fs::read_to_string(&path).unwrap();
            for call in ["t(\"", "tf(\""] {
                for (at, _) in source.match_indices(call) {
                    let before = source[..at].chars().next_back();
                    if before.is_some_and(|c| c.is_alphanumeric() || c == '_' || c == '.' || c == ':') {
                        continue;
                    }
                    let line = &source[source[..at].rfind('\n').map_or(0, |i| i + 1)..at];
                    if line.trim_start().starts_with("//") {
                        continue;
                    }
                    let rest = &source[at + call.len()..];
                    let key = &rest[..rest.find('"').unwrap()];
                    if CATALOG[format!("desktop.{key}")].is_null() {
                        missing.push(format!("{}: {key}", path.display()));
                    }
                }
            }
        }
        assert!(missing.is_empty(), "keys missing from translations.json: {missing:#?}");
    }
}
