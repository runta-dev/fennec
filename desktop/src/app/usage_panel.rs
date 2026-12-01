//! FEN-472: what is left of the subscriptions the agents run on (Claude,
//! Codex, ...): the right pane's Usages tab (#699: its own tab beside
//! Agenda, Sessions and Triggers). One row per account: its name, a bar of
//! what is left (it empties as the allowance is used, like a battery), the
//! share left and when its headline window renews, in local time.
//!
//! The board reads the cloud computer's Magpie (`GET /v1/usage`, at most
//! every 2 minutes on its side). This reads the board when the tab opens and
//! while it is open when the channel moves, like the Agenda: no timer, no
//! frames. Until the first read the rows are skeleton bars; accounts that
//! can't be read (signed out) have no row.
use super::*;
use crate::ui::{self, c};
use chrono::{DateTime, Datelike, Local, TimeZone};
use serde::Deserialize;

/// Below this share left a bar turns orange, and red when it is empty.
const LOW: f64 = 20.0;

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub(crate) struct Usage {
    pub providers: Vec<ProviderUsage>,
    pub read_at: String,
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
    pub error: String,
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
}

/// One row: an account's name and the window that runs out first, or
/// (`left: None`) an account that can't be read now.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Row {
    pub name: String,
    pub left: Option<f64>,
    pub resets_at: String,
}

/// The rows to show: readable accounts, each by its headline window, then
/// the ones that can't be read (#719: signed out, revoked), each its own
/// row so one account never fails the tab. When a provider has two
/// accounts, each says which by its plan; same-named unreadable rows show
/// once.
pub(crate) fn rows(u: &Usage) -> Vec<Row> {
    let listed: Vec<&ProviderUsage> = u.providers.iter().filter(|p| !p.error.is_empty() || !p.windows.is_empty()).collect();
    let mut out: Vec<Row> = Vec::new();
    for p in &listed {
        let twin = listed.iter().filter(|q| q.provider == p.provider).count() > 1;
        let name = match (twin, p.plan.is_empty()) {
            (true, false) => format!("{} {}", p.name, plan_label(&p.plan)),
            _ => p.name.clone(),
        };
        let row = match headline(&p.windows) {
            Some(w) if p.error.is_empty() => Row { name, left: Some(w.left.clamp(0.0, 100.0)), resets_at: w.resets_at.clone() },
            _ => Row { name, left: None, resets_at: String::new() },
        };
        if row.left.is_none() && out.iter().any(|r| r.left.is_none() && r.name == row.name) {
            continue;
        }
        out.push(row);
    }
    out
}

/// The window a row shows: the tightest of the timed ones (5 hours, 7 days:
/// what runs out first). An account with none (Cursor: per-model shares of
/// one month) shows its Total, so one model group at 0% doesn't read as the
/// whole account being empty; failing that, its tightest.
fn headline(windows: &[UsageWindow]) -> Option<&UsageWindow> {
    let least = |a: &&UsageWindow, b: &&UsageWindow| a.left.total_cmp(&b.left);
    windows
        .iter()
        .filter(|w| w.span_secs > 0)
        .min_by(least)
        .or_else(|| windows.iter().find(|w| w.name == "Total"))
        .or_else(|| windows.iter().min_by(least))
}

/// A plan as the vendor names it ("pro", "self_serve_business_prolite") in
/// a few readable words.
fn plan_label(plan: &str) -> String {
    let word = plan.rsplit('_').next().unwrap_or(plan);
    let mut chars = word.chars();
    chars.next().map(|f| f.to_uppercase().chain(chars).collect()).unwrap_or_default()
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

/// When a window renews, in local time: the clock today, the weekday and
/// clock within the week, else the date.
pub(crate) fn reset_label(at: &str) -> String {
    reset_label_in(at, &Local::now(), crate::i18n::language())
}

fn reset_label_in<Tz: TimeZone>(at: &str, now: &DateTime<Tz>, language: &str) -> String
where
    Tz::Offset: std::fmt::Display,
{
    let Ok(t) = DateTime::parse_from_rfc3339(at) else { return String::new() };
    let t = t.with_timezone(&now.timezone());
    let time = if language == "zh-CN" { t.format("%H:%M") } else { t.format("%-I:%M %p") }.to_string();
    let text = |key: &str| crate::i18n::text_in(key, language);
    match (t.date_naive() - now.date_naive()).num_days() {
        ..=0 => time,
        1..=6 => text("usage_weekday")
            .replace("{weekday}", &text(&format!("weekday_short_{}", t.weekday().number_from_monday())))
            .replace("{time}", &time),
        _ => text("usage_date")
            .replace("{month}", &t.format("%b").to_string())
            .replace("{m}", &t.month().to_string())
            .replace("{day}", &t.day().to_string()),
    }
}

/// Fetches the usage from the board (off the main thread).
fn fetch_usage() -> anyhow::Result<Usage> {
    Ok(serde_json::from_value(crate::board::call("GET", "/v1/usage", None)?)?)
}

const FAILED: &str = "usage";

/// How long to wait before trying a failed first read again: 2, 4, 8, 16,
/// then every 30 seconds, while the tab is open.
fn retry_after(tries: usize) -> std::time::Duration {
    std::time::Duration::from_secs((2u64 << tries.min(4)).min(30))
}

impl FennecWindow {
    /// Reads the usage (the tab opened, or its channel moved). A read that
    /// fails before anything is shown is tried again, sooner first, while
    /// the tab stays open (#719: the first read after an install ran while
    /// the cloud connection was still coming back, and nothing retried;
    /// the reads also lacked the board scope, so all of them failed).
    /// No timer otherwise.
    pub(super) fn usage_tab_opened(&mut self, cx: &mut Context<Self>) {
        if self.usage_reading {
            return;
        }
        self.usage_reading = true;
        self._tasks.push(cx.spawn(async move |this, cx| {
            let mut tries = 0usize;
            loop {
                // Board calls carry the window's board scope (on this Mac's
                // board, `control_call` refuses a call without one: #719).
                let scope = this.update(cx, |this, _| this.board_scope.clone()).ok().flatten();
                let read = match scope {
                    Some(scope) => cx.background_spawn(async move { scope.run(fetch_usage) }).await,
                    None => Err(anyhow::anyhow!("board not connected yet")),
                };
                let again = this.update(cx, |this, cx| {
                    match read {
                        Ok(u) => {
                            let failed = this.load_failed.remove(FAILED);
                            if failed || this.usage.as_ref() != Some(&u) {
                                this.usage = Some(u);
                                cx.notify();
                            }
                        }
                        Err(e) => {
                            tracing::warn!("usage: read failed: {e:#}");
                            // A later failure keeps what is shown.
                            if this.usage.is_none() && this.load_failed.insert(FAILED.into()) {
                                cx.notify();
                            }
                        }
                    }
                    let again = this.usage.is_none() && this.side_tab == SideTab::Usage;
                    if !again {
                        this.usage_reading = false;
                    }
                    again
                });
                match again {
                    Ok(true) => {
                        cx.background_executor().timer(retry_after(tries)).await;
                        tries += 1;
                    }
                    _ => break,
                }
            }
        }));
    }

    /// The Usages tab.
    pub(super) fn usage_view(&self) -> impl IntoElement {
        let content = self.usage.as_ref().map(|u| {
            let rows = rows(u);
            if rows.is_empty() {
                // FEN-414: one light line, nothing else.
                return div()
                    .id("no-usage")
                    .debug_selector(|| "no-usage".into())
                    .py(px(40.0))
                    .flex()
                    .justify_center()
                    .text_size(px(12.5))
                    .text_color(c("f_muted"))
                    .child(t("no_usage"))
                    .into_any_element();
            }
            usage_list(rows.iter().enumerate().map(|(i, r)| usage_row(i, r)).collect()).into_any_element()
        });
        v_flex().id("usage").debug_selector(|| "usage".into()).w_full().child(
            skeleton::reveal(
                "usage-reveal",
                content,
                self.load_failed.contains(FAILED),
                || skeleton::pulse("usage-skeleton", "background", skeleton_rows()).into_any_element(),
                || skeleton_rows().into_any_element(),
            )
            .w_full(),
        )
    }
}

/// Rows under the tabs, hairlines between them (no cards).
fn usage_list(rows: Vec<AnyElement>) -> Div {
    let n = rows.len();
    v_flex().w_full().pt(px(SIDE_LIST_TOP)).children(rows.into_iter().enumerate().flat_map(move |(i, row)| {
        let rule = (i + 1 < n).then(|| div().mx(px(PAD)).h(px(ui::HAIRLINE)).bg(c("f_sep")).into_any_element());
        std::iter::once(row).chain(rule)
    }))
}

/// Column widths, so the bars line up from row to row.
const NAME_W: f32 = 96.0;
const LEFT_W: f32 = 38.0;
const RESET_W: f32 = 80.0;
const ROW_H: f32 = 38.0;
const BAR_H: f32 = 4.0;
/// Row inset, as the Sessions cards'.
const PAD: f32 = 11.0;

fn usage_row(i: usize, r: &Row) -> AnyElement {
    let base = h_flex()
        .debug_selector(move || format!("usage-row-{i}"))
        .w_full()
        .h(px(ROW_H))
        .px(px(PAD))
        .gap(px(10.0))
        .text_size(px(13.0));
    let Some(left) = r.left else {
        // Can't be read now: the name and one muted word, no bar.
        return base
            .child(div().w(px(NAME_W)).flex_none().truncate().text_color(c("f_muted")).child(r.name.clone()))
            .child(div().flex_1())
            .child(div().flex_none().text_color(c("f_muted")).child(t("usage_unreadable")))
            .into_any_element();
    };
    let fill = if left <= 0.0 {
        c("bug")
    } else if left < LOW {
        c("orange")
    } else {
        c("f_muted")
    };
    base.child(div().w(px(NAME_W)).flex_none().truncate().text_color(c("f_text")).child(r.name.clone()))
        .child(
            div()
                .flex_1()
                .min_w_0()
                .h(px(BAR_H))
                .rounded(px(BAR_H / 2.0))
                .bg(c("f_line"))
                .child(div().h_full().w(relative((left / 100.0) as f32)).rounded(px(BAR_H / 2.0)).bg(fill)),
        )
        .child(
            h_flex()
                .w(px(LEFT_W))
                .flex_none()
                .justify_end()
                .text_color(if left < LOW { fill } else { c("f_text") })
                .child(percent(left)),
        )
        .child(
            h_flex()
                .w(px(RESET_W))
                .flex_none()
                .justify_end()
                .text_color(c("f_muted"))
                .child(div().truncate().child(reset_label(&r.resets_at))),
        )
        .into_any_element()
}

/// The rows' shape as gray bars, until the first read.
fn skeleton_rows() -> Div {
    usage_list((0..3).map(|i| {
        h_flex()
            .w_full()
            .h(px(ROW_H))
            .px(px(PAD))
            .gap(px(10.0))
            .child(div().w(px(NAME_W)).flex_none().child(skeleton::line(13.0, px([78.0, 48.0, 56.0][i]))))
            .child(div().flex_1().child(skeleton::bar(relative(1.0), BAR_H)))
            .child(h_flex().w(px(LEFT_W)).flex_none().justify_end().child(skeleton::line(13.0, px(28.0))))
            .child(h_flex().w(px(RESET_W)).flex_none().justify_end().child(skeleton::line(13.0, px(56.0))))
            .into_any_element()
    }).collect())
}

#[cfg(test)]
mod tests {
    use super::{headline, percent, reset_label_in, retry_after, rows, ProviderUsage, Row, Usage, UsageWindow};
    use chrono::{FixedOffset, TimeZone};

    fn window(name: &str, left: f64, at: &str) -> UsageWindow {
        let span_secs = if name.ends_with("hours") { 18_000 } else if name.starts_with("7 days") { 604_800 } else { 0 };
        UsageWindow { name: name.into(), used: 100.0 - left, left, resets_at: at.into(), span_secs }
    }

    #[test]
    fn a_row_per_account_and_unreadable_ones_on_their_own() {
        let u = Usage {
            providers: vec![
                ProviderUsage {
                    provider: "claude".into(),
                    name: "Claude Code".into(),
                    plan: "team".into(),
                    windows: vec![window("5 hours", 97.0, "2026-12-01T19:40:00Z"), window("7 days", 17.0, "2026-12-03T10:00:00Z")],
                    ..Default::default()
                },
                ProviderUsage { provider: "codex".into(), name: "Codex".into(), plan: "pro".into(), windows: vec![window("7 days", 100.0, "2026-12-08T03:05:53Z")], ..Default::default() },
                ProviderUsage { provider: "grok".into(), name: "Grok".into(), error: "signed out".into(), ..Default::default() },
                ProviderUsage { provider: "grok".into(), name: "Grok".into(), error: "signed out".into(), ..Default::default() },
                ProviderUsage { provider: "codex".into(), name: "Codex".into(), plan: "self_serve_business_prolite".into(), error: "revoked".into(), ..Default::default() },
            ],
            ..Default::default()
        };
        assert_eq!(
            rows(&u),
            vec![
                Row { name: "Claude Code".into(), left: Some(17.0), resets_at: "2026-12-03T10:00:00Z".into() },
                Row { name: "Codex Pro".into(), left: Some(100.0), resets_at: "2026-12-08T03:05:53Z".into() },
                Row { name: "Grok".into(), left: None, resets_at: String::new() },
                Row { name: "Codex Prolite".into(), left: None, resets_at: String::new() },
            ]
        );
        assert!(rows(&Usage::default()).is_empty());
    }

    #[test]
    fn failed_reads_are_tried_again_sooner_first() {
        let secs: Vec<u64> = (0..7).map(|i| retry_after(i).as_secs()).collect();
        assert_eq!(secs, vec![2, 4, 8, 16, 30, 30, 30]);
    }

    #[test]
    fn a_row_shows_what_runs_out_first_or_the_accounts_total() {
        // Timed windows: the tightest of them, even under a fuller untimed one.
        let claude = [window("5 hours", 97.0, ""), window("7 days", 17.0, ""), window("MCP · Month", 5.0, "")];
        assert_eq!(headline(&claude).unwrap().name, "7 days");
        // Cursor: no timed windows; its Total, not "Other Models" at 0%.
        let cursor = [window("Cursor Models", 92.0, ""), window("Other Models", 0.0, ""), window("Total", 78.0, "")];
        assert_eq!(headline(&cursor).unwrap().name, "Total");
        let bare = [window("A", 60.0, ""), window("B", 40.0, "")];
        assert_eq!(headline(&bare).unwrap().name, "B");
        assert!(headline(&[]).is_none());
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
    fn resets_read_in_local_time() {
        let sgt = FixedOffset::east_opt(8 * 3600).unwrap();
        let now = sgt.with_ymd_and_hms(2026, 12, 1, 22, 50, 0).unwrap();
        // 19:40Z is 03:40 the next morning in Singapore.
        let zh = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(reset_label_in("2026-12-01T19:40:00Z", &now, "zh-CN"), format!("{} 03:40", zh("weekday_short_3")));
        assert_eq!(reset_label_in("2026-12-01T19:40:00Z", &now, "en-US"), "Wed 3:40 AM");
        assert_eq!(reset_label_in("2026-12-01T15:30:00Z", &now, "zh-CN"), "23:30");
        assert_eq!(reset_label_in("2026-12-01T15:30:00Z", &now, "en-US"), "11:30 PM");
        assert_eq!(reset_label_in("2026-12-03T10:00:00Z", &now, "en-US"), "Thu 6:00 PM");
        assert_eq!(reset_label_in("2026-12-08T03:05:53Z", &now, "zh-CN"), zh("usage_date").replace("{m}", "12").replace("{day}", "8"));
        assert_eq!(reset_label_in("2026-12-08T03:05:53Z", &now, "en-US"), "Dec 8");
        assert_eq!(reset_label_in("", &now, "en-US"), "");
    }
}
