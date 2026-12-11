//! FEN-749: the sidebar's Other Sessions group lists the cloud computer's
//! sessions outside every project, and a row opens the session's terminal.

use super::{FennecWindow, Route};
use crate::board::Project;
use crate::sessions::{Session, State};
use gpui::{Entity, Modifiers, TestAppContext, VisualTestContext, px};

fn session(address: &str, name: &str, directory: &str, project: &str, state: State, since_ms: u64) -> Session {
    Session {
        address: address.into(),
        name: name.into(),
        agent: "codex".into(),
        title: String::new(),
        directory: directory.into(),
        project: project.into(),
        board_scope: String::new(),
        request: (!project.is_empty()).then_some(7),
        internal: false,
        state,
        activity: String::new(),
        since_ms,
        runtime_id: String::new(),
    }
}

fn window(cx: &mut TestAppContext, sessions: Vec<Session>) -> (Entity<FennecWindow>, &mut VisualTestContext) {
    cx.update(gpui_base::init);
    let (app, cx) = cx.add_window_view(|window, cx| {
        let (_, receive) = async_channel::unbounded();
        let mut app = FennecWindow::build(receive, window, cx, false);
        app.board_scope = None;
        app.projects = vec![Project { id: "fennec".into(), key: "FEN".into(), name: "Fennec".into(), ..Default::default() }];
        app.requests.insert("fennec".into(), Vec::new());
        app.route = Some(Route::Project("fennec".into()));
        app.sessions = sessions;
        app
    });
    cx.simulate_resize(gpui::size(px(1200.0), px(800.0)));
    cx.run_until_parked();
    (app, cx)
}

#[gpui::test]
fn other_sessions_sit_under_the_projects_and_open_their_terminal(cx: &mut TestAppContext) {
    let (app, cx) = window(
        cx,
        vec![
            session("cloud:t1", "thorn-hill", "/root/.fen/thorn-hill", "", State::Idle, 10),
            session("cloud:t2", "heart-left", "/root/repos/website", "", State::Working, 30),
            session("cloud:t3", &"a".repeat(32), "/root/.fen/x", "fennec", State::Working, 50),
        ],
    );
    let project = cx.debug_bounds("rail-project-fennec").expect("project row");
    let projects = cx.debug_bounds("side-group-projects").expect("Projects label");
    let group = cx.debug_bounds("rail-other-sessions").expect("Other Sessions group");
    assert!(projects.bottom() <= project.top() && project.bottom() <= group.top());
    let newest = cx.debug_bounds("rail-other-heart-left").expect("working session row");
    let older = cx.debug_bounds("rail-other-thorn-hill").expect("idle session row");
    assert!(newest.bottom() <= older.top(), "most recent activity first");
    // As dense as the early Sessions list (e0b8a066): 30 pt rows.
    assert_eq!(older.size.height, px(30.0));
    assert!(cx.debug_bounds("rail-other-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa").is_none(), "a thread's session stays in its project");
    cx.simulate_click(older.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| assert!(app.route == Some(Route::Session("cloud:t1".into())), "the row opens its session"));
}

// FEN-749 (#2960): with no session the Sessions group keeps only its label
// and + (no rows, no empty text); its + offers Terminal and the agents.
#[gpui::test]
fn no_sessions_leaves_the_label_and_its_plus(cx: &mut TestAppContext) {
    let (app, cx) = window(cx, vec![session("cloud:t3", &"a".repeat(32), "/root/.fen/x", "fennec", State::Working, 50)]);
    assert!(cx.debug_bounds("rail-other-sessions").is_some());
    assert!(cx.debug_bounds("rail-other-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa").is_none());
    let plus = cx.debug_bounds("rail-new-session").expect("the + on the Sessions label");
    let rail = cx.debug_bounds("rail").unwrap();
    assert!(plus.right() <= rail.right());
    cx.simulate_click(plus.center(), Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        let labels = app.context_menu_labels();
        // #2973: Local Terminal on this Mac, Cloud Terminal on the cloud
        // computer, then the agents.
        assert_eq!(&labels[..2], &["rail_local_terminal", "rail_cloud_terminal"]);
        assert!(labels.len() > 2, "then the agents");
        assert!(app.route == Some(Route::Project("fennec".into())), "nothing starts before a pick");
    });
}

// FEN-749: a Codex that never reported a status runs under `fennec-terminal`;
// the activity service names that program, which must not replace the agent
// its launch label gave (the row would draw a plain terminal icon). A name
// that is an agent still wins, and anything names an unknown agent.
#[gpui::test]
fn a_wrapper_program_does_not_hide_the_agent(cx: &mut TestAppContext) {
    let mut unknown = session("cloud:t3", "pale-sun", "/root/.fen/pale-sun", "", State::Idle, 5);
    unknown.agent = "fennec-terminal".into();
    let (app, cx) = window(
        cx,
        vec![
            session("cloud:t1", "heart-left", "/root/.fen/heart-left", "", State::Idle, 10),
            session("cloud:t2", "thorn-hill", "/root/.fen/thorn-hill", "", State::Idle, 20),
            unknown,
        ],
    );
    app.update(cx, |app, _| {
        app.activity = serde_json::json!({
            "cloud:t1": {"program": {"name": "fennec-terminal"}, "group_state": "idle"},
            "cloud:t2": {"program": {"name": "Claude Code"}, "group_state": "idle"},
            "cloud:t3": {"program": {"name": "zsh"}, "group_state": "idle"},
        });
        app.apply_activity();
        let agent = |a: &str| app.sessions.iter().find(|s| s.address == a).unwrap().agent.clone();
        assert_eq!(agent("cloud:t1"), "codex");
        assert_eq!(agent("cloud:t2"), "Claude Code");
        assert_eq!(agent("cloud:t3"), "zsh");
    });
}

// FEN-749 (#2934): a row's right-click menu offers Open terminal and, apart
// below a divider, Stop session; a right-click does not open the session.
#[gpui::test]
fn right_click_offers_stop_session(cx: &mut TestAppContext) {
    let (app, cx) = window(cx, vec![session("cloud:t1", "thorn-hill", "/root/.fen/thorn-hill", "", State::Idle, 10)]);
    let row = cx.debug_bounds("rail-other-thorn-hill").expect("row");
    cx.simulate_mouse_down(row.center(), gpui::MouseButton::Right, Modifiers::default());
    cx.simulate_mouse_up(row.center(), gpui::MouseButton::Right, Modifiers::default());
    cx.run_until_parked();
    app.read_with(cx, |app, _| {
        assert_eq!(app.context_menu_labels(), vec!["context_open_terminal", "context_stop_session"]);
        assert!(app.route == Some(Route::Project("fennec".into())), "the menu, not the session");
    });
}

// FEN-749: a cloud Terminal (agent "shell") is a session outside every
// project, drawn with the terminal glyph and titled "~" (its folder is the
// home folder).
#[test]
fn a_cloud_terminal_is_listed_by_its_name() {
    let mut shell = session("cloud:t9", "quiet-pond", "/root", "", State::Idle, 5);
    shell.agent = "shell".into();
    let list = [shell];
    let other = crate::sessions::other_sessions(&list);
    assert_eq!(other.len(), 1);
    assert_eq!(crate::sessions::other_session_title(other[0]), "~");
    assert!(crate::sessions::agent_icon(&other[0].agent).is_none());
}

// FEN-749 (#2973): a terminal Desktop opened on the Mac (Local Terminal,
// `desktop-<ms>`) is a Sessions row, titled "Local Terminal" in its home
// folder; other local terminals are not.
#[test]
fn a_local_terminal_is_listed_as_local() {
    let mut local = session("t4", "desktop-1796298000000", "/Users/me", "", State::Idle, 9);
    local.agent = "shell".into();
    let mut other = session("t5", "local-one", "/Users/me/x", "", State::Idle, 8);
    other.agent = "shell".into();
    let list = [local, other];
    let rows = crate::sessions::other_sessions(&list);
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].address, "t4");
    // #2994: "Local Terminal" names only the + menu's item, never a row.
    assert_eq!(crate::sessions::other_session_title(rows[0]), "~");
}

// FEN-749 (#3011): a local terminal's row follows it as its tab does: the
// foreground program's icon (python3, then zsh again) and the current
// folder (after `cd`). An agent keeps its own icon. Local rows come before
// the cloud computer's.
#[gpui::test]
fn a_rows_icon_and_title_follow_the_program_and_folder(cx: &mut TestAppContext) {
    use super::rail::RowIcon;
    let mut local = session("t4", "desktop-1796298000000", "/Users/me", "", State::Idle, 1);
    local.agent = "zsh".into();
    let (app, cx) = window(cx, vec![local, session("cloud:t1", "heart-left", "/root/.fen/heart-left", "", State::Idle, 50)]);
    let face = |app: &FennecWindow| {
        let s = app.sessions.iter().find(|s| s.address == "t4").unwrap();
        app.other_row_face(s)
    };
    app.update(cx, |app, _| {
        let order: Vec<_> = crate::sessions::other_sessions(&app.sessions).iter().map(|s| s.address.clone()).collect();
        assert_eq!(order, ["t4", "cloud:t1"], "this Mac's terminals first");
        assert_eq!(face(app), ("~".to_owned(), RowIcon::Program));
        let cloud = app.sessions.iter().find(|s| s.address == "cloud:t1").unwrap();
        assert_eq!(app.other_row_face(cloud), ("heart-left".to_owned(), RowIcon::Agent("codex".into())));
        // FEN-1125: once the agent names its session, the row shows that title.
        app.sessions.iter_mut().find(|s| s.address == "cloud:t1").unwrap().title = "\u{7533}\u{8bf7} HSBC US \u{8d26}\u{6237}".into();
        let cloud = app.sessions.iter().find(|s| s.address == "cloud:t1").unwrap();
        assert_eq!(app.other_row_face(cloud).0, "\u{7533}\u{8bf7} HSBC US \u{8d26}\u{6237}");
        // python3: the activity service names the program; the row draws its icon.
        app.activity = serde_json::json!({"t4": {"program": {"name": "Python", "icon": "icons/python.svg"}, "group_state": "idle"}});
        app.apply_activity();
        assert_eq!(app.program("t4")["icon"], "icons/python.svg");
        assert_eq!(face(app).1, RowIcon::Program, "not the Python name as a title");
        // exit, then cd ~/work: zsh again, and the folder's name.
        app.activity = serde_json::json!({"t4": {"program": {"name": "zsh"}, "group_state": "idle"}});
        app.apply_activity();
        app.directories.insert("t4".into(), "/Users/me/work".into());
        assert_eq!(face(app).0, "work");
    });
}

// FEN-749 (#3035), FEN-875: every row icon sits in the same 16 pt box without
// overflowing it, and its artwork is drawn to one 12 pt size matching the
// sidebar's small icons (+ and search).
#[test]
fn row_icons_draw_their_artwork_at_one_size() {
    use super::rail::{OTHER_ICON, ROW_GLYPH};
    use crate::ui::{agent_icon_fill, program_icon_fill, LUCIDE_FILL};
    let drawn = |fill: f32| ROW_GLYPH / fill;
    assert_eq!(drawn(program_icon_fill("icons/python.svg")), ROW_GLYPH);
    assert_eq!(drawn(program_icon_fill("icons/shell.svg")), OTHER_ICON);
    assert!((drawn(program_icon_fill("icons/shell.svg")) * LUCIDE_FILL - ROW_GLYPH).abs() < 0.01);
    assert!(drawn(agent_icon_fill("codex")) > drawn(agent_icon_fill("claude")));
    assert_eq!(agent_icon_fill("zsh"), LUCIDE_FILL, "no agent icon: the terminal glyph");
    for agent in ["claude", "codex", "kimi", "pi", "xai", "antigravity", "zsh"] {
        assert!(drawn(agent_icon_fill(agent)) <= OTHER_ICON, "{agent} icon must stay inside its box");
    }
    for path in ["icons/shell.svg", "icons/python.svg", "icons/ssh.svg"] {
        assert!(drawn(program_icon_fill(path)) <= OTHER_ICON, "{path} icon must stay inside its box");
    }
}
