//! Session list, terminals, preferences and subscription usage.
mod activity;
mod cloud;
mod context_menu;
mod hover_fade;
mod kept_views;
mod keyboard;
pub(crate) mod motion;
mod motion_layer;
#[cfg(target_os = "macos")]
mod native_motion;
mod nav_history;
mod notices;
mod rail;
mod rail_reorder;
mod rail_resize;
pub(crate) mod root;
mod row_motion;
pub(crate) mod screen_motion;
pub(crate) mod skeleton;
pub(crate) mod startup_cache;
pub(crate) mod swap;
mod subagents;
mod tab_close;
mod tabs;
mod usage_panel;
use crate::hc::{Core, EventLines, Stream};
use crate::i18n::t;
use crate::session_api;
use crate::sessions::{self, Session, State};
use crate::terminal::{TerminalEvent, TerminalView};
use crate::ui::{self, Hairline as _, c};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_base::input::{Input, InputEditorStyle, InputEvent, InputState};
use gpui_base::{h_flex, v_flex};
use gpui_shell::action::ShellAction;
use std::collections::HashMap;
use std::sync::Arc;
use std::time::Duration;

#[derive(Clone, PartialEq)]
pub(crate) enum Route {
    AppSettings,
    Session(String),
}
pub struct FennecWindow {
    motion: Entity<motion_layer::MotionLayer>,
    usage_open: bool,
    subagents: subagents::Panel,
    usage_task: Option<Task<()>>,
    activity_send: Option<async_channel::Sender<(serde_json::Value, Option<Arc<Core>>)>>,
    activity_input: serde_json::Value,
    activity: serde_json::Value,
    session_notices: Vec<notices::SessionNotice>,
    pending_session_link: Option<(String, Task<()>)>,
    /// The last program each terminal was seen running. An activity result
    /// replaces `activity` whole, and one that briefly lacks a terminal would
    /// flash its icon back to the plain terminal glyph (FEN-161).
    programs_seen: HashMap<String, serde_json::Value>,
    cloud_listing: serde_json::Value,
    _observe_activation: Option<Subscription>,
    /// FEN-392: `terminals_shown` when the window was last notified of them.
    terminals_shown: u64,
    /// FEN-392: counts `update_terminals` calls (`start_layout` looks again only after one).
    terminals_gen: u64,
    cloud_generation: u64,
    cloud_views: HashMap<String, String>,
    /// FEN-468: each cloud view's state file (`FENNEC_VIEW_STATE`) and the
    /// state last written to it (true: hidden).
    view_states: HashMap<String, (std::path::PathBuf, Option<bool>)>,
    /// FEN-468: cloud views an older build left running were ended once.
    old_views_retired: bool,
    cloud_attach_pending: std::collections::HashSet<String>,
    cloud_attach_failed: std::collections::HashSet<String>,
    /// What `fen attach` printed before it exited, shown with "try again".
    cloud_attach_error: HashMap<String, String>,
    /// FEN-1122: kept cloud views, least recently shown first.
    cloud_seen: Vec<String>,
    /// FEN-1122: automatic re-attaches of a view (count, since).
    cloud_reconnects: HashMap<String, (u32, std::time::Instant)>,
    /// FEN-1122: a re-attach waits until then.
    cloud_reconnect_at: HashMap<String, std::time::Instant>,
    cloud_events: Option<EventLines>,
    core: Option<Arc<Core>>,
    core_error: Option<String>,
    events: Option<EventLines>,
    sessions: Vec<Session>,
    pub(crate) load_failed: skeleton::Failures,
    /// FEN-472: what is left of the agents' subscriptions (`usage_panel`).
    usage: Option<usage_panel::Usage>,
    usage_reset: usage_panel::ResetState,
    pub(crate) route: Option<Route>,
    pub(crate) terms: HashMap<String, Entity<TerminalView>>,
    pub(crate) search: Entity<InputState>,
    login_admission: Option<String>,
    /// FEN-318: the sidebar shows its search field (focused or holding a
    /// query), as of the last frame.
    search_shown: std::cell::Cell<bool>,
    /// FEN-677: the search result ↑/↓ picked (Enter opens it), as an
    /// index into `search_hits`; back to the first when the query changes.
    search_pick: usize,
    /// FEN-677: Settings' scroll, for Page Down, ↓ and Space.
    pub(crate) settings_scroll: ScrollHandle,
    notice: Option<String>,
    /// FEN-203: the places visited, for back and forward.
    history: nav_history::History,
    /// FEN-304: dragging the sidebar's right edge.
    pub(crate) rail_resize: rail_resize::State,
    /// Dragging a sidebar row to a new place.
    rail_reorder: rail_reorder::State,
    focus: FocusHandle,
    pending_focus: Option<String>,
    confirmed_session: Option<String>,
    prefix: bool,
    close_others: Option<Vec<String>>,
    pub(crate) me: String,
    context_menu: Option<context_menu::ContextMenu>,
    /// A session asked for and not yet listed: shown once it appears.
    starting: Option<String>,
    rail_agents: Vec<String>,
    rail_agents_task: Option<Task<()>>,
    pub(crate) app_preferences: crate::app_preferences::State,
    creating_local: bool,
    has_connected: bool,
    /// This Mac's own core (Fennec's instance), for local shell tabs.
    local: Option<Arc<Core>>,
    /// Local shells by the session they sit beside (`fennec.shell-of`), in order.
    shells: HashMap<String, Vec<String>>,
    shell_names: HashMap<String, String>,
    directories: HashMap<String, String>,
    /// The tab shown in each session: a local shell's `local:<address>`, else the agent's.
    tab: HashMap<String, String>,
    layout: tabs::Layout,
    pub(crate) _subs: Vec<Subscription>,
    pub(crate) _tasks: Vec<Task<()>>,
}

impl FennecWindow {
    pub(crate) fn show_plan_picker() {
        usage_panel::open_menubar_panel(Some("billing-plans"));
    }

    pub(crate) fn author(&self) -> String {
        self.app_preferences
            .profile_name
            .clone()
            .unwrap_or_else(|| self.me.clone())
    }

    pub fn new(
        requests: async_channel::Receiver<crate::mods::Request>,
        window: &mut Window,
        cx: &mut Context<Self>,
        app_preferences: crate::app_preferences::State,
    ) -> Self {
        Self::build_with_preferences(requests, window, cx, true, app_preferences)
    }

    #[cfg(test)]
    fn build(
        requests: async_channel::Receiver<crate::mods::Request>,
        window: &mut Window,
        cx: &mut Context<Self>,
        connect: bool,
    ) -> Self {
        Self::build_with_preferences(requests, window, cx, connect, Default::default())
    }

    fn build_with_preferences(
        requests: async_channel::Receiver<crate::mods::Request>,
        window: &mut Window,
        cx: &mut Context<Self>,
        connect: bool,
        app_preferences: crate::app_preferences::State,
    ) -> Self {
        let search = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder(t("search"))
                .clean_on_escape()
        });
        let mut subs = vec![cx.subscribe_in(
            &search,
            window,
            |this, _, ev: &InputEvent, window, cx| match ev {
                InputEvent::Change => {
                    this.search_pick = 0;
                    cx.notify()
                }
                // FEN-677: or the one ↑/↓ picked.
                InputEvent::PressEnter { .. } => this.open_search_hit(window, cx),
                _ => {}
            },
        )];
        subs.push(cx.observe_window_activation(window, |this, window, cx| {
            if window.is_window_active()
                && !this.prefix
                && this.close_others.is_none()
                && this.context_menu.is_none()
            {
                if let Some(Route::Session(id)) = &this.route {
                    this.pending_focus = Some(this.shown_tab(id));
                    cx.notify();
                }
            }
        }));
        // FEN-468 / FEN-735: keep cloud views live whenever the window is
        // visible (even when unfocused, matching FEN-634); hold output only
        // when occluded, minimized, in a hidden Space, or not the shown tab.
        subs.push(cx.observe_window_activation(window, |this, window, _| {
            this.sync_view_states(window);
        }));
        // FEN-634: pause motion animations when occluded/minimized/hidden and resume immediately on reveal.
        subs.push(
            cx.observe_window_visibility(window, |this, visibility, window, cx| {
                this.sync_view_states(window);
                this.sync_subagents(window, cx);
                motion_layer::on_visibility_change(window, visibility, cx);
            }),
        );
        subs.push(cx.observe_window_appearance(window, |this, window, cx| {
            if crate::preview::active() && std::env::var("FENNEC_PREVIEW_THEME").is_ok() {
                return;
            }
            if this.app_preferences.value.theme != "system" {
                return;
            }
            let dark = matches!(
                window.appearance(),
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            );
            if crate::settings::set_dark(dark) {
                for t in this.terms.values() {
                    t.read(cx).refresh_theme();
                }
                cx.notify();
            }
        }));
        // The window shows at once; the cloud computer's core is reached meanwhile
        // (over SSH from a Mac, a second or more), and sessions appear with it.
        let (core, core_error): (Option<Arc<Core>>, Option<String>) = (None, None);
        let mut this = FennecWindow {
            motion: cx.new(|_| motion_layer::MotionLayer),
            usage_open: false,
            subagents: Default::default(),
            usage_task: None,
            activity_send: None,
            activity_input: serde_json::Value::Null,
            activity: serde_json::Value::Null,
            session_notices: Vec::new(),
            pending_session_link: None,
            programs_seen: HashMap::new(),
            cloud_listing: serde_json::Value::Null,
            _observe_activation: None,
            terminals_shown: 0,
            terminals_gen: 0,
            cloud_generation: 0,
            cloud_views: HashMap::new(),
            view_states: HashMap::new(),
            old_views_retired: false,
            cloud_attach_pending: Default::default(),
            cloud_attach_failed: Default::default(),
            cloud_attach_error: HashMap::new(),
            cloud_seen: Vec::new(),
            cloud_reconnects: HashMap::new(),
            cloud_reconnect_at: HashMap::new(),
            cloud_events: None,
            core,
            core_error,
            events: None,
            sessions: Vec::new(),
            load_failed: Default::default(),
            usage: None,
            usage_reset: Default::default(),
            route: None,
            terms: HashMap::new(),
            search,
            login_admission: None,
            search_shown: Default::default(),
            search_pick: 0,
            settings_scroll: ScrollHandle::new(),
            notice: None,
            history: Default::default(),
            rail_resize: Default::default(),
            rail_reorder: Default::default(),
            focus: cx.focus_handle(),
            pending_focus: None,
            confirmed_session: None,
            prefix: false,
            close_others: None,
            me: std::env::var("USER").unwrap_or_else(|_| "me".into()),
            context_menu: None,
            starting: None,
            rail_agents: Vec::new(),
            rail_agents_task: None,
            app_preferences,
            creating_local: false,
            has_connected: false,
            local: None,
            shells: HashMap::new(),
            shell_names: HashMap::new(),
            directories: HashMap::new(),
            tab: HashMap::new(),
            layout: tabs::Layout::default(),
            _subs: subs,
            _tasks: Vec::new(),
        };
        if connect && !crate::preview::active() {
            #[cfg(all(target_os = "macos", not(test)))]
            if let Some(links) = crate::sound::connect_parent() {
                this._tasks.push(cx.spawn_in(window, async move |this, cx| {
                    while let Ok(link) = links.recv().await {
                        if this
                            .update_in(cx, |this, window, cx| {
                                window.activate_window();
                                this.open_session_link(link, window, cx);
                            })
                            .is_err()
                        {
                            break;
                        }
                    }
                }));
            }
            this.apply_desktop_preferences(window, cx);
            this.follow_desktop_preferences(window, cx);
            this.start_activity(window, cx);
            this.start_layout(window, cx);
            this.follow_cloud(window, cx);
            this.follow_billing(window, cx);
            this.follow_usage(cx);
            this.refresh_rail_agents(cx);
        }
        if crate::preview::active() {
            this.app_preferences.billing = crate::preview::billing();
            this.preview_profile(window, cx);
            this.app_preferences.dashboard_url = Some("https://dashboard.runta.com".into());
            this.usage =
                crate::preview::usage().and_then(|value| serde_json::from_value(value).ok());
            this.sessions = sessions::from_terminals(&crate::preview::terminals());
            this.shells = crate::preview::shells();
            this.activity = crate::preview::activity();
            this.remember_programs();
            this.apply_activity();
            this.core_error = Some(String::new());
        } else if connect {
            this._tasks.push(cx.spawn_in(window, async move |this, cx| {
                let connected = cx.background_spawn(async move { Core::connect() }).await;
                let _ = this.update_in(cx, |this, window, cx| match connected {
                    Ok(core) => {
                        this.core = Some(core.clone());
                        if !crate::core_bin::cloud() {
                            this.local = Some(core);
                        }
                        this.follow_core(window, cx);
                        this.has_connected = true;
                        cx.notify();
                    }
                    Err(e) => {
                        this.core_error = Some(format!("{e:#}"));
                        cx.notify();
                    }
                });
            }));
        }
        #[cfg(feature = "qa")]
        if let Some(path) = crate::shot::path() {
            this._tasks.push(cx.spawn_in(window, async move |this, cx| {
                loop {
                    cx.background_executor()
                        .timer(Duration::from_millis(500))
                        .await;
                    let Some(what) = crate::shot::request(&path) else {
                        continue;
                    };
                    if this
                        .update_in(cx, |this, window, cx| this.show(&what, window, cx))
                        .is_err()
                    {
                        break;
                    }
                    cx.background_executor()
                        .timer(Duration::from_millis(
                            if crate::preview::active() && what.starts_with("click:") {
                                150
                            } else {
                                2500
                            },
                        ))
                        .await;
                    let handle = cx.window_handle();
                    if let Err(e) = crate::shot::save(handle, cx, &path) {
                        tracing::warn!("screenshot failed: {e:#}");
                    }
                }
            }));
        }
        // Toasts the terminal core asks for (a refused file drop).
        this._tasks.push(cx.spawn_in(window, async move |this, cx| {
            while let Ok(crate::mods::Request::OpenOverlay { spec, id: _ }) = requests.recv().await
            {
                let n = &spec["notification"];
                let text = [n["title"].as_str(), n["body"].as_str()]
                    .into_iter()
                    .flatten()
                    .collect::<Vec<_>>()
                    .join(": ");
                if this.update(cx, |this, cx| this.say(text, cx)).is_err() {
                    break;
                }
            }
        }));
        this
    }

    #[cfg(feature = "qa")]
    fn show(&mut self, what: &str, window: &mut Window, cx: &mut Context<Self>) {
        match what {
            "settings" => self.open_app_settings(window, cx),
            "usage" => self.usage_open = true,
            _ => self.go_home(window, cx),
        }
        cx.notify();
    }

    pub(crate) fn say(&mut self, text: String, cx: &mut Context<Self>) {
        tracing::warn!("desktop action: {text}");
        self.inform(t("action_failed"), cx);
    }

    /// Shows `text` in the notice for 5 s (FEN-316: also for what isn't a
    pub(crate) fn inform(&mut self, text: String, cx: &mut Context<Self>) {
        self.notice = Some(text.clone());
        cx.notify();
        self._tasks.push(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(5)).await;
            let _ = this.update(cx, |this, cx| {
                if this.notice.as_ref() == Some(&text) {
                    this.notice = None;
                    cx.notify();
                }
            });
        }));
    }

    /// The cloud computer's terminals, live: which ones are Fennec sessions.
    fn follow_core(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(core) = self.core.clone() else {
            return;
        };
        let (channel, stream, snapshot) = match core.subscribe() {
            Ok(s) => s,
            Err(e) => {
                self.core_error = Some(format!("{e:#}"));
                return;
            }
        };
        self.events = Some(EventLines::new(&snapshot));
        self.terminals_changed(window, cx);
        let core = core.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            while let Ok(item) = stream.recv().await {
                let gone = matches!(item, Stream::Closed(_) | Stream::Lost);
                let ok = this.update_in(cx, |this, window, cx| {
                    if let Stream::Data(bytes) = &item {
                        core.credit(channel, bytes.len());
                        // Preserve intermediate status transitions even within one transport frame.
                        for line in bytes.split_inclusive(|b| *b == b'\n') {
                            let pushed = this
                                .events
                                .as_mut()
                                .map(|events| events.push(line))
                                .unwrap_or_default();
                            if pushed.shown {
                                crate::bench::cause("terminal_event");
                                this.terminals_event(window, cx);
                            } else if pushed.terminals {
                                // FEN-392: a turn or a size: nothing shown
                                // changed, only what attention reads.
                                this.queue_activity(window);
                            }
                        }
                    }
                    if gone {
                        this.core_error = Some(t("terminal_closed"));
                        this.heal_core(core.clone(), window, cx);
                        cx.notify();
                    }
                });
                if ok.is_err() || gone {
                    break;
                }
            }
        }));
    }

    fn terminals_changed(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.update_terminals(true, window, cx);
    }

    /// FEN-392: `terminals_changed` for what arrives on its own (core
    /// events, the cloud listing every 2 s): the window is notified only
    /// when what it shows of the terminals changed. An agent at work sends
    /// several of these a second, and each used to redraw the whole window.
    pub(super) fn terminals_event(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.update_terminals(false, window, cx);
    }

    /// What the window shows of the terminals, as a hash: their records
    /// without the turn count and the size.
    fn terminals_shown(records: &[serde_json::Value]) -> u64 {
        use std::hash::{Hash, Hasher};
        let mut h = std::collections::hash_map::DefaultHasher::new();
        for t in records {
            let mut t = t.clone();
            if let Some(o) = t.as_object_mut() {
                for key in ["turn", "cols", "rows"] {
                    o.remove(key);
                }
            }
            t.to_string().hash(&mut h);
        }
        h.finish()
    }

    fn update_terminals(&mut self, always: bool, window: &mut Window, cx: &mut Context<Self>) {
        let records = self.terminal_records();
        let shown = Self::terminals_shown(&records);
        // FEN-392: nothing shown changed (a 2 s cloud listing with only
        // turn counts moved): what follows would rebuild the same sessions.
        if !always && shown == self.terminals_shown {
            self.queue_activity(window);
            return;
        }
        self.terminals_gen += 1;
        let route_before = self.route.clone();
        let previously_shown = match &self.route {
            Some(Route::Session(root)) => Some(self.shown_tab(root)),
            _ => None,
        };
        let live = serde_json::json!({"terminals": records});
        if !crate::core_bin::cloud() {
            self.shells.clear();
        }
        for terminal in live["terminals"].as_array().into_iter().flatten() {
            if let Some(address) = terminal["address"].as_str() {
                self.shell_names
                    .insert(address.to_owned(), sessions::shell_name(terminal));
                self.directories
                    .insert(address.to_owned(), sessions::terminal_directory(terminal));
                if !address.starts_with("cloud:")
                    && let Some(parent) = terminal["labels"]["fennec.shell-of"].as_str()
                {
                    let list = self.shells.entry(parent.to_owned()).or_default();
                    if !list.iter().any(|a| a == address) {
                        list.push(address.to_owned());
                    }
                }
            }
        }

        self.queue_activity(window);
        crate::mods::publish_terminals(live["terminals"].clone());
        self.sessions = sessions::from_terminals(
            live["terminals"]
                .as_array()
                .map(Vec::as_slice)
                .unwrap_or_default(),
        );
        self.layout_snapshot();
        self.apply_layout();
        // `apply_layout` rebuilds sessions from raw terminal labels; overlay the
        // attention state afterwards, or every core event drops rows into their
        // raw group until the next activity result moves them back (flicker).
        self.apply_activity();
        if previously_shown
            .as_ref()
            .is_some_and(|key| !self.layout.members.contains_key(key) && self.subagents.tab(key).is_none())
        {
            self.focus.focus(window, cx);
        }
        if let Some(Route::Session(a)) = &self.route
            && self.confirmed_session.as_ref() != Some(a)
            && !a.starts_with("local:")
            && !self.sessions.iter().any(|s| &s.address == a)
        {
            self.route = self.home_route();
        }
        if self
            .confirmed_session
            .as_ref()
            .is_some_and(|id| self.sessions.iter().any(|s| &s.address == id))
        {
            self.confirmed_session = None;
        }
        // A session opens only when it is picked: attaching resizes its terminal.
        if let Some(name) = self.starting.clone()
            && let Some(s) = self.sessions.iter().find(|s| s.name == name)
        {
            self.starting = None;
            startup_cache::session_listed(&name);
            self.pending_focus = Some(s.address.clone());
            self.route = Some(Route::Session(s.address.clone()));
        }
        if self.pending_session_link.is_some() {
            self.resolve_session_link(window, cx);
        } else if self.route.is_none() && self.starting.is_none() {
            self.route = self.home_route();
            if let Some(Route::Session(id)) = &self.route {
                self.pending_focus = Some(self.shown_tab(id));
            }
        }
        if always || shown != self.terminals_shown || self.route != route_before {
            self.terminals_shown = shown;
            cx.notify();
        }
    }

    pub(crate) fn go(&mut self, mut route: Route, _window: &mut Window, cx: &mut Context<Self>) {
        self.pending_session_link = None;
        self.usage_open = false;
        self.close_others = None;
        self.prefix = false;
        self.layout.intent += 1;
        self.context_menu = None;
        if let Route::Session(address) = &route {
            if !address.starts_with("local:")
                && !self.sessions.iter().any(|s| &s.address == address)
            {
                if let Some(first) = self.sessions.first() {
                    route = Route::Session(first.address.clone());
                }
            }
        }
        if let Route::Session(address) = &route {
            self.cloud_attach_failed.remove(address);
            self.pending_focus = Some(self.shown_tab(address));
        }
        if self.route.as_ref() != Some(&route) {
            // Only the session on screen streams: every attached terminal shares one
            // paced connection to the cloud computer, so a busy hidden agent would
            // delay the echo of what is typed here. Coming back attaches again
            // (the core repaints the screen and its history). FEN-1122: a cloud
            // session's view stays attached (`kept_views`): its `fen attach`
            // tells the cloud it is hidden, so it costs next to nothing, and
            // coming back shows it as it was, without a second attach.
            if let Some(Route::Session(old)) = &self.route {
                let shown = self.shown_tab(old);
                if !shown.starts_with("cloud:") {
                    if let Some(view) = self.terms.remove(&shown) {
                        view.read(cx).detach();
                    }
                }
            }
            if let Route::Session(address) = &route {
                self.pending_focus = Some(self.shown_tab(address));
            }
            self.route = Some(route);
        }
        cx.notify();
    }

    fn terminal(
        &mut self,
        key: &str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<Entity<TerminalView>> {
        if let Some(t) = self.terms.get(key) {
            let t = t.clone();
            if key.starts_with("cloud:") {
                self.touch_cloud_view(key, window, cx);
            }
            return Some(t);
        }
        let (core, address) = if let Some(a) = key.strip_prefix("cloud:") {
            let _ = a;
            self.ensure_cloud_view(key, window, cx);
            let address = self.cloud_views.get(key)?.clone();
            self.touch_cloud_view(key, window, cx);
            (self.local.clone()?, address)
        } else if let Some(a) = key.strip_prefix("local:") {
            (self.local.clone()?, a.to_owned())
        } else {
            (self.core.clone()?, key.to_owned())
        };
        let addr = key.to_owned();
        let cloud = key.starts_with("cloud:");
        let view = cx.new(|cx| {
            let mut view = TerminalView::attach(core, address, (120, 40), cx);
            if cloud {
                view.relay_colors();
            }
            if (cloud || (crate::core_bin::cloud() && !key.starts_with("local:")))
                && let Some(session) = self.layout.members.get(key)
                    .or_else(|| self.sessions.iter().find(|s| s.address == key))
            {
                view.sandbox_links = Some(crate::sandbox_links::Pane::new(session));
            }
            view
        });
        let sub = cx.subscribe_in(
            &view,
            window,
            move |this, _, ev: &TerminalEvent, window, cx| match ev {
                TerminalEvent::Clipboard(text) => {
                    let text = this
                        .codex_clipboard_link(&addr, text)
                        .unwrap_or_else(|| text.clone());
                    cx.write_to_clipboard(ClipboardItem::new_string(text));
                }
                TerminalEvent::Link(click) => {
                    if let Some(target @ crate::links::Target::Url(_)) = &click.native {
                        crate::links::open(target);
                    }
                }
                TerminalEvent::Notice { title, body } => this.say(format!("{title}: {body}"), cx),
                TerminalEvent::Ended => {
                    if addr.starts_with("cloud:") {
                        this.cloud_view_ended(addr.clone(), window, cx);
                    } else {
                        this.tab_closed(&addr, window, cx);
                    }
                    cx.notify();
                }
                TerminalEvent::TitleChanged => cx.notify(),
                _ => {}
            },
        );
        self._subs.push(sub);
        self.terms.insert(key.to_owned(), view.clone());
        Some(view)
    }

    fn shown_tab(&self, session: &str) -> String {
        let terminal = self.terminal_tab(session);
        self.subagents.active(&terminal).map_or(terminal, |tab| tab.key.clone())
    }

    /// Only terminals participate in the daemon's saved layout.
    fn terminal_tab(&self, session: &str) -> String {
        self.tab
            .get(session)
            .cloned()
            .unwrap_or_else(|| session.to_owned())
    }

    /// Whether cloud view `key` should currently be held by the cloud (`hidden`)
    /// because the window is not visible or `key` is not the shown session/modal.
    pub(super) fn is_cloud_view_hidden(&self, key: &str, window: &Window) -> bool {
        if !window.is_visible() {
            return true;
        }
        if let Some(Route::Session(id)) = &self.route {
            if self.shown_tab(id) == key {
                return false;
            }
        }
        true
    }

    /// FEN-468 / FEN-735: tells each cloud view's `fen attach` whether the view
    /// is on screen (the shown session tab, or the session modal's Session tab,
    /// in a visible window). The cloud merges a hidden view's output into one
    /// frame every few seconds, so a busy agent in a background tab or occluded
    /// window costs next to nothing here; shown again, its latest screen comes
    /// at once. Files are written only when a view's state changes.
    fn sync_view_states(&mut self, window: &Window) {
        if self.view_states.is_empty() {
            return;
        }
        let visible = window.is_visible();
        let mut shown = Vec::new();
        if let Some(Route::Session(id)) = &self.route {
            shown.push(self.shown_tab(id));
        }
        for (key, (path, last)) in self.view_states.iter_mut() {
            let hidden = !(visible && shown.iter().any(|k| k == key));
            if *last == Some(hidden) {
                continue;
            }
            let next = path.with_extension("next");
            let written = std::fs::write(&next, if hidden { "hidden\n" } else { "shown\n" })
                .and_then(|_| std::fs::rename(&next, path));
            if written.is_ok() {
                *last = Some(hidden);
            }
        }
    }

    /// FEN-468: cloud views started by an older build don't follow a view
    /// state file, so their output is never held. End them once (the cloud
    /// sessions stay); a view reattaches, following its state, when shown.
    fn retire_old_views(&mut self, cx: &mut Context<Self>) {
        if self.old_views_retired {
            return;
        }
        let (Some(core), Some(events)) = (self.local.clone(), self.events.as_ref()) else {
            return;
        };
        self.old_views_retired = true;
        let kept: std::collections::HashSet<&String> = self.cloud_views.values().collect();
        let old: Vec<String> = events.live()["terminals"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|r| {
                r["labels"]["fennec.cloud-view"].is_string()
                    && r["labels"]["fennec.view-state"] != "1"
            })
            .filter_map(|r| r["address"].as_str().map(str::to_owned))
            .filter(|a| !kept.contains(a))
            .collect();
        // FEN-1122: state files of views that ended without being let go
        // (173 had piled up on one Mac). A file still followed by a running
        // `fen attach` stays: its view would otherwise count as shown.
        let mut followed: std::collections::HashSet<std::path::PathBuf> = self
            .view_states
            .values()
            .map(|(path, _)| path.clone())
            .collect();
        followed.extend(
            events.live()["terminals"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|r| !old.iter().any(|a| r["address"].as_str() == Some(a)))
                .filter_map(|r| r["labels"]["fennec.cloud-view"].as_str())
                .map(cloud::view_state_path),
        );
        cx.background_spawn(async move { cloud::sweep_view_states(&followed) })
            .detach();
        if old.is_empty() {
            return;
        }
        self._tasks.push(cx.spawn(async move |_, cx| {
            let _ = cx
                .background_spawn(async move {
                    for address in old {
                        let _ =
                            core.call("terminal.kill", serde_json::json!({"terminal": address}));
                    }
                })
                .await;
        }));
    }

    fn shown_terminal(&self) -> Option<Entity<TerminalView>> {
        match &self.route {
            Some(Route::Session(a)) => self.terms.get(&self.shown_tab(a)).cloned(),
            _ => None,
        }
    }

    // ---------- local shells ----------

    /// Connects to this Mac's core once, and finds the shells left from before.
    fn with_local(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
        then: impl FnOnce(&mut Self, &mut Window, &mut Context<Self>) + 'static,
    ) {
        if self.local.as_ref().is_some_and(|c| !c.is_closed()) {
            return then(self, window, cx);
        }
        self.local = None;
        let Some(program) = crate::core_bin::local() else {
            return;
        };
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let connected = cx
                .background_spawn(async move {
                    let core = crate::core_bin::using(program, Core::connect)?;
                    let listed = core.call("terminal.list", serde_json::json!({}))?;
                    anyhow::Ok((core, listed))
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| match connected {
                Ok((core, listed)) => {
                    for t in listed["terminals"].as_array().into_iter().flatten() {
                        if let (Some(of), Some(a)) = (
                            t["labels"]["fennec.shell-of"].as_str(),
                            t["address"].as_str(),
                        ) {
                            this.shell_names
                                .insert(a.to_owned(), sessions::shell_name(t));
                            this.directories
                                .insert(a.to_owned(), sessions::terminal_directory(t));
                            let list = this.shells.entry(of.to_owned()).or_default();
                            if !list.iter().any(|x| x == a) {
                                list.push(a.to_owned());
                            }
                        }
                    }
                    this.watch_core(core.clone(), window, cx);
                    this.local = Some(core);
                    then(this, window, cx);
                    cx.notify();
                }
                Err(e) => {
                    this.creating_local = false;
                    this.say(format!("{e:#}"), cx)
                }
            });
        }));
    }

    fn new_shell(&mut self, session: Session, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        self.new_shell_once(session, true, window, cx);
    }

    /// `retry`: a core left running by an earlier Fennec.app refuses new terminals
    /// once the app (and its herdr-core) was replaced ("no holder ... is not
    /// current"); Fennec's own instance is restarted and asked once more.
    fn new_shell_once(
        &mut self,
        session: Session,
        retry: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        self.with_local(window, cx, move |this, window, cx| {
            let Some(core) = this.local.clone() else {
                return;
            };
            let display = crate::terminal::initial_display(window);
            let name = session.group_key();
            this._tasks.push(cx.spawn_in(window, async move |this, cx| {
                let started = cx
                    .background_spawn(async move {
                        let shell = std::env::var("SHELL").unwrap_or_else(|_| "/bin/zsh".into());
                        let home = std::env::var("HOME").ok();
                        core.run(
                            vec!["/usr/bin/env".into(), "-u".into(), "NO_COLOR".into(), shell, "-l".into()],
                            home,
                            serde_json::json!({"fennec.shell-of": name}),
                            None,
                            None,
                            display,
                        )
                    })
                    .await;
                let stale = matches!(&started, Err(e) if format!("{e:#}").contains("no holder") || format!("{e:#}").contains("is not current"));
                if stale && retry {
                    let restarted = cx
                        .background_spawn(async move {
                            let program = crate::core_bin::local()?;
                            crate::spawn::command(program).args(["server", "restart"]).output().ok()
                        })
                        .await;
                    let _ = this.update_in(cx, |this, window, cx| {
                        if restarted.is_none() {
                            return this.say(t("try_again"), cx);
                        }
                        this.local = None;
                        this.new_shell_once(session, false, window, cx);
                    });
                    return;
                }
                let _ = this.update_in(cx, |this, window, cx| match started {
                    Ok(address) => {
                        if let Some(group) = this.layout_group(&session.address) {
                            this.layout.pending = Some(serde_json::json!({"operation":"move","tab":format!("local:{address}"),"target":group.id}));
                        }
                        let list=this.shells.entry(session.group_key()).or_default();
                        if !list.contains(&address){list.push(address.clone());}
                        this.shell_names.entry(address.clone()).or_insert_with(||sessions::shell_name(&serde_json::Value::Null));
                        this.set_shown_tab(session.address.clone(), format!("local:{address}"), cx);
                        this.route = Some(Route::Session(session.address.clone()));
                        this.pending_focus = Some(format!("local:{address}"));
                        this.focus.focus(window, cx);
                        cx.notify();
                    }
                    Err(e) => this.say(format!("{e:#}"), cx),
                });
            }));
        });
    }

    fn close_shell(&mut self, address: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(core) = self.local.clone() else {
            return;
        };
        let target = address.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move {
                    core.call("terminal.kill", serde_json::json!({"terminal":target}))
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                if result.is_ok() {
                    this.tab_closed(&format!("local:{address}"), window, cx);
                } else {
                    this.say(t("try_again"), cx);
                }
                cx.notify();
            });
        }));
    }
    pub(crate) fn open_app_settings(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.route != Some(Route::AppSettings) {
            self.app_preferences.previous = self.route.clone();
        }
        self.go(Route::AppSettings, window, cx);
        self.load_billing(window, cx);
        self.focus.focus(window, cx);
    }

    fn new_tab(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let context = if self.route == Some(Route::AppSettings) {
            &self.app_preferences.previous
        } else {
            &self.route
        };
        if let Some(Route::Session(id)) = context {
            if let Some(session) = self.sessions.iter().find(|s| &s.address == id).cloned() {
                self.new_shell(session, window, cx);
                return;
            }
        }
        self.start_session(String::new(), window, cx);
    }
    fn tab_keys(&self) -> Vec<String> {
        let Some(Route::Session(id)) = &self.route else {
            return Vec::new();
        };
        self.subagents.with_children(self.group_tabs(id))
    }
    fn pick_tab(&mut self, index: usize, cx: &mut Context<Self>) {
        let Some(Route::Session(id)) = &self.route else {
            return;
        };
        if let Some(key) = self.tab_keys().get(index) {
            self.set_shown_tab(id.clone(), key.clone(), cx);
            self.pending_focus = Some(key.clone());
            cx.notify();
        }
    }
    fn step_tab(&mut self, delta: isize, cx: &mut Context<Self>) {
        let Some(Route::Session(id)) = &self.route else {
            return;
        };
        let keys = self.tab_keys();
        if keys.is_empty() {
            return;
        }
        let current = keys
            .iter()
            .position(|k| k == &self.shown_tab(id))
            .unwrap_or(0);
        self.pick_tab(
            (current as isize + delta).rem_euclid(keys.len() as isize) as usize,
            cx,
        );
    }
    fn adopt_local_terminal(
        &mut self,
        record: serde_json::Value,
        select: bool,
        cx: &mut Context<Self>,
    ) {
        let Some(terminal) = sessions::from_terminals(&[record]).pop() else {
            return;
        };
        let address = terminal.address.clone();
        if let Some(view) = self.terms.remove(&format!("local:{address}")) {
            view.read(cx).detach();
        }
        if let Some(tabs) = self.shells.get_mut(&terminal.group_key()) {
            tabs.retain(|a| a != &address);
        }
        self.sessions.retain(|s| s.address != address);
        self.sessions.push(terminal);
        if select {
            self.confirmed_session = Some(address.clone());
            self.pending_focus = Some(address.clone());
            self.route = Some(Route::Session(address));
        }
        cx.notify();
    }
    pub(super) fn close_tab_key(
        &mut self,
        key: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if matches!(&self.route,Some(Route::Session(root)) if self.shown_tab(root)==key) {
            self.focus.focus(window, cx);
        }
        if key.starts_with("subagent:") {
            self.close_subagent(&key, cx);
            return;
        }
        if let Some(address) = key.strip_prefix("local:") {
            self.close_shell(address.to_owned(), window, cx);
            return;
        }
        if key.starts_with("cloud:") {
            self.close_cloud_session(key, window, cx);
            return;
        }
        let remote = crate::core_bin::cloud();
        let Some(core) = self.core.clone() else {
            return;
        };
        let address = key.clone();
        let root = self
            .layout
            .members
            .get(&key)
            .or_else(|| self.sessions.iter().find(|s| s.address == key));
        let remote_target = if remote {
            root.map(|s| (s.name.clone(), s.runtime_id.clone()))
        } else {
            None
        };
        let promotion = if remote || !self.layout.groups.is_empty() {
            None
        } else {
            root.and_then(|s| {
                self.shells
                    .get(&s.group_key())
                    .and_then(|tabs| tabs.first())
                    .map(|a| (s.name.clone(), a.clone()))
            })
        };
        self._tasks.push(cx.spawn_in(window,async move|this,cx|{
            let result=cx.background_spawn(async move{
                let promoted=if let Some((name,child))=promotion{Some(core.call("terminal.label",serde_json::json!({"terminal":child,"labels":{"fennec.session":name,"fennec.agent":"shell","fennec.shell-of":""}}))?)}else{None};
                if let Some((name,runtime_id))=remote_target{let params=if runtime_id.is_empty(){serde_json::json!({"session_id":name})}else{serde_json::json!({"session_id":name,"expected_runtime_id":runtime_id})};crate::control::call("sessions.stop",params)?;}else{core.call("terminal.kill",serde_json::json!({"terminal":address}))?;}
                anyhow::Ok(promoted)
            }).await;
            let _=this.update_in(cx,|this,window,cx|match result{
                Ok(promoted)=>{
                    let select=this.route==Some(Route::Session(key.clone()))||this.route.is_none();
                    this.tab_closed(&key,window,cx);
                    if let Some(record)=promoted{this.adopt_local_terminal(record,select,cx);}
                    cx.notify();
                },Err(e)=>this.say(format!("{e:#}"),cx)
            });
        }));
    }
    fn step_session(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        if self.sessions.is_empty() {
            return;
        }
        let current = self
            .sessions
            .iter()
            .position(|s| self.route == Some(Route::Session(s.address.clone())))
            .unwrap_or(0);
        let index = (current as isize + delta).rem_euclid(self.sessions.len() as isize) as usize;
        self.go(
            Route::Session(self.sessions[index].address.clone()),
            window,
            cx,
        );
    }

    /// Key bindings the terminal core sends up (keys.rs).
    fn on_shell_action(&mut self, a: &ShellAction, window: &mut Window, cx: &mut Context<Self>) {
        if self.context_menu.is_some() {
            return;
        }
        match a.id() {
            "app.settings" => {
                self.open_app_settings(window, cx);
                return;
            }
            "tab.new" => {
                self.new_tab(window, cx);
                return;
            }
            "tab.next" => {
                self.step_tab(1, cx);
                return;
            }
            "tab.prev" => {
                self.step_tab(-1, cx);
                return;
            }
            "tab.close" => {
                if let Some(Route::Session(id)) = &self.route {
                    self.close_tab_key(self.shown_tab(id), window, cx);
                } else if !self.close_top(window, cx) {
                    cx.propagate();
                }
                return;
            }
            "focus.next" | "focus.prev" => {
                self.step_focus(a.id() == "focus.next", window, cx);
                return;
            }
            "space.next" | "agent.next" => {
                self.step_session(1, window, cx);
                return;
            }
            "space.prev" | "agent.prev" => {
                self.step_session(-1, window, cx);
                return;
            }
            "session.new" => {
                self.open_new_session_menu(point(px(110.0), px(70.0)), window, cx);
                return;
            }
            "history.back" | "history.forward" => {
                self.go_history(a.id() == "history.back", window, cx);
                return;
            }
            "mod.open:picker" => {
                self.focus_search(window, cx);
                return;
            }
            "mod.open:tui-prefix" => {
                self.prefix = true;
                self.focus.focus(window, cx);
                cx.notify();
                return;
            }
            "mod.open:tui-close-others" => {
                self.confirm_close_other_tabs(window, cx);
                return;
            }
            "app.zoom_in" | "app.zoom_out" | "app.zoom_reset" => {
                let mut settings = (*crate::settings::get()).clone();
                settings.zoom = match a.id() {
                    "app.zoom_in" => (settings.zoom + 0.1).min(2.0),
                    "app.zoom_out" => (settings.zoom - 0.1).max(0.5),
                    _ => 1.0,
                };
                crate::settings::set(settings);
                cx.notify();
                return;
            }
            _ => {}
        }
        if let Some(index) = a
            .id()
            .strip_prefix("tab.select:")
            .and_then(|n| n.parse::<usize>().ok())
        {
            self.pick_tab(index.saturating_sub(1), cx);
            return;
        }
        if let Some(index) = a
            .id()
            .strip_prefix("space.select:")
            .and_then(|n| n.parse::<usize>().ok())
        {
            if let Some(s) = self.sessions.get(index.saturating_sub(1)) {
                self.go(Route::Session(s.address.clone()), window, cx);
            }
            return;
        }
        let Some(t) = self.shown_terminal() else {
            return cx.propagate();
        };
        match a.id() {
            "terminal.copy" => {
                t.update(cx, |t, cx| t.copy(cx));
            }
            "terminal.paste" => t.update(cx, |t, cx| t.paste(cx)),
            "terminal.paste_image" => t.update(cx, |t, cx| t.paste_image(cx)),
            "terminal.select_all" => t.update(cx, |t, cx| t.select_all(cx)),
            "terminal.search" => t.update(cx, |t, cx| t.open_search(window, cx)),
            _ => cx.propagate(),
        }
    }

    fn query(&self, cx: &App) -> String {
        self.search.read(cx).value().trim().to_lowercase()
    }

    fn start_session(&mut self, agent: String, window: &mut Window, cx: &mut Context<Self>) {
        self.start_session_selection(agent, true, window, cx);
    }
    pub(super) fn start_session_selection(
        &mut self,
        agent: String,
        select: bool,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if crate::preview::active() {
            cx.notify();
            return;
        }
        if !crate::core_bin::cloud() || agent.is_empty() {
            if self.creating_local {
                return;
            }
            self.creating_local = true;
            let origin = self.route.clone();
            let display = crate::terminal::initial_display(window);
            self.with_local(window, cx, move |this, window, cx| {
                let Some(core) = this.local.clone() else { return; };
                this._tasks.push(cx.spawn_in(window, async move |this, cx| {
                    let started = cx.background_spawn(async move {
                        let shell = std::env::var("SHELL").unwrap_or_else(|_| "/bin/zsh".into());
                        let command = if agent == "cursor" { "cursor-agent" } else { &agent };
                        let argv = if agent.is_empty() { vec![shell, "-l".into()] }
                            else { vec![shell, "-ilc".into(), format!("exec {command}")] };
                        let name = format!("desktop-{}", sessions::now_ms());
                        // A long-lived core can retain NO_COLOR from a noninteractive launcher.
                        let argv = [vec!["/usr/bin/env".into(), "-u".into(), "NO_COLOR".into()], argv].concat();
                        let cwd = if agent.is_empty() { None } else { session_api::local_folder(&agent, &name) }
                            .or_else(|| std::env::var("HOME").ok());
                        core.run(argv, cwd, serde_json::json!({"fennec.session":name, "fennec.agent":if agent.is_empty() { "shell" } else { &agent }}), None, None, display)
                    }).await;
                    let _ = this.update(cx, |this, cx| {this.creating_local=false;match started {
                        Ok(address) => { let key = if crate::core_bin::cloud() { format!("local:{address}") } else { address }; this.confirmed_session = Some(key.clone()); if select && (this.route==origin || this.route.is_none()) {this.pending_focus = Some(key.clone()); this.route = Some(Route::Session(key));} cx.notify(); },
                        Err(e) => this.say(format!("{e:#}"), cx),
                    }});
                }));
            });
            return;
        }
        let origin = self.route.clone();
        self.starting = Some(String::new());
        startup_cache::session_clicked(&agent);
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let started = cx
                .background_spawn(async move { session_api::start_session(&agent) })
                .await;
            startup_cache::session_started(started.as_ref().ok().map(String::as_str));
            let _ = this.update_in(cx, |this, window, cx| match started {
                Ok(name) => {
                    this.starting = if this.route == origin {
                        Some(name)
                    } else {
                        None
                    };
                    this.terminals_changed(window, cx);
                }
                Err(e) => {
                    this.starting = None;
                    this.say(format!("{e:#}"), cx);
                }
            });
        }));
    }

    fn session(
        &mut self,
        address: &str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let shown = self.shown_tab(address);
        let pane = if self.subagents.tab(&shown).is_some() {
            if self.pending_focus.as_deref() == Some(&shown) {
                self.focus.focus(window, cx);
                self.pending_focus = None;
            }
            self.subagent_conversation(&shown)
        } else {
            self.terminal_pane(shown, window, cx)
        };
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(
                h_flex()
                    .id("tabs")
                    .h(px(TAB_ROW_HEIGHT))
                    .flex_none()
                    .px(px(10.0))
                    .gap(px(8.0))
                    .bg(c("f_bg"))
                    .sep_b()
                    .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
                    .child(self.tab_strip(address, cx))
                    .child(div().flex_1())
                    .when(self.subagents.available(), |bar| bar.child(self.subagent_toggle(cx))),
            )
            .child(
                h_flex()
                    .flex_1()
                    .min_h_0()
                    .child(pane)
                    .when(self.subagents.visible(), |row| row.child(self.subagent_panel(window, cx))),
            )
    }

    fn terminal_pane(
        &mut self,
        shown: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let view = self.terminal(&shown, window, cx);
        // The terminal schedules output paints only while marked in this frame.
        if let Some(view) = &view {
            view.read(cx).mark_shown();
        }
        let cloud_failed = self.cloud_attach_failed.contains(&shown);
        let connecting_cloud = shown.starts_with("cloud:") && view.is_none() && !cloud_failed;
        if self.pending_focus.as_deref() == Some(&shown) {
            if let Some(view) = &view {
                view.read(cx).focus_target(cx).focus(window, cx);
                self.pending_focus = None;
            }
        }
        div()
            .flex_1()
            .min_w_0()
            .h_full()
            .when(connecting_cloud, |d| {
                d.flex().items_center().justify_center().child(
                    svg()
                        .path("programs/activity-spinner.svg")
                        .size(px(18.0))
                        .text_color(c("muted"))
                        .with_animation(
                            "cloud-connecting",
                            Animation::new(Duration::from_millis(900)).repeat(),
                            |icon, delta| {
                                icon.with_transformation(Transformation::rotate(percentage(delta)))
                            },
                        ),
                )
            })
            .when(cloud_failed, |d| {
                d.flex()
                    .items_center()
                    .justify_center()
                    .child(self.cloud_failure("retry-cloud-attach", shown.clone(), cx))
            })
            .when_some(view, |d, v| d.child(v))
            .into_any_element()
    }
}

pub(crate) fn secondary_button(
    id: impl Into<ElementId>,
    label: impl Into<SharedString>,
    check: bool,
) -> Stateful<Div> {
    h_flex()
        .id(id)
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .h(px(25.0))
        .px(px(9.0))
        .gap(px(5.0))
        .rounded(px(7.0))
        .bg(c("f_card"))
        .border_1()
        .border_color(c("f_field"))
        .text_size(px(12.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(c("f_text"))
        .hover(|s| s.bg(ui::secondary_fill(1.0)))
        .active(|s| s.bg(ui::secondary_press()))
        .when(check, |d| d.child(ui::icon("check", 13.0, c("f_text"))))
        .child(label.into())
}

impl FennecWindow {
    /// gpui-kit inputs fall back to its own theme, not the app palette, so the
    /// caret and text would stay dark on a dark card. Re-applied each frame to
    /// follow theme switches.
    fn input_editor_style() -> InputEditorStyle {
        InputEditorStyle {
            foreground: c("f_text"),
            muted_foreground: c("f_muted"),
            selection: c("selection"),
            caret: c("f_text"),
            ..InputEditorStyle::default()
        }
    }

    fn sync_input_styles(&mut self, cx: &mut Context<Self>) {
        let style = Self::input_editor_style();
        self.search
            .update(cx, |s, _| s.set_editor_style(style.clone()));
    }
}

impl Render for FennecWindow {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        // FEN-392: the root (`root.rs`) caches this view: it renders only
        // when the window was notified, not for a spinner's frame.
        let _render_time = crate::bench::timed(&crate::bench::WINDOW_US);
        crate::terminal::next_frame();
        self.retire_old_views(cx);
        self.sync_view_states(window);
        // FEN-424: every `.hover()` background fades in and out over Grok
        // Bot's 150 ms (gpui patch, `set_hover_fade`); Reduce motion
        // switches at once. Frames run only while a fade moves.
        // FENNEC_HOVER_FADE_MS (checks only) slows it, so a shot can catch
        // a fade halfway.
        static FADE: std::sync::OnceLock<Duration> = std::sync::OnceLock::new();
        let fade = *FADE.get_or_init(|| {
            std::env::var("FENNEC_HOVER_FADE_MS")
                .ok()
                .and_then(|ms| ms.parse().ok())
                .map_or(hover_fade::DURATION, Duration::from_millis)
        });
        gpui::set_hover_fade(if ui::reduce_motion() {
            Duration::ZERO
        } else {
            fade
        });
        // Spinners in the window's own tree (the session tab row) are
        // painted by the motion layer too.
        motion_layer::building(true);
        crate::settings::arm_theme_fade();
        if crate::settings::theme_fading() {
            window.request_animation_frame();
        }
        window.set_rem_size(px(crate::settings::ui_font_size()));
        self.sync_input_styles(cx);
        self.step_tabs(window, cx);
        self.step_rail(window, cx);
        self.sync_subagents(window, cx);
        let route = self.route.clone();
        self.note_place();
        self.note_looking(window);
        let main = match &route {
            Some(Route::AppSettings) => self.desktop_preferences_view(cx).into_any_element(),
            Some(Route::Session(address)) => self.session(address, window, cx).into_any_element(),
            None => self.session_home(cx),
        };
        let rail = self.rail(window, cx).into_any_element();
        let status = self.usage_status(window, cx).into_any_element();
        let usage_popover = self.usage_popover(window, cx);
        motion_layer::building(false);
        let motion_layer = self.motion.clone();
        let context_menu = self.context_menu_view(window, cx);
        let root = v_flex()
            .relative()
            .track_focus(&self.focus)
            .key_context("FennecWindow")
            .size_full()
            .font_family(crate::settings::get().ui_font_family.clone())
            .text_size(px(13.0))
            .font_weight(FontWeight::NORMAL)
            .line_height(relative(1.45))
            .bg(c("f_card"))
            .text_color(c("f_text"))
            .child(gpui_base::TextSelectionLayer)
            // Trackpad flicks keep gliding after the fingers lift (FEN-205).
            .child(crate::inertia::layer())
            .on_action(cx.listener(Self::on_shell_action))
            .on_mouse_down(
                MouseButton::Right,
                cx.listener(|this, e: &MouseDownEvent, window, cx| {
                    this.open_text_context_menu(e.position, window, cx)
                }),
            )
            // Captured first: a focused reply box would otherwise copy its own empty selection.
            // Any click clears the window selection, so a non-empty one is what was just selected.
            .capture_action(cx.listener(|_, _: &gpui_base::input::Copy, window, cx| {
                copy_selected_text(window, cx)
            }))
            // FEN-675: Esc in an empty search closes it; with text in it the
            // field clears itself first. Captured: the field takes Esc as an
            // action before any key-down listener hears it.
            .capture_action(
                cx.listener(|this, _: &gpui_base::input::Escape, window, cx| {
                    let search = this.search.read(cx);
                    if search.value().is_empty() && search.focus_handle(cx).is_focused(window) {
                        this.leave_search(window, cx);
                        cx.stop_propagation();
                    }
                }),
            )
            // FEN-677: Tab in a text field moves focus on, as from a
            // button; Fennec's fields have nothing to indent.
            .capture_action(
                cx.listener(|this, _: &gpui_base::input::IndentInline, window, cx| {
                    this.step_focus(true, window, cx);
                    cx.stop_propagation();
                }),
            )
            .capture_action(
                cx.listener(|this, _: &gpui_base::input::OutdentInline, window, cx| {
                    this.step_focus(false, window, cx);
                    cx.stop_propagation();
                }),
            )
            // FEN-677: ↑ / ↓ in search pick among its results.
            .capture_action(
                cx.listener(|this, _: &gpui_base::input::MoveUp, window, cx| {
                    if this.search.read(cx).focus_handle(cx).is_focused(window)
                        && this.move_search_pick(-1, cx)
                    {
                        cx.stop_propagation();
                    }
                }),
            )
            .capture_action(
                cx.listener(|this, _: &gpui_base::input::MoveDown, window, cx| {
                    if this.search.read(cx).focus_handle(cx).is_focused(window)
                        && this.move_search_pick(1, cx)
                    {
                        cx.stop_propagation();
                    }
                }),
            )
            .on_drag_move::<rail_resize::RailResizeDrag>(cx.listener(Self::drag_rail))
            .on_drop(
                cx.listener(|this, _: &rail_resize::RailResizeDrag, window, cx| {
                    this.finish_rail_resize(window, cx)
                }),
            )
            .capture_any_mouse_up(cx.listener(|this, event: &MouseUpEvent, window, cx| {
                if event.button == MouseButton::Left {
                    this.finish_rail_resize(window, cx);
                }
            }))
            .on_mouse_up_out(
                MouseButton::Left,
                cx.listener(|this, _, window, cx| {
                    this.finish_rail_resize(window, cx);
                }),
            )
            // ⌘K (Ctrl-K elsewhere) goes to search; Esc there clears it.
            .on_key_down(cx.listener(|this, e: &KeyDownEvent, window, cx| {
                if this.context_key(&e.keystroke.key, window, cx) {
                    return;
                }
                let k = &e.keystroke;
                if k.key == "escape" && this.usage_open {
                    this.close_usage(cx);
                    cx.stop_propagation();
                    return;
                }
                if k.key == "escape" && cx.has_active_drag() {
                    this.cancel_rail_resize(window, cx);
                    cx.stop_active_drag(window);
                    this.layout.hover = None;
                    this.rail_reorder.cancel();
                    cx.stop_propagation();
                    cx.notify();
                    return;
                }
                if this.prefix {
                    this.prefix = false;
                    match k.key.as_str() {
                        "s" => {
                            this.focus_search(window, cx);
                        }
                        "." => {
                            this.open_app_settings(window, cx);
                        }
                        _ => {}
                    }
                    if k.key != "s" {
                        if let Some(Route::Session(id)) = &this.route {
                            this.pending_focus = Some(this.shown_tab(id));
                        }
                    }
                    cx.stop_propagation();
                    cx.notify();
                    return;
                }
                if k.key == "escape" && (this.escape_page(window, cx)) {
                    cx.stop_propagation();
                    return;
                }
                // FEN-677: Page Down, ↓ and Space scroll Settings.
                if this.scroll_settings_key(k, window, cx) {
                    cx.stop_propagation();
                    return;
                }
                if k.key == "k"
                    && (k.modifiers.platform
                        || (cfg!(not(target_os = "macos")) && k.modifiers.control))
                {
                    this.focus_search(window, cx);
                    cx.stop_propagation();
                }
            }))
            .child(
                h_flex()
                    .flex_1()
                    .min_h_0()
                    .min_w_0()
                    .bg(c("f_bg"))
                    .child(rail)
                    .child(
                        div()
                            .id("main-panel")
                            .debug_selector(|| "main-panel".into())
                            .relative()
                            .flex_1()
                            .min_w_0()
                            .h_full()
                            .flex()
                            .flex_col()
                            .bg(c("background"))
                            .overflow_hidden()
                            .when_some(self.login_admission.clone(), |panel, admission| {
                                let (title, body) = if admission == "account_access_blocked" {
                                    (
                                        t("runta_admission_blocked_title"),
                                        t("runta_admission_blocked_body"),
                                    )
                                } else {
                                    (
                                        t("runta_admission_waiting_title"),
                                        t("runta_admission_waiting_body"),
                                    )
                                };
                                panel.child(
                                    div()
                                        .id("runta-admission-notice")
                                        .flex_none()
                                        .p(px(16.0))
                                        .border_b_1()
                                        .border_color(c("f_line"))
                                        .child(div().font_weight(FontWeight::SEMIBOLD).child(title))
                                        .child(div().mt(px(8.0)).child(body)),
                                )
                            })
                            .child(div().flex_1().min_h_0().flex().child(main))
                            .child(status)
                            .when_some(self.notice.clone(), |d, text| {
                                d.child(
                                    div()
                                        .absolute()
                                        .bottom(px(usage_panel::HEIGHT + 2.0))
                                        .left(px(18.0))
                                        .text_size(px(11.0))
                                        .text_color(c("f_muted"))
                                        .child(text),
                                )
                            }),
                    ),
            )
            .when(!motion_layer::at_root(), |d| d.child(motion_layer))
            .when(!self.session_notices.is_empty(), |d| {
                d.child(self.session_notice_stack(cx))
            })
            .children(usage_popover)
            .when_some(context_menu, |d, m| d.child(m))
            .when(self.prefix, |d| {
                d.child(
                    div()
                        .absolute()
                        .top(px(50.0))
                        .left(px(270.0))
                        .p(px(16.0))
                        .rounded(px(9.0))
                        .bg(c("f_card"))
                        .border_1()
                        .border_color(c("f_line"))
                        .text_size(px(13.0))
                        .child(t("keyboard_prefix")),
                )
            });
        motion_layer::building(false);
        root
    }
}

const TAB_ROW_HEIGHT: f32 = 46.0;
fn copy_selected_text(window: &mut Window, cx: &mut App) {
    let text = gpui_base::TextSelection::selected_text(window, cx);
    let text = text.trim();
    if !text.is_empty() {
        cx.write_to_clipboard(ClipboardItem::new_string(text.to_owned()));
        cx.stop_propagation();
    }
}
