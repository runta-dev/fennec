//! Project settings (docs/desktop-app.md): the General tab. The Agents tab
//! is gone (FEN-145): the composer picks agent, model and effort. The
//! Knowledge page (FEN-211) is gone too (FEN-916): the knowledge bundle is
//! for agents only.

use crate::app::{FennecWindow, Route, secondary_button};
use crate::board::{self, Project};
use crate::i18n::{t, tf};
use crate::ui::{self, Hairline as _, c};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_base::input::{Input, InputEditorStyle, InputEvent, InputState};
use gpui_base::{h_flex, v_flex};
use serde_json::json;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Tab {
    General,
}

#[derive(Default)]
pub struct State {
    pub(crate) project: String,
    name: Option<Entity<InputState>>,
    key: Option<Entity<InputState>>,
    description: Option<Entity<InputState>>,
    repository: Option<Entity<InputState>>,
    /// FEN-491: the agents that can start on the cloud computer, read when
    /// Settings opens; None until read (the project's own agents show).
    pub(crate) ready_agents: Option<Vec<String>>,
}

impl State {
    pub(crate) fn sync_input_styles(&self, style: &InputEditorStyle, cx: &mut App) {
        for input in [
            &self.name,
            &self.key,
            &self.description,
            &self.repository,
        ]
        .into_iter()
        .flatten()
        {
            input.update(cx, |s, _| s.set_editor_style(style.clone()));
        }
    }
}

impl FennecWindow {
    pub(crate) fn focus_project_name(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(input) = &self.settings.name {
            input.read(cx).focus_handle(cx).focus(window, cx);
            input.update(cx, |input, cx| input.select_all(window, cx));
        }
    }

    /// Fills the forms from the project and loads its schedulable agents.
    pub(crate) fn open_settings(
        &mut self,
        id: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(p) = self.projects.iter().find(|p| p.id == id).cloned() else {
            return;
        };
        if self.settings.project != id {
            let input = |value: &str, window: &mut Window, cx: &mut Context<Self>| {
                let value = value.to_owned();
                cx.new(|cx| {
                    let mut s = InputState::new(window, cx);
                    s.set_value(value, window, cx);
                    s
                })
            };
            let ready_agents = self.settings.ready_agents.take();
            self.settings = State {
                project: id.clone(),
                ready_agents,
                name: Some(input(&p.display_name(), window, cx)),
                key: Some(input(&p.key, window, cx)),
                description: Some(input(&p.display_description(), window, cx)),
                repository: Some(input(&p.repository, window, cx)),
                ..Default::default()
            };
            for input in [
                &self.settings.name,
                &self.settings.key,
                &self.settings.description,
                &self.settings.repository,
            ]
            .into_iter()
            .flatten()
            {
                self._subs.push(cx.subscribe_in(
                    input,
                    window,
                    |this, _, event: &InputEvent, window, cx| {
                        if matches!(event, InputEvent::Blur) {
                            this.save_general(window, cx);
                        }
                    },
                ));
            }
        }
        self.load_ready_agents(window, cx);
    }

    /// FEN-491: which agents a project can schedule (`/v1/agents`). Read
    /// each time Settings opens; a failed read keeps the last list.
    fn load_ready_agents(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let read = cx.background_spawn(async move { worker_scope.run(board::ready_agents) }).await;
            let _ = this.update(cx, |this, cx| {
                if this.board_scope.as_ref() != Some(&scope) {
                    return;
                }
                if let Ok(agents) = read {
                    this.settings.ready_agents = Some(agents);
                    cx.notify();
                }
            });
        }));
    }

    pub(crate) fn patch_project(
        &mut self,
        change: serde_json::Value,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let id = self.settings.project.clone();
        let Some(scope) = self.board_scope.clone() else { return; };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let changed = cx
                .background_spawn(async move { worker_scope.run(|| { board::update_project(&id, change) }) })
                .await;
            let _ = this.update_in(cx, |this, window, cx| { if this.board_scope.as_ref() != Some(&scope) { return; } match changed {
                Ok(p) => {
                    if let Some(old) = this.projects.iter_mut().find(|o| o.id == p.id) {
                        let (open, needs_you) = (old.open, old.needs_you);
                        *old = Project {
                            open,
                            needs_you,
                            ..p
                        };
                    }
                    this.refresh_now(window, cx);
                }
                Err(error) => match refusal(&error) {
                    Some(text) => this.inform(text, cx),
                    None => this.say(t("try_again"), cx),
                },
            } });
        }));
    }

    fn save_general(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let s = &self.settings;
        let value = |i: &Option<Entity<InputState>>| {
            i.as_ref()
                .map(|i| i.read(cx).value().trim().to_owned())
                .unwrap_or_default()
        };
        let mut name = value(&s.name);
        let mut description = value(&s.description);
        if let Some(project) = self.projects.iter().find(|p| p.id == s.project) {
            // Merely opening or blurring a translated default is not a rename.
            if name == project.display_name() { name = project.name.clone(); }
            if description == project.display_description() { description = project.description.clone(); }
        }
        let change = json!({
            "name": name,
            "key": value(&s.key).to_uppercase(),
            "description": description,
            "repository": value(&s.repository),
        });
        self.patch_project(change, window, cx);
    }

    pub(crate) fn project_settings(
        &mut self,
        p: &Project,
        _tab: Tab,
        _window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let body = self.general(p, cx).into_any_element();
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(self.page_head(p, "project_settings", cx))
            .child(
                div()
                    .id("settings-body")
                    .flex_1()
                    .min_w_0()
                    .min_h_0()
                    .overflow_y_scroll()
                    .child(
                        v_flex()
                            .w_full()
                            .max_w(px(760.0))
                            .pb(px(40.0))
                            .px(px(28.0))
                            .pt(px(20.0))
                            .child(
                                div()
                                    .mb(px(14.0))
                                    .text_size(px(17.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("general")),
                            )
                            .child(body),
                    ),
            )
    }

    /// The head of a project's Settings page.
    pub(crate) fn page_head(&self, p: &Project, subtitle: &str, cx: &mut Context<Self>) -> impl IntoElement {
        let back = p.id.clone();
        h_flex()
        .id("settings-head")
        .h(px(58.0))
        .flex_none()
        .px(px(18.0))
        .gap(px(11.0))
        .sep_b()
        .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
        .pl(px(18.0))
        .child(
            ui::icon_button("settings-back", "back").on_click(cx.listener(move |this, _, window, cx| {
                this.go(Route::Project(back.clone()), window, cx)
            })),
        )
        .child(ui::project_icon(p, 30.0))
        .child(
            v_flex()
                .gap(px(2.0))
                .child(
                    div()
                        .text_size(px(13.5))
                        .font_weight(FontWeight::MEDIUM)
                        .child(p.display_name()),
                )
                .child(
                    div()
                        .text_size(px(11.5))
                        .text_color(c("f_muted"))
                        .child(t(subtitle)),
                ),
        )
    }

    fn upload_project_icon(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        let project = self.settings.project.clone();
        let selected = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: false,
            prompt: Some(t("upload_image").into()),
        });
        let Some(scope) = self.board_scope.clone() else { return; };
        let worker_scope = scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let Ok(Ok(Some(paths))) = selected.await else {
                return;
            };
            let Some(path) = paths.first() else {
                return;
            };
            let path = path.to_string_lossy().into_owned();
            let target = project.clone();
            let result = cx
                .background_spawn(async move { worker_scope.run(|| {
                    let value = crate::control::call("board.icon", json!({"path":path}))?;
                    board::update_project(&target, json!({"icon":value["icon"]}))
                }) })
                .await;
            let _ = this.update(cx, |this, cx| { if this.board_scope.as_ref() != Some(&scope) { return; } match result {
                Ok(project) => {
                    if let Some(old) = this.projects.iter_mut().find(|p| p.id == project.id) {
                        let (open, needs_you) = (old.open, old.needs_you);
                        *old = Project {
                            open,
                            needs_you,
                            ..project
                        };
                    }
                    cx.notify();
                }
                Err(error) => {
                    tracing::warn!("project icon update failed: {error:#}");
                    if this.project_id().as_deref() == Some(project.as_str()) {
                        this.say(t("try_again"), cx);
                    }
                }
            } });
        }));
    }

    fn general(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let s = &self.settings;
        let field = |label: String, hint: Option<String>, input: &Option<Entity<InputState>>| {
            let compact = hint.is_some();
            h_flex()
                .min_h(px(46.0))
                .py(px(8.0))
                .gap(px(14.0))
                .sep_t()
                .child(
                    div()
                        .w(px(150.0))
                        .flex_none()
                        .text_size(px(13.0))
                        .child(label),
                )
                .when_some(input.as_ref(), |d, i| {
                    d.child(
                        div()
                            .h(px(30.0))
                            .when(compact, |d| d.w(px(110.0)).flex_none())
                            .when(!compact, |d| d.flex_1())
                            .min_w_0()
                            .px(px(9.0))
                            .rounded(px(7.0))
                            .border_1()
                            .border_color(c("f_field"))
                            .bg(c("f_card"))
                            .flex()
                            .items_center()
                            .text_size(px(13.0))
                            .child(Input::new(i)),
                    )
                })
                .when_some(hint, |d, h| {
                    d.child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_size(px(12.0))
                            .text_color(c("f_muted"))
                            .child(h),
                    )
                })
        };
        let swatches = board::COLORS.iter().map(|color| {
            let on = p.color.eq_ignore_ascii_case(color);
            let value = color.to_string();
            let tint = crate::settings::parse_hex(color).unwrap_or(c("orange"));
            div()
                .id(SharedString::from(format!("color-{color}")))
                .size(px(18.0))
                .rounded_full()
                .bg(tint)
                .when(on, |d| {
                    d.shadow(vec![BoxShadow {
                        color: tint,
                        offset: point(px(0.0), px(0.0)),
                        blur_radius: px(0.0),
                        spread_radius: px(3.0),
                        inset: false,
                    }])
                    .border_2()
                    .border_color(c("f_card"))
                })
                .when(!on, |d| d.hover(|s| s.opacity(0.85)))
                .active(|s| s.opacity(0.7))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.patch_project(json!({"color":value,"icon":""}), window, cx)
                }))
        });
        let key = s
            .key
            .as_ref()
            .map(|k| k.read(cx).value().trim().to_uppercase())
            .filter(|k| !k.is_empty())
            .unwrap_or_else(|| p.key.clone());
        let card = || {
            v_flex()
                .bg(c("f_card"))
                .border_1()
                .border_color(c("f_line"))
                .rounded(px(11.0))
                .px(px(14.0))
                .py(px(4.0))
        };
        v_flex()
            .child(
                card()
                    .child(
                        h_flex()
                            .min_h(px(56.0))
                            .py(px(8.0))
                            .gap(px(14.0))
                            .child(
                                div()
                                    .w(px(150.0))
                                    .flex_none()
                                    .text_size(px(13.0))
                                    .child(t("icon")),
                            )
                            .child(ui::project_icon(p, 40.0))
                            .child(h_flex().gap(px(6.0)).children(swatches))
                            .child(div().flex_1())
                            .child(
                                secondary_button("upload-icon", t("upload_image"), false).on_click(
                                    cx.listener(|this, _, window, cx| {
                                        this.upload_project_icon(window, cx)
                                    }),
                                ),
                            ),
                    )
                    .child(field(t("name"), None, &s.name))
                    .child(field(
                        t("key"),
                        Some(tf("key_hint", &[("key", &key)])),
                        &s.key,
                    ))
                    .child(field(t("description"), None, &s.description))
                    .child(field(t("repository"), None, &s.repository)),
            )
            .child(
                div()
                    .mt(px(22.0))
                    .mb(px(10.0))
                    .text_size(px(13.0))
                    .font_weight(FontWeight::MEDIUM)
                    .child(t("execution")),
            )
            .child(self.dispatch_card(p, cx))
    }

    /// FEN-491: one agent for every thread, or several picked by what is
    /// left of each plan, among the ones the person ticks (#896). The
    /// choices are every agent that can start on the cloud computer.
    fn dispatch_card(&self, p: &Project, cx: &mut Context<Self>) -> impl IntoElement {
        let choice = |id: SharedString, label: String, on: bool, change: serde_json::Value| {
            div()
                .id(id)
                .h(px(28.0))
                .px(px(10.0))
                .rounded(px(6.0))
                .flex()
                .items_center()
                .text_size(px(12.5))
                .text_color(if on { c("f_text") } else { c("f_muted") })
                .when(on, |d| d.bg(c("f_card")).shadow(ui::selection_ring()))
                .when(!on, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                .on_click(cx.listener(move |this, _, window, cx| {
                    if !on {
                        this.patch_project(change.clone(), window, cx)
                    }
                }))
                .child(label)
        };
        let row = |label: AnyElement, control: AnyElement| {
            h_flex()
                .min_h(px(48.0))
                .gap(px(10.0))
                .child(h_flex().flex_1().min_w_0().gap(px(10.0)).text_size(px(13.0)).child(label))
                .child(control)
        };
        let single = p.single_agent();
        let pool = p.pool();
        // Every agent that can start, then any saved one that no longer can.
        let mut agents = self.settings.ready_agents.clone().unwrap_or_else(|| p.agents_on());
        for a in pool.iter().chain(single.iter()) {
            if !a.is_empty() && !agents.contains(a) {
                agents.push(a.clone());
            }
        }
        let mut rows = vec![row(
            t("dispatch").into_any_element(),
            h_flex()
                .p(px(2.0))
                .gap(px(2.0))
                .rounded(px(8.0))
                .bg(c("f_line"))
                .child(choice("dispatch-single".into(), t("dispatch_single"), single.is_some(), json!({"dispatch": "single"})))
                .child(choice("dispatch-multiple".into(), t("dispatch_multiple"), single.is_none(), json!({"dispatch": "multiple"})))
                .into_any_element(),
        )];
        if let Some(picked) = single {
            let project = p.id.clone();
            let menu_agents = agents.clone();
            let current = picked.clone();
            let picker = h_flex()
                .id("dispatch-agent")
                .h(px(28.0))
                .pl(px(9.0))
                .pr(px(7.0))
                .gap(px(7.0))
                .rounded(px(7.0))
                .border_1()
                .border_color(c("f_field"))
                .bg(c("f_card"))
                .text_size(px(12.5))
                .text_color(c("f_text"))
                .hover(|s| s.bg(ui::secondary_fill(1.0)))
                .active(|s| s.bg(ui::secondary_press()))
                .child(ui::agent_icon(&picked, 14.0))
                .child(crate::sessions::agent_name(&picked).to_string())
                .child(ui::icon("chevron", 13.0, c("f_muted")))
                .on_mouse_down(
                    MouseButton::Left,
                    cx.listener(move |this, event: &MouseDownEvent, window, cx| {
                        cx.stop_propagation();
                        this.open_agent_menu(project.clone(), current.clone(), menu_agents.clone(), event.position, window, cx);
                    }),
                );
            rows.push(row(t("agent").into_any_element(), picker.into_any_element()));
        } else {
            for agent in agents {
                let on = pool.contains(&agent);
                // #896: never none; the last ticked one stays.
                let locked = on && pool.len() == 1;
                let change = {
                    let mut next: Vec<String> = pool.iter().filter(|a| **a != agent).cloned().collect();
                    if !on {
                        next.push(agent.clone());
                    }
                    json!({"dispatch": "multiple", "agents": next})
                };
                let mark = div()
                    .size(px(15.0))
                    .rounded(px(4.0))
                    .border_1()
                    .border_color(if on { c("orange") } else { c("f_field") })
                    .when(on, |d| d.bg(c("orange")))
                    .flex()
                    .items_center()
                    .justify_center()
                    .when(on, |d| d.child(ui::icon("check", 11.0, gpui::white())));
                let toggle = div()
                    .id(SharedString::from(format!("dispatch-pool-{agent}")))
                    .p(px(6.0))
                    .rounded(px(ui::control_radius(27.0)))
                    .opacity(if locked { 0.45 } else { 1.0 })
                    .when(!locked, |d| {
                        d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())).on_click(cx.listener(
                            move |this, _, window, cx| this.patch_project(change.clone(), window, cx),
                        ))
                    })
                    .child(mark);
                rows.push(row(
                    h_flex()
                        .gap(px(9.0))
                        .child(ui::agent_icon(&agent, 16.0))
                        .child(crate::sessions::agent_name(&agent).to_string())
                        .into_any_element(),
                    toggle.into_any_element(),
                ));
            }
        }
        v_flex()
            .bg(c("f_card"))
            .border_1()
            .border_color(c("f_line"))
            .rounded(px(11.0))
            .px(px(14.0))
            .py(px(4.0))
            .children(rows.into_iter().enumerate().map(|(i, r)| r.when(i > 0, |r| r.sep_t())))
    }
}

/// Why Settings didn't save a change, when the person can act on it: a key
/// another project (live or deleted) already has (FEN-960). None for the
/// rest, which get the generic "try again" notice.
fn refusal(error: &anyhow::Error) -> Option<String> {
    match crate::control::fault_code(error) {
        "key_taken" => Some(t("key_taken")),
        "name_taken" => Some(t("name_taken")),
        _ => None,
    }
}

#[cfg(test)]
mod refusal_tests {
    use super::{refusal, t};

    #[test]
    fn a_taken_key_is_named() {
        let fault = |code: &str| -> anyhow::Error {
            crate::control::Fault { code: code.into(), message: "refused".into() }.into()
        };
        assert_eq!(refusal(&fault("key_taken")), Some(t("key_taken")));
        assert_ne!(t("key_taken"), t("action_failed"));
        assert_eq!(refusal(&fault("conflict")), None);
        assert_eq!(refusal(&anyhow::anyhow!("Fennec isn't running")), None);
    }
}
