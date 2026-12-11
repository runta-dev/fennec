//! Fennec sessions are the cloud computer's herdr-core terminals labeled
//! `fennec.session` (and `fennec.agent`), with the status their agent reports.

use serde_json::Value;

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub enum State {
    NeedsYou,
    Done,
    Working,
    Idle,
    Unknown,
}

#[derive(Clone, Debug)]
pub struct Session {
    /// herdr-core's address of the agent's terminal.
    pub address: String,
    /// Fennec's session name (`fen attach <name>`).
    pub name: String,
    pub agent: String,
    pub title: String,
    pub directory: String,
    /// The project of the thread this session runs (`fennec.project` label).
    pub project: String,
	pub board_scope: String,
    pub request: Option<u64>,
    /// Not a session the person works in: a native sign-in terminal
    /// (`fennec.login`) or a run nobody is at (`fennec.background`, FEN-773).
    pub internal: bool,
    pub state: State,
    /// What the agent says it is doing now (herdr-core's `status.msg`).
    pub activity: String,
    /// When the status last changed, in ms since the epoch.
    pub since_ms: u64,
    /// Authoritative runtime identity this session came from (e.g. Runta
    /// runtime ID or `"fenbase:<context>"`), bound to the session itself.
    pub runtime_id: String,
}

impl Session {
    pub fn group_key(&self) -> String {
        if self.address.starts_with("cloud:") {
            format!("cloud:{}", self.name)
        } else {
            self.name.clone()
        }
    }

    pub fn fenbase_context(&self) -> Option<&str> {
        self.runtime_id
            .strip_prefix("fenbase:")
            .filter(|context| !context.is_empty())
    }
}

/// FEN-749: the cloud computer's sessions that belong to no project (no
/// thread's `fennec.project` label, not a sign-in or background run), as `fen sessions` lists
/// them: agents the person started in a terminal or with New session. Most
/// recent activity first.
pub fn other_sessions(sessions: &[Session]) -> Vec<&Session> {
    let mut out: Vec<&Session> = sessions
        .iter()
        .filter(|s| (s.address.starts_with("cloud:") || is_desktop_shell(s)) && s.project.is_empty() && s.request.is_none() && !s.internal)
        .collect();
    // This Mac's terminals first, then the cloud computer's, as the early
    // Sessions list put plain local shells above the rest (63431fac).
    out.sort_by(|a, b| {
        a.address.starts_with("cloud:").cmp(&b.address.starts_with("cloud:"))
            .then(b.since_ms.cmp(&a.since_ms))
            .then_with(|| a.name.cmp(&b.name))
    });
    out
}

/// FEN-749 (#2973): a terminal this window opened on the Mac (Sessions +
/// › Local Terminal, ⌘T), named `desktop-<ms>`. Shell tabs beside a
/// cloud session and other local terminals are not rows of their own.
fn is_desktop_shell(s: &Session) -> bool {
    !s.address.starts_with("cloud:") && s.name.starts_with("desktop-")
}

/// The row title of a session outside every project: a cloud agent's own
/// title (FEN-1125), else its working directory's name, else its session
/// name (FEN-749).
pub fn other_session_title(session: &Session) -> String {
    if let Some(title) = agent_title(session) {
        return title.to_owned();
    }
    let label = directory_label(&session.directory);
    if label.is_empty() { session.name.clone() } else { label }
}

/// FEN-1125: the title a cloud session's agent gave it (OSC title, or agy's
/// conversation title the cloud fills in), as iOS and `fen sessions` show
/// it. None until the agent names it: a title that is only the session's
/// random name or a hex id is no title (`fenSessionTitle`).
pub fn agent_title(session: &Session) -> Option<&str> {
    // A plain shell's title ("root@host: ~") is not a session title.
    if !session.address.starts_with("cloud:") || agent_icon(&session.agent).is_none() {
        return None;
    }
    let title = session.title.trim();
    let technical = title.len() >= 24 && title.chars().all(|c| c.is_ascii_hexdigit() || c == '-');
    (!title.is_empty() && !title.eq_ignore_ascii_case(&session.name) && !technical).then_some(title)
}

/// A working directory as a sidebar row names it: its last folder, "~" for
/// the home folder (FEN-749, as Fennec's early Sessions list, e0b8a066).
pub fn directory_label(path: &str) -> String {
    let path = path.trim_end_matches('/');
    if path.is_empty() {
        return String::new();
    }
    if std::env::var("HOME").ok().as_deref().map(|h| h.trim_end_matches('/')) == Some(path) || is_home(path) {
        return "~".into();
    }
    std::path::Path::new(path)
        .file_name()
        .and_then(|p| p.to_str())
        .filter(|p| !p.is_empty())
        .unwrap_or(path)
        .to_owned()
}

fn is_home(directory: &str) -> bool {
    directory == "/root"
        || ["/home/", "/Users/"].iter().any(|p| directory.strip_prefix(p).is_some_and(|rest| !rest.contains('/')))
}

/// The sidebar sessions of request `n` in project `project` that Mark done
/// ends now: every one but a working agent's, which finishes its turn first.
pub fn thread_sessions_to_end(sessions: &[Session], project: &str, n: u64) -> Vec<String> {
    sessions
        .iter()
        .filter(|s| s.project == project && s.request == Some(n) && s.state != State::Working)
        .map(|s| s.address.clone())
        .collect()
}

pub fn from_terminals(terminals: &[Value]) -> Vec<Session> {
    let mut out: Vec<Session> = terminals
        .iter()
        .filter(|t| t["state"] == "live")
        .filter_map(|t| {
            let labels = &t["labels"];
            let name = labels["fennec.session"].as_str()?.to_owned();
            // FEN-749: an agent that never reported a status (a Codex started
            // with `fen codex`) is still named by its launch label.
            let agent = t["status"]["app"]
                .as_str()
                .filter(|s| !s.is_empty())
                .or_else(|| labels["fennec.agent"].as_str().filter(|a| agent_icon(a).is_some()))
                .map(str::to_owned)
                .unwrap_or_else(|| shell_name(t));
            let directory = terminal_directory(t);
            let state = match t["status"]["state"].as_str().unwrap_or_default() {
                "blocked" | "error" => State::NeedsYou,
                "working" => State::Working,
                // A turn that ended while a background shell or monitor still
                // reports working counts as working, as the thread scheduler counts it
                // (THI-173, THI-193).
                "idle" | "done" if background_working(t).is_some() => State::Working,
                "idle" | "done" => State::Idle,
                _ => State::Unknown,
            };
            // Agents put a spinner or a mark before their title ("✳ Fix login").
            let title = t["title"]
                .as_str()
                .map(|s| {
                    s.trim_start_matches(|c: char| !c.is_alphanumeric() && !"~/(".contains(c))
                        .trim()
                })
                .filter(|s| !s.is_empty())
                .map(|s| {
                    let pipe = format!(" | {name}");
                    let dot = format!(" · {name}");
                    s.strip_suffix(&pipe)
                        .or_else(|| s.strip_suffix(&dot))
                        .unwrap_or(s)
                        .to_owned()
                })
                .unwrap_or_else(|| name.clone());
            Some(Session {
				board_scope: labels["fennec.board"].as_str().unwrap_or_default().to_owned(),
                address: t["address"].as_str()?.to_owned(),
                name,
                agent,
                title,
                directory,
                project: labels["fennec.workspace"]
                    .as_str()
                    .filter(|s| !s.is_empty())
                    .or_else(|| labels["fennec.project"].as_str())
                    .unwrap_or_default()
                    .to_owned(),
                request: labels["fennec.request"]
                    .as_str()
                    .and_then(|n| n.parse().ok()),
                internal: ["fennec.login", "fennec.background"]
                    .iter()
                    .any(|k| labels[*k].as_str().is_some_and(|v| !v.is_empty())),
                state,
                activity: t["status"]["msg"]
                    .as_str()
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .or_else(|| background_working(t))
                    .unwrap_or_default()
                    .to_owned(),
                since_ms: t["status_ms"]
                    .as_u64()
                    .or_else(|| t["created_ms"].as_u64())
                    .unwrap_or(0),
                runtime_id: t["runtime_id"]
                    .as_str()
                    .or_else(|| labels["fennec.runtime"].as_str())
                    .unwrap_or_default()
                    .to_owned(),
            })
        })
        .collect();
    out.sort_by(|a, b| a.state.cmp(&b.state).then(b.since_ms.cmp(&a.since_ms)));
    out
}

/// The title of a working background record (Claude Code reports each
/// background shell or monitor as its own OSC 7501 record), if any.
fn background_working(t: &Value) -> Option<&str> {
    t["records"]
        .as_object()?
        .values()
        .find(|r| r["state"] == "working")
        .map(|r| r["title"].as_str().map(str::trim).unwrap_or_default())
}

/// The agent's icon in assets/agents (the iPhone app's), by agent or program name.
pub fn agent_icon(agent: &str) -> Option<&'static str> {
    let a = agent.to_lowercase();
    Some(match () {
        _ if a.contains("claude") => "claudecode",
        _ if a.contains("codex") => "codex",
        _ if a.contains("cursor") => "cursor",
        _ if a.contains("kimi") => "kimi",
        _ if a.contains("zcode") => "zcode",
        _ if a.contains("opencode") => "opencode",
        _ if a.contains("grok") || a.contains("xai") => "xai",
        _ if a == "pi" => "pi",
        _ if a == "agy" || a.contains("antigravity") => "antigravity",
        _ => return None,
    })
}

pub fn agent_name(agent: &str) -> &str {
    if agent == "shell" {
        return "Terminal";
    }
    match agent_icon(agent) {
        Some("claudecode") => "Claude Code",
        Some("codex") => "Codex",
        Some("cursor") => "Cursor",
        Some("kimi") => "Kimi Code",
        Some("zcode") => "ZCode",
        Some("opencode") => "OpenCode",
        Some("xai") => "Grok",
        Some("pi") => "Pi",
        Some("antigravity") => "Antigravity CLI",
        _ => agent,
    }
}

/// "3m", "2h", "5d": the age shown beside a row.
///
/// FEN-462: counted in whole clock minutes (`12:00:50` → `12:01:10` is
/// 1 min), so every age on screen changes at the same minute boundary.
/// Counted from each row's own second, the Sessions cards' ages changed one
/// after another (one every few seconds with many cards), and each change is
/// a 300 ms swap (FEN-434) whose frames redraw the list pane; now all of
/// them swap together, once a minute. An age is still never more than a
/// minute off, as before.
pub fn age(ms: u64, now_ms: u64) -> String {
    let s = (now_ms / 60_000).saturating_sub(ms / 60_000) * 60;
    let n = |key: &str, v: u64| crate::i18n::tf(key, &[("n", &v.to_string())]);
    match s {
        0..60 => crate::i18n::t("now"),
        60..3600 => n("minutes", s / 60),
        3600..86400 => n("hours", s / 3600),
        _ => n("days", s / 86400),
    }
}

pub fn now_ms() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

/// Board timestamps (RFC 3339) as ms since the epoch, for `age`. FEN-467:
/// an offset (`+08:00`) is honored, so a time written in another zone
/// isn't hours off.
pub fn rfc3339_ms(s: &str) -> u64 {
    if let Ok(t) = chrono::DateTime::parse_from_rfc3339(s) {
        return t.timestamp_millis().max(0) as u64;
    }
    // Without a zone: read as UTC, to the second.
    let n = |r: std::ops::Range<usize>| s.get(r).and_then(|v| v.parse::<i64>().ok());
    let (Some(y), Some(mo), Some(d), Some(h), Some(mi), Some(se)) =
        (n(0..4), n(5..7), n(8..10), n(11..13), n(14..16), n(17..19))
    else {
        return 0;
    };
    let (y, m) = if mo <= 2 { (y - 1, mo + 12) } else { (y, mo) };
    let days = 365 * y + y / 4 - y / 100 + y / 400 + (153 * (m - 3) + 2) / 5 + d - 719469;
    ((days * 86400 + h * 3600 + mi * 60 + se) * 1000).max(0) as u64
}

pub fn shell_name(terminal: &Value) -> String {
    let base = |path: &str| {
        std::path::Path::new(path)
            .file_name()
            .and_then(|p| p.to_str())
            .unwrap_or(path)
            .trim_start_matches('-')
            .to_owned()
    };
    let foreground = terminal["foreground"]["name"].as_str().unwrap_or_default();
    if [
        "zsh",
        "bash",
        "fish",
        "sh",
        "nu",
        "pwsh",
        "powershell",
        "xonsh",
        "dash",
        "ksh",
        "tcsh",
        "elvish",
    ]
    .contains(&foreground)
    {
        return foreground.to_owned();
    }
    terminal["argv"]
        .get(0)
        .and_then(Value::as_str)
        .map(base)
        .or_else(|| std::env::var("SHELL").ok().map(|p| base(&p)))
        .unwrap_or_else(|| "sh".into())
}
pub fn terminal_directory(terminal: &Value) -> String {
    terminal["foreground"]["cwd"]
        .as_str()
        .or_else(|| terminal["cwd"].as_str())
        .unwrap_or_default()
        .to_owned()
}
/// Child tabs have their own OSC title even though they share a sidebar group.
pub fn agent_terminal_title(terminal: &Value) -> Option<String> {
    agent_icon(terminal["status"]["app"].as_str()?)?;
    let title = terminal["title"]
        .as_str()?
        .trim_start_matches(|c: char| !c.is_alphanumeric() && !"~/(".contains(c))
        .trim();
    let directory = terminal_directory(terminal);
    let cwd = std::path::Path::new(&directory)
        .file_name()
        .and_then(|s| s.to_str());
    let mut title = title;
    for suffix in [terminal["labels"]["fennec.session"].as_str(), cwd]
        .into_iter()
        .flatten()
        .filter(|s| !s.is_empty())
    {
        for separator in [" | ", " · "] {
            if let Some(clean) = title.strip_suffix(&format!("{separator}{suffix}")) {
                title = clean;
            }
        }
    }
    (!title.is_empty()).then(|| title.to_owned())
}

#[cfg(test)]
mod title_tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn child_agent_titles_do_not_require_a_parent_session_label() {
        let mut child = json!({"status":{"app":"codex"},"title":"⠙ Fix login | repo", "cwd":"/work/repo", "labels":{"fennec.shell-of":"parent"}});
        assert_eq!(agent_terminal_title(&child).as_deref(), Some("Fix login"));
        child["title"] = json!("Review changes | repo");
        assert_eq!(
            agent_terminal_title(&child).as_deref(),
            Some("Review changes")
        );
        child["status"]["app"] = json!("zsh");
        assert_eq!(agent_terminal_title(&child), None);
    }
}

#[cfg(test)]
mod mark_done_tests {
    use super::*;
    use serde_json::json;

    fn terminal(address: &str, request: &str, status: &str) -> Value {
        json!({"address": address, "state": "live", "status": {"app": "claude-code", "state": status},
               "labels": {"fennec.session": address, "fennec.project": "this", "fennec.request": request}})
    }

    // THI-47: Mark done ends the thread's own sessions at once, except an agent
    // still working, which the thread scheduler ends after its turn.
    #[test]
    fn mark_done_ends_only_the_threads_idle_sessions() {
        let sessions = from_terminals(&[
            terminal("t1", "47", "done"),
            terminal("t2", "47", "working"),
            terminal("t3", "48", "done"),
            terminal("t4", "47", "blocked"),
        ]);
        let mut keys = thread_sessions_to_end(&sessions, "this", 47);
        keys.sort();
        assert_eq!(keys, ["t1", "t4"]);
        assert!(thread_sessions_to_end(&sessions, "other", 47).is_empty());
    }
    // THI-193: the thread scheduler counted THI-160 as running while the sidebar listed
    // its session as idle: Claude Code had left the root status at done with
    // a background shell still reporting working in its own record.
    #[test]
    fn background_record_counts_as_working() {
        let mut t = terminal("t1", "160", "done");
        t["records"] = json!({"bnye50fsb": {"app": "claude-code", "state": "working", "title": "Wait for THI-150"}});
        let s = &from_terminals(&[t.clone()])[0];
        assert_eq!(s.state, State::Working);
        assert_eq!(s.activity, "Wait for THI-150");
        t["records"] = json!({"bnye50fsb": {"state": "done"}});
        assert_eq!(from_terminals(&[t])[0].state, State::Idle);
    }
}

#[cfg(test)]
mod age_tests {
    use super::age;

    #[test]
    fn ages_change_together_at_the_minute() {
        let minute = 60_000;
        let t0 = 1_000 * minute;
        // Two rows updated 40 s apart within one minute read the same until
        // the next minute boundary, then change at the same instant.
        let (a, b) = (t0 + 5_000, t0 + 45_000);
        for now in [t0 + 50_000, t0 + 59_999] {
            assert_eq!(age(a, now), age(b, now));
        }
        let next = t0 + minute;
        assert_eq!(age(a, next), age(b, next));
        assert_ne!(age(a, next - 1), age(a, next));
        // Never more than a minute off the real age, and never negative.
        assert_eq!(age(t0 + 59_000, t0 + 61_000), age(t0, t0 + minute));
        assert_eq!(age(t0 + 5_000, t0), age(t0, t0));
    }

    #[test]
    fn board_times_honor_their_offset() {
        use super::rfc3339_ms;
        let utc = rfc3339_ms("2026-12-01T06:00:00Z");
        assert_eq!(rfc3339_ms("2026-12-01T14:00:00+08:00"), utc);
        assert_eq!(rfc3339_ms("2026-12-01T06:00:00.250Z"), utc + 250);
        assert_eq!(rfc3339_ms("2026-12-01T06:00:00"), utc);
        assert_eq!(rfc3339_ms(""), 0);
    }
}

#[cfg(test)]
mod other_session_tests {
    use super::*;
    use serde_json::json;

    fn terminal(address: &str, name: &str, cwd: &str, labels: Value, state: &str, ms: u64) -> Value {
        let mut l = json!({"fennec.session": name, "fennec.agent": "codex"});
        for (k, v) in labels.as_object().unwrap() {
            l[k] = v.clone();
        }
        json!({"address": address, "state": "live", "cwd": cwd, "labels": l,
               "status": {"app": "codex", "state": state}, "status_ms": ms})
    }

    // FEN-749: only cloud sessions with no project's thread and no sign-in,
    // newest activity first, titled by their folder.
    #[test]
    fn other_sessions_are_cloud_sessions_outside_every_project() {
        let sessions = from_terminals(&[
            terminal("cloud:t1", "thorn-hill", "/root/.fen/thorn-hill", json!({}), "idle", 10),
            terminal("cloud:t2", "a".repeat(32).as_str(), "/root/.fen/x", json!({"fennec.project": "fennec", "fennec.request": "7"}), "working", 50),
            terminal("cloud:t3", "heart-left", "/root/repos/website/", json!({}), "working", 30),
            terminal("cloud:t4", "b".repeat(32).as_str(), "/", json!({"fennec.login": "1"}), "working", 60),
            terminal("t5", "local-one", "/Users/me/x", json!({}), "working", 70),
            terminal("cloud:t6", "quiet-moon", "/root", json!({}), "idle", 20),
            // FEN-773: Codex's updater ran `codex app-server daemon restart`
            // from the Mac every few minutes; each run lived ~0.6 s.
            terminal("cloud:t8", "graceful-copper", "/root/.fen/graceful-copper", json!({"fennec.background": "1"}), "working", 80),
        ]);
        let mut silent = terminal("cloud:t7", "still-pond", "/root/.fen/still-pond", json!({}), "idle", 5);
        silent["status"] = Value::Null;
        assert_eq!(from_terminals(&[silent])[0].agent, "codex", "named by its launch label");
        let other: Vec<_> = other_sessions(&sessions).iter().map(|s| (s.name.clone(), other_session_title(s))).collect();
        assert_eq!(
            other,
            vec![
                ("heart-left".to_owned(), "website".to_owned()),
                ("quiet-moon".to_owned(), "~".to_owned()),
                ("thorn-hill".to_owned(), "thorn-hill".to_owned()),
            ]
        );
    }

    // FEN-1125: a cloud agent's own title names its row, as on iOS; the
    // random session name only until the agent gives one.
    #[test]
    fn other_sessions_show_the_agents_title() {
        let titled = |title: &str| {
            let mut t = terminal("cloud:t1", "nut-right", "/root/.fen/nut-right", json!({}), "idle", 10);
            t["title"] = json!(title);
            other_session_title(&from_terminals(&[t])[0])
        };
        assert_eq!(titled("\u{6392}\u{67e5} Fennec Desktop \u{672c}\u{5730}\u{6253}\u{4e0d}\u{5f00}\u{95ee}\u{9898} | nut-right"), "\u{6392}\u{67e5} Fennec Desktop \u{672c}\u{5730}\u{6253}\u{4e0d}\u{5f00}\u{95ee}\u{9898}");
        assert_eq!(titled("⠋ \u{7533}\u{8bf7} HSBC US \u{8d26}\u{6237}"), "\u{7533}\u{8bf7} HSBC US \u{8d26}\u{6237}");
        assert_eq!(titled("nut-right"), "nut-right");
        assert_eq!(titled(""), "nut-right");
        assert_eq!(titled("0123456789abcdef0123456789abcdef"), "nut-right");
        // A Mac shell keeps its folder name.
        let mut local = terminal("t9", "desktop-1", "/Users/me/site", json!({}), "idle", 10);
        local["title"] = json!("zsh");
        assert_eq!(other_session_title(&from_terminals(&[local])[0]), "site");
    }

    // FEN-1202: Fenbase sessions adapted by the daemon appear in Sessions
    // with their harness icon and title.
    #[test]
    fn fenbase_sessions_appear_in_other_sessions() {
        let id = "11111111111141118111111111111111";
        let record = json!({
            "id": id,
            "address": format!("cloud:tfenbase{id}"),
            "name": "codex",
            "agent": "codex",
            "title": "codex · 11111111",
            "state": "live",
            "status": {"app": "codex", "state": "working"},
            "status_ms": 1700000000000u64,
            "labels": {
                "fennec.session": id,
                "fennec.agent": "codex",
                "fennec.source": "fenbase"
            }
        });
        let parsed = from_terminals(&[record]);
        let other = other_sessions(&parsed);
        assert_eq!(other.len(), 1);
        assert_eq!(other[0].name, id);
        assert_eq!(other[0].agent, "codex");
        assert_eq!(other[0].state, State::Working);
        assert_eq!(other_session_title(other[0]), "codex · 11111111");
    }
}
