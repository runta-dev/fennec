//! FEN-650: Settings → the models Fennec (the projects' owner agent) replies
//! on, in the order it tries them. The list comes from the cloud computer's
//! Magpie (`GET /v1/model_order`: one model per provider it routes, never
//! written down here), the person drags a row to change the order, and the
//! new order is saved on the cloud board (`POST /v1/model_order`) for every
//! project; the Usages tab lists accounts in the same order. The model the
//! last reply ran on is marked "In use".
//!
//! Dragging follows the sidebar's projects (FEN-281, `rail.rs`): the row is
//! lifted under the pointer, its place shows as a faded row, the others move
//! live, and the order dropped shows at once while the board saves it.
use super::*;
use crate::ui::{self, Hairline as _, c};
use serde::Deserialize;

/// A row's height and the gap between rows, for the slot under a drag.
const ROW_HEIGHT: f32 = 48.0;
const LIST_PAD: f32 = 4.0;

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct ModelOption {
    pub provider: String,
    pub provider_name: String,
    pub model: String,
    pub model_name: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct InUse {
    pub model: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct View {
    pub models: Vec<ModelOption>,
    pub in_use: InUse,
    pub error: String,
}

/// The section's state.
#[derive(Default)]
pub(crate) struct ModelOrder {
    /// The last list read; None before the first answer.
    pub(crate) view: Option<View>,
    /// The first read failed (nothing to show).
    pub(crate) failed: bool,
    /// The dragged provider and the slot it would land in.
    hover: Option<(String, usize)>,
    /// The order just dropped, shown until the board answers.
    pub(crate) pending: Option<Vec<String>>,
}

/// A row being dragged.
#[derive(Clone)]
pub(crate) struct ModelDrag {
    option: ModelOption,
    in_use: bool,
    width: f32,
}

impl Render for ModelDrag {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        // Lifted: the field colour and a shadow, as the sidebar's dragged
        // project.
        model_row(&self.option, self.in_use, 0)
            .w(px(self.width))
            .px(px(14.0))
            .rounded(px(9.0))
            .bg(c("f_field"))
            .shadow_lg()
    }
}

/// `ids` with `drag` moved to `slot` (counted without it).
pub(crate) fn moved(mut ids: Vec<String>, drag: &str, slot: usize) -> Vec<String> {
    if let Some(from) = ids.iter().position(|id| id == drag) {
        let id = ids.remove(from);
        ids.insert(slot.min(ids.len()), id);
    }
    ids
}

/// The models in the order to show: the dropped one until it is saved.
pub(crate) fn shown(view: &View, pending: Option<&Vec<String>>) -> Vec<ModelOption> {
    let mut models = view.models.clone();
    if let Some(order) = pending {
        models.sort_by_key(|m| order.iter().position(|p| p == &m.provider).unwrap_or(usize::MAX));
    }
    models
}

fn fetch() -> Result<View, String> {
    let value = crate::board::call("GET", "/v1/model_order", None).map_err(|e| e.to_string())?;
    serde_json::from_value(value).map_err(|e| e.to_string())
}

fn save(order: &[String]) -> Result<View, String> {
    let value = crate::board::call("POST", "/v1/model_order", Some(serde_json::json!({ "providers": order })))
        .map_err(|e| e.to_string())?;
    serde_json::from_value(value).map_err(|e| e.to_string())
}

/// The six-dot handle that says a row can be dragged.
fn grip() -> Div {
    let dot = || div().size(px(2.5)).rounded_full().bg(c("f_muted"));
    h_flex()
        .w(px(12.0))
        .flex_none()
        .justify_center()
        .gap(px(3.0))
        .child(v_flex().gap(px(3.0)).child(dot()).child(dot()).child(dot()))
        .child(v_flex().gap(px(3.0)).child(dot()).child(dot()).child(dot()))
}

/// One row: the handle, its place, the provider's logo and name, the model,
/// and "In use" on the model the last reply ran on.
fn model_row(m: &ModelOption, in_use: bool, place: usize) -> Div {
    h_flex()
        .h(px(ROW_HEIGHT))
        .gap(px(10.0))
        .child(grip())
        .when(place > 0, |d| {
            d.child(
                div()
                    .w(px(14.0))
                    .flex_none()
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .child(place.to_string()),
            )
        })
        .child(super::usage_panel::logo(&m.provider))
        .child(div().flex_none().text_size(px(13.0)).child(m.provider_name.clone()))
        .child(
            div()
                .flex_1()
                .min_w_0()
                .truncate()
                .text_size(px(12.0))
                .text_color(c("f_muted"))
                .child(m.model_name.clone()),
        )
        .when(in_use, |d| {
            d.child(
                h_flex()
                    .flex_none()
                    .gap(px(5.0))
                    .h(px(22.0))
                    .px(px(8.0))
                    .rounded_full()
                    .bg(c("ok").opacity(0.12))
                    .child(div().size(px(6.0)).rounded_full().bg(c("ok")))
                    .child(div().text_size(px(11.5)).text_color(c("ok")).child(t("model_in_use"))),
            )
        })
}

impl FennecWindow {
    /// Reads the list when Settings opens.
    pub(crate) fn load_model_order(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let scope = self.board_scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move {
                    match scope {
                        Some(scope) => scope.run(fetch),
                        None => fetch(),
                    }
                })
                .await;
            let _ = this.update(cx, |this, cx| {
                match result {
                    Ok(view) => {
                        this.model_order.view = Some(view);
                        this.model_order.failed = false;
                    }
                    Err(error) => {
                        tracing::warn!("model order: {error}");
                        this.model_order.failed = this.model_order.view.is_none();
                    }
                }
                cx.notify();
            });
        }));
    }

    fn hover_model_slot(&mut self, event: &DragMoveEvent<ModelDrag>, cx: &mut Context<Self>) {
        if !event.bounds.contains(&event.event.position) {
            return;
        }
        let drag = event.drag(cx).option.provider.clone();
        let count = self.model_order.view.as_ref().map_or(0, |v| v.models.len());
        let y = f32::from(event.event.position.y - event.bounds.top());
        let slot = ((y - LIST_PAD).max(0.0) / ROW_HEIGHT).floor() as usize;
        let next = Some((drag, slot.min(count.saturating_sub(1))));
        if self.model_order.hover != next {
            self.model_order.hover = next;
            cx.notify();
        }
    }

    /// A row dropped outside the list stays where it was.
    pub(super) fn cancel_model_drag(&mut self, cx: &mut Context<Self>) {
        if self.model_order.hover.take().is_some() {
            cx.notify();
        }
    }

    fn drop_model(&mut self, drag: &ModelDrag, window: &mut Window, cx: &mut Context<Self>) {
        let Some((id, slot)) = self.model_order.hover.take().filter(|(id, _)| id == &drag.option.provider) else {
            return;
        };
        let Some(view) = &self.model_order.view else { return };
        let ids: Vec<String> = shown(view, self.model_order.pending.as_ref()).into_iter().map(|m| m.provider).collect();
        let order = moved(ids.clone(), &id, slot);
        cx.notify();
        if order == ids {
            return;
        }
        self.model_order.pending = Some(order.clone());
        if crate::preview::active() {
            return;
        }
        let scope = self.board_scope.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let sent = order.clone();
            let result = cx
                .background_spawn(async move {
                    match scope {
                        Some(scope) => scope.run(|| save(&sent)),
                        None => save(&sent),
                    }
                })
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.model_order.pending.as_ref() != Some(&order) {
                    return;
                }
                this.model_order.pending = None;
                match result {
                    Ok(view) => this.model_order.view = Some(view),
                    Err(error) => {
                        tracing::warn!("model order: {error}");
                        this.say(t("try_again"), cx);
                    }
                }
                cx.notify();
            });
        }));
    }

    /// The Settings section: its title, a line on what the order does, and
    /// the list.
    pub(crate) fn model_order_section(&self, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let title = div()
            .mt(px(8.0))
            .text_size(px(13.0))
            .font_weight(FontWeight::MEDIUM)
            .child(t("model_order"))
            .into_any_element();
        let detail = div()
            .mt(px(-8.0))
            .text_size(px(12.0))
            .text_color(c("f_muted"))
            .child(t("model_order_detail"))
            .into_any_element();
        let card = || {
            v_flex()
                .id("model-order-list")
                .px(px(14.0))
                .py(px(LIST_PAD))
                .bg(c("f_card"))
                .rounded(px(11.0))
                .border_1()
                .border_color(c("f_line"))
        };
        let note = |text: SharedString| {
            card().child(h_flex().h(px(ROW_HEIGHT)).text_size(px(13.0)).text_color(c("f_muted")).child(text)).into_any_element()
        };
        let Some(view) = &self.model_order.view else {
            let text = if self.model_order.failed { t("model_order_unavailable") } else { t("loading") };
            return vec![title, detail, note(text.into())];
        };
        if view.models.is_empty() {
            // FEN-983: an empty list is not a failed read; the account has no
            // agent signed in yet, so say what to do (same copy as the channel).
            return vec![title, detail, card().child(
                h_flex()
                    .min_h(px(ROW_HEIGHT))
                    .flex_wrap()
                    .gap(px(8.0))
                    .text_size(px(13.0))
                    .text_color(c("f_muted"))
                    .child(t("channel_sign_in_agent_hint"))
                    .child(secondary_button("model-order-sign-in", t("channel_open_menubar"), false)
                        .on_click(|_, _, _| super::main_channel::readiness::open_menubar_panel(None))),
            ).into_any_element()];
        }
        let mut models = shown(view, self.model_order.pending.as_ref());
        let dragging = self.model_order.hover.clone().filter(|_| cx.has_active_drag());
        if let Some((id, slot)) = &dragging {
            let order = moved(models.iter().map(|m| m.provider.clone()).collect(), id, *slot);
            models.sort_by_key(|m| order.iter().position(|p| p == &m.provider).unwrap_or(usize::MAX));
        }
        // The settings column is at most 760 wide, less its padding.
        let width = 760.0 - 2.0 * 28.0 - 2.0 * 14.0;
        let rows = models.into_iter().enumerate().map(|(i, m)| {
            let ghost = dragging.as_ref().is_some_and(|(id, _)| id == &m.provider);
            let in_use = !view.in_use.model.is_empty() && view.in_use.model == m.model;
            let drag = ModelDrag { option: m.clone(), in_use, width };
            model_row(&m, in_use, i + 1)
                .id(SharedString::from(format!("model-order-{}", m.provider)))
                .mx(px(-8.0))
                .px(px(8.0))
                .rounded(px(8.0))
                .cursor_grab()
                .when(i > 0, |r| r.sep_t())
                .hover(|s| s.bg(c("f_line").opacity(0.5)))
                // Pressed, ready to drag: one step past hover.
                .active(|s| s.bg(ui::press_bg()))
                .when(ghost, |d| d.opacity(0.3))
                .on_drag(drag, |drag, _, _, cx| cx.new(|_| drag.clone()))
                .into_any_element()
        });
        let list = card()
            .on_drag_move::<ModelDrag>(cx.listener(|this, event: &DragMoveEvent<ModelDrag>, _, cx| {
                this.hover_model_slot(event, cx)
            }))
            .on_drop(cx.listener(|this, drag: &ModelDrag, window, cx| {
                cx.stop_propagation();
                this.drop_model(drag, window, cx)
            }))
            .children(rows)
            .into_any_element();
        vec![title, detail, list]
    }
}

#[cfg(test)]
mod tests {
    use super::{ModelOption, View, moved, shown};

    fn option(provider: &str) -> ModelOption {
        ModelOption { provider: provider.into(), provider_name: provider.into(), model: format!("{provider}/m"), model_name: "M".into() }
    }

    #[test]
    fn a_drop_moves_one_row() {
        let ids = vec!["claude".to_string(), "codex".into(), "cursor".into()];
        assert_eq!(moved(ids.clone(), "cursor", 0), ["cursor", "claude", "codex"]);
        assert_eq!(moved(ids.clone(), "claude", 2), ["codex", "cursor", "claude"]);
        assert_eq!(moved(ids.clone(), "codex", 9), ["claude", "cursor", "codex"]);
        assert_eq!(moved(ids, "zai", 0), ["claude", "codex", "cursor"]);
    }

    #[test]
    fn the_dropped_order_shows_until_saved() {
        let view = View { models: vec![option("claude"), option("codex"), option("cursor")], ..Default::default() };
        let names = |p: Option<&Vec<String>>| shown(&view, p).into_iter().map(|m| m.provider).collect::<Vec<_>>();
        assert_eq!(names(None), ["claude", "codex", "cursor"]);
        let pending = vec!["codex".to_string(), "claude".into()];
        // A provider the dropped order doesn't name goes last.
        assert_eq!(names(Some(&pending)), ["codex", "claude", "cursor"]);
    }

    #[test]
    fn reads_the_board_answer() {
        let answer = r#"{"models": [{"provider": "codex", "provider_name": "Codex", "model": "codex/gpt-6-astra", "model_name": "GPT-6-Astra"}],
            "in_use": {"model": "codex/gpt-6-astra", "why": "first in the model order", "at": "2026-12-03T01:00:00Z"}, "custom": true}"#;
        let view: View = serde_json::from_str(answer).unwrap();
        assert_eq!(view.models[0].provider_name, "Codex");
        assert_eq!(view.in_use.model, "codex/gpt-6-astra");
    }
}
