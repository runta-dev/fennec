//! Remaining subscription allowances in the window status bar.
use super::*;
use crate::ui::{self, c};
use chrono::DateTime;
use serde::Deserialize;

/// Below this share left a window's share and bar turn red (the TV card's
/// threshold).
const LOW: f64 = 15.0;

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct Usage {
    pub providers: Vec<ProviderUsage>,
    pub error: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct ProviderUsage {
    pub provider: String,
    pub name: String,
    pub plan: String,
    pub account: String,
    pub windows: Vec<UsageWindow>,
    pub resets: Option<UsageResets>,
    pub error: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct UsageResets {
    /// Resets of the week's window (Codex: all; Z.ai: its weekly ones).
    pub count: u32,
    /// Z.ai's resets of its five hours (FEN-653), shown by that window.
    pub five_hour: u32,
    /// The Codex credit Reset spends; empty when Fennec can't spend one
    /// (Z.ai's are spent on its own page): a count with no button.
    pub credit: String,
}

#[derive(Default)]
pub(super) struct ResetState {
    confirming: Option<(String, String)>,
    pending: bool,
    generation: usize,
    note: Option<(String, &'static str)>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct UsageWindow {
    pub name: String,
    pub used: f64,
    pub left: f64,
    pub resets_at: String,
    /// How long the window runs (seconds), 0 when its name doesn't say.
    pub span_secs: u64,
    /// A pool the subscription's agent doesn't draw on (FEN-653: Cursor's
    /// Other Models, as cursor-agent runs on Auto): not shown, never red.
    pub aside: bool,
}

/// One account in the usage popover; `windows` empty and `readable` false
/// for one that can't be read now.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Account {
    pub provider: String,
    pub name: String,
    pub plan: String,
    pub readable: bool,
    pub windows: Vec<Win>,
    pub account: String,
    pub resets: Option<UsageResets>,
}

#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Win {
    pub name: String,
    pub left: f64,
    pub resets_at: String,
}

/// The accounts to show: readable ones first, each with the windows worth
/// a glance, then the ones that can't be read (#719), each once.
pub(crate) fn accounts(u: &Usage) -> Vec<Account> {
    let mut out: Vec<Account> = Vec::new();
    for p in &u.providers {
        let readable = p.error.is_empty();
        let a = Account {
            provider: p.provider.clone(),
            name: p.name.clone(),
            plan: plan_label(&p.plan),
            readable,
            windows: if readable {
                glance(&p.windows)
            } else {
                Vec::new()
            },
            account: p.account.clone(),
            resets: if readable && matches!(p.provider.as_str(), "codex" | "zai") {
                p.resets.clone()
            } else {
                None
            },
        };
        if readable && a.windows.is_empty() && p.provider != "agy" {
            continue;
        }
        if !readable
            && out
                .iter()
                .any(|b| !b.readable && b.name == a.name && b.plan == a.plan)
        {
            continue;
        }
        out.push(a);
    }
    out.sort_by_key(|account| {
        let rank = match account.provider.as_str() {
            "codex" => 0,
            "claude" => 1,
            "gemini" => 2,
            "google" => 3,
            "agy" => 4,
            _ => 5,
        };
        (!account.readable, rank)
    });
    out
}

/// At most two windows, as the TV card: the timed ones shortest first
/// (5 hours, then 7 days; a per-model week like "7 days · Fable" comes
/// after the week itself), else the first two (Cursor: its Cursor Models
/// pool and the Total). Pools the agent doesn't draw on are left out
/// (FEN-653: Cursor's Other Models, spent, read as Cursor running out).
fn glance(windows: &[UsageWindow]) -> Vec<Win> {
    let windows: Vec<&UsageWindow> = windows.iter().filter(|w| !w.aside).collect();
    let mut timed: Vec<&UsageWindow> = windows
        .iter()
        .copied()
        .filter(|w| w.span_secs > 0)
        .collect();
    timed.sort_by_key(|w| w.span_secs); // stable: Magpie's order within a length
    let picked: Vec<&UsageWindow> = if timed.is_empty() {
        windows.into_iter().take(2).collect()
    } else {
        timed.into_iter().take(2).collect()
    };
    picked
        .into_iter()
        .map(|w| Win {
            name: w.name.clone(),
            left: w.left.clamp(0.0, 100.0),
            resets_at: w.resets_at.clone(),
        })
        .collect()
}

/// A window's name in the person's language: "5 hours", "7 days · Fable",
/// "Cursor Models" are Magpie's English names.
pub(crate) fn window_label(name: &str) -> String {
    window_label_in(name, crate::i18n::language())
}

fn window_label_in(name: &str, language: &str) -> String {
    let text = |key: &str| crate::i18n::text_in(key, language);
    let period = |part: &str| match part {
        "Day" => Some(text("usage_period_day")),
        "Week" => Some(text("usage_period_week")),
        "Month" => Some(text("usage_period_month")),
        _ => None,
    };
    let (head, tail) = match name.split_once(" · ") {
        Some((h, t)) => {
            let localized_tail = period(t).unwrap_or_else(|| t.to_owned());
            (h, format!(" · {localized_tail}"))
        }
        None => (name, String::new()),
    };
    let head = match head.split_once(' ') {
        Some((n, unit)) if n.parse::<u32>().is_ok() => match unit {
            "minute" | "minutes" => text(if n == "1" {
                "usage_minute"
            } else {
                "usage_minutes"
            })
            .replace("{n}", n),
            "hour" | "hours" => text(if n == "1" {
                "usage_hour"
            } else {
                "usage_hours"
            })
            .replace("{n}", n),
            "day" | "days" => {
                text(if n == "1" { "usage_day" } else { "usage_days" }).replace("{n}", n)
            }
            "week" | "weeks" => text(if n == "1" {
                "usage_week"
            } else {
                "usage_weeks"
            })
            .replace("{n}", n),
            "month" | "months" => text(if n == "1" {
                "usage_month"
            } else {
                "usage_months"
            })
            .replace("{n}", n),
            _ => head.to_owned(),
        },
        _ => match head {
            "Total" => text("usage_total"),
            "Cursor Models" => text("usage_cursor_models"),
            "Other Models" => text("usage_other_models"),
            _ => period(head).unwrap_or_else(|| head.to_owned()),
        },
    };
    head + &tail
}

/// A plan as the vendor names it ("pro", "team") in a readable word.
/// ChatGPT's business seats come as "self_serve_business_prolite" and the
/// like (#764: it read "Prolite"): the plan is Business; same for
/// Enterprise and Edu.
fn plan_label(plan: &str) -> String {
    let lower = plan.to_lowercase();
    for (word, label) in [
        ("business", "Business"),
        ("enterprise", "Enterprise"),
        ("edu", "Edu"),
    ] {
        if lower.split('_').any(|w| w == word) {
            return label.to_owned();
        }
    }
    let word = plan.rsplit('_').next().unwrap_or(plan);
    let mut chars = word.chars();
    chars
        .next()
        .map(|f| f.to_uppercase().chain(chars).collect())
        .unwrap_or_default()
}

/// The share left, as shown: whole percent, never "100%" for an allowance
/// with anything used, never "0%" for one with anything left.
pub(crate) fn percent(left: f64) -> String {
    let p = if left > 0.0 && left < 1.0 {
        1.0
    } else if left > 99.0 && left < 100.0 {
        99.0
    } else {
        left.round()
    };
    format!("{p:.0}%")
}

#[derive(Default)]
struct ResetLabels {
    full: String,
    countdown: String,
}

fn reset_labels(at: &str) -> ResetLabels {
    reset_labels_in(at, chrono::Utc::now(), crate::i18n::language())
}

/// Use the same whole minutes for the status bar and its tooltip. Above a
/// day show days and hours (FEN-653: never round "1d 20h" to "2d").
fn reset_labels_in(at: &str, now: DateTime<chrono::Utc>, language: &str) -> ResetLabels {
    let Ok(t) = DateTime::parse_from_rfc3339(at) else {
        return ResetLabels::default();
    };
    let text = |key: &str| crate::i18n::text_in(key, language);
    let unit = |key: &str, n: i64| text(key).replace("{n}", &n.to_string()).replace(' ', "");
    let minutes = (t.with_timezone(&chrono::Utc) - now).num_minutes();
    match minutes {
        ..=0 => {
            let full = text("usage_resets_soon");
            ResetLabels {
                countdown: full.clone(),
                full,
            }
        }
        1..=59 => ResetLabels {
            full: text("usage_resets_in_m").replace("{m}", &minutes.to_string()),
            countdown: unit("minutes", minutes),
        },
        60..=1439 => {
            let (h, m) = (minutes / 60, minutes % 60);
            if m == 0 {
                ResetLabels {
                    full: text("usage_resets_in_h").replace("{h}", &h.to_string()),
                    countdown: unit("hours", h),
                }
            } else {
                ResetLabels {
                    full: text("usage_resets_in_hm")
                        .replace("{h}", &h.to_string())
                        .replace("{m}", &m.to_string()),
                    countdown: unit("hours", h) + &unit("minutes", m),
                }
            }
        }
        _ => {
            let (d, h) = (minutes / 1440, minutes % 1440 / 60);
            if h == 0 {
                ResetLabels {
                    full: text("usage_resets_in_d").replace("{d}", &d.to_string()),
                    countdown: unit("days", d),
                }
            } else {
                ResetLabels {
                    full: text("usage_resets_in_dh")
                        .replace("{d}", &d.to_string())
                        .replace("{h}", &h.to_string()),
                    countdown: unit("days", d) + &unit("hours", h),
                }
            }
        }
    }
}

/// The renewal in full local time, for the tooltip.
fn reset_at_local(at: &str) -> String {
    crate::local_time::stamp(at)
}

const FAILED: &str = "usage";
pub(super) fn retry_after(tries: usize) -> std::time::Duration {
    std::time::Duration::from_secs((1u64 << tries.min(4)).min(15))
}

pub(super) const HEIGHT: f32 = 24.0;
const STATUS_FONT: f32 = 11.0;
const STATUS_PAD: f32 = 10.0;
const ACCOUNT_GAP: f32 = 12.0;
const ITEM_GAP: f32 = 6.0;
const METER_WIDTH: f32 = 48.0;

// A compact account shows what is left of its 7 days, or its limiting window
// when it has no week (Cursor's pools). The complete breakdown and reset
// controls are available without taking space away from the terminal.
fn status_window(account: &Account) -> Option<&Win> {
    account
        .windows
        .iter()
        .find(|w| matches!(w.name.as_str(), "7 days" | "1 week"))
        .or_else(|| {
            account
                .windows
                .iter()
                .min_by(|a, b| a.left.total_cmp(&b.left))
        })
}

fn empty_status_key(account: &Account) -> &'static str {
    if account.readable {
        "usage_signed_in"
    } else {
        "usage_unreadable"
    }
}

fn fetch_usage() -> anyhow::Result<Usage> {
    let value = crate::control::call("usage.get", serde_json::json!({}))?;
    Ok(serde_json::from_value(value)?)
}

impl FennecWindow {
    pub(super) fn follow_usage(&mut self, cx: &mut Context<Self>) {
        if crate::preview::active() || cfg!(test) {
            return;
        }
        self.usage = None;
        self.usage_open = false;
        self.usage_reset = Default::default();
        self.load_failed.remove(FAILED);
        self.poll_usage(cx);
    }

    fn poll_usage(&mut self, cx: &mut Context<Self>) {
        if crate::preview::active() || cfg!(test) {
            return;
        }
        self.usage_task = Some(cx.spawn(async move |this, cx| {
            let mut tries = 0;
            loop {
                let Ok(generation) = this.update(cx, |w, _| w.usage_reset.generation) else {
                    break;
                };
                let result = cx.background_spawn(async move { fetch_usage() }).await;
                let ok = this.update(cx, |w, cx| {
                    if generation != w.usage_reset.generation || w.usage_reset.pending {
                        return true;
                    }
                    match result {
                        Ok(u) if u.error.is_empty() || !u.providers.is_empty() => {
                            w.load_failed.remove(FAILED);
                            // The relative countdown changes even when the quota doesn't.
                            w.usage = Some(u);
                            cx.notify();
                            true
                        }
                        _ => {
                            if w.usage.is_none() && w.read_failed(FAILED, cx) {
                                cx.notify();
                            }
                            false
                        }
                    }
                });
                let delay = match ok {
                    Ok(true) => {
                        tries = 0;
                        Duration::from_secs(30)
                    }
                    Ok(false) => {
                        let delay = retry_after(tries);
                        tries += 1;
                        delay
                    }
                    Err(_) => break,
                };
                cx.background_executor().timer(delay).await;
            }
        }));
    }

    pub(super) fn close_usage(&mut self, cx: &mut Context<Self>) {
        self.usage_open = false;
        self.usage_reset.confirming = None;
        if let Some(Route::Session(id)) = &self.route {
            self.pending_focus = Some(self.shown_tab(id));
        }
        cx.notify();
    }

    pub(super) fn usage_status(&self, window: &Window, cx: &mut Context<Self>) -> impl IntoElement {
        let rows = self.usage.as_ref().map(accounts).unwrap_or_default();
        // The bar sits under the content only; the sidebar runs to the bottom.
        let mut available =
            f32::from(window.viewport_size().width) - self.rail_width(window) - 2.0 * STATUS_PAD;
        let mut style = window.text_style();
        style.font_family = crate::settings::get().ui_font_family.clone().into();
        let text_width = |text: &str| {
            let line = window.text_system().layout_line(
                text,
                px(STATUS_FONT),
                &[style.to_run(text.len())],
                None,
            );
            f32::from(line.width).ceil()
        };
        let mut hidden = rows.len();
        let mut button = ui::key_stop(h_flex().id("usage-status"), ui::tab_tier::RAIL_FOOT, false)
            .debug_selector(|| "usage-status".into())
            .h_full()
            .px(px(STATUS_PAD))
            .gap(px(ACCOUNT_GAP))
            .whitespace_nowrap()
            .cursor_pointer()
            .when(self.usage_open, |d| d.bg(c("f_field")))
            .hover(|d| d.bg(c("f_line")))
            .on_click(cx.listener(|this, _, window, cx| {
                if this.usage_open {
                    this.close_usage(cx);
                } else {
                    this.usage_open = true;
                    this.poll_usage(cx);
                    this.pending_focus = None;
                    this.focus.focus(window, cx);
                    cx.notify();
                }
            }));
        if rows.is_empty() {
            button = button.child(if self.load_failed.shown(FAILED) {
                t("usage_unreadable")
            } else if self.usage.is_none() {
                "…".to_owned()
            } else {
                "—".to_owned()
            });
        }
        for (i, a) in rows.iter().enumerate() {
            let mut width = ICON + ITEM_GAP;
            let mut group = h_flex()
                .id(("allowance", i))
                .gap(px(ITEM_GAP))
                .flex_none()
                .child(logo(&a.provider));
            let mut tip = format!("{} {}", a.name, a.plan);
            if let Some(w) = status_window(a) {
                let color = if w.left < LOW { c("bug") } else { c("orange") };
                let share = percent(w.left);
                width += METER_WIDTH + ITEM_GAP + text_width(&share);
                group = group
                    .child(
                        div()
                            .w(px(METER_WIDTH))
                            .child(ui::meter((w.left / 100.0) as f32, color)),
                    )
                    .child(
                        div()
                            .when(w.left < LOW, |d| d.text_color(color))
                            .child(share.clone()),
                    );
                tip.push_str(&format!(
                    " · {} · {}",
                    window_label(&w.name),
                    t("usage_left").replace("{percent}", &share)
                ));
                let ResetLabels { full, countdown } = reset_labels(&w.resets_at);
                if !countdown.is_empty() {
                    width += ITEM_GAP + text_width(&countdown);
                    group = group.child(countdown);
                    tip.push_str(&format!(" · {full}"));
                }
            } else {
                width += text_width("—");
                group = group.child("—");
                tip.push_str(&format!(" · {}", t(empty_status_key(a))));
            }
            // Keep each percentage and its countdown together, with room for +N.
            let overflow = if hidden > 1 {
                ACCOUNT_GAP + text_width(&format!("+{}", hidden - 1))
            } else {
                0.0
            };
            if i > 0 && width + overflow > available {
                break;
            }
            available -= width + ACCOUNT_GAP;
            hidden -= 1;
            button = button.child(
                group.tooltip(move |_, cx| cx.new(|_| ui::TextTip(tip.clone().into())).into()),
            );
        }
        if hidden > 0 {
            button = button.child(format!("+{hidden}"));
        }
        h_flex()
            .id("status-bar")
            .debug_selector(|| "status-bar".into())
            .w_full()
            .h(px(HEIGHT))
            .flex_none()
            .sep_t()
            .bg(c("f_bg"))
            .text_size(px(STATUS_FONT))
            .text_color(c("f_muted"))
            .overflow_hidden()
            .child(button)
    }

    pub(super) fn usage_popover(
        &self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        if !self.usage_open {
            return None;
        }
        let size = window.viewport_size();
        let rail = self.rail_width(window);
        let panel = v_flex()
            .id("usage-details")
            .absolute()
            .left(px(rail + 8.0))
            .bottom(px(HEIGHT + 6.0))
            .w(px(320.0_f32.min(f32::from(size.width) - rail - 16.0)))
            .max_h(px((f32::from(size.height) - HEIGHT - 20.0).max(40.0)))
            .rounded(px(9.0))
            .border_1()
            .border_color(c("f_line"))
            .bg(c("f_card"))
            .shadow_md()
            .overflow_y_scroll()
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(self.usage_view(window, cx));
        Some(
            div()
                .absolute()
                .inset_0()
                .child(div().absolute().inset_0().occlude().on_mouse_down(
                    MouseButton::Left,
                    cx.listener(|this, _, _, cx| {
                        this.close_usage(cx);
                        cx.stop_propagation();
                    }),
                ))
                .child(panel.occlude())
                .into_any_element(),
        )
    }

    pub(super) fn usage_view(
        &self,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> impl IntoElement {
        let content = self.usage.as_ref().map(|u| {
            let rows = accounts(u);
            if rows.is_empty() {
                // FEN-414: one light line, nothing else. FEN-653: its end
                // says where subscriptions come from and opens it (the menu
                // bar's Agents, where an agent is signed in).
                return h_flex()
                    .id("no-usage")
                    .debug_selector(|| "no-usage".into())
                    .py(px(40.0))
                    .px(px(PAD))
                    .flex_wrap()
                    .justify_center()
                    .gap(px(2.0))
                    .text_size(px(12.5))
                    .text_color(c("f_muted"))
                    .child(t("no_usage"))
                    .child(
                        quiet_message_button("usage-sign-in".into(), t("usage_sign_in"), window)
                            .h_auto()
                            .px(px(3.0))
                            .border_0()
                            .rounded(px(3.0))
                            .text_size(px(12.5))
                            .debug_selector(|| "usage-sign-in".into())
                            .on_click(|_, _, _| open_menubar_panel(None)),
                    )
                    .into_any_element();
            }
            usage_list(
                rows.iter()
                    .enumerate()
                    .map(|(i, account)| {
                        let controls = self.usage_reset_controls(i, account, window, cx);
                        account_view(i, account, controls)
                    })
                    .collect(),
            )
            .into_any_element()
        });
        v_flex()
            .id("usage")
            .debug_selector(|| "usage".into())
            .w_full()
            .child(
                skeleton::reveal(
                    "usage-reveal",
                    content,
                    self.load_failed.shown(FAILED),
                    || {
                        skeleton::pulse("usage-skeleton", "background", skeleton_rows())
                            .into_any_element()
                    },
                    || skeleton_rows().into_any_element(),
                )
                .w_full(),
            )
    }

    fn usage_reset_controls(
        &self,
        index: usize,
        account: &Account,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Option<AnyElement> {
        let resets = account.resets.as_ref()?;
        // A Codex count is shown even at 0 (known, none left); Z.ai lists
        // only the resets it has.
        if resets.count == 0 && account.provider != "codex" {
            return None;
        }
        let target = (account.account.clone(), resets.credit.clone());
        let confirming = self.usage_reset.confirming.as_ref() == Some(&target);
        let available = !crate::preview::active()
            && account.provider == "codex"
            && resets.count > 0
            && !resets.credit.is_empty()
            && !account.account.is_empty();
        let mut row = h_flex().gap(px(6.0)).flex_none().child(reset_count(
            format!("usage-reset-count-{index}"),
            resets.count,
        ));
        if available && !self.usage_reset.pending {
            let pick = target.clone();
            row = row.child(
                quiet_message_button(
                    format!("usage-use-reset-{index}").into(),
                    t("usage_reset"),
                    window,
                )
                .h_auto()
                .px(px(3.0))
                .border_0()
                .rounded(px(3.0))
                .text_size(px(RESET_SIZE))
                .debug_selector(move || format!("usage-use-reset-{index}"))
                .on_click(cx.listener(move |this, _, _, cx| {
                    if this.usage_reset.pending {
                        return;
                    }
                    this.usage_reset.confirming = Some(pick.clone());
                    this.usage_reset.note = None;
                    cx.notify();
                })),
            );
        }
        let mut controls = v_flex()
            .flex_none()
            .mt(px(3.0))
            .max_w(px(180.0))
            .items_end()
            .gap(px(4.0))
            .child(row);
        if confirming && !self.usage_reset.pending {
            controls = controls
                .child(
                    div()
                        .text_size(px(RESET_SIZE))
                        .text_color(c("f_muted"))
                        .child(t("usage_reset_confirm")),
                )
                .child(
                    h_flex()
                        .gap(px(6.0))
                        .child(
                            quiet_message_button(
                                format!("usage-reset-cancel-{index}").into(),
                                t("cancel"),
                                window,
                            )
                            .debug_selector(move || format!("usage-reset-cancel-{index}"))
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.usage_reset.confirming = None;
                                cx.notify();
                            })),
                        )
                        .child(
                            message_button(
                                format!("usage-reset-confirm-{index}").into(),
                                None,
                                t("usage_reset"),
                                window,
                            )
                            .debug_selector(move || format!("usage-reset-confirm-{index}"))
                            .on_click(cx.listener(
                                move |this, _, _, cx| {
                                    this.reset_usage(target.clone(), cx);
                                },
                            )),
                        ),
                );
        }
        if let Some((who, message)) = &self.usage_reset.note {
            if who == &account.account {
                controls = controls.child(
                    div()
                        .text_size(px(RESET_SIZE))
                        .text_color(c("f_muted"))
                        .child(t(message)),
                );
            }
        }
        Some(controls.into_any_element())
    }

    fn reset_usage(&mut self, target: (String, String), cx: &mut Context<Self>) {
        if self.usage_reset.pending || self.usage_reset.confirming.as_ref() != Some(&target) {
            return;
        }
        if crate::preview::active() {
            return;
        }
        self.usage_reset.pending = true;
        self.usage_reset.confirming = None;
        self.usage_reset.generation += 1;
        self.usage_reset.note = Some((target.0.clone(), "usage_reset_pending"));
        cx.notify();
        let generation = self.usage_reset.generation;
        self._tasks.push(cx.spawn(async move |this, cx| {
            let account = target.0.clone();
            let result = cx.background_spawn(async move {
                crate::control::call("usage.reset", serde_json::json!({
                    "provider": "codex", "account": target.0, "credit": target.1, "confirmed": true
                }))
            }).await;
            let _ = this.update(cx, |this, cx| {
                if generation != this.usage_reset.generation || !this.usage_reset.pending {
                    return;
                }
                this.usage_reset.pending = false;
                this.usage_reset.generation += 1;
                let mut message = "usage_reset_unknown";
                if let Ok(value) = result {
                    message = match value["code"].as_str().unwrap_or_default() {
                        "reset" => "usage_reset_done",
                        "nothing_to_reset" => "usage_reset_unused",
                        "no_credit" | "already_redeemed" | "unavailable" => {
                            "usage_reset_unavailable"
                        }
                        "busy" => "usage_reset_busy",
                        _ => "usage_reset_unknown",
                    };
                    if let Ok(usage) = serde_json::from_value::<Usage>(value["usage"].clone()) {
                        if message == "usage_reset_done" && !usage.error.is_empty() {
                            message = "usage_reset_refreshing";
                        }
                        this.usage = Some(usage);
                    }
                }
                this.usage_reset.note = Some((account, message));
                cx.notify();
            });
        }));
    }
}

/// "1 reset left" (FEN-653: "1 reset" beside the Reset button read twice),
/// at the renewal line's size.
fn reset_count(selector: String, n: u32) -> Div {
    div()
        .flex_none()
        .whitespace_nowrap()
        .text_size(px(RESET_SIZE))
        .text_color(c("f_muted"))
        .debug_selector(move || selector.clone())
        .child(reset_count_label(n, crate::i18n::language()))
}

fn reset_count_label(n: u32, language: &str) -> String {
    crate::i18n::text_in(
        if n == 1 {
            "usage_reset_one"
        } else {
            "usage_reset_count"
        },
        language,
    )
    .replace("{n}", &n.to_string())
}

/// Rows under the tabs, hairlines between them (no cards).
fn usage_list(rows: Vec<AnyElement>) -> Div {
    let n = rows.len();
    v_flex()
        .w_full()
        .children(rows.into_iter().enumerate().flat_map(move |(i, row)| {
            let rule = (i + 1 < n).then(|| {
                div()
                    .mx(px(PAD))
                    .h(px(ui::HAIRLINE))
                    .bg(c("f_sep"))
                    .into_any_element()
            });
            std::iter::once(row).chain(rule)
        }))
}

/// Type, after the TV card scaled to the side lists: name and share as
/// Triggers' descriptions (medium), window and plan as its times, the
/// renewal a step smaller.
const NAME_SIZE: f32 = 12.5;
const SHARE_SIZE: f32 = 12.0;
const WINDOW_SIZE: f32 = 11.5;
const RESET_SIZE: f32 = 11.0;
const ICON: f32 = 14.0;
/// Row inset, as the Sessions cards'.
const PAD: f32 = 11.0;

/// The account's logo: the agents' icons, and the marks of plans that are
/// no agent (Z.ai, #751: its row had an empty slot). One-colour marks take
/// the text colour, so they show in both themes. Anything else: an empty
/// slot, so the names still line up.
pub(super) fn logo(provider: &str) -> AnyElement {
    if let Some(mark) = plan_mark(provider) {
        if matches!(provider, "copilot" | "github-copilot") {
            return gpui::img(SharedString::from(mark))
                .size(px(ICON))
                .flex_none()
                .into_any_element();
        }
        return svg()
            .path(SharedString::from(mark))
            .size(px(ICON))
            .flex_none()
            .text_color(c("f_text"))
            .into_any_element();
    }
    if crate::sessions::agent_icon(provider).is_some() {
        div()
            .size(px(ICON))
            .flex_none()
            .child(ui::agent_icon(provider, ICON))
            .into_any_element()
    } else {
        div().size(px(ICON)).flex_none().into_any_element()
    }
}

/// The mark of a provider that isn't an agent, by Magpie's provider id.
fn plan_mark(provider: &str) -> Option<&'static str> {
    match provider {
        "copilot" | "github-copilot" => Some("programs/copilot-color.svg"),
        "gemini" | "google" => Some("programs/gemini.svg"),
        "zai" => Some("agents/zai.svg"),
        "devin" => Some("agents/devin.svg"),
        _ => None,
    }
}

fn account_view(i: usize, a: &Account, controls: Option<AnyElement>) -> AnyElement {
    let muted = !a.readable;
    let head = h_flex()
        .w_full()
        .gap(px(6.0))
        .child(
            div()
                .when(muted, |d| d.opacity(0.5))
                .child(logo(&a.provider)),
        )
        .child(
            div()
                .flex_none()
                .text_size(px(NAME_SIZE))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if muted { c("f_muted") } else { c("f_text") })
                .child(a.name.clone()),
        )
        .when(!a.plan.is_empty(), |d| {
            d.child(
                div()
                    .min_w_0()
                    .truncate()
                    .text_size(px(WINDOW_SIZE))
                    .text_color(c("f_muted"))
                    .child(a.plan.clone()),
            )
        })
        .child(div().flex_1())
        .when(a.windows.is_empty(), |d| {
            let status = if muted { "unavailable" } else { "signed-in" };
            d.child(
                div()
                    .debug_selector(move || format!("usage-{status}-{i}"))
                    .flex_none()
                    .text_size(px(WINDOW_SIZE))
                    .text_color(c("f_muted"))
                    .child(t(empty_status_key(a))),
            )
        });
    let mut controls = controls;
    v_flex()
        .debug_selector(move || format!("usage-row-{i}"))
        .w_full()
        .px(px(PAD))
        .py(px(10.0))
        .gap(px(7.0))
        .child(head)
        .children(a.windows.iter().enumerate().map(|(j, w)| {
            let reset = match w.name.as_str() {
                "7 days" => controls.take(),
                // Z.ai's resets of its five hours: a count only (FEN-653).
                "5 hours" => a.resets.as_ref().filter(|r| r.five_hour > 0).map(|r| {
                    div()
                        .flex_none()
                        .mt(px(3.0))
                        .child(reset_count(
                            format!("usage-reset-count-{i}-5h"),
                            r.five_hour,
                        ))
                        .into_any_element()
                }),
                _ => None,
            };
            window_view(format!("usage-reset-{i}-{j}"), w, reset)
        }))
        .into_any_element()
}

/// A window: its name and "N% left", the bar under them, the renewal under
/// the bar (relative, its local time on hover), or for a window not started
/// yet (Z.ai's 5 hours before its first request: Magpie has no renewal for
/// it) that it starts with the first request.
fn window_view(id: String, w: &Win, controls: Option<AnyElement>) -> AnyElement {
    let window_id = id.clone();
    let share_id = id.clone();
    let bar_id = id.clone();
    let renewal_id = id.clone();
    let low = w.left < LOW;
    let fill = if low { c("bug") } else { c("orange") };
    let reset = reset_labels(&w.resets_at).full;
    let at: SharedString = reset_at_local(&w.resets_at).into();
    v_flex()
        .debug_selector(move || format!("{window_id}-window"))
        .w_full()
        .child(
            h_flex()
                .w_full()
                .items_baseline()
                .child(
                    div()
                        .min_w_0()
                        .flex_1()
                        .truncate()
                        .text_size(px(WINDOW_SIZE))
                        .text_color(c("f_muted"))
                        .child(window_label(&w.name)),
                )
                .child(
                    div()
                        .debug_selector(move || format!("{share_id}-share"))
                        .flex_none()
                        .text_size(px(SHARE_SIZE))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(if low { c("bug") } else { c("f_text") })
                        .child(t("usage_left").replace("{percent}", &percent(w.left))),
                ),
        )
        // #753: the menu bar's meter (Computers), not a bar of its own.
        .child(
            div()
                .debug_selector(move || format!("{bar_id}-bar"))
                .mt(px(5.0))
                .child(ui::meter((w.left / 100.0) as f32, fill)),
        )
        .child(
            h_flex()
                .w_full()
                .items_start()
                .gap(px(6.0))
                .child(div().flex_1().min_w_0().child(if reset.is_empty() {
                    div()
                        .mt(px(3.0))
                        .text_size(px(RESET_SIZE))
                        .text_color(c("f_muted"))
                        .child(t("usage_not_started"))
                        .into_any_element()
                } else {
                    div()
                        .debug_selector(move || format!("{renewal_id}-renewal"))
                        .id(SharedString::from(id))
                        .mt(px(3.0))
                        // One line whatever sits beside it (FEN-547: the reset count
                        // and button never move the rows); the tooltip has it all.
                        .truncate()
                        .text_size(px(RESET_SIZE))
                        .text_color(c("f_muted"))
                        .tooltip(move |_, cx| cx.new(|_| ui::TextTip(at.clone())).into())
                        .child(reset)
                        .into_any_element()
                }))
                .children(controls),
        )
        .into_any_element()
}

/// The accounts' shape as gray bars, until the first read.
fn skeleton_rows() -> Div {
    usage_list(
        (0..3)
            .map(|i| {
                let win = || {
                    v_flex()
                        .w_full()
                        .child(
                            h_flex()
                                .w_full()
                                .child(skeleton::line(WINDOW_SIZE, px(44.0)))
                                .child(div().flex_1())
                                .child(skeleton::line(SHARE_SIZE, px(54.0))),
                        )
                        .child(div().mt(px(5.0)).child(skeleton::bar(relative(1.0), 2.0)))
                        .child(
                            div()
                                .mt(px(3.0))
                                .child(skeleton::line(RESET_SIZE, px(92.0))),
                        )
                };
                v_flex()
                    .w_full()
                    .px(px(PAD))
                    .py(px(10.0))
                    .gap(px(7.0))
                    .child(
                        h_flex()
                            .gap(px(6.0))
                            .child(skeleton::dot(ICON))
                            .child(skeleton::line(NAME_SIZE, px([78.0, 48.0, 56.0][i]))),
                    )
                    .child(win())
                    .child(win())
                    .into_any_element()
            })
            .collect(),
    )
}

pub(super) fn message_button(
    id: SharedString,
    icon: Option<&'static str>,
    label: impl Into<SharedString>,
    window: &mut Window,
) -> Stateful<Div> {
    message_button_face(id, icon, label, false, window)
}
pub(super) fn quiet_message_button(
    id: SharedString,
    label: impl Into<SharedString>,
    window: &mut Window,
) -> Stateful<Div> {
    message_button_face(id, None, label, true, window)
}
fn message_button_face(
    id: SharedString,
    icon: Option<&'static str>,
    label: impl Into<SharedString>,
    quiet: bool,
    window: &mut Window,
) -> Stateful<Div> {
    let button = h_flex()
        .id(id.clone())
        .flex_none()
        .h(px(26.0))
        .px(px(10.0))
        .gap(px(5.0))
        .rounded(px(7.0))
        .border_1()
        .border_color(if quiet {
            gpui::transparent_black()
        } else {
            c("f_field")
        })
        .text_size(px(12.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(c("f_text"))
        .cursor_pointer();
    if quiet {
        return hover_fade::fill(button, id, window, |hover| {
            c("f_text").opacity(0.06 * hover)
        })
        .active(|s| s.bg(c("f_text").opacity(0.12)))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .child(label.into());
    }
    hover_fade::fill(button, id, window, ui::secondary_fill)
        .active(|s| s.bg(ui::secondary_press()))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .children(icon.map(|name| ui::icon(name, 12.0, c("f_text"))))
        .child(label.into())
}

/// Asks the Fennec menu bar app to open on the Agents tab, and when `agent`
/// is given, expand that agent's row to its model picker (FEN-596 / FEN-609).
#[cfg(target_os = "macos")]
pub(in crate::app) fn open_menubar_panel(agent: Option<&str>) {
    use objc2::runtime::{AnyObject, Bool};
    use objc2::{class, msg_send};
    use objc2_foundation::NSString;

    unsafe {
        let center: *mut AnyObject =
            msg_send![class!(NSDistributedNotificationCenter), defaultCenter];
        if center.is_null() {
            return;
        }
        let name = NSString::from_str("com.runta.fennec.open-panel");
        let object = agent.filter(|s| !s.is_empty()).map(NSString::from_str);
        let obj_ptr: *const NSString = object.as_deref().map_or(std::ptr::null(), |s| s);
        let user_info: *const AnyObject = std::ptr::null();
        let _: () = msg_send![
            center,
            postNotificationName: &*name,
            object: obj_ptr,
            userInfo: user_info,
            deliverImmediately: Bool::YES
        ];
    }
}

#[cfg(not(target_os = "macos"))]
pub(in crate::app) fn open_menubar_panel(_agent: Option<&str>) {}

#[cfg(test)]
mod tests {
    use super::{
        Account, ProviderUsage, Usage, UsageResets, UsageWindow, Win, accounts, percent,
        reset_count_label, reset_labels_in, retry_after, window_label_in,
    };
    use chrono::TimeZone;

    fn window(name: &str, left: f64, at: &str) -> UsageWindow {
        let span_secs = if name.starts_with("5 hours") {
            18_000
        } else if name.starts_with("7 days") {
            604_800
        } else {
            0
        };
        UsageWindow {
            name: name.into(),
            used: 100.0 - left,
            left,
            resets_at: at.into(),
            span_secs,
            aside: false,
        }
    }

    fn win(name: &str, left: f64, at: &str) -> Win {
        Win {
            name: name.into(),
            left,
            resets_at: at.into(),
        }
    }

    #[test]
    fn native_agy_without_quota_keeps_its_status_icon() {
        let usage: Usage = serde_json::from_str(
            r#"{"providers":[{"provider":"agy","name":"Antigravity CLI","plan":"Agent Platform","windows":[]},{"provider":"google","windows":[]}]}"#,
        )
        .unwrap();
        let rows = accounts(&usage);
        assert_eq!(rows.len(), 1);
        assert_eq!(rows[0].plan, "Agent Platform");
        assert!(rows[0].readable);
        assert_eq!(super::empty_status_key(&rows[0]), "usage_signed_in");
        assert!(super::status_window(&rows[0]).is_none());
    }

    #[test]
    fn agy_distinguishes_zero_quota_from_errors() {
        let mut usage: Usage =
            serde_json::from_str(r#"{"providers":[{"provider":"agy","windows":[{"left":0}]}]}"#)
                .unwrap();
        let rows = accounts(&usage);
        assert_eq!(super::status_window(&rows[0]).unwrap().left, 0.0);
        usage.providers[0].error = "invalid_account".into();
        let rows = accounts(&usage);
        assert!(!rows[0].readable);
        assert!(rows[0].windows.is_empty());
        assert_eq!(super::empty_status_key(&rows[0]), "usage_unreadable");
    }

    #[test]
    fn status_preserves_distinct_subscriptions_in_provider_order() {
        let reading = |provider: &str, account: &str| ProviderUsage {
            provider: provider.into(),
            account: account.into(),
            windows: vec![window("7 days", 80.0, "")],
            ..Default::default()
        };
        let mut usage = Usage {
            providers: vec![
                reading("copilot", "github"),
                reading("claude", "claude"),
                reading("codex", "pro"),
                reading("codex", "team"),
                reading("gemini", "personal"),
                reading("cursor", "work"),
                reading("agy", "native"),
                ProviderUsage {
                    provider: "google".into(),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };
        let visible = |usage: &Usage| {
            accounts(usage)
                .into_iter()
                .map(|row| row.account)
                .collect::<Vec<_>>()
        };
        assert_eq!(
            visible(&usage),
            [
                "pro", "team", "claude", "personal", "native", "github", "work"
            ]
        );
        usage.providers[2].error = "offline".into();
        assert_eq!(visible(&usage)[0], "team");
        usage.providers.retain(|row| row.provider != "codex");
        assert_eq!(
            visible(&usage),
            ["claude", "personal", "native", "github", "work"]
        );
    }

    #[test]
    fn status_bar_shows_what_is_left_of_the_7_days() {
        let mut aside = window("Other Models", 0.0, "");
        aside.aside = true;
        let usage = Usage {
            providers: vec![
                ProviderUsage {
                    provider: "codex".into(),
                    windows: vec![
                        aside,
                        window("5 hours", 3.0, "2026-12-01T17:00:00Z"),
                        window("7 days", 7.5, "2026-12-04T18:00:00Z"),
                    ],
                    ..Default::default()
                },
                ProviderUsage {
                    provider: "claude".into(),
                    error: "offline".into(),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };
        let rows = accounts(&usage);
        assert_eq!(
            super::status_window(&rows[0]),
            Some(&win("7 days", 7.5, "2026-12-04T18:00:00Z"))
        );
        assert_eq!(super::status_window(&rows[1]), None);
    }

    #[test]
    fn status_countdown_shows_only_the_duration() {
        let now = chrono::Utc.with_ymd_and_hms(2026, 12, 1, 16, 0, 0).unwrap();
        let label = |at: &str, language: &str| reset_labels_in(at, now, language).countdown;
        assert_eq!(label("2026-12-04T18:00:00Z", "en-US"), "3d2h");
        assert_eq!(label("2026-12-04T16:00:00Z", "en-US"), "3d");
        assert_eq!(label("2026-12-01T19:04:00Z", "en-US"), "3h4m");
        assert_eq!(label("2026-12-01T19:00:00Z", "en-US"), "3h");
        assert_eq!(label("2026-12-01T16:05:00Z", "en-US"), "5m");
        assert_eq!(label("2026-12-01T16:00:10Z", "en-US"), "Resets soon");
        assert_eq!(label("", "en-US"), "");
        assert_eq!(label("invalid", "en-US"), "");
        assert_eq!(
            label("2026-12-04T18:00:00Z", "zh-CN"),
            "3\u{5929}2\u{5c0f}\u{65f6}"
        );
    }

    #[test]
    fn each_account_with_the_windows_worth_a_glance() {
        let u = Usage {
            providers: vec![
                ProviderUsage {
                    provider: "claude".into(),
                    name: "Claude Code".into(),
                    plan: "team".into(),
                    windows: vec![
                        window("7 days", 17.0, "b"),
                        window("7 days · Fable", 100.0, "b"),
                        window("5 hours", 97.0, "a"),
                    ],
                    ..Default::default()
                },
                ProviderUsage {
                    provider: "cursor".into(),
                    name: "Cursor".into(),
                    // FEN-653: Other Models is a pool cursor-agent (Auto)
                    // doesn't draw on; the provider marks it aside.
                    windows: vec![
                        window("Cursor Models", 92.0, "c"),
                        UsageWindow {
                            aside: true,
                            ..window("Other Models", 0.0, "c")
                        },
                        UsageWindow {
                            aside: true,
                            ..window("Grok Bot", 99.0, "c")
                        },
                        window("Total", 78.0, "c"),
                    ],
                    ..Default::default()
                },
                ProviderUsage {
                    provider: "grok".into(),
                    name: "Grok".into(),
                    error: "signed out".into(),
                    ..Default::default()
                },
                ProviderUsage {
                    provider: "grok".into(),
                    name: "Grok".into(),
                    error: "signed out".into(),
                    ..Default::default()
                },
                ProviderUsage {
                    provider: "codex".into(),
                    name: "Codex".into(),
                    plan: "self_serve_business_prolite".into(),
                    error: "revoked".into(),
                    ..Default::default()
                },
            ],
            ..Default::default()
        };
        let account = |provider: &str, name: &str, plan: &str, windows: Vec<Win>| Account {
            provider: provider.into(),
            name: name.into(),
            plan: plan.into(),
            readable: !windows.is_empty(),
            windows,
            account: String::new(),
            resets: None,
        };
        assert_eq!(
            accounts(&u),
            vec![
                // 5 hours before 7 days; the per-model week is left out.
                account(
                    "claude",
                    "Claude Code",
                    "Team",
                    vec![win("5 hours", 97.0, "a"), win("7 days", 17.0, "b")]
                ),
                // No timed windows: the first two the agent draws on, as
                // Magpie lists them; the Total shows what is left overall.
                account(
                    "cursor",
                    "Cursor",
                    "",
                    vec![win("Cursor Models", 92.0, "c"), win("Total", 78.0, "c")]
                ),
                account("codex", "Codex", "Business", vec![]),
                account("grok", "Grok", "", vec![]),
            ]
        );
        assert!(accounts(&Usage::default()).is_empty());
    }

    #[test]
    fn plans_read_as_their_names() {
        use super::plan_label;
        assert_eq!(plan_label("self_serve_business_prolite"), "Business");
        assert_eq!(plan_label("business"), "Business");
        assert_eq!(plan_label("enterprise"), "Enterprise");
        assert_eq!(plan_label("pro"), "Pro");
        assert_eq!(plan_label("team"), "Team");
        assert_eq!(plan_label("Team"), "Team");
        assert_eq!(plan_label(""), "");
    }

    #[test]
    fn window_names_in_the_persons_language() {
        assert_eq!(window_label_in("1 day", "en-US"), "1 day");
        assert_eq!(window_label_in("5 hours", "en-US"), "5 hours");
        assert_eq!(window_label_in("7 days · Fable", "en-US"), "7 days · Fable");
        assert_eq!(window_label_in("MCP · Month", "en-US"), "MCP · Month");
        let zh = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(
            window_label_in("1 day", "zh-CN"),
            zh("usage_day").replace("{n}", "1")
        );
        assert_eq!(
            window_label_in("5 hours", "zh-CN"),
            zh("usage_hours").replace("{n}", "5")
        );
        assert_eq!(
            window_label_in("7 days · Fable", "zh-CN"),
            zh("usage_days").replace("{n}", "7") + " · Fable"
        );
        assert_eq!(
            window_label_in("1 week", "zh-CN"),
            zh("usage_week").replace("{n}", "1")
        );
        assert_eq!(
            window_label_in("30 minutes", "zh-CN"),
            zh("usage_minutes").replace("{n}", "30")
        );
        assert_eq!(
            window_label_in("1 month", "zh-CN"),
            zh("usage_month").replace("{n}", "1")
        );
        assert_eq!(window_label_in("Total", "zh-CN"), zh("usage_total"));
        assert_eq!(
            window_label_in("Cursor Models", "zh-CN"),
            zh("usage_cursor_models")
        );
        assert_eq!(
            window_label_in("Other Models", "zh-CN"),
            zh("usage_other_models")
        );
        assert_eq!(
            window_label_in("MCP · Month", "zh-CN"),
            format!("MCP · {}", zh("usage_period_month"))
        );
    }

    #[test]
    fn usage_copy_is_localized_in_en_and_zh_and_uses_unavailable() {
        let en = |key: &str| crate::i18n::text_in(key, "en-US");
        let zh = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(en("usages"), "Usages");
        assert_eq!(en("usage_unreadable"), "Unavailable");
        assert_ne!(en("usage_unreadable"), "Can't read");
        assert_ne!(zh("usages"), "Usages");
        assert_ne!(zh("usage_unreadable"), "Unavailable");
        let keys = [
            "usages",
            "no_usage",
            "usage_unreadable",
            "usage_left",
            "usage_not_started",
            "usage_resets_soon",
            "usage_resets_in_m",
            "usage_resets_in_h",
            "usage_resets_in_hm",
            "usage_resets_in_d",
            "usage_resets_in_dh",
            "usage_sign_in",
            "usage_reset",
            "usage_reset_one",
            "usage_reset_count",
            "usage_reset_confirm",
            "usage_reset_pending",
            "usage_reset_done",
            "usage_reset_unused",
            "usage_reset_unavailable",
            "usage_reset_busy",
            "usage_reset_unknown",
            "usage_reset_refreshing",
            "usage_minute",
            "usage_minutes",
            "usage_hour",
            "usage_hours",
            "usage_day",
            "usage_days",
            "usage_week",
            "usage_weeks",
            "usage_month",
            "usage_months",
            "usage_period_day",
            "usage_period_week",
            "usage_period_month",
            "usage_total",
            "usage_cursor_models",
            "usage_other_models",
        ];
        for key in keys {
            let e = en(key);
            let z = zh(key);
            assert_ne!(e, key, "missing en-US for {key}");
            assert_ne!(z, key, "missing zh-CN for {key}");
            assert_ne!(z, e, "zh-CN for {key} was left in English: {z}");
            assert!(
                z.chars().any(|c| !c.is_ascii()),
                "zh-CN for {key} has no localized characters: {z}"
            );
            assert!(
                !z.to_ascii_lowercase().contains("reset"),
                "zh-CN for {key} still contains English reset: {z}"
            );
        }
    }

    /// #751: every provider Magpie reports today has a logo (an agent icon
    /// or a plan's mark), and each mark is embedded.
    #[test]
    fn every_provider_has_a_logo() {
        for provider in [
            "copilot",
            "github-copilot",
            "agy",
            "gemini",
            "google",
            "claude",
            "codex",
            "cursor",
            "kimi-code",
            "grok",
            "zai",
            "devin",
        ] {
            let mark = super::plan_mark(provider);
            assert!(
                mark.is_some() || crate::sessions::agent_icon(provider).is_some(),
                "{provider} has no logo"
            );
            if let Some(mark) = mark {
                assert!(
                    crate::ui::FILES.iter().any(|(path, _)| *path == mark),
                    "{mark} isn't embedded"
                );
            }
        }
    }

    #[test]
    fn copilot_usage_uses_the_native_color_logo() {
        assert_eq!(
            super::plan_mark("copilot"),
            Some("programs/copilot-color.svg")
        );
        assert_eq!(
            super::plan_mark("github-copilot"),
            Some("programs/copilot-color.svg")
        );
    }

    #[test]
    fn failed_reads_are_tried_again_sooner_first() {
        let secs: Vec<u64> = (0..7).map(|i| retry_after(i).as_secs()).collect();
        assert_eq!(secs, vec![1, 2, 4, 8, 15, 15, 15]);
    }

    #[test]
    fn percent_never_rounds_to_full_or_empty() {
        assert_eq!(percent(17.4), "17%");
        assert_eq!(percent(99.6), "99%");
        assert_eq!(percent(0.2), "1%");
        assert_eq!(percent(0.0), "0%");
        assert_eq!(percent(100.0), "100%");
    }

    #[test]
    fn resets_read_as_time_from_now() {
        let now = chrono::Utc
            .with_ymd_and_hms(2026, 12, 1, 16, 0, 30)
            .unwrap();
        let en = |at: &str| reset_labels_in(at, now, "en-US").full;
        assert_eq!(en("2026-12-01T19:40:30Z"), "Resets in 3h 40m");
        assert_eq!(en("2026-12-01T19:00:30Z"), "Resets in 3h");
        assert_eq!(en("2026-12-01T16:41:00Z"), "Resets in 40m");
        // FEN-653: past a day, days and hours, never rounded.
        assert_eq!(en("2026-12-08T03:05:53Z"), "Resets in 6d 11h");
        assert_eq!(en("2026-12-03T12:00:30Z"), "Resets in 1d 20h"); // was "2d"
        assert_eq!(en("2026-12-02T16:00:30Z"), "Resets in 1d");
        assert_eq!(en("2026-12-02T17:00:00Z"), "Resets in 1d");
        assert_eq!(en("2026-12-03T15:59:30Z"), "Resets in 1d 23h");
        assert_eq!(en("2026-12-01T15:00:00Z"), "Resets soon");
        assert_eq!(en(""), "");
        let zh = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(
            reset_labels_in("2026-12-01T19:40:30Z", now, "zh-CN").full,
            zh("usage_resets_in_hm")
                .replace("{h}", "3")
                .replace("{m}", "40")
        );
        assert_eq!(
            reset_labels_in("2026-12-03T12:00:30Z", now, "zh-CN").full,
            zh("usage_resets_in_dh")
                .replace("{d}", "1")
                .replace("{h}", "20")
        );
        assert_eq!(
            reset_labels_in("2026-12-02T16:00:30Z", now, "zh-CN").full,
            zh("usage_resets_in_d").replace("{d}", "1")
        );
    }

    /// FEN-653: the Chinese count beside Reset ("1 reset Reset") read twice;
    /// the count says what is left.
    #[test]
    fn reset_counts_say_what_is_left() {
        assert_eq!(reset_count_label(1, "en-US"), "1 reset left");
        assert_eq!(reset_count_label(4, "en-US"), "4 resets left");
        assert_eq!(reset_count_label(0, "en-US"), "0 resets left");
        let zh = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(reset_count_label(1, "zh-CN"), zh("usage_reset_one"));
        assert_eq!(
            reset_count_label(4, "zh-CN"),
            zh("usage_reset_count").replace("{n}", "4")
        );
        // The count leads with what can still be done, then the number.
        assert!(
            zh("usage_reset_count").ends_with("{n} \u{6b21}"),
            "{}",
            zh("usage_reset_count")
        );
        for language in ["zh-TW", "ja", "ko"] {
            for key in [
                "usage_reset_one",
                "usage_reset_count",
                "usage_resets_in_dh",
                "usage_sign_in",
            ] {
                let text = crate::i18n::text_in(key, language);
                assert_ne!(
                    text,
                    crate::i18n::text_in(key, "en-US"),
                    "{key} has no {language}"
                );
            }
        }
    }

    /// FEN-653: Z.ai's resets show as counts with no button (they are spent
    /// on Z.ai's page); Claude's stay unknown.
    #[test]
    fn zai_resets_are_shown_and_claude_stays_unknown() {
        let zai = ProviderUsage {
            provider: "zai".into(),
            name: "Z.ai".into(),
            windows: vec![window("5 hours", 100.0, ""), window("7 days", 0.0, "z")],
            resets: Some(UsageResets {
                count: 4,
                five_hour: 0,
                credit: String::new(),
            }),
            ..Default::default()
        };
        let claude = ProviderUsage {
            provider: "claude".into(),
            resets: Some(UsageResets {
                count: 2,
                ..Default::default()
            }),
            ..zai.clone()
        };
        let rows = accounts(&Usage {
            providers: vec![zai, claude],
            ..Default::default()
        });
        assert_eq!(
            rows[1]
                .resets
                .as_ref()
                .map(|r| (r.count, r.credit.is_empty())),
            Some((4, true))
        );
        assert_eq!(rows[0].resets, None);
    }
}
