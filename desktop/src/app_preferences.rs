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
/// 280, then 320 at the user's request ("make the default 40 wider").
pub(crate) const RAIL_DEFAULT: u16 = 320;

#[derive(Clone, Deserialize, Serialize)]
#[serde(default)]
pub struct Preferences {
    pub notification_sounds: bool,
    /// FEN-1152: the custom sound's copy in ~/.config/fennec/sounds/ ("" plays
    /// the bundled fennec-task-done) and the picked file's name, for display.
    pub notification_sound_file: String,
    pub notification_sound_name: String,
    pub revision: u64,
    pub theme: String,
    pub language: String,
    pub font_size: u16,
    pub padding_x: u16,
    pub padding_y: u16,
    pub sidebar_width: u16,
    /// The project's request list; 0 follows the window (a third of it plus 50 px).
    pub list_width: u16,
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
            notification_sounds: true,
            notification_sound_file: String::new(),
            notification_sound_name: String::new(),
            revision: 0,
            theme: "dark".into(),
            language: "system".into(),
            font_size: 14,
            padding_x: 0,
            padding_y: 0,
            sidebar_width: 252,
            list_width: 0,
            rail_width: 0,
            rail_default: RAIL_DEFAULT,
        }
    }
}
impl Preferences {
    pub(crate) fn window_appearance(&self) -> Option<WindowAppearance> {
        match self.theme.as_str() {
            "dark" => Some(WindowAppearance::Dark),
            "light" => Some(WindowAppearance::Light),
            _ => None,
        }
    }
    pub(crate) fn dark(&self, system_dark: bool) -> bool {
        match self.theme.as_str() {
            "dark" => true,
            "light" => false,
            _ => system_dark,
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
    /// FEN-447: the account's `avatar_url` from Runta, None when it has none.
    pub profile_avatar_url: Option<String>,
    /// FEN-447: the picture read for a URL, decoded once and kept for the
    /// app session (the daemon keeps the file in ~/Library/Caches/Fennec).
    pub profile_avatar: Option<(String, std::sync::Arc<Image>)>,
}

impl State {
    /// FEN-447: the picture to draw for the signed-in account, or None for
    /// the initials: no `avatar_url`, still loading, or it failed to load.
    pub fn account_avatar(&self) -> Option<std::sync::Arc<Image>> {
        let url = self.profile_avatar_url.as_ref()?;
        self.profile_avatar.as_ref().filter(|(read, _)| read == url).map(|(_, image)| image.clone())
    }

    /// The URL whose picture still has to be read: a new one, or one that
    /// failed (tried again on the next ten-minute profile read).
    pub fn avatar_to_read(&self) -> Option<String> {
        self.account_avatar().is_none().then(|| self.profile_avatar_url.clone()).flatten()
    }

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
        let config = std::env::var_os("HOME")
            .map(|home| std::path::PathBuf::from(home).join(".config/fennec"));
        let read = |name: &str| {
            config
                .as_ref()
                .and_then(|dir| std::fs::read(dir.join(name)).ok())
                .and_then(|bytes| serde_json::from_slice::<Value>(&bytes).ok())
        };
        let mut value = read("desktop-settings.json")
            .and_then(|mut v| {
                if let Some(o) = v.as_object_mut() {
                    if o.get("rail_default").and_then(Value::as_u64) != Some(RAIL_DEFAULT as u64) {
                        o.insert("rail_width".into(), json!(0));
                        o.insert("rail_default".into(), json!(RAIL_DEFAULT));
                    }
                    // FEN-588: Appearance and Language live in settings.json.
                    o.remove("theme");
                    o.remove("language");
                }
                serde_json::from_value::<Preferences>(v).ok()
            })
            .filter(|p| {
                (8..=32).contains(&p.font_size)
                    && p.padding_x <= 32
                    && p.padding_y <= 32
                    && (180..=480).contains(&p.sidebar_width)
                    && (p.list_width == 0 || (240..=720).contains(&p.list_width))
                    && (p.rail_width == 0 || (240..=400).contains(&p.rail_width))
            })
            .unwrap_or_default();
        if let Some(shared) = read("settings.json") {
            apply_shared(&mut value, &shared);
        }
        Self {
            value,
            ..Default::default()
        }
    }
}

/// FEN-588: the menu bar and this window share one Appearance and Language,
/// saved in settings.json; a value the daemon would refuse is ignored.
pub(crate) fn apply_shared(p: &mut Preferences, shared: &Value) {
    // Files from before FEN-793 have no marker and already hold a saved choice.
    // Only a newly initialized default (theme_set: false) leaves Desktop dark.
    if shared["theme_set"].as_bool() != Some(false) {
        if let Some(theme) = shared["theme"].as_str().filter(|t| ["system", "light", "dark"].contains(t)) {
            p.theme = theme.into();
        }
    }
    if let Some(language) = shared["language"].as_str().filter(|l| LANGUAGES.contains(l)) {
        p.language = language.into();
    }
}

/// The languages the shared setting can hold (the panel's, and "system").
/// This window's copy is English or Simplified Chinese; see `i18n::set_language`.
pub(crate) const LANGUAGES: &[&str] = &["system", "en-US", "en-GB", "zh-CN", "zh-TW", "ja", "ko"];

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
        cx.set_window_appearance(p.window_appearance());
        let mut settings = (*crate::settings::get()).clone();
        settings.dark = p.dark(matches!(
            window.appearance(),
            WindowAppearance::Dark | WindowAppearance::VibrantDark
        ));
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
    pub(crate) fn change_desktop_preferences(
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
                            value.list_width = this.app_preferences.value.list_width;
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
    /// FEN-588: follows Appearance and Language (and the rest) changed
    /// elsewhere, such as in the menu bar's Settings, as soon as they are
    /// saved. `desktop.settings.watch` answers on a change or after 20 s.
    pub(crate) fn follow_desktop_preferences(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let Ok(revision) = this.update(cx, |this, _| this.app_preferences.value.revision) else {
                    return;
                };
                let result = cx
                    .background_spawn(async move {
                        crate::control::call("desktop.settings.watch", json!({ "revision": revision }))
                            .and_then(|v| Ok(serde_json::from_value::<Preferences>(v)?))
                    })
                    .await;
                let Ok(mut value) = result else {
                    // The daemon is restarting (or predates the watch).
                    cx.background_executor().timer(std::time::Duration::from_secs(5)).await;
                    continue;
                };
                let Ok(waiting) = this.update_in(cx, |this, window, cx| {
                    if this.app_preferences.saving {
                        return true;
                    }
                    if value.revision != this.app_preferences.value.revision {
                        if this.column_resize_busy() {
                            value.list_width = this.app_preferences.value.list_width;
                        }
                        if this.rail_resize_busy() {
                            value.rail_width = this.app_preferences.value.rail_width;
                        }
                        this.app_preferences.value = value;
                        this.apply_desktop_preferences(window, cx);
                    }
                    false
                }) else {
                    return;
                };
                if waiting {
                    // Our own save answers with the new settings.
                    cx.background_executor().timer(std::time::Duration::from_millis(200)).await;
                }
            }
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

    /// Preview windows read the account once: the fixture's `profile`, else
    /// the running daemon's (FEN-447 screenshots of the account row). A
    /// fixture's `avatar_file` (a PNG `account.avatar` made) skips the daemon.
    pub(crate) fn preview_profile(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let fixture = crate::preview::profile();
        if let Some((profile, file)) = fixture.as_ref().and_then(|f| Some((parse_profile(f), f["avatar_file"].as_str()?))) {
            let picture = std::fs::read(file).ok().map(|bytes| std::sync::Arc::new(Image::from_bytes(ImageFormat::Png, bytes)));
            self.app_preferences.profile_name = profile.name;
            self.app_preferences.profile_avatar = profile.avatar_url.clone().zip(picture);
            self.app_preferences.profile_avatar_url = profile.avatar_url;
            return;
        }
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let profile = match fixture {
                Some(profile) => Some(parse_profile(&profile)),
                None => cx.background_spawn(async move { fetch_profile() }).await,
            };
            read_profile(&this, profile, cx).await;
        }));
    }

    /// FEN-246: keeps billing fresh for the title bar's plan label, reading it
    /// at start and then every ten minutes.
    pub(crate) fn follow_billing(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let (billing, dashboard) = cx.background_spawn(async move { fetch_billing() }).await;
                let profile = cx.background_spawn(async move { fetch_profile() }).await;
                if this.update(cx, |this, cx| { this.app_preferences.set_billing(billing, dashboard); cx.notify(); }).is_err() {
                    break;
                }
                read_profile(&this, profile, cx).await;
                cx.background_executor().timer(std::time::Duration::from_secs(30)).await;
            }
        }));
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
                muted(money(cents, billing["currency"].as_str().unwrap_or("USD"))),
            ));
        }
        if plan.is_some_and(|p| !p.is_empty()) {
            let date = billing["plan_period_end"]
                .as_str()
                .filter(|d| chrono::DateTime::parse_from_rfc3339(d).is_ok())
                .map(crate::local_time::day);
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
        if plan == Some("") {
            // FEN-1333: a column may shrink to 260 pt and wrap its lines; below
            // that the plans stack instead of leaving the card.
            let mut comparison = h_flex().items_start().flex_wrap().gap_x(px(20.0)).gap_y(px(14.0)).py(px(14.0));
            for (name, price, spec, hours) in [
                ("Starter", "$30", "plans_starter_spec", "plans_starter_hours"),
                ("Pro", "$50", "plans_pro_spec", "plans_pro_hours"),
            ] {
                comparison = comparison.child(v_flex().flex_1().min_w(px(260.0)).gap(px(8.0))
                    .child(div().font_weight(FontWeight::SEMIBOLD).text_color(if name == "Starter" { c("orange") } else { c("f_text") }).child(format!("{name} · {price} {}", t("plans_month"))))
                    .child(muted(t(spec))).child(muted(t(hours))));
            }
            rows.push(comparison);
        }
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
                    .on_click(move |_, _, _| FennecWindow::show_plan_picker())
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

    /// FEN-1152: Settings › Custom sound › Choose…: the daemon copies the
    /// picked file into ~/.config/fennec/sounds/ and both Desktop and the
    /// menu bar play it.
    fn choose_notification_sound(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.app_preferences.saving || crate::preview::active() {
            return;
        }
        let selected = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: false,
            prompt: Some(t("custom_sound_prompt").into()),
        });
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let Ok(Ok(Some(paths))) = selected.await else {
                return;
            };
            let Some(path) = paths.into_iter().next() else {
                return;
            };
            let _ = this.update_in(cx, |this, window, cx| {
                this.set_notification_sound(path.to_string_lossy().into_owned(), window, cx)
            });
        }));
    }

    /// Saves a picked sound file, or "" to restore fennec-task-done. Unlike
    /// other settings, a refused file says so instead of quietly reloading.
    fn set_notification_sound(&mut self, source: String, window: &mut Window, cx: &mut Context<Self>) {
        if self.app_preferences.saving || crate::preview::active() {
            return;
        }
        self.app_preferences.saving = true;
        cx.notify();
        let reset = source.is_empty();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let result = cx
                .background_spawn(async move {
                    crate::control::call("desktop.settings.set", json!({ "notification_sound_source": source }))
                        .and_then(|v| Ok(serde_json::from_value::<Preferences>(v)?))
                })
                .await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.app_preferences.saving = false;
                match result {
                    Ok(mut value) => {
                        if this.column_resize_busy() {
                            value.list_width = this.app_preferences.value.list_width;
                        }
                        if this.rail_resize_busy() {
                            value.rail_width = this.app_preferences.value.rail_width;
                        }
                        this.app_preferences.value = value;
                        this.apply_desktop_preferences(window, cx);
                    }
                    Err(_) if reset => this.say(t("try_again"), cx),
                    Err(_) => this.say(t("custom_sound_invalid"), cx),
                }
                cx.notify();
            });
        }));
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
        crate::interaction::reveal("app-settings-ready", true);
        // FEN-650: built first; the closures below hold `cx`.
        let model_order = self.model_order_section(cx);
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
        let shortcut_row = |label: String, keys: String| {
            row(label, div().text_size(px(12.0)).text_color(c("f_muted")).child(keys).into_any_element())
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
                    .debug_selector(|| "desktop-settings-scroll".into())
                    .flex_1()
                    .min_h_0()
                    // FEN-677: Page Down, ↓ and Space scroll it (keyboard.rs).
                    .track_scroll(&self.settings_scroll)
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
                                        t("notification_sounds"),
                                        h_flex()
                                            .p(px(2.0))
                                            .gap(px(2.0))
                                            .rounded(px(8.0))
                                            .bg(c("f_line"))
                                            .child(choice(
                                                "sounds-on",
                                                t("on"),
                                                p.notification_sounds,
                                                json!({"notification_sounds":true}),
                                            ))
                                            .child(choice(
                                                "sounds-off",
                                                t("off"),
                                                !p.notification_sounds,
                                                json!({"notification_sounds":false}),
                                            ))
                                            .into_any_element(),
                                    ),
                                    // FEN-1152: Custom sound, beside the switch.
                                    row(
                                        t("custom_sound"),
                                        h_flex()
                                            .gap(px(8.0))
                                            .child(
                                                div()
                                                    .id("custom-sound-name")
                                                    .max_w(px(200.0))
                                                    .truncate()
                                                    .text_size(px(12.0))
                                                    .text_color(c("f_muted"))
                                                    .child(if p.notification_sound_file.is_empty() {
                                                        t("custom_sound_default")
                                                    } else {
                                                        p.notification_sound_name.clone()
                                                    }),
                                            )
                                            .child(
                                                plain_button("custom-sound-preview", t("custom_sound_preview"), false)
                                                    .on_click(|_, _, _| crate::sound::preview()),
                                            )
                                            .child(
                                                plain_button("custom-sound-choose", t("custom_sound_choose"), busy)
                                                    .on_click(cx.listener(|this, _, window, cx| {
                                                        this.choose_notification_sound(window, cx)
                                                    })),
                                            )
                                            .when(!p.notification_sound_file.is_empty(), |d| {
                                                d.child(
                                                    plain_button("custom-sound-reset", t("custom_sound_reset"), busy)
                                                        .on_click(cx.listener(|this, _, window, cx| {
                                                            this.set_notification_sound(String::new(), window, cx)
                                                        })),
                                                )
                                            })
                                            .into_any_element(),
                                    ),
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
                                                p.language.starts_with("en"),
                                                json!({"language":"en-US"}),
                                            ))
                                            .child(choice(
                                                "language-zh",
                                                t("app_chinese"),
                                                p.language.starts_with("zh"),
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
                            // FEN-650: the models Fennec replies on, in order.
                            .children(model_order)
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
                            // FEN-675: what works anywhere first (⌘N, ⌘K,
                            // ⌘[ / ⌘] were missing). FEN-677: switching
                            // projects, Tab and ⌘W; a session's tabs in
                            // their own group.
                            .child(card(
                                [
                                    ("new_request", crate::keys::shortcut("request.new")),
                                    ("search", crate::keys::shortcut("mod.open:picker")),
                                    ("go_back", crate::keys::shortcut("history.back")),
                                    ("go_forward", crate::keys::shortcut("history.forward")),
                                    ("shortcut_project_number", crate::keys::shortcut_range("workspace.select:1", "workspace.select:9")),
                                    ("shortcut_project_step", crate::keys::shortcut_pair("workspace.prev", "workspace.next")),
                                    ("shortcut_focus", crate::keys::shortcut_pair("focus.next", "focus.prev")),
                                    ("shortcut_close", crate::keys::shortcut("tab.close")),
                                    ("settings", crate::keys::shortcut("app.settings")),
                                ]
                                .into_iter()
                                .map(|(label, keys)| shortcut_row(t(label), keys))
                                .collect(),
                            ))
                            .child(
                                div()
                                    .mt(px(8.0))
                                    .text_size(px(13.0))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(t("shortcuts_session")),
                            )
                            .child(card(
                                [
                                    ("new_tab", "tab.new"),
                                    ("close_tab", "tab.close"),
                                    ("app_prev_tab", "tab.prev"),
                                    ("app_next_tab", "tab.next"),
                                ]
                                .into_iter()
                                .map(|(label, action)| shortcut_row(t(label), crate::keys::shortcut(action)))
                                .collect(),
                            ))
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

/// A bordered text button, styled like Settings › Export… (FEN-1152).
fn plain_button(id: &'static str, label: String, busy: bool) -> Stateful<Div> {
    div()
        .id(id)
        .h(px(28.0))
        .px(px(12.0))
        .rounded(px(7.0))
        .border_1()
        .border_color(c("f_field"))
        .flex()
        .flex_none()
        .items_center()
        .text_size(px(12.5))
        .opacity(if busy { 0.55 } else { 1.0 })
        .when(!busy, |d| d.hover(|s| s.bg(c("f_line"))).active(|s| s.bg(ui::press_bg())))
        .child(label)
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
/// A balance in minor units as the menu bar's Account tab shows it: the
/// sign kept (an overdrawn 50 cents is "-$0.50", not "$0.50"), thousands
/// grouped, and the account's currency (dollars as "$", others by code).
fn money(minor: i64, currency: &str) -> String {
    let sign = if minor < 0 { "-" } else { "" };
    let abs = minor.unsigned_abs();
    let amount = format!("{}.{:02}", group((abs / 100) as f64), abs % 100);
    if currency.is_empty() || currency.eq_ignore_ascii_case("USD") {
        format!("{sign}${amount}")
    } else {
        format!("{sign}{} {amount}", currency.to_uppercase())
    }
}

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

/// What the sidebar's foot shows about the signed-in account.
#[derive(Debug, Default, PartialEq)]
pub(crate) struct Profile {
    /// FEN-318: the display name, else the email's local part.
    pub name: Option<String>,
    /// FEN-447: Runta's `avatar_url` when it is an https URL.
    pub avatar_url: Option<String>,
}

pub(crate) fn parse_profile(profile: &Value) -> Profile {
    let name = profile["display_name"].as_str().map(str::trim).filter(|n| !n.is_empty());
    let email = profile["email"].as_str().and_then(|e| e.split('@').next()).filter(|n| !n.is_empty());
    let avatar_url = profile["avatar_url"]
        .as_str()
        .map(str::trim)
        .filter(|url| url.starts_with("https://") && url.len() > "https://".len());
    Profile { name: name.or(email).map(str::to_owned), avatar_url: avatar_url.map(str::to_owned) }
}

fn fetch_profile() -> Option<Profile> {
    crate::control::call("account.profile", json!({})).ok().map(|profile| parse_profile(&profile))
}

/// Takes a profile read (None when it failed: the last one stays) and,
/// FEN-447, reads its picture once; the ten-minute reads after it find it
/// in memory and ask nothing.
async fn read_profile(this: &WeakEntity<FennecWindow>, profile: Option<Profile>, cx: &mut AsyncWindowContext) {
    let to_read = this.update(cx, |this, cx| {
        if let Some(profile) = profile {
            if profile.name.is_some() {
                this.app_preferences.profile_name = profile.name;
            }
            this.app_preferences.profile_avatar_url = profile.avatar_url;
        }
        cx.notify();
        this.app_preferences.avatar_to_read()
    });
    let Ok(Some(url)) = to_read else { return };
    let read = url.clone();
    if let Some(image) = cx.background_spawn(async move { fetch_avatar(&read) }).await {
        let _ = this.update(cx, |this, cx| {
            this.app_preferences.profile_avatar = Some((url, image));
            cx.notify();
        });
    }
}

/// The sidebar draws the picture 30 pt wide; 60 px is sharp on Retina.
const AVATAR_PIXELS: u32 = 60;

/// FEN-447: the daemon's square PNG of the picture (fetched once, then
/// read from its disk cache), decoded here. None keeps the initials.
fn fetch_avatar(url: &str) -> Option<std::sync::Arc<Image>> {
    let reply = crate::control::call("account.avatar", json!({ "url": url, "pixels": AVATAR_PIXELS })).ok()?;
    let path = reply["path"].as_str().filter(|path| !path.is_empty())?;
    let bytes = std::fs::read(path).ok()?;
    image::load_from_memory_with_format(&bytes, image::ImageFormat::Png).ok()?;
    Some(std::sync::Arc::new(Image::from_bytes(ImageFormat::Png, bytes)))
}

/// `account.billing` and the Runta dashboard URL, read from the daemon.

fn fetch_billing() -> (Option<Value>, Option<String>) {
    let billing = crate::control::call("account.billing", json!({})).ok();
    let dashboard = crate::control::call("settings.get", json!({}))
        .ok()
        .and_then(|s| s["dashboard_url"].as_str().map(str::to_owned))
        .filter(|url| url.starts_with("https://"));
    (billing, dashboard)
}

#[cfg(test)]
mod profile_tests {
    use super::{Profile, State, parse_profile};
    use gpui::{Image, ImageFormat};
    use serde_json::json;
    use std::sync::Arc;

    #[test]
    fn profile_reads_name_and_https_avatar_url() {
        let url = "https://lh3.googleusercontent.com/a/x=s96-c";
        assert_eq!(
            parse_profile(&json!({"display_name": " Jordan Lee ", "email": "s@x.com", "avatar_url": url})),
            Profile { name: Some("Jordan Lee".into()), avatar_url: Some(url.into()) }
        );
        // Email sign-in: Runta sends null; older daemons leave it out.
        for avatar in [json!(null), json!(""), json!("http://x/a.png"), json!("https://"), json!(7)] {
            let read = parse_profile(&json!({"display_name": "", "email": "jordan@example.com", "avatar_url": avatar}));
            assert_eq!(read, Profile { name: Some("jordan".into()), avatar_url: None }, "{avatar}");
        }
        assert_eq!(parse_profile(&json!({})), Profile::default());
    }

    #[test]
    fn initials_until_the_picture_for_this_url_is_read() {
        let image = Arc::new(Image::from_bytes(ImageFormat::Png, vec![1, 2, 3]));
        let mut state = State::default();
        // No avatar_url: initials, nothing to read.
        assert!(state.account_avatar().is_none() && state.avatar_to_read().is_none());
        // Loading: initials, and the URL is read once.
        state.profile_avatar_url = Some("https://a/1.png".into());
        assert!(state.account_avatar().is_none());
        assert_eq!(state.avatar_to_read().as_deref(), Some("https://a/1.png"));
        // Read: the picture, and the next profile reads ask for nothing.
        state.profile_avatar = Some(("https://a/1.png".into(), image.clone()));
        assert!(state.account_avatar().is_some() && state.avatar_to_read().is_none());
        // A new picture: initials until it is read, never the old one.
        state.profile_avatar_url = Some("https://a/2.png".into());
        assert!(state.account_avatar().is_none());
        assert_eq!(state.avatar_to_read().as_deref(), Some("https://a/2.png"));
        // The account dropped its picture: initials.
        state.profile_avatar_url = None;
        assert!(state.account_avatar().is_none() && state.avatar_to_read().is_none());
    }
}

#[cfg(test)]
mod billing_tests {
    #[test]
    fn hours_group_by_thousands() {
        assert_eq!(super::group(5990.4), "5,990");
        assert_eq!(super::group(150000.0), "150,000");
        assert_eq!(super::group(12.0), "12");
        assert_eq!(super::group(-3.0), "0");
    }

    #[test]
    fn balances_keep_their_sign_and_group_thousands() {
        assert_eq!(super::money(-50, "USD"), "-$0.50");
        assert_eq!(super::money(-150, "usd"), "-$1.50");
        assert_eq!(super::money(1_234_567, "USD"), "$12,345.67");
        assert_eq!(super::money(5, ""), "$0.05");
        assert_eq!(super::money(1999, "eur"), "EUR 19.99");
    }
}

#[cfg(test)]
mod tests {
    use super::{Preferences, apply_shared};
    use serde_json::json;

    /// FEN-793: an uninitialized shared theme leaves Desktop dark; every saved
    /// choice wins, including system. Legacy files have no theme_set marker.
    #[test]
    fn shared_settings_set_appearance_and_language() {
        let mut p = Preferences::default();
        assert_eq!((p.theme.as_str(), p.language.as_str()), ("dark", "system"));
        assert!(p.dark(false));
        assert_eq!(p.window_appearance(), Some(gpui::WindowAppearance::Dark));
        apply_shared(&mut p, &json!({"theme": "system", "theme_set": false, "language": "system"}));
        assert_eq!((p.theme.as_str(), p.language.as_str()), ("dark", "system"));
        apply_shared(&mut p, &json!({"theme": "light", "language": "ja"}));
        assert_eq!((p.theme.as_str(), p.language.as_str()), ("light", "ja"));
        assert!(!p.dark(true));
        apply_shared(&mut p, &json!({"theme": "system", "theme_set": true, "language": "en-US"}));
        assert_eq!((p.theme.as_str(), p.language.as_str()), ("system", "en-US"));
        assert!(!p.dark(false) && p.dark(true));
        assert_eq!(p.window_appearance(), None);
        apply_shared(&mut p, &json!({"theme": "blue", "language": "fr"}));
        assert_eq!((p.theme.as_str(), p.language.as_str()), ("system", "en-US"));
    }
}
