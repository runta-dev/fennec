use super::*;
pub(super) const LOCAL_SHELL: &str = "local-shell";
#[derive(Clone)]
pub(super) enum Target {
    Terminal {
        session: String,
        tab: String,
    },
    Text(String),
    OtherSession(String),
    /// FEN-749: the sidebar Sessions group's +: a Terminal or one of
    /// these agents, started on the cloud computer.
    NewSession(Vec<String>),
}
#[derive(Clone)]
enum Action {
    OpenTerminal(String, String),
    NewTab(String),
    CopyDirectory(String),
    CloseTab(String),
    SplitTab(String),
    CopyText(String),
    StartSession(String),
    StopSession(String),
}
impl Action {
    fn destructive(&self) -> bool {
        matches!(self, Action::StopSession(_))
    }
    fn separated(&self) -> bool {
        matches!(self, Action::CloseTab(_)) || self.destructive()
    }
}
struct Item {
    label: &'static str,
    icon: &'static str,
    action: Action,
}
pub(super) struct ContextMenu {
    position: Point<Pixels>,
    items: Vec<Item>,
    selected: Option<usize>,
    /// Keys this opening's entrance (FEN-372), so a menu opened over
    /// another one comes in afresh.
    opened: u64,
}

/// A fresh key per menu opened.
fn next_menu_key() -> u64 {
    use std::sync::atomic::{AtomicU64, Ordering};
    static OPENED: AtomicU64 = AtomicU64::new(0);
    OPENED.fetch_add(1, Ordering::Relaxed) + 1
}

fn new_session_items(agents: Vec<String>) -> Vec<Item> {
    [LOCAL_SHELL.to_owned(), "shell".to_owned()]
        .into_iter()
        .chain(agents)
        .map(|a| Item {
            label: if a == LOCAL_SHELL {
                "rail_local_terminal"
            } else {
                "rail_cloud_terminal"
            },
            icon: "term",
            action: Action::StartSession(a),
        })
        .collect()
}

impl FennecWindow {
    pub(super) fn context_row(
        &self,
        row: Stateful<Div>,
        target: Target,
        cx: &Context<Self>,
    ) -> Stateful<Div> {
        let control_target = target.clone();
        row.on_mouse_down(
            MouseButton::Right,
            cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                cx.stop_propagation();
                this.open_context_menu(target.clone(), event.position, window, cx);
            }),
        )
        .on_mouse_down(
            MouseButton::Left,
            cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                if event.modifiers.control {
                    cx.stop_propagation();
                    this.open_context_menu(control_target.clone(), event.position, window, cx);
                }
            }),
        )
    }

    /// Right-click anywhere else: offers Copy when text views have a selection. The text is
    /// read now, because the left click on the menu item clears the window selection.
    pub(super) fn open_text_context_menu(
        &mut self,
        position: Point<Pixels>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let text = gpui_base::TextSelection::selected_text(window, cx);
        let text = text.trim();
        if !text.is_empty() {
            self.open_context_menu(Target::Text(text.to_owned()), position, window, cx);
        }
    }
    pub(super) fn open_context_menu(
        &mut self,
        target: Target,
        position: Point<Pixels>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let items = match target {
            Target::Text(text) => vec![Item {
                label: "context_copy",
                icon: "copy",
                action: Action::CopyText(text),
            }],
            Target::NewSession(agents) => new_session_items(agents),
            Target::OtherSession(address) => vec![
                Item {
                    label: "context_open_terminal",
                    icon: "term",
                    action: Action::OpenTerminal(address.clone(), address.clone()),
                },
                Item {
                    label: "context_stop_session",
                    icon: "stop",
                    action: Action::StopSession(address),
                },
            ],
            Target::Terminal { session, tab } => {
                let mut items = vec![Item {
                    label: "context_open_terminal",
                    icon: "term",
                    action: Action::OpenTerminal(session.clone(), tab.clone()),
                }];
                if crate::core_bin::local().is_some() || crate::preview::active() {
                    items.push(Item {
                        label: "context_new_tab",
                        icon: "plus",
                        action: Action::NewTab(session.clone()),
                    });
                }
                let address = tab.strip_prefix("local:").unwrap_or(&tab);
                if self.group_tabs(&session).len() > 1 {
                    items.push(Item {
                        label: "tabs_split",
                        icon: "layers",
                        action: Action::SplitTab(tab.clone()),
                    });
                }
                let directory = self
                    .directories
                    .get(address)
                    .cloned()
                    .or_else(|| {
                        self.sessions
                            .iter()
                            .find(|s| s.address == address)
                            .map(|s| s.directory.clone())
                    })
                    .unwrap_or_default();
                if !directory.is_empty() {
                    items.push(Item {
                        label: "context_copy_directory",
                        icon: "link",
                        action: Action::CopyDirectory(directory),
                    });
                }
                items.push(Item {
                    label: "close_tab",
                    icon: "close",
                    action: Action::CloseTab(tab),
                });
                items
            }
        };
        self.pending_focus = None;
        // A menu still open fades out while this one comes in.
        self.context_menu = Some(ContextMenu {
            position,
            items,
            selected: None,
            opened: next_menu_key(),
        });
        self.focus.focus(window, cx);
        cx.notify();
    }

    /// FEN-749: whether the sidebar Sessions +'s menu is open (its button
    /// stays lit meanwhile).
    pub(super) fn context_menu_for_new_session(&self) -> bool {
        self.context_menu.as_ref().is_some_and(|m| {
            m.items
                .first()
                .is_some_and(|i| matches!(&i.action, Action::StartSession(a) if a == LOCAL_SHELL))
        })
    }

    pub(super) fn open_new_session_menu(
        &mut self,
        position: Point<Pixels>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        crate::telemetry::record(
            "onboarding_action",
            serde_json::json!({"step":"session_create","action":"click"}),
        );
        crate::telemetry::record(
            "onboarding_action",
            serde_json::json!({"step":"session_harness","action":"shown"}),
        );
        self.open_context_menu(
            Target::NewSession(self.rail_agents.clone()),
            position,
            window,
            cx,
        );
        self.refresh_rail_agents(cx);
    }

    pub(super) fn refresh_rail_agents(&mut self, cx: &mut Context<Self>) {
        self.rail_agents_task = Some(cx.spawn(async move |this, cx| {
            let Ok(agents) = cx
                .background_spawn(async { session_api::ready_agents() })
                .await
            else {
                return;
            };
            let _ = this.update(cx, |this, cx| {
                if agents == this.rail_agents {
                    return;
                }
                this.rail_agents = agents;
                if this.context_menu_for_new_session() {
                    if let Some(menu) = this.context_menu.as_mut() {
                        menu.items = new_session_items(this.rail_agents.clone());
                        menu.selected = None;
                        cx.notify();
                    }
                }
            });
        }));
    }

    /// FEN-749: starts `agent` ("shell": a login shell) on the cloud
    /// computer and opens its terminal once the
    /// listing shows it (`starting`, as New session did).
    fn start_cloud_session(&mut self, agent: String, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        if agent != "shell" {
            crate::telemetry::record(
                "onboarding_action",
                serde_json::json!({"step":"session_harness","action":"submit","agent":agent}),
            );
        }
        let origin = self.route.clone();
        self.starting = Some(String::new());
        crate::app::startup_cache::session_clicked(&agent);
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let started = cx
                .background_spawn(async move { session_api::start_session(&agent) })
                .await;
            crate::app::startup_cache::session_started(started.as_ref().ok().map(String::as_str));
            let _ = this.update_in(cx, |this, window, cx| match started {
                Ok(name) => {
                    this.starting = (this.route == origin).then_some(name);
                    this.terminals_changed(window, cx);
                }
                Err(e) => {
                    this.starting = None;
                    this.say(format!("{e:#}"), cx);
                }
            });
        }));
    }
    fn dismiss_context_menu(&mut self, restore_focus: bool, cx: &mut Context<Self>) {
        if self.context_menu_for_new_session() {
            crate::telemetry::record(
                "onboarding_action",
                serde_json::json!({"step":"session_harness","action":"close"}),
            );
        }
        // FEN-372: it fades out over 100 ms.
        self.context_menu = None;
        if restore_focus {
            if let Some(Route::Session(id)) = &self.route {
                self.pending_focus = Some(self.shown_tab(id));
            }
        }
        cx.notify();
    }

    fn choose_context_item(&mut self, index: usize, window: &mut Window, cx: &mut Context<Self>) {
        let action = self
            .context_menu
            .as_ref()
            .and_then(|menu| menu.items.get(index))
            .map(|item| item.action.clone());
        if let Some(Action::StartSession(agent)) = &action {
            if agent != "shell" && agent != LOCAL_SHELL {
                crate::telemetry::record(
                    "onboarding_action",
                    serde_json::json!({"step":"session_harness","action":"click","agent":agent}),
                );
            }
        }
        self.dismiss_context_menu(true, cx);
        match action {
            Some(Action::OpenTerminal(session, tab)) => {
                self.set_shown_tab(session.clone(), tab, cx);
                self.go(Route::Session(session), window, cx);
            }
            Some(Action::NewTab(id)) => {
                if let Some(session) = self.sessions.iter().find(|s| s.address == id).cloned() {
                    self.go(Route::Session(id), window, cx);
                    self.new_shell(session, window, cx);
                }
            }
            Some(Action::CopyDirectory(path) | Action::CopyText(path)) => {
                cx.write_to_clipboard(ClipboardItem::new_string(path))
            }
            Some(Action::CloseTab(key)) if !crate::preview::active() => {
                self.close_tab_key(key, window, cx)
            }
            Some(Action::StartSession(agent)) if agent == LOCAL_SHELL => {
                self.start_session_selection(String::new(), true, window, cx)
            }
            Some(Action::StartSession(agent)) => self.start_cloud_session(agent, window, cx),
            // A cloud session: the listing drops the row at once and the
            // cloud stops it; a local terminal is killed (as Close tab).
            Some(Action::StopSession(key)) if !crate::preview::active() => {
                self.close_tab_key(key, window, cx)
            }
            Some(Action::SplitTab(key)) => {
                let drag = self.drag_tab(&key);
                self.move_tab(&drag, String::new(), String::new(), cx);
            }
            _ => {}
        }
    }
    pub(super) fn context_key(
        &mut self,
        key: &str,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> bool {
        let Some(menu) = &mut self.context_menu else {
            return false;
        };
        let count = menu.items.len();
        match key {
            "down" => menu.selected = Some(menu.selected.map_or(0, |i| (i + 1) % count)),
            "up" => {
                menu.selected = Some(menu.selected.map_or(count - 1, |i| (i + count - 1) % count))
            }
            "enter" => {
                let selected = menu.selected.unwrap_or(0);
                self.choose_context_item(selected, window, cx);
            }
            "escape" => self.dismiss_context_menu(true, cx),
            _ => {}
        }
        cx.stop_propagation();
        cx.notify();
        true
    }

    pub(super) fn context_menu_view(
        &self,
        window: &Window,
        cx: &Context<Self>,
    ) -> Option<AnyElement> {
        let menu = self.context_menu.as_ref()?;
        Some(self.context_menu_element(menu, true, window, cx))
    }

    /// `menu` drawn where it was opened. A `live` one comes in (opacity
    /// 0→1, rising 4 px, 200 ms ease-sharp, FEN-372) and takes clicks; one
    /// that is leaving is only drawn.
    pub(super) fn context_menu_element(
        &self,
        menu: &ContextMenu,
        live: bool,
        window: &Window,
        cx: &Context<Self>,
    ) -> AnyElement {
        let height = px(12.0
            + menu.items.len() as f32 * 31.0
            + if menu.items.iter().skip(1).any(|i| i.action.separated()) {
                9.0
            } else {
                0.0
            });
        let viewport = window.viewport_size();
        let position = point(
            menu.position
                .x
                .min((viewport.width - px(238.0)).max(px(8.0))),
            menu.position
                .y
                .min((viewport.height - height - px(8.0)).max(px(8.0))),
        );
        let element = v_flex()
            .id("sidebar-context-menu")
            .absolute()
            .left(position.x)
            .top(position.y)
            .w(px(230.0))
            .p(px(5.0))
            .rounded(px(9.0))
            .bg(c("popover"))
            .border_1()
            .border_color(c("border"))
            .when(live, |d| {
                d.occlude().on_mouse_down_out(
                    cx.listener(|this, _, _, cx| this.dismiss_context_menu(false, cx)),
                )
            })
            .children(menu.items.iter().enumerate().map(|(index, item)| {
                v_flex()
                    .when(index > 0 && item.action.separated(), |d| {
                        d.child(
                            div()
                                .mx(px(7.0))
                                .my(px(4.0))
                                .h(px(ui::HAIRLINE))
                                .bg(c("f_sep")),
                        )
                    })
                    .child(
                        h_flex()
                            .id(SharedString::from(format!("context-item-{index}")))
                            .h(px(31.0))
                            .px(px(8.0))
                            .gap(px(9.0))
                            .rounded(px(7.0))
                            .text_size(px(12.8))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c(if item.action.destructive() {
                                "blocked"
                            } else {
                                "foreground"
                            }))
                            .when(menu.selected == Some(index), |d| d.bg(c("selected")))
                            .when(live, |d| {
                                d.hover(|s| s.bg(c("hover")))
                                    .active(|s| s.bg(c("selected")))
                                    .on_mouse_down(
                                        MouseButton::Left,
                                        cx.listener(move |this, _, window, cx| {
                                            cx.stop_propagation();
                                            this.choose_context_item(index, window, cx);
                                        }),
                                    )
                            })
                            .map(|d| match &item.action {
                                // FEN-491: an agent shows its own icon and name.
                                // FEN-749: agents in their own colors; Terminal, the term glyph.
                                Action::StartSession(agent)
                                    if agent != "shell" && agent != LOCAL_SHELL =>
                                {
                                    d.child(ui::agent_icon(agent, 14.0))
                                        .child(crate::sessions::agent_name(agent).to_string())
                                }
                                _ => d
                                    .child(ui::icon(
                                        item.icon,
                                        14.0,
                                        c(if item.action.destructive() {
                                            "blocked"
                                        } else {
                                            "muted"
                                        }),
                                    ))
                                    .child(t(item.label)),
                            }),
                    )
            }));
        if !live {
            return element.into_any_element();
        }
        super::motion::enter(
            ElementId::NamedInteger("context-menu-in".into(), menu.opened),
            super::motion::POPOVER,
            element,
            move |menu, dy| menu.top(position.y + dy),
        )
    }
}
