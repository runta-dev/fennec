//! The shown terminal owns the list, even in a group of several agents.
use super::*;
use serde::Deserialize;
use serde_json::json;

#[derive(Clone, PartialEq)]
struct Target {
    address: String,
    session: String,
    runtime: String,
}

#[derive(Deserialize, PartialEq)]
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
}

#[derive(Default)]
pub(super) struct Panel {
    pub open: bool,
    target: Option<Target>,
    listing: Option<Listing>,
    failed: bool,
    task: Option<Task<()>>,
}

impl Panel {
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
        let key = self.shown_tab(root);
        let address = key.strip_prefix("cloud:")?;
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
            address: address.to_owned(),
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
            *panel = Panel {
                open: panel.open,
                target,
                ..Default::default()
            };
        }
        if !panel.visible() || !window.is_visible() {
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
                let params = json!({
                    "address": target.address,
                    "session_id": target.session,
                    "expected_runtime_id": target.runtime,
                });
                let result = cx
                    .background_spawn(async move {
                        let value = crate::control::call("sessions.subagents", params).ok()?;
                        serde_json::from_value::<Listing>(value).ok()
                    })
                    .await;
                let slow = result.as_ref().is_none_or(|list| !list.supported);
                let keep = this.update(cx, |app, cx| {
                    let panel = &mut app.subagents;
                    if !panel.open || panel.target.as_ref() != Some(&target) {
                        return false;
                    }
                    let failed = result.is_none();
                    if failed != panel.failed || (!failed && panel.listing != result) {
                        panel.failed = failed;
                        if let Some(list) = result {
                            panel.listing = Some(list);
                        }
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

    pub(super) fn subagent_panel(&self) -> impl IntoElement {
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
            .flex_none()
            .w(px(264.0))
            .max_w(relative(0.42))
            .h_full()
            .border_l(px(ui::HAIRLINE))
            .border_color(c("f_sep"))
            .bg(c("f_bg"))
            .text_size(px(12.0))
            .text_color(c("f_muted"))
            .child(
                h_flex()
                    .flex_none()
                    .h(px(38.0))
                    .px(px(14.0))
                    .gap(px(7.0))
                    .child(
                        div()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c("f_text"))
                            .child(t("subagents")),
                    )
                    .when(!rows.is_empty(), |d| d.child(rows.len().to_string())),
            )
            .when_some(message, |d, msg| {
                d.child(div().px(px(14.0)).pb(px(8.0)).child(msg))
            })
            .child(
                v_flex()
                    .id("subagent-list")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .pb(px(8.0))
                    .children(rows.iter().map(subagent_row)),
            )
    }
}

fn subagent_row(row: &Row) -> impl IntoElement + use<> {
    let (label, color) = match row.state.as_str() {
        "working" => (t("working"), "working"),
        "blocked" => (t("unknown"), "orange"),
        "done" => (t("done"), "done"),
        "idle" => (t("idle"), "f_muted"),
        "error" => (t("failed"), "blocked"),
        "closed" => (t("subagent_closed"), "f_muted"),
        _ => (String::new(), "f_muted"),
    };
    let role = if row.name == row.role {
        &row.id
    } else {
        &row.role
    };
    let detail = [label.as_str(), role.as_str()]
        .into_iter()
        .filter(|s| !s.is_empty() && *s != row.name)
        .collect::<Vec<_>>()
        .join(" · ");
    let tip = SharedString::from(format!("{} · {}", row.name, row.id));
    h_flex()
        .id(SharedString::from(format!("subagent-{}", row.id)))
        .debug_selector(|| format!("subagent-{}", row.id))
        .w_full()
        .flex_none()
        .items_start()
        .gap(px(8.0))
        .py(px(6.0))
        .pl(px(14.0 + row.depth.min(4) as f32 * 12.0))
        .pr(px(12.0))
        .tooltip(move |_, cx| cx.new(|_| ui::TextTip(tip.clone())).into())
        .child(div().mt(px(2.0)).child(ui::icon("bot", 14.0, c(color))))
        .child(
            v_flex()
                .flex_1()
                .min_w_0()
                .child(
                    div()
                        .truncate()
                        .text_color(c("f_text"))
                        .text_size(px(13.0))
                        .child(row.name.clone()),
                )
                .when(!detail.is_empty(), |d| {
                    d.child(div().truncate().text_size(px(11.5)).child(detail))
                }),
        )
}

#[cfg(test)]
mod tests {
    use super::{EventLines, FennecWindow, Route, json, sessions, tabs};
    use gpui::{Modifiers, MouseButton, TestAppContext, VisualTestContext, px, size};

    #[gpui::test]
    fn subagents_follow_the_shown_tab_and_clear_old_results(cx: &mut TestAppContext) {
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
        let click = |cx: &mut VisualTestContext| {
            let p = cx.debug_bounds("toggle-subagents").unwrap().center();
            cx.simulate_mouse_move(p, None, Modifiers::default());
            cx.simulate_mouse_down(p, MouseButton::Left, Modifiers::default());
            cx.simulate_mouse_up(p, MouseButton::Left, Modifiers::default());
            cx.run_until_parked();
        };
        assert!(cx.debug_bounds("subagents").is_none());
        click(cx);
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
        click(cx);
        assert!(cx.debug_bounds("subagents").is_none());
        app.update(cx, |app, cx| {
            app.set_shown_tab("cloud:t1".into(), "local:t3".into(), cx)
        });
        cx.run_until_parked();
        assert!(cx.debug_bounds("toggle-subagents").is_none());
    }
}
