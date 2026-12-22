//! The shown terminal owns the list, even in a group of several agents.
use super::*;
use serde::Deserialize;
use serde_json::json;

#[derive(Clone, PartialEq)]
struct Target {
    address: String,
    session: String,
    runtime: String,
    agent: String,
}

#[derive(Clone, Deserialize, PartialEq)]
struct Row {
    id: String,
    name: String,
    #[serde(default)]
    role: String,
    #[serde(default)]
    state: String,
    #[serde(default)]
    depth: usize,
}

#[derive(Deserialize, PartialEq)]
struct Listing {
    supported: bool,
    #[serde(default)]
    agents: Vec<Row>,
    conversation: Option<Conversation>,
}

#[derive(Deserialize, PartialEq)]
struct Conversation {
    id: String,
    #[serde(default)]
    messages: Vec<Message>,
    #[serde(default)]
    truncated: bool,
}

#[derive(Deserialize, PartialEq)]
struct Message {
    kind: String,
    #[serde(default)]
    author: String,
    text: String,
}

// These are views of children, never terminals. The daemon only persists
// the underlying terminal selection, including when groups are rearranged.
pub(super) struct ChildTab {
    parent: Target,
    pub key: String,
    row: Row,
    active: bool,
}

impl ChildTab {
    pub fn title(&self) -> String {
        self.row.name.clone()
    }

    pub fn icon(&self) -> AnyElement {
        ui::agent_icon(&self.parent.agent, 14.0)
    }
}

#[derive(Default)]
pub(super) struct Panel {
    pub open: bool,
    target: Option<Target>,
    tabs: Vec<ChildTab>,
    selected: Option<String>,
    scroll: ScrollHandle,
    loading: bool,
    seen: std::collections::HashSet<String>,
    listing: Option<Listing>,
    failed: bool,
    task: Option<Task<()>>,
}

impl Panel {
    pub fn tab(&self, key: &str) -> Option<&ChildTab> {
        self.tabs.iter().find(|tab| tab.key == key)
    }

    pub fn active(&self, parent: &str) -> Option<&ChildTab> {
        self.tabs
            .iter()
            .find(|tab| tab.active && tab.parent.address == parent)
    }

    pub fn with_children(&self, mut terminals: Vec<String>) -> Vec<String> {
        let children: Vec<_> = self
            .tabs
            .iter()
            .filter(|tab| terminals.contains(&tab.parent.address))
            .map(|tab| tab.key.clone())
            .collect();
        terminals.extend(children);
        terminals
    }

    pub fn retain_parents(&mut self, members: &HashMap<String, Session>, runtime: &str) {
        self.tabs.retain(|tab| {
            let parent = &tab.parent;
            parent.runtime == runtime
                && members.get(&parent.address).is_some_and(|s| {
                    s.name == parent.session
                        && s.agent == parent.agent
                        && !s.internal
                        && (s.runtime_id.is_empty() || s.runtime_id == runtime)
                })
        });
    }

    pub fn select(&mut self, key: &str) -> String {
        let parent = self
            .tab(key)
            .map_or_else(|| key.to_owned(), |tab| tab.parent.address.clone());
        for tab in &mut self.tabs {
            if tab.parent.address == parent {
                tab.active = tab.key == key;
            }
        }
        parent
    }

    fn apply(&mut self, result: Option<Listing>) -> bool {
        let failed = result.is_none();
        if !self.loading && failed == self.failed && (failed || self.listing == result) {
            return false;
        }
        self.failed = failed;
        self.loading = false;
        if let Some(list) = result {
            self.seen.retain(|id| {
                list.agents
                    .iter()
                    .any(|row| row.id == *id && row.state == "done")
            });
            if let Some(id) = &self.selected {
                self.seen.insert(id.clone());
                // Follow new messages unless the reader scrolled up.
                if list.conversation.as_ref().is_some_and(|v| &v.id == id)
                    && self.scroll.max_offset().y + self.scroll.offset().y <= px(1.)
                {
                    self.scroll.scroll_to_bottom();
                }
            }
            for tab in &mut self.tabs {
                if Some(&tab.parent) == self.target.as_ref()
                    && let Some(row) = list.agents.iter().find(|r| r.id == tab.row.id)
                {
                    tab.row = row.clone();
                }
            }
            self.listing = Some(list);
        }
        true
    }

    pub fn available(&self) -> bool {
        self.target.is_some()
    }

    pub fn visible(&self) -> bool {
        self.open && self.available()
    }
}

impl FennecWindow {
    fn subagent_target(&self) -> Option<Target> {
        let Route::Session(root) = self.route.as_ref()? else {
            return None;
        };
        let key = self.terminal_tab(root);
        key.strip_prefix("cloud:")?;
        let session = self
            .layout
            .members
            .get(&key)
            .or_else(|| self.sessions.iter().find(|s| s.address == key))?;
        if session.internal || sessions::agent_icon(&session.agent).is_none() {
            return None;
        }
        let runtime = self.cloud_listing["runtime_id"].as_str()?;
        if runtime.is_empty() || (!session.runtime_id.is_empty() && runtime != session.runtime_id) {
            return None;
        }
        Some(Target {
            address: key,
            agent: session.agent.clone(),
            session: session.name.clone(),
            runtime: runtime.to_owned(),
        })
    }

    // Dropping the task cancels its timer and the delivery of an in-flight
    // reply. A different terminal must never paint the previous one's rows.
    pub(super) fn sync_subagents(&mut self, window: &Window, cx: &mut Context<Self>) {
        let target = self.subagent_target();
        let panel = &mut self.subagents;
        if target != panel.target {
            panel.target = target;
            panel.selected = None;
            panel.loading = false;
            panel.listing = None;
            panel.task = None;
            panel.seen.clear();
            panel.failed = false;
        }
        let selected = panel
            .target
            .as_ref()
            .and_then(|p| panel.active(&p.address))
            .map(|tab| tab.row.id.clone());
        if panel.selected != selected {
            panel.selected = selected.clone();
            panel.scroll = ScrollHandle::new();
            panel.task = None;
            panel.failed = false;
            panel.loading = selected.is_some();
            if let Some(list) = &mut panel.listing {
                list.conversation = None;
            }
            if let Some(id) = &selected {
                panel.seen.insert(id.clone());
            }
        }
        if (!panel.visible() && selected.is_none()) || !window.is_visible() {
            panel.task = None;
            return;
        }
        if panel.task.is_some() || crate::preview::active() || cfg!(test) {
            return;
        }
        let Some(target) = panel.target.clone() else {
            return;
        };
        panel.task = Some(cx.spawn(async move |this, cx| {
            loop {
                let mut params = json!({
                    "address": target.address.trim_start_matches("cloud:"),
                    "session_id": target.session,
                    "expected_runtime_id": target.runtime,
                });
                if let Some(id) = &selected {
                    params["subagent_id"] = json!(id);
                }
                let result = cx
                    .background_spawn(async move {
                        let value = crate::control::call("sessions.subagents", params).ok()?;
                        serde_json::from_value::<Listing>(value).ok()
                    })
                    .await;
                let slow = result.as_ref().is_none_or(|list| !list.supported);
                let keep = this.update(cx, |app, cx| {
                    let panel = &mut app.subagents;
                    if panel.target.as_ref() != Some(&target)
                        || panel.selected != selected
                        || (!panel.open && selected.is_none())
                    {
                        return false;
                    }
                    if panel.apply(result) {
                        cx.notify();
                    }
                    true
                });
                if !matches!(keep, Ok(true)) {
                    break;
                }
                cx.background_executor()
                    .timer(Duration::from_secs(if slow { 10 } else { 2 }))
                    .await;
            }
        }));
    }

    pub(super) fn subagent_toggle(&self, cx: &Context<Self>) -> impl IntoElement {
        let open = self.subagents.open;
        let tip = if open {
            t("hide_subagents")
        } else {
            t("show_subagents")
        };
        ui::key_stop(
            ui::round_button("toggle-subagents", 28.0),
            ui::tab_tier::PANE,
            true,
        )
        .debug_selector(|| "toggle-subagents".into())
        .when(open, |b| b.bg(c("f_field")))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .tooltip(move |_, cx| cx.new(|_| ui::TextTip(tip.clone().into())).into())
        .on_click(cx.listener(|this, _, _, cx| {
            this.subagents.open = !this.subagents.open;
            cx.notify();
        }))
        .child(
            ui::icon("sidebar", 18.0, c(if open { "f_text" } else { "f_muted" }))
                .with_transformation(Transformation::rotate(percentage(0.5))),
        )
    }

    fn open_subagent(&mut self, parent: &Target, row: &Row, cx: &mut Context<Self>) {
        if self.subagent_target().as_ref() != Some(parent) {
            return;
        }
        let Some(Route::Session(root)) = self.route.clone() else {
            return;
        };
        let key = format!("subagent:{}:{}", parent.address, row.id);
        if self.subagents.tab(&key).is_none() {
            self.subagents.tabs.push(ChildTab {
                key: key.clone(),
                parent: parent.clone(),
                row: row.clone(),
                active: false,
            });
        }
        self.set_shown_tab(root, key, cx);
    }

    pub(super) fn close_subagent(&mut self, key: &str, cx: &mut Context<Self>) {
        let Some(tab) = self.subagents.tab(key) else {
            return;
        };
        let parent = tab.parent.address.clone();
        let shown =
            matches!(&self.route, Some(Route::Session(root)) if self.shown_tab(root) == key);
        self.subagents.tabs.retain(|tab| tab.key != key);
        if shown {
            self.pending_focus = Some(parent);
        }
        cx.notify();
    }

    pub(super) fn subagent_panel(&self, window: &Window, cx: &Context<Self>) -> impl IntoElement {
        let panel = &self.subagents;
        let list = panel.listing.as_ref();
        let rows = list.map_or(&[][..], |l| l.agents.as_slice());
        let message = match list {
            _ if panel.failed => Some(t("subagents_reconnecting")),
            None => Some(t("loading")),
            Some(l) if !l.supported => Some(t("subagents_unavailable")),
            Some(_) if rows.is_empty() => Some(t("subagents_empty")),
            _ => None,
        };
        v_flex()
            .id("subagents")
            .debug_selector(|| "subagents".into())
            .relative()
            .flex_none()
            .w(px(self.subagents_width(window)))
            .h_full()
            .border_l(px(ui::HAIRLINE))
            .border_color(c("f_sep"))
            .bg(c("f_card"))
            .text_size(px(12.0))
            .text_color(c("f_muted"))
            .child(
                h_flex()
                    .flex_none()
                    .h(px(rail::TITLEBAR_HEIGHT))
                    .px(px(rail::ROW_INSET + 8.0))
                    .gap(px(6.0))
                    .child(t("subagents"))
                    .child(rows.len().to_string()),
            )
            .when_some(message, |d, msg| {
                d.child(div().px(px(rail::ROW_INSET + 8.0)).pb(px(8.0)).child(msg))
            })
            .child(
                v_flex()
                    .id("subagent-list")
                    .w_full()
                    .flex_1()
                    .min_h_0()
                    .px(px(rail::ROW_INSET))
                    .gap(px(2.0))
                    .overflow_y_scroll()
                    .pb(px(8.0))
                    .children(rows.iter().map(|row| self.subagent_row(row, cx))),
            )
            .child(self.rail_resize_handle(rail_resize::Side::Subagents, cx))
    }

    fn subagent_row(&self, row: &Row, cx: &Context<Self>) -> impl IntoElement + use<> {
        let panel = &self.subagents;
        let parent = panel.target.clone().expect("visible sidebar has a parent");
        let selected = panel.selected.as_ref() == Some(&row.id);
        let state = match row.state.as_str() {
            "error" => State::NeedsYou,
            "done" if panel.seen.contains(&row.id) => State::Idle,
            s => activity::state(s),
        };
        let label = match row.state.as_str() {
            "working" => t("working"),
            "blocked" => t("needs_you"),
            "done" => t("done"),
            "idle" => t("idle"),
            "error" => t("failed"),
            "closed" => t("subagent_closed"),
            _ => String::new(),
        };
        let tip = SharedString::from(
            [row.name.as_str(), row.role.as_str(), &label]
                .into_iter()
                .filter(|s| !s.is_empty())
                .collect::<Vec<_>>()
                .join(" · "),
        );
        let icon = ui::agent_icon(
            &parent.agent,
            rail::ROW_GLYPH / ui::agent_icon_fill(&parent.agent),
        );
        let row = row.clone();
        let id = format!("subagent-{}", row.id);
        let entry = rail::session_row(
            id.clone(),
            icon,
            row.name.clone().into(),
            state,
            selected,
            false,
        )
        .debug_selector(|| id)
        .pl(px(7.0 + row.depth.min(4) as f32 * 12.0))
        .tooltip(move |_, cx| cx.new(|_| ui::TextTip(tip.clone())).into())
        .on_click(cx.listener(move |this, event: &ClickEvent, _, cx| {
            if !event.is_right_click() && !event.modifiers().control {
                this.open_subagent(&parent, &row, cx);
            }
        }));
        ui::key_stop(entry, ui::tab_tier::PANE, false)
    }

    pub(super) fn subagent_conversation(&self, key: &str) -> AnyElement {
        let panel = &self.subagents;
        let tab = panel.tab(key).expect("open child tab");
        let conversation = panel
            .listing
            .as_ref()
            .and_then(|list| list.conversation.as_ref())
            .filter(|v| v.id == tab.row.id);
        let hint = match conversation {
            _ if panel.failed => Some(t("subagents_reconnecting")),
            None if panel.loading => Some(t("loading")),
            None => Some(t("subagent_log_unavailable")),
            Some(v) if v.messages.is_empty() => Some(t("subagent_log_empty")),
            Some(v) if v.truncated => Some(t("subagent_log_recent")),
            _ => None,
        };
        v_flex()
            .id(SharedString::from(format!("conversation-{key}")))
            .debug_selector(|| format!("conversation-{}", tab.row.id))
            .flex_1()
            .min_w_0()
            .h_full()
            .track_scroll(&panel.scroll)
            .overflow_y_scroll()
            .p(px(20.0))
            .gap(px(16.0))
            .when_some(hint, |el, hint| {
                el.child(div().text_color(c("f_muted")).child(hint))
            })
            .children(
                conversation
                    .into_iter()
                    .flat_map(|v| v.messages.iter())
                    .enumerate()
                    .map(|(i, msg)| {
                        let outgoing = msg.kind == "agent";
                        let author = if outgoing {
                            tab.row.name.clone()
                        } else if msg.author.is_empty() || msg.author == "root" {
                            t("subagent_parent")
                        } else {
                            msg.author.clone()
                        };
                        v_flex()
                            .debug_selector(|| format!("subagent-message-{i}"))
                            .flex_none()
                            .w_full()
                            .gap(px(4.0))
                            .child(
                                div()
                                    .text_size(px(12.0))
                                    .text_color(c("f_muted"))
                                    .child(author),
                            )
                            .child(
                                div()
                                    .text_size(px(14.0))
                                    .text_color(c("f_text"))
                                    .child(msg.text.clone()),
                            )
                    }),
            )
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::{EventLines, FennecWindow, Route, json, sessions, tabs};
    use gpui::{
        Entity, Modifiers, MouseButton, MouseDownEvent, TestAppContext, VisualTestContext, point,
        px, size,
    };

    fn window(cx: &mut TestAppContext) -> (Entity<FennecWindow>, &mut VisualTestContext) {
        cx.update(gpui_base::init);
        let (app, cx) = cx.add_window_view(|window, cx| {
            let (_, receive) = async_channel::unbounded();
            let mut app = FennecWindow::build(receive, window, cx, false);
            app.cloud_listing = json!({"runtime_id":"r1", "terminals":[
                {"address":"t1","state":"live","labels":{"fennec.session":"first-test","fennec.agent":"codex"}},
                {"address":"t2","state":"live","labels":{"fennec.session":"other-test","fennec.agent":"claude"}}
            ]});
            app.cloud_events = Some(EventLines::new(&app.cloud_listing));
            app.sessions = sessions::from_terminals(&app.terminal_records());
            app.layout_snapshot();
            app.layout.groups = vec![tabs::Group {
                id: "group".into(),
                tabs: vec!["cloud:t1".into(), "cloud:t2".into()],
                active: "cloud:t1".into(),
                custom: true,
            }];
            app.route = Some(Route::Session("cloud:t1".into()));
            app
        });
        cx.simulate_resize(size(px(1000.), px(620.)));
        cx.run_until_parked();
        (app, cx)
    }

    fn click(cx: &mut VisualTestContext, selector: &'static str) {
        let p = cx
            .debug_bounds(selector)
            .unwrap_or_else(|| panic!("missing {selector}"))
            .center();
        cx.simulate_mouse_move(p, None, Modifiers::default());
        cx.simulate_mouse_down(p, MouseButton::Left, Modifiers::default());
        cx.simulate_mouse_up(p, MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
    }

    #[gpui::test]
    fn subagents_follow_the_shown_tab_and_clear_old_results(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        assert!(cx.debug_bounds("subagents").is_none());
        click(cx, "toggle-subagents");
        let panel = cx.debug_bounds("subagents").unwrap();
        assert_eq!(
            panel.right(),
            cx.debug_bounds("main-panel").unwrap().right()
        );
        app.update(cx, |app, cx| {
            assert_eq!(app.subagents.target.as_ref().unwrap().session, "first-test");
            app.subagents.listing = Some(
                serde_json::from_value(json!({
                    "supported":true,"agents":[{"id":"child","name":"Review","state":"working"}]
                }))
                .unwrap(),
            );
            cx.notify();
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("subagent-child").is_some());
        app.update(cx, |app, cx| {
            app.set_shown_tab("cloud:t1".into(), "cloud:t2".into(), cx);
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("subagent-child").is_none());
        app.update(cx, |app, _| {
            assert_eq!(app.subagents.target.as_ref().unwrap().session, "other-test");
            assert!(app.subagents.listing.is_none());
        });
        click(cx, "toggle-subagents");
        assert!(cx.debug_bounds("subagents").is_none());
        app.update(cx, |app, cx| {
            app.set_shown_tab("cloud:t1".into(), "local:t3".into(), cx)
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("toggle-subagents").is_none());
    }

    #[gpui::test]
    fn click_opens_a_child_once_and_close_returns_to_its_own_parent(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        click(cx, "toggle-subagents");
        click(cx, "tab-cloud:t2");
        let listing = |id: &str| {
            serde_json::from_value(json!({
            "supported":true,
            "agents":[{"id":"first","name":"Review","state":"done"},{"id":"second","name":"Tests","state":"working","depth":1}],
            "conversation":{"id":id,"messages":[{"kind":"agent","text":"Reviewed!"}]}
        })).unwrap()
        };
        app.update(cx, |app, cx| {
            app.subagents.apply(Some(listing("first")));
            cx.notify();
        });
        cx.run_until_parked();
        assert_eq!(
            cx.debug_bounds("subagent-first").unwrap().size.height,
            px(30.)
        );
        click(cx, "subagent-first");
        click(cx, "subagent-first");
        app.update(cx, |app, cx| {
            assert_eq!(app.tab_keys().len(), 3);
            assert_eq!(app.shown_tab("cloud:t1"), "subagent:cloud:t2:first");
            assert_eq!(app.layout.selection.as_deref(), Some("cloud:t2"));
            assert_eq!(app.subagents.tabs[0].parent.agent, "claude");
            assert_eq!(app.subagents.tabs[0].title(), "Review");
            assert_eq!(app.layout_snapshot().as_array().unwrap().len(), 2);
            app.apply_layout();
            app.subagents.apply(Some(listing("first")));
            cx.notify();
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("conversation-first").is_some());
        assert!(cx.debug_bounds("subagent-message-0").is_some());
        cx.update(|window, cx| {
            app.update(cx, |app, cx| {
                app.confirm_close_other_tabs(window, cx);
                assert!(app.close_others.is_none(), "the parent must be retained");
            })
        });
        click(cx, "subagent-second");
        assert!(cx.debug_bounds("conversation-second").is_some());
        assert!(cx.debug_bounds("subagent-message-0").is_none());
        app.update(cx, |app, cx| {
            app.subagents.apply(Some(listing("first")));
            cx.notify();
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("subagent-message-0").is_none());
        click(cx, "toggle-subagents");
        assert!(cx.debug_bounds("conversation-second").is_some());
        let strip = cx.debug_bounds("session-tab-strip").unwrap();
        assert!(strip.contains(&cx.debug_bounds("tab-close-3").unwrap().center()));
        click(cx, "tab-close-3");
        app.read_with(cx, |app, _| {
            assert_eq!(app.shown_tab("cloud:t1"), "cloud:t2");
            assert_eq!(app.tab_keys().len(), 3);
            assert_eq!(app.layout.members.len(), 2);
        });
        click(cx, "tab-subagent:cloud:t2:first");
        app.update(cx, |app, cx| {
            assert_eq!(app.subagents.selected.as_deref(), Some("first"));
            app.cloud_listing["runtime_id"] = json!("replacement");
            app.layout_snapshot();
            cx.notify();
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("conversation-first").is_none());
        app.read_with(cx, |app, _| assert_eq!(app.tab_keys().len(), 2));
    }

    #[gpui::test]
    fn subagents_resize_from_the_left_and_reset_independently(cx: &mut TestAppContext) {
        let (app, cx) = window(cx);
        cx.simulate_resize(size(px(1350.), px(720.)));
        click(cx, "toggle-subagents");
        let width = |cx: &mut VisualTestContext| cx.debug_bounds("subagents").unwrap().size.width;
        let drag = |cx: &mut VisualTestContext, distance: f32, cancel: bool| {
            let start = cx.debug_bounds("subagents-resize").unwrap().center();
            let end = start + point(px(distance), px(0.));
            cx.simulate_mouse_move(start, None, Modifiers::default());
            cx.simulate_mouse_down(start, MouseButton::Left, Modifiers::default());
            cx.simulate_mouse_move(
                start + point(px(-8.), px(0.)),
                Some(MouseButton::Left),
                Modifiers::default(),
            );
            cx.simulate_mouse_move(end, Some(MouseButton::Left), Modifiers::default());
            if cancel {
                cx.simulate_keystrokes("escape");
            }
            cx.simulate_mouse_up(end, MouseButton::Left, Modifiers::default());
            cx.run_until_parked();
        };
        assert_eq!(width(cx), px(264.));
        let left = cx.debug_bounds("rail").unwrap().size.width;
        drag(cx, -60., false);
        assert_eq!(width(cx), px(324.));
        drag(cx, 42., true);
        assert_eq!(width(cx), px(324.));
        drag(cx, -180., false);
        assert_eq!(width(cx), px(400.));
        drag(cx, 200., false);
        assert_eq!(width(cx), px(240.));
        let at = cx.debug_bounds("subagents-resize").unwrap().center();
        cx.simulate_event(MouseDownEvent {
            position: at,
            button: MouseButton::Left,
            click_count: 2,
            modifiers: Modifiers::default(),
            first_mouse: false,
        });
        cx.simulate_mouse_up(at, MouseButton::Left, Modifiers::default());
        cx.run_until_parked();
        assert_eq!(width(cx), px(264.));
        assert_eq!(cx.debug_bounds("rail").unwrap().size.width, left);
        app.read_with(cx, |app, _| {
            assert_eq!(app.app_preferences.value.subagents_width, 0)
        });
    }
}
