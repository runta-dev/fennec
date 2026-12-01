//! FEN-472: what is left of the subscriptions the agents run on (Claude,
//! Codex, ...), pinned at the bottom of the right pane under whichever tab
//! is open (Sessions, Watchers, FEN-470's agenda), so it never competes with
//! them for a tab. One row per account: its name, a bar of what is left (it
//! empties as the allowance is used, like a battery), the share left and
//! when the window that runs out first renews, in local time.
//!
//! The board reads the cloud computer's Magpie (`GET /v1/usage`, at most
//! every 2 minutes on its side); this reads the board every 5 minutes, a
//! timer and nothing else, so it adds no idle frames. Until the first read
//! the rows are skeleton bars; accounts that can't be read (signed out) and
//! a board with no subscriptions show nothing.
use super::*;
use crate::ui::c;
use chrono::{DateTime, Datelike, Local, TimeZone};
use serde::Deserialize;

/// How often the desktop reads the board's usage. A 5-hour window moves a
/// few percent in 5 minutes of heavy use; the board caches Magpie for 2.
const POLL: std::time::Duration = std::time::Duration::from_secs(300);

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

/// One row: an account's name and the window that runs out first.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Row {
    pub name: String,
    pub left: f64,
    pub resets_at: String,
}

/// The rows to show: readable accounts, each by its headline window. When
/// a provider has two readable accounts, each says which.
pub(crate) fn rows(u: &Usage) -> Vec<Row> {
    let readable: Vec<&ProviderUsage> = u.providers.iter().filter(|p| p.error.is_empty() && !p.windows.is_empty()).collect();
    readable
        .iter()
        .filter_map(|p| {
            let w = headline(&p.windows)?;
            let twin = readable.iter().filter(|q| q.provider == p.provider).count() > 1;
            let name = match (twin, p.plan.is_empty()) {
                (true, false) => format!("{} {}", p.name, plan_label(&p.plan)),
                _ => p.name.clone(),
            };
            Some(Row { name, left: w.left.clamp(0.0, 100.0), resets_at: w.resets_at.clone() })
        })
        .collect()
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

impl FennecWindow {
    /// Reads the usage now and every `POLL` after.
    pub(crate) fn follow_usage(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            loop {
                let read = cx.background_spawn(async move { fetch_usage() }).await;
                let gone = this
                    .update(cx, |this, cx| {
                        match read {
                            Ok(u) => {
                                this.load_failed.remove(FAILED);
                                if this.usage.as_ref() != Some(&u) {
                                    this.usage = Some(u);
                                    cx.notify();
                                }
                            }
                            // A later failure keeps what is shown.
                            Err(_) if this.usage.is_none() => {
                                if this.load_failed.insert(FAILED.into()) {
                                    cx.notify();
                                }
                            }
                            Err(_) => {}
                        }
                    })
                    .is_err();
                if gone {
                    break;
                }
                cx.background_executor().timer(POLL).await;
            }
        }));
    }

    /// The footer under the right pane's list; None when there is nothing
    /// to show (no subscriptions, or the board couldn't be read at all).
    pub(super) fn usage_footer(&self) -> Option<AnyElement> {
        let rows = match &self.usage {
            Some(u) => {
                let rows = rows(u);
                if rows.is_empty() {
                    return None;
                }
                Some(rows)
            }
            None if self.load_failed.contains(FAILED) => return None,
            None => None,
        };
        let content = rows.map(|rows| {
            v_flex()
                .w_full()
                .children(rows.iter().enumerate().map(|(i, r)| usage_row(i, r)))
                .into_any_element()
        });
        Some(
            v_flex()
                .id("usage-footer")
                .debug_selector(|| "usage-footer".into())
                .w_full()
                .flex_none()
                .sep_t()
                .px(px(14.0))
                .pt(px(10.0))
                .pb(px(12.0))
                .child(div().pb(px(4.0)).text_size(px(12.0)).text_color(c("f_muted")).child(t("usage")))
                .child(
                    skeleton::reveal(
                        "usage-reveal",
                        content,
                        false,
                        || skeleton::pulse("usage-skeleton", "background", skeleton_rows()).into_any_element(),
                        || skeleton_rows().into_any_element(),
                    )
                    .w_full(),
                )
                .into_any_element(),
        )
    }
}

/// Column widths, so the bars line up from row to row.
const NAME_W: f32 = 84.0;
const LEFT_W: f32 = 36.0;
const RESET_W: f32 = 78.0;
const ROW_H: f32 = 24.0;
const BAR_H: f32 = 4.0;

fn usage_row(i: usize, r: &Row) -> impl IntoElement {
    let fill = if r.left <= 0.0 {
        c("bug")
    } else if r.left < LOW {
        c("orange")
    } else {
        c("f_muted")
    };
    h_flex()
        .debug_selector(move || format!("usage-row-{i}"))
        .w_full()
        .h(px(ROW_H))
        .gap(px(8.0))
        .text_size(px(12.0))
        .child(div().w(px(NAME_W)).flex_none().truncate().text_color(c("f_text")).child(r.name.clone()))
        .child(
            div()
                .flex_1()
                .min_w_0()
                .h(px(BAR_H))
                .rounded(px(BAR_H / 2.0))
                .bg(c("f_line"))
                .child(div().h_full().w(relative((r.left / 100.0) as f32)).rounded(px(BAR_H / 2.0)).bg(fill)),
        )
        .child(
            h_flex()
                .w(px(LEFT_W))
                .flex_none()
                .justify_end()
                .text_color(if r.left < LOW { fill } else { c("f_text") })
                .child(percent(r.left)),
        )
        .child(
            h_flex()
                .w(px(RESET_W))
                .flex_none()
                .justify_end()
                .text_color(c("f_muted"))
                .child(div().truncate().child(reset_label(&r.resets_at))),
        )
}

/// The rows' shape as gray bars, until the first read.
fn skeleton_rows() -> Div {
    v_flex().w_full().children((0..2).map(|i| {
        h_flex()
            .w_full()
            .h(px(ROW_H))
            .gap(px(8.0))
            .child(div().w(px(NAME_W)).flex_none().child(skeleton::line(12.0, px(if i == 0 { 70.0 } else { 46.0 }))))
            .child(div().flex_1().child(skeleton::bar(relative(1.0), BAR_H)))
            .child(h_flex().w(px(LEFT_W)).flex_none().justify_end().child(skeleton::line(12.0, px(26.0))))
            .child(h_flex().w(px(RESET_W)).flex_none().justify_end().child(skeleton::line(12.0, px(54.0))))
    }))
}

#[cfg(test)]
mod tests {
    use super::{headline, percent, reset_label_in, rows, ProviderUsage, Row, Usage, UsageWindow};
    use chrono::{FixedOffset, TimeZone};

    fn window(name: &str, left: f64, at: &str) -> UsageWindow {
        let span_secs = if name.ends_with("hours") { 18_000 } else if name.starts_with("7 days") { 604_800 } else { 0 };
        UsageWindow { name: name.into(), used: 100.0 - left, left, resets_at: at.into(), span_secs }
    }

    #[test]
    fn one_row_per_readable_account_by_its_tightest_window() {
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
                ProviderUsage { provider: "codex".into(), name: "Codex".into(), plan: "self_serve_business_prolite".into(), windows: vec![window("7 days", 40.0, "2026-12-04T09:24:20Z")], ..Default::default() },
                ProviderUsage { provider: "grok".into(), name: "Grok".into(), error: "signed out".into(), ..Default::default() },
            ],
            ..Default::default()
        };
        assert_eq!(
            rows(&u),
            vec![
                Row { name: "Claude Code".into(), left: 17.0, resets_at: "2026-12-03T10:00:00Z".into() },
                Row { name: "Codex Pro".into(), left: 100.0, resets_at: "2026-12-08T03:05:53Z".into() },
                Row { name: "Codex Prolite".into(), left: 40.0, resets_at: "2026-12-04T09:24:20Z".into() },
            ]
        );
        assert!(rows(&Usage::default()).is_empty());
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
