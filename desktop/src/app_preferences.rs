//! Preferences owned by the native desktop, independent of the menu bar.
use crate::app::{FennecWindow, Route};
use crate::i18n::t;
use crate::ui::{self, Hairline as _, c};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_base::{h_flex, v_flex};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

/// The sidebar's default width (`rail::RAIL_WIDTH`). FEN-378: Grok Bot's
/// 280, then 320 at the user's request ("默认宽度可以再加40").
pub(crate) const RAIL_DEFAULT: u16 = 320;

#[derive(Clone, Deserialize, Serialize)]
#[serde(default)]
pub struct Preferences {
    pub revision: u64,
    pub theme: String,
    pub language: String,
    pub font_size: u16,
    pub padding_x: u16,
    pub padding_y: u16,
    pub sidebar_width: u16,
    /// The queue's request list; 0 follows the window (a third of it, so list:thread is 1:2).
    pub queue_width: u16,
    /// The sidebar, dragged wider or narrower (FEN-304); 0 is the default width.
    pub rail_width: u16,
    /// The default width `rail_width` was dragged from. FEN-378: a width
    /// saved against an older default is dropped once (the daemon does the
    /// same), so the current default shows.
    pub rail_default: u16,
}
impl Default for Preferences {
    fn default() -> Self {
        Self {
            revision: 0,
            theme: "dark".into(),
            language: "system".into(),
            font_size: 14,
            padding_x: 0,
            padding_y: 0,
            sidebar_width: 252,
            queue_width: 0,
            rail_width: 0,
            rail_default: RAIL_DEFAULT,
        }
    }
}
#[derive(Default)]
pub struct State {
    pub value: Preferences,
    pub previous: Option<Route>,
    pub saving: bool,
    /// Settings → Export logs: busy while the daemon builds the archive.
    pub exporting_logs: bool,
    /// What the export row says after the save panel closes.
    pub log_export_status: Option<String>,
    /// `account.billing` (balance, Fennec plan, hours left), read when
    /// Settings opens.
    pub billing: Option<Value>,
    /// The Runta dashboard, where plans are chosen and changed.
    pub dashboard_url: Option<String>,
    /// FEN-318: the signed-in account's name (`account.profile`), shown at
    /// the sidebar's foot; the Mac's user name until it is read.
    pub profile_name: Option<String>,
}
impl State {
    /// Keeps the last billing when a later read fails (offline, daemon
    /// restarting), so the plan label does not blink away.
    pub fn set_billing(&mut self, billing: Option<Value>, dashboard: Option<String>) {
        if billing.is_some() {
            self.billing = billing;
        }
        if dashboard.is_some() {
            self.dashboard_url = dashboard;
        }
    }
    pub fn load() -> Self {
        let value = std::env::var_os("HOME")
            .and_then(|home| {
                std::fs::read(
                    std::path::PathBuf::from(home).join(".config/fennec/desktop-settings.json"),
                )
                .ok()
            })
            .and_then(|bytes| serde_json::from_slice::<Value>(&bytes).ok())
            .and_then(|mut v| {
                if let Some(o) = v.as_object_mut()
                    && o.get("rail_default").and_then(Value::as_u64) != Some(RAIL_DEFAULT as u64)
                {
                    o.insert("rail_width".into(), json!(0));
                    o.insert("rail_default".into(), json!(RAIL_DEFAULT));
                }
                serde_json::from_value::<Preferences>(v).ok()
            })
            .filter(|p| {
                ["system", "light", "dark"].contains(&p.theme.as_str())
                    && ["system", "en-US", "zh-CN"].contains(&p.language.as_str())
                    && (8..=32).contains(&p.font_size)
                    && p.padding_x <= 32
                    && p.padding_y <= 32
                    && (180..=480).contains(&p.sidebar_width)
                    && (p.queue_width == 0 || (240..=720).contains(&p.queue_width))
                    && (p.rail_width == 0 || (240..=400).contains(&p.rail_width))
            })
            .unwrap_or_default();
        Self {
            value,
            ..Default::default()
        }
    }
}
impl FennecWindow {
    pub(crate) fn apply_desktop_preferences(
        &mut self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let p = &self.app_preferences.value;
        // FEN-187: give AppKit the chosen theme too. Otherwise a dark Fennec
        // theme on a light Mac keeps a light NSWindow, whose inactive traffic
        // lights are drawn dark (black dots on the dark title bar) instead of gray.
        cx.set_window_appearance(match p.theme.as_str() {
            "dark" => Some(WindowAppearance::Dark),
            "light" => Some(WindowAppearance::Light),
            _ => None,
        });
        let mut settings = (*crate::settings::get()).clone();
        settings.dark = match p.theme.as_str() {
            "dark" => true,
            "light" => false,
            _ => matches!(
                window.appearance(),
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            ),
        };
        settings.font_size = f32::from(p.font_size);
        settings.terminal_padding = [f32::from(p.padding_x), f32::from(p.padding_y)];
        crate::settings::set(settings);
        let old_language = crate::i18n::language();
        crate::i18n::set_language(&p.language);
        if old_language != crate::i18n::language() {
            self.settings = Default::default();
        }
        self.search
            .update(cx, |s, cx| s.set_placeholder(t("search"), window, cx));
        self.main
            .input
            .update(cx, |s, cx| s.set_placeholder(t("main_placeholder"), window, cx));
        for term in self.terms.values() {
            term.read(cx).refresh_theme();
        }
        cx.notify();
    }
    fn change_desktop_preferences(
        &mut self,
        mut change: Value,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if self.app_preferences.saving || crate::preview::active() {
            return;
        }
        change["expected_revision"] = json!(self.app_preferences.value.revision);
        self.app_preferences.saving = true;
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move {
                    crate::control::call("desktop.settings.set", change)
                        .or_else(|_| crate::control::call("desktop.settings.get", json!({})))
                        .and_then(|v| Ok(serde_json::from_value::<Preferences>(v)?))
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.app_preferences.saving = false;
                match result {
                    Ok(mut value) => {
                        if this.column_resize_busy() {
                            value.queue_width = this.app_preferences.value.queue_width;
                        }
                        if this.rail_resize_busy() {
                            value.rail_width = this.app_preferences.value.rail_width;
                        }
                        this.app_preferences.value = value;
                        this.apply_desktop_preferences(window, cx);
                    }
                    Err(_) => this.say(t("try_again"), cx),
                };
                cx.notify();
            });
        }));
    }
    /// Reads the account's billing and plan for Settings › Billing & plan.
    pub(crate) fn load_billing(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if crate::preview::active() {
            return;
        }
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let (billing, dashboard) = cx.background_spawn(async move { fetch_billing() }).await;
            let _ = this.update(cx, |this, cx| {
                this.app_preferences.set_billing(billing, dashboard);
                cx.notify();
            });
        }));
    }

    /// FEN-246: keeps billing fresh for the title bar's plan label, reading it
    /// at start and then every ten minutes.
    pub(crate) fn follow_billing(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let (billing, dashboard) = cx.background_spawn(async move { fetch_billing() }).await;
                let name = cx.background_spawn(async move { fetch_profile_name() }).await;
                let updated = this.update(cx, |this, cx| {
                    this.app_preferences.set_billing(billing, dashboard);
                    if name.is_some() {
                        this.app_preferences.profile_name = name;
                    }
                    cx.notify();
                });
                if updated.is_err() {
                    break;
                }
                cx.background_executor().timer(std::time::Duration::from_secs(600)).await;
            }
        }));
    }

    /// FEN-246: the title bar's plan label (Starter, Pro, Pay as you go or
    /// Out of credits). It opens Settings › Billing & plan. Nothing is shown
    /// until billing loads, or where Runta has no plans.
    pub(crate) fn plan_chip(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let (label, kind) = plan_chip_label(self.app_preferences.billing.as_ref()?)?;
        let (bg, fg, border) = match kind {
            ChipKind::Plan => (c("orange").opacity(0.16), c("f_text"), c("orange").opacity(0.35)),
            ChipKind::PayAsYouGo => (gpui::transparent_black(), c("f_muted"), c("f_line")),
            ChipKind::OutOfCredits => (gpui::transparent_black(), c("bug"), c("bug").opacity(0.5)),
        };
        Some(
            div()
                .id("titlebar-plan")
                .debug_selector(|| "titlebar-plan".into())
                .flex_none()
                .h(px(22.0))
                .px(px(9.0))
                .flex()
                .items_center()
                .rounded(px(11.0))
                .border_1()
                .border_color(border)
                .bg(bg)
                .text_color(fg)
                .text_size(px(11.5))
                .hover(|s| s.opacity(0.9))
                .active(|s| s.opacity(0.8))
                .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                .on_click(cx.listener(|this, _, window, cx| this.open_app_settings(window, cx)))
                .child(label)
                .into_any_element(),
        )
    }

    /// Settings › Billing & plan: the plan, the hours left this month and the
    /// balance, with a link to the Runta billing page. Nothing is shown until
    /// billing loads, or when the account cannot read billing.
    fn billing_section(&self) -> Option<AnyElement> {
        let billing = self.app_preferences.billing.as_ref()?;
        if billing["web_only"] == true || billing["reauth_required"] == true || billing["offline"] == true {
            return None;
        }
        let plan = billing["plan"].as_str();
        let plan_name = |plan: &str| match plan {
            "starter" => Some(t("plan_starter")),
            "pro" => Some(t("plan_pro")),
            _ => None,
        };
        let row = |label: String, value: AnyElement| {
            h_flex()
                .min_h(px(44.0))
                .gap(px(14.0))
                .child(div().flex_1().text_size(px(13.0)).child(label))
                .child(value)
        };
        let muted = |text: String| {
            div()
                .text_size(px(12.5))
                .text_color(c("f_muted"))
                .child(text)
                .into_any_element()
        };
        let mut rows: Vec<Div> = Vec::new();
        let badge = plan
            .and_then(plan_name)
            .unwrap_or_else(|| t("pay_as_you_go"));
        rows.push(row(
            t("plan_label"),
            div()
                .px(px(9.0))
                .py(px(2.0))
                .rounded(px(10.0))
                .bg(c("f_line"))
                .text_size(px(12.0))
                .child(badge)
                .into_any_element(),
        ));
        if let Some(cents) = billing["balance"].as_i64() {
            rows.push(row(
                t("available_balance"),
                muted(format!("${}.{:02}", cents / 100, (cents % 100).abs())),
            ));
        }
        if plan.is_some_and(|p| !p.is_empty()) {
            let date = billing["plan_period_end"]
                .as_str()
                .and_then(|d| chrono::DateTime::parse_from_rfc3339(d).ok())
                .map(|d| d.format("%Y-%m-%d").to_string());
            if let Some(date) = date {
                let status = if let Some(next) = billing["plan_next"].as_str().and_then(plan_name) {
                    t("plan_changes_on").replace("{plan}", &next).replace("{date}", &date)
                } else if billing["plan_cancel_at_period_end"] == true {
                    t("plan_ends_on").replace("{date}", &date)
                } else {
                    t("plan_renews_on").replace("{date}", &date)
                };
                rows.push(row(t("plan_status"), muted(status)));
            }
            for allowance in billing["plan_allowances"].as_array().into_iter().flatten() {
                let label = match allowance["resource"].as_str() {
                    Some("cpu") => "CPU".to_owned(),
                    Some("memory") => t("memory"),
                    Some("storage") => t("disk"),
                    _ => continue,
                };
                let number = |key: &str| {
                    allowance[key]
                        .as_str()
                        .and_then(|v| v.parse::<f64>().ok())
                        .unwrap_or(0.0)
                };
                let (left, included) = (number("remaining").max(0.0), number("included"));
                let unit = allowance["unit"].as_str().unwrap_or("");
                let share = if included > 0.0 { (left / included).clamp(0.0, 1.0) } else { 0.0 };
                rows.push(row(
                    label,
                    v_flex()
                        .w(px(220.0))
                        .gap(px(5.0))
                        .child(
                            div()
                                .text_size(px(12.5))
                                .text_color(c("f_muted"))
                                .child(format!("{} / {} {unit}", group(left), group(included))),
                        )
                        .child(
                            div()
                                .h(px(4.0))
                                .w_full()
                                .rounded(px(2.0))
                                .bg(c("f_line"))
                                .child(div().h_full().w(relative(share as f32)).rounded(px(2.0)).bg(c("orange"))),
                        )
                        .into_any_element(),
                ));
            }
        }
        let has_plan = plan.is_some_and(|p| !p.is_empty());
        if plan.is_some() {
            let url = self.app_preferences.dashboard_url.clone();
            rows.push(row(
                t(if has_plan { "plan_change_hint" } else { "plan_offer" }),
                div()
                    .id("billing-plan-action")
                    .h(px(28.0))
                    .px(px(12.0))
                    .rounded(px(7.0))
                    .border_1()
                    .border_color(c("f_field"))
                    .flex()
                    .items_center()
                    .text_size(px(12.5))
                    .opacity(if url.is_some() { 1.0 } else { 0.45 })
                    .when(url.is_some(), |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                    .on_click(move |_, _, cx| {
                        if let Some(url) = &url {
                            cx.open_url(&format!("{}/billing", url.trim_end_matches('/')));
                        }
                    })
                    .child(t(if has_plan { "manage_plan" } else { "choose_plan" }))
                    .into_any_element(),
            ));
        }
        Some(
            v_flex()
                .gap(px(14.0))
                .child(
                    div()
                        .text_size(px(17.0))
                        .font_weight(FontWeight::MEDIUM)
                        .child(t("billing_plan")),
                )
                .child(
                    v_flex()
                        .px(px(14.0))
                        .py(px(4.0))
                        .bg(c("f_card"))
                        .rounded(px(11.0))
                        .border_1()
                        .border_color(c("f_line"))
                        .children(rows.into_iter().enumerate().map(|(i, r)| {
                            r.when(i > 0, |r| r.sep_t())
                        })),
                )
                .into_any_element(),
        )
    }

    fn export_logs(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.app_preferences.exporting_logs || crate::preview::active() {
            return;
        }
        self.app_preferences.exporting_logs = true;
        self.app_preferences.log_export_status = Some(t("export_logs_collecting"));
        cx.notify();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let exported = cx
                .background_spawn(async move { crate::control::call("logs.export", json!({})) })
                .await
                .ok()
                .and_then(|v| Some((v["path"].as_str()?.to_owned(), v["name"].as_str()?.to_owned())));
            let finish = |this: &mut FennecWindow, status: Option<String>, cx: &mut Context<FennecWindow>| {
                this.app_preferences.exporting_logs = false;
                this.app_preferences.log_export_status = status;
                cx.notify();
            };
            let Some((source, name)) = exported else {
                let _ = this.update(cx, |this, cx| finish(this, Some(t("export_logs_retry")), cx));
                return;
            };
            let downloads = std::env::var_os("HOME")
                .map(|home| std::path::PathBuf::from(home).join("Downloads"))
                .unwrap_or_default();
            let Ok(chosen) = this.update(cx, |_, cx| cx.prompt_for_new_path(&downloads, Some(&name))) else {
                return;
            };
            let Ok(Ok(Some(destination))) = chosen.await else {
                let _ = std::fs::remove_file(&source);
                let _ = this.update(cx, |this, cx| finish(this, None, cx));
                return;
            };
            let target = destination.clone();
            let moved = cx
                .background_spawn(async move {
                    let _ = std::fs::remove_file(&target);
                    std::fs::rename(&source, &target).or_else(|_| {
                        std::fs::copy(&source, &target)?;
                        std::fs::remove_file(&source)
                    })
                })
                .await;
            let _ = this.update(cx, |this, cx| match moved {
                Ok(()) => {
                    cx.reveal_path(&destination);
                    finish(this, Some(t("export_logs_saved")), cx);
                }
                Err(error) => {
                    tracing::warn!("log export: {error}");
                    finish(this, Some(t("export_logs_retry")), cx);
                }
            });
        }));
    }
    pub(crate) fn desktop_preferences_view(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let p = &self.app_preferences.value;
        let busy = self.app_preferences.saving;
        let choice = |id: &'static str, label: String, on: bool, change: Value| {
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
                .opacity(if busy { 0.55 } else { 1.0 })
                .when(!on && !busy, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.change_desktop_preferences(change.clone(), window, cx)
                }))
                .child(label)
        };
        let row = |label: String, control: AnyElement| {
            h_flex()
                .min_h(px(48.0))
                .gap(px(14.0))
                .child(div().flex_1().text_size(px(13.0)).child(label))
                .child(control)
        };
        let stepper = |key: &'static str, value: u16, min: u16, max: u16| {
            h_flex()
                .h(px(28.0))
                .rounded(px(7.0))
                .border_1()
                .border_color(c("f_field"))
                .overflow_hidden()
                .child(
                    div()
                        .id(SharedString::from(format!("{key}-less")))
                        .w(px(28.0))
                        .h_full()
                        .flex()
                        .items_center()
                        .justify_center()
                        .opacity(if value > min && !busy { 1.0 } else { 0.35 })
                        .when(value > min && !busy, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                        .on_click(cx.listener(move |this, _, window, cx| {
                            if value > min {
                                this.change_desktop_preferences(json!({(key):value-1}), window, cx);
                            }
                        }))
                        .child("−"),
                )
                .child(
                    div()
                        .w(px(36.0))
                        .flex()
                        .justify_center()
                        .text_size(px(13.0))
                        .child(value.to_string()),
                )
                .child(
                    div()
                        .id(SharedString::from(format!("{key}-more")))
                        .w(px(28.0))
                        .h_full()
                        .flex()
                        .items_center()
                        .justify_center()
                        .opacity(if value < max && !busy { 1.0 } else { 0.35 })
                        .when(value < max && !busy, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                        .on_click(cx.listener(move |this, _, window, cx| {
                            if value < max {
                                this.change_desktop_preferences(json!({(key):value+1}), window, cx);
                            }
                        }))
                        .child("+"),
                )
        };
        // Dividers go between rows only, so a card never ends in a stray line.
        let card = |rows: Vec<Div>| {
            v_flex()
                .px(px(14.0))
                .py(px(4.0))
                .bg(c("f_card"))
                .rounded(px(11.0))
                .border_1()
                .border_color(c("f_line"))
                .children(rows.into_iter().enumerate().map(|(i, r)| {
                    r.when(i > 0, |r| r.sep_t())
                }))
        };
        v_flex()
            .flex_1()
            .min_w_0()
            .h_full()
            .bg(c("background"))
            .child(
                h_flex()
                    .h(px(58.0))
                    .flex_none()
                    .px(px(18.0))
                    .gap(px(11.0))
                    .sep_b()
                    .on_mouse_down(MouseButton::Left, ui::drag_titlebar)
                    .pl(px(18.0))
                    .child(
                        ui::icon_button("settings-home", "back").on_click(cx.listener(
                            |this, _, window, cx| {
                                if let Some(route) = this.app_preferences.previous.clone() {
                                    this.go(route, window, cx);
                                } else {
                                    this.route = None;
                                    cx.notify();
                                }
                            },
                        )),
                    )
                    .child(
                        div()
                            .text_size(px(13.5))
                            .font_weight(FontWeight::MEDIUM)
                            .child(t("settings")),
                    ),
            )
            .child(
                div()
                    .id("desktop-settings-scroll")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .child(
                        v_flex()
                            .max_w(px(760.0))
                            .px(px(28.0))
                            .py(px(20.0))
                            .gap(px(14.0))
                            .children(self.billing_section())
                            .child(
                                div()
                                    .text_size(px(17.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("general")),
                            )
                            .child(
                                card(vec![
                                    row(
                                        t("app_appearance"),
                                        h_flex()
                                            .p(px(2.0))
                                            .gap(px(2.0))
                                            .rounded(px(8.0))
                                            .bg(c("f_line"))
                                            .child(choice(
                                                "theme-system",
                                                t("app_system"),
                                                p.theme == "system",
                                                json!({"theme":"system"}),
                                            ))
                                            .child(choice(
                                                "theme-light",
                                                t("app_light"),
                                                p.theme == "light",
                                                json!({"theme":"light"}),
                                            ))
                                            .child(choice(
                                                "theme-dark",
                                                t("app_dark"),
                                                p.theme == "dark",
                                                json!({"theme":"dark"}),
                                            ))
                                            .into_any_element(),
                                    ),
                                    row(
                                        t("app_language"),
                                        h_flex()
                                            .gap(px(2.0))
                                            .child(choice(
                                                "language-system",
                                                t("app_system"),
                                                p.language == "system",
                                                json!({"language":"system"}),
                                            ))
                                            .child(choice(
                                                "language-en",
                                                "English".into(),
                                                p.language == "en-US",
                                                json!({"language":"en-US"}),
                                            ))
                                            .child(choice(
                                                "language-zh",
                                                t("app_chinese"),
                                                p.language == "zh-CN",
                                                json!({"language":"zh-CN"}),
                                            ))
                                            .into_any_element(),
                                    ),
                                    row(
                                        t("app_font_size"),
                                        stepper("font_size", p.font_size, 8, 32).into_any_element(),
                                    ),
                                ]),
                            )
                            .child(
                                div()
                                    .mt(px(8.0))
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("app_padding")),
                            )
                            .child(
                                card(vec![
                                    row(
                                        t("app_horizontal"),
                                        stepper("padding_x", p.padding_x, 0, 32).into_any_element(),
                                    ),
                                    row(
                                        t("app_vertical"),
                                        stepper("padding_y", p.padding_y, 0, 32).into_any_element(),
                                    ),
                                ]),
                            )
                            .child(
                                div()
                                    .mt(px(8.0))
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("app_shortcuts")),
                            )
                            .child(
                                card(
                                    [
                                        ("tab.new", "new_tab"),
                                        ("tab.close", "close_tab"),
                                        ("tab.prev", "app_prev_tab"),
                                        ("tab.next", "app_next_tab"),
                                        ("mod.open:picker", "search"),
                                        ("app.knowledge", "knowledge"),
                                        ("app.settings", "settings"),
                                    ]
                                    .into_iter()
                                    .map(|(action, label)| {
                                        row(
                                            t(label),
                                            div()
                                                .text_size(px(12.0))
                                                .text_color(c("f_muted"))
                                                .child(crate::keys::shortcut(action))
                                                .into_any_element(),
                                        )
                                    })
                                    .collect(),
                                ),
                            )
                            .child(
                                div()
                                    .mt(px(8.0))
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("archive_section")),
                            )
                            .child(card(vec![
                                archive_row(
                                    "archive-export-row",
                                    t("archive_export"),
                                    t("archive_export_description"),
                                    crate::app_archive::Mode::Export,
                                    cx,
                                ),
                                archive_row(
                                    "archive-import-row",
                                    t("archive_import"),
                                    t("archive_import_description"),
                                    crate::app_archive::Mode::Import,
                                    cx,
                                ),
                            ]))
                            .child(
                                div()
                                    .mt(px(8.0))
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("app_troubleshooting")),
                            )
                            .child(card(vec![row(
                                t("export_logs_label"),
                                h_flex()
                                    .gap(px(10.0))
                                    .when_some(
                                        self.app_preferences.log_export_status.clone(),
                                        |d, status| {
                                            d.child(
                                                div()
                                                    .text_size(px(12.0))
                                                    .text_color(c("f_muted"))
                                                    .child(status),
                                            )
                                        },
                                    )
                                    .child(
                                        div()
                                            .id("export-logs")
                                            .h(px(28.0))
                                            .px(px(12.0))
                                            .rounded(px(7.0))
                                            .border_1()
                                            .border_color(c("f_field"))
                                            .flex()
                                            .items_center()
                                            .text_size(px(12.5))
                                            .opacity(if self.app_preferences.exporting_logs { 0.55 } else { 1.0 })
                                            .when(!self.app_preferences.exporting_logs, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
                                            .on_click(cx.listener(|this, _, window, cx| {
                                                this.export_logs(window, cx)
                                            }))
                                            .child(t("export_logs")),
                                    )
                                    .into_any_element(),
                            )])),
                    ),
            )
    }
}

/// A Settings › Cloud computer row that opens the export or import dialog.
fn archive_row(
    id: &'static str,
    label: String,
    description: String,
    mode: crate::app_archive::Mode,
    cx: &mut Context<FennecWindow>,
) -> Div {
    h_flex().child(
        h_flex()
            .id(id)
            .flex_1()
            .min_h(px(52.0))
            .py(px(8.0))
            .gap(px(14.0))
            .mx(px(-8.0))
            .px(px(8.0))
            .rounded(px(7.0))
            .cursor_pointer()
            .hover(|s| s.bg(c("f_expanded")))
            .active(|s| s.bg(c("f_field")))
            .on_click(cx.listener(move |this, _, window, cx| this.open_archive(mode, window, cx)))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap(px(2.0))
                    .child(div().text_size(px(13.0)).child(label))
                    .child(div().text_size(px(11.5)).text_color(c("f_muted")).child(description)),
            )
            .child(ui::icon("forward", 13.0, c("f_muted"))),
    )
}

/// 12345.6 → "12,346": whole hours with thousands separators.
fn group(value: f64) -> String {
    let digits = format!("{:.0}", value.round().max(0.0));
    let mut out = String::new();
    for (i, ch) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(ch);
    }
    out
}

/// `account.billing` and the Runta dashboard URL, read from the daemon.
/// FEN-318: the account's display name, else its email's local part.
fn fetch_profile_name() -> Option<String> {
    let profile = crate::control::call("account.profile", json!({})).ok()?;
    let name = profile["display_name"].as_str().map(str::trim).filter(|n| !n.is_empty());
    let email = profile["email"].as_str().and_then(|e| e.split('@').next()).filter(|n| !n.is_empty());
    name.or(email).map(str::to_owned)
}

fn fetch_billing() -> (Option<Value>, Option<String>) {
    let billing = crate::control::call("account.billing", json!({})).ok();
    let dashboard = crate::control::call("settings.get", json!({}))
        .ok()
        .and_then(|s| s["dashboard_url"].as_str().map(str::to_owned))
        .filter(|url| url.starts_with("https://"));
    (billing, dashboard)
}

#[derive(Debug, PartialEq)]
pub(crate) enum ChipKind {
    Plan,
    PayAsYouGo,
    OutOfCredits,
}

/// What the title bar's plan label says, or None when it is hidden: billing
/// is not readable here, or this Runta has no plans (no `plan` key). The
/// account is out of credits when its balance is used up and it has no plan,
/// or its plan's hours for one resource are used up too.
pub(crate) fn plan_chip_label(billing: &Value) -> Option<(String, ChipKind)> {
    if billing["web_only"] == true || billing["reauth_required"] == true || billing["offline"] == true {
        return None;
    }
    let plan = billing["plan"].as_str()?;
    let number = |v: &Value| v.as_f64().or_else(|| v.as_str().and_then(|s| s.parse().ok()));
    let exhausted = billing["plan_allowances"]
        .as_array()
        .into_iter()
        .flatten()
        .any(|a| number(&a["remaining"]).is_some_and(|left| left <= 0.0));
    let broke = billing["balance"].as_i64().is_some_and(|cents| cents <= 0);
    let named = match plan {
        "starter" => Some(t("plan_starter")),
        "pro" => Some(t("plan_pro")),
        _ => None,
    };
    Some(if broke && (named.is_none() || exhausted) {
        (t("out_of_credits"), ChipKind::OutOfCredits)
    } else if let Some(name) = named {
        (name, ChipKind::Plan)
    } else {
        (t("pay_as_you_go"), ChipKind::PayAsYouGo)
    })
}

#[cfg(test)]
mod billing_tests {
    use super::{ChipKind, plan_chip_label};
    use serde_json::json;

    #[test]
    fn plan_chip_follows_plan_and_balance() {
        let kind = |v| plan_chip_label(&v).map(|(_, k)| k);
        assert_eq!(kind(json!({"balance": 500})), None, "no plans in this Runta");
        assert_eq!(kind(json!({"plan": "pro", "offline": true})), None);
        assert_eq!(kind(json!({"plan": "", "balance": 500})), Some(ChipKind::PayAsYouGo));
        assert_eq!(kind(json!({"plan": "", "balance": 0})), Some(ChipKind::OutOfCredits));
        assert_eq!(kind(json!({"plan": "pro", "balance": 0,
            "plan_allowances": [{"resource": "cpu", "remaining": "12"}]})), Some(ChipKind::Plan));
        assert_eq!(kind(json!({"plan": "starter", "balance": 0,
            "plan_allowances": [{"resource": "cpu", "remaining": "0"}]})), Some(ChipKind::OutOfCredits));
        assert_eq!(kind(json!({"plan": "starter", "balance": 900,
            "plan_allowances": [{"resource": "cpu", "remaining": 0}]})), Some(ChipKind::Plan));
    }

    #[test]
    fn hours_group_by_thousands() {
        assert_eq!(super::group(5990.4), "5,990");
        assert_eq!(super::group(150000.0), "150,000");
        assert_eq!(super::group(12.0), "12");
        assert_eq!(super::group(-3.0), "0");
    }
}
