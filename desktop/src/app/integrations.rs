//! FEN-555: the Integrations tab beside a channel lists the external services
//! connected to this account. Icons are agent-drawn monochrome line SVGs (the
//! same rules as Routines). Adding an integration fills a localized prompt
//! template into the main channel composer without sending it.
use super::*;
use crate::board::{IntegrationRoutineView, IntegrationView};
use crate::ui::{self, c};
use gpui::{ImageSource, ObjectFit, RenderImage};

const SLOT: f32 = super::CARD_SLOT;
const SLOT_GAP: f32 = 8.0;
const ICON_ALPHA: f32 = 0.68;

pub(crate) struct IntegrationModal {
    pub id: String,
    pub backdrop: Option<Arc<RenderImage>>,
}

impl FennecWindow {
    /// Prefetches integrations once and refreshes while the Integrations tab or
    /// modal is open (every 9 s).
    pub(super) fn follow_integrations(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let mut round = 0u64;
            let mut prefetched = false;
            loop {
                let Ok((shown, open)) = this.update(cx, |this, _| {
                    (this.side_tab == SideTab::Integrations && !this.side_hidden, this.integration_modal.is_some())
                }) else {
                    return;
                };
                let alive = this.update(cx, |this, cx| {
                    let first = !prefetched && this.integrations.is_none();
                    if first || (shown || open) && round % 3 == 0 {
                        prefetched = true;
                        this.fetch_integrations(cx);
                    }
                });
                if alive.is_err() {
                    return;
                }
                round += 1;
                cx.background_executor().timer(Duration::from_secs(3)).await;
            }
        }));
    }

    pub(super) fn integrations_tab_opened(&mut self, cx: &mut Context<Self>) {
        self.fetch_integrations(cx);
    }

    pub(super) fn fetch_integrations(&mut self, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else {
            return;
        };
        if self.integrations_loading {
            return;
        }
        self.integrations_loading = true;
        self._tasks.push(cx.spawn(async move |this, cx| {
            let result = cx.background_spawn(async move { scope.run(board::integrations) }).await;
            let _ = this.update(cx, |this, cx| {
                this.integrations_loading = false;
                match result {
                    Ok(res) => {
                        this.load_failed.remove("integrations");
                        this.integrations = Some(res.integrations);
                    }
                    Err(e) => {
                        tracing::warn!("integrations: {e:#}");
                        this.load_failed.insert("integrations".into());
                    }
                }
                cx.notify();
            });
        }));
    }

    pub(super) fn integrations_view(&self, cx: &mut Context<Self>) -> AnyElement {
        let content = self.integrations.as_ref().map(|items| self.integrations_list(items, cx));
        v_flex()
            .w_full()
            .child(skeleton::reveal(
                "integrations-reveal",
                content,
                self.load_failed.contains("integrations"),
                || skeleton::pulse("integrations-skeleton", "background", skeleton::ingestions()).into_any_element(),
                || skeleton::ingestions().into_any_element(),
            ))
            .into_any_element()
    }

    fn integrations_list(&self, items: &[IntegrationView], cx: &mut Context<Self>) -> AnyElement {
        let add_button = secondary_button("integration-add", t("integration_add"), false)
            .debug_selector(|| "integration-add".into())
            .on_click(cx.listener(|this, _, window, cx| this.compose_add_integration(window, cx)));

        // FEN-555: minimal empty state — no subtitle, no example buttons, only the add button.
        if items.is_empty() {
            return v_flex()
                .debug_selector(|| "integrations-empty".into())
                .w_full()
                .pt(px(super::SIDE_LIST_TOP + 12.0))
                .px(px(11.0))
                .items_start()
                .child(add_button)
                .into_any_element();
        }

        let count = items.len();
        let rows: Vec<_> = items
            .iter()
            .enumerate()
            .map(|(index, item)| {
                let id = item.id.clone();
                let row = h_flex()
                    .id(SharedString::from(format!("integration-{}", item.id)))
                    .debug_selector({
                        let id = item.id.clone();
                        move || format!("integration-card-{id}")
                    })
                    .w_full()
                    .px(px(11.0))
                    .py(px(7.0))
                    .gap(px(SLOT_GAP))
                    .rounded(px(9.0))
                    .cursor_pointer()
                    .hover(|s| s.bg(c("f_line")))
                    .active(|s| s.bg(ui::press_bg()))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.open_integration(id.clone(), window, cx);
                    }))
                    .child(
                        h_flex()
                            .debug_selector({
                                let id = item.id.clone();
                                move || format!("integration-icon-{id}")
                            })
                            .w(px(SLOT))
                            .flex_none()
                            .justify_center()
                            .child(ui::watcher_icon(&item.icon, "integration-default", 16.0, c("f_text").opacity(ICON_ALPHA))),
                    )
                    .child(
                        v_flex()
                            .flex_1()
                            .min_w_0()
                            .gap(px(1.0))
                            .child(
                                div()
                                    .h(px(super::CARD_TITLE_LINE))
                                    .line_height(px(super::CARD_TITLE_LINE))
                                    .truncate()
                                    .text_size(px(13.5))
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(c("f_text"))
                                    .child(item.title.clone()),
                            )
                            .when(!item.description.is_empty(), |d| {
                                d.child(
                                    div()
                                        .truncate()
                                        .text_size(px(12.0))
                                        .line_height(px(17.0))
                                        .text_color(c("f_muted"))
                                        .child(item.description.clone()),
                                )
                            }),
                    );
                v_flex().w_full().child(row).when(index + 1 < count, |d| d.child(Self::card_hairline()))
            })
            .collect();

        v_flex()
            .debug_selector(|| "integrations-list".into())
            .w_full()
            .pt(px(super::SIDE_LIST_TOP))
            .children(rows)
            .child(h_flex().px(px(11.0)).pt(px(12.0)).child(add_button))
            .into_any_element()
    }

    /// FEN-555: fills a localized prompt template into the main channel composer
    /// without sending it, so the user only adds what service to connect.
    pub(crate) fn compose_add_integration(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.close_integration_modal(cx);
        let prompt = t("integration_add_prompt");
        self.prefill_main_composer(prompt, window, cx);
    }

    fn compose_edit_integration(&mut self, name: String, window: &mut Window, cx: &mut Context<Self>) {
        self.close_integration_modal(cx);
        let prompt = tf("integration_edit_prompt", &[("name", &name)]);
        self.prefill_main_composer(prompt, window, cx);
    }

    fn prefill_main_composer(&mut self, prompt: String, window: &mut Window, cx: &mut Context<Self>) {
        self.main.input.update(cx, |input, cx| {
            let existing = input.value().to_string();
            input.set_value(if existing.trim().is_empty() { prompt } else { format!("{existing}\n{prompt}") }, window, cx);
        });
        self.main.input.read(cx).focus_handle(cx).focus(window, cx);
        cx.notify();
    }

    pub(crate) fn open_integration(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        self.close_session_modal(window, cx);
        self.close_ingestion_modal(cx);
        self.context_menu = None;
        let frame = window.render_to_image().ok();
        self.integration_modal = Some(IntegrationModal { id: id.clone(), backdrop: None });
        self.fetch_integrations(cx);
        if let Some(frame) = frame {
            self._tasks.push(cx.spawn(async move |this, cx| {
                let image = cx.background_spawn(async move { session_modal::blurred(frame) }).await;
                let _ = this.update(cx, |this, cx| {
                    if let Some(m) = this.integration_modal.as_mut().filter(|m| m.id == id) {
                        m.backdrop = image;
                        cx.notify();
                    }
                });
            }));
        }
        self.focus.focus(window, cx);
        cx.notify();
    }

    pub(super) fn close_integration_modal(&mut self, cx: &mut Context<Self>) -> bool {
        if self.integration_modal.take().is_none() {
            return false;
        }
        cx.notify();
        true
    }

    pub(super) fn integration_modal_view(&mut self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let m = self.integration_modal.as_ref()?;
        let id = m.id.clone();
        let backdrop = m.backdrop.clone();
        let item = self.integrations.as_ref().and_then(|list| list.iter().find(|x| x.id == id)).cloned();

        let title = item.as_ref().map(|x| x.title.clone()).unwrap_or_else(|| id.clone());
        let icon = item.as_ref().map(|x| x.icon.as_str()).unwrap_or("");
        let header = h_flex()
            .h(px(44.0))
            .flex_none()
            .pl(px(14.0))
            .pr(px(8.0))
            .gap(px(8.0))
            .rounded_t(px(session_modal::INNER_RADIUS))
            .bg(c("f_bg"))
            .sep_b()
            .child(ui::watcher_icon(icon, "integration-default", 16.0, c("f_text").opacity(ICON_ALPHA)))
            .child(
                div()
                    .min_w_0()
                    .flex_1()
                    .truncate()
                    .text_size(px(13.5))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(c("f_text"))
                    .child(title.clone()),
            )
            .child(
                ui::icon_button("integration-modal-close", "close").on_click(cx.listener(|this, _, _, cx| {
                    this.close_integration_modal(cx);
                })),
            );

        let body = if let Some(item) = item {
            let (status_key, status_color) = integration_status_display(&item.status);
            let routines: Vec<AnyElement> = item
                .routine_views
                .iter()
                .map(|rv| self.integration_routine_row(rv, cx))
                .collect();
            let edit_name = item.title.clone();
            v_flex()
                .id("integration-modal-body")
                .flex_1()
                .min_h_0()
                .overflow_y_scroll()
                .p(px(16.0))
                .gap(px(16.0))
                .when(!item.description.is_empty(), |d| {
                    d.child(div().text_size(px(13.0)).line_height(px(19.0)).text_color(c("f_muted")).child(item.description.clone()))
                })
                .child(
                    v_flex()
                        .gap(px(4.0))
                        .child(div().text_size(px(11.5)).font_weight(FontWeight::MEDIUM).text_color(c("f_muted")).child(t("integration_status")))
                        .child(
                            div()
                                .debug_selector(|| "integration-detail-status".into())
                                .text_size(px(13.5))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(c(status_color))
                                .child(t(status_key)),
                        )
                        .when(!item.status_text.is_empty(), |d| {
                            d.child(div().text_size(px(12.5)).line_height(px(18.0)).text_color(c("f_muted")).child(item.status_text.clone()))
                        }),
                )
                .child(
                    v_flex()
                        .gap(px(6.0))
                        .child(div().text_size(px(11.5)).font_weight(FontWeight::MEDIUM).text_color(c("f_muted")).child(t("integration_routines")))
                        .when(routines.is_empty(), |d| {
                            d.child(div().text_size(px(13.0)).text_color(c("f_muted")).child(t("integration_routines_none")))
                        })
                        .children(routines),
                )
                .child(
                    h_flex().pt(px(4.0)).child(
                        secondary_button("integration-edit", t("integration_edit"), false)
                            .debug_selector(|| "integration-edit".into())
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.compose_edit_integration(edit_name.clone(), window, cx);
                            })),
                    ),
                )
                .into_any_element()
        } else {
            div().p(px(16.0)).text_size(px(13.0)).text_color(c("f_muted")).child(t("loading")).into_any_element()
        };

        let panel = v_flex()
            .id("integration-modal")
            .debug_selector(|| "integration-modal".into())
            .w(px(460.0))
            .max_w(relative(0.88))
            .max_h(relative(0.76))
            .rounded(px(session_modal::RADIUS))
            .overflow_hidden()
            .border_1()
            .border_color(c("f_line"))
            .bg(c("background"))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(header)
            .child(body);

        let scrim = div()
            .id("integration-modal-backdrop")
            .absolute()
            .inset_0()
            .occlude()
            .flex()
            .items_center()
            .justify_center()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, _, _, cx| {
                    this.close_integration_modal(cx);
                }),
            )
            .when_some(backdrop, |d, image| {
                d.child(img(ImageSource::Render(image)).object_fit(ObjectFit::Cover).absolute().inset_0().size_full())
            })
            .child(motion::backdrop("integration-scrim-in", div().absolute().inset_0().bg(hsla(0.0, 0.0, 0.0, 0.35))))
            .child(motion::dialog("integration-card-in", panel));

        Some(scrim.into_any_element())
    }

    fn integration_routine_row(&self, rv: &IntegrationRoutineView, cx: &mut Context<Self>) -> AnyElement {
        let project = rv.project.clone();
        let name = rv.name.clone();
        let title = if rv.title.is_empty() { rv.name.clone() } else { rv.title.clone() };
        h_flex()
            .id(SharedString::from(format!("integration-routine-{}-{}", rv.project, rv.name)))
            .debug_selector({
                let n = rv.name.clone();
                move || format!("integration-routine-{n}")
            })
            .w_full()
            .px(px(10.0))
            .py(px(7.0))
            .gap(px(SLOT_GAP))
            .rounded(px(8.0))
            .cursor_pointer()
            .hover(|s| s.bg(c("f_line")))
            .active(|s| s.bg(ui::press_bg()))
            .on_click(cx.listener(move |this, _, window, cx| {
                this.close_integration_modal(cx);
                this.open_ingestion(project.clone(), name.clone(), window, cx);
            }))
            .child(
                h_flex()
                    .w(px(SLOT))
                    .flex_none()
                    .justify_center()
                    .child(ui::watcher_icon(&rv.icon, "watcher-default", 15.0, c("f_text").opacity(ICON_ALPHA))),
            )
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(1.0))
                    .child(
                        div()
                            .truncate()
                            .text_size(px(13.0))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(c(if rv.state == "retired" { "f_muted" } else { "f_text" }))
                            .child(title),
                    )
                    .when(!rv.summary.is_empty(), |d| {
                        d.child(div().truncate().text_size(px(12.0)).text_color(c("f_muted")).child(rv.summary.clone()))
                    }),
            )
            .into_any_element()
    }
}

pub(crate) fn integration_status_display(status: &str) -> (&'static str, &'static str) {
    match status {
        "connected" => ("integration_status_connected", "ok"),
        "reauth" => ("integration_status_reauth", "working"),
        "error" => ("integration_status_error", "danger"),
        _ => ("integration_status_disconnected", "f_muted"),
    }
}
