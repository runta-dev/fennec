//! Board times in the user's own time zone (THI-119).
//!
//! The board stores RFC 3339 times in UTC (`2026-11-25T07:30:57.553Z`).
//! Everything the desktop shows goes through here so a user in Singapore
//! sees 15:30, not 07:30. A string that doesn't parse is shown as is.

use chrono::{DateTime, Datelike, Local, TimeZone};

fn parse<Tz: TimeZone>(at: &str, tz: &Tz) -> Option<DateTime<Tz>> {
    DateTime::parse_from_rfc3339(at).ok().map(|t| t.with_timezone(tz))
}

fn format_in<Tz: TimeZone>(at: &str, tz: &Tz, fmt: &str) -> String
where
    Tz::Offset: std::fmt::Display,
{
    parse(at, tz).map_or_else(|| at.to_owned(), |t| t.format(fmt).to_string())
}

/// FEN-983: a short date ("Nov 6" in English, numeric month-day in zh-CN) in the app's language.
pub fn month_day<D: Datelike>(d: &D) -> String {
    month_day_in(d, crate::i18n::language())
}

fn month_day_in<D: Datelike>(d: &D, language: &str) -> String {
    if language == "zh-CN" {
        format!("{}\u{6708}{}\u{65e5}", d.month(), d.day())
    } else {
        format!("{} {}", MONTHS[d.month0() as usize], d.day())
    }
}

/// FEN-1135: a day heading for the Activities timeline in the app's language:
/// "Mon Dec 7" in English, localized month-day + weekday in zh-CN. Days outside `this_year`
/// carry the year ("Mon Dec 7, 2025", or year-month-day + weekday in zh-CN).
pub fn day_heading<D: Datelike>(d: &D, this_year: i32) -> String {
    day_heading_in(d, this_year, crate::i18n::language())
}

fn day_heading_in<D: Datelike>(d: &D, this_year: i32, language: &str) -> String {
    let weekday = d.weekday().num_days_from_monday() as usize;
    let other_year = d.year() != this_year;
    if language == "zh-CN" {
        let year = if other_year { format!("{}\u{5e74}", d.year()) } else { String::new() };
        format!("{year}{} {}", month_day_in(d, language), WEEKDAYS_ZH[weekday])
    } else {
        let year = if other_year { format!(", {}", d.year()) } else { String::new() };
        format!("{} {}{year}", WEEKDAYS[weekday], month_day_in(d, language))
    }
}

const WEEKDAYS: [&str; 7] = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];
const WEEKDAYS_ZH: [&str; 7] = [
    "\u{5468}\u{4e00}", "\u{5468}\u{4e8c}", "\u{5468}\u{4e09}", "\u{5468}\u{56db}",
    "\u{5468}\u{4e94}", "\u{5468}\u{516d}", "\u{5468}\u{65e5}",
];
const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/// `YYYY-MM-DD HH:MM`, for a knowledge entry.
pub fn stamp(at: &str) -> String {
    format_in(at, &Local, "%Y-%m-%d %H:%M")
}

/// `YYYY-MM-DD`, the local date.
pub fn day(at: &str) -> String {
    format_in(at, &Local, "%Y-%m-%d")
}

/// FEN-492 (#667, #847): how long ago, in the local zone: "just now", "5
/// min ago", "3 hr ago" (the same day), "Yesterday", "3 days ago", then
/// months and years; never a date. Both are ms since the epoch; `now_ms` is
/// the caller's clock (`sessions::now_ms`), so one view uses one now.
pub fn relative(at_ms: u64, now_ms: u64) -> String {
    let at = |ms: u64| Local.timestamp_millis_opt(ms as i64).single();
    match (at(at_ms), at(now_ms)) {
        (Some(t), Some(now)) => ago(&t, &now, crate::i18n::language()),
        _ => String::new(),
    }
}

fn ago<Tz: TimeZone>(t: &DateTime<Tz>, now: &DateTime<Tz>, language: &str) -> String {
    let n = |key: &str, v: i64| crate::i18n::text_in(key, language).replace("{n}", &v.to_string());
    let seconds = (now.clone() - t.clone()).num_seconds();
    let days = (now.date_naive() - t.date_naive()).num_days();
    match () {
        _ if seconds < 60 => crate::i18n::text_in("ago_now", language),
        _ if seconds < 3600 => n("ago_minutes", seconds / 60),
        _ if days <= 0 => n("ago_hours", seconds / 3600),
        _ if days == 1 => crate::i18n::text_in("ago_yesterday", language),
        _ if days < 30 => n("ago_days", days),
        _ if days < 365 => n("ago_months", days / 30),
        _ => n("ago_years", days / 365),
    }
}

/// FEN-300: in the main channel, a time shows between two messages this many
/// minutes apart (or on different days), like a chat app, not on each one.
const CHAT_GAP_MINUTES: i64 = 10;

/// Whether a time goes between a message sent at `prev` and the next at `at`.
pub fn chat_gap(prev: &str, at: &str) -> bool {
    chat_gap_in(prev, at, &Local)
}

fn chat_gap_in<Tz: TimeZone>(prev: &str, at: &str, tz: &Tz) -> bool {
    match (parse(prev, tz), parse(at, tz)) {
        (Some(a), Some(b)) => {
            a.date_naive() != b.date_naive() || (b - a).num_minutes().abs() >= CHAT_GAP_MINUTES
        }
        _ => false,
    }
}

/// The time between messages: "Today 7:31 PM", "Yesterday 7:31 PM", the
/// weekday within the last week, the date before that (with the year when
/// it isn't this year). Chinese uses the 24-hour clock.
pub fn chat_divider(at: &str) -> String {
    chat_divider_in(at, &Local::now(), crate::i18n::language())
}

fn chat_divider_in<Tz: TimeZone>(at: &str, now: &DateTime<Tz>, language: &str) -> String
where
    Tz::Offset: std::fmt::Display,
{
    let Some(t) = parse(at, &now.timezone()) else { return at.to_owned() };
    let text = |key: &str| crate::i18n::text_in(key, language);
    let time = if language == "zh-CN" { t.format("%H:%M") } else { t.format("%-I:%M %p") }.to_string();
    let line = match (now.date_naive() - t.date_naive()).num_days() {
        // A clock a little ahead of this one still reads as today.
        ..=0 => text("chat_today"),
        1 => text("chat_yesterday"),
        2..=6 => text("chat_weekday")
            .replace("{weekday}", &text(&format!("weekday_{}", t.weekday().number_from_monday()))),
        _ if t.year() == now.year() => text("chat_date"),
        _ => text("chat_date_year"),
    };
    line.replace("{month}", &t.format("%b").to_string())
        .replace("{m}", &t.month().to_string())
        .replace("{day}", &t.day().to_string())
        .replace("{year}", &t.year().to_string())
        .replace("{time}", &time)
}

#[cfg(test)]
mod tests {
    use super::*;
    use chrono::FixedOffset;

    fn sgt() -> FixedOffset {
        FixedOffset::east_opt(8 * 3600).unwrap()
    }

    /// FEN-492: relative times count back from now in the local zone and
    /// never fall back to a date.
    #[test]
    fn relative_times_count_back_from_now_in_the_local_zone() {
        // 2026-12-01 10:00 in Singapore.
        let now = sgt().with_ymd_and_hms(2026, 12, 1, 10, 0, 0).unwrap();
        let ago_in = |at: &str, language: &str| ago(&parse(at, &sgt()).unwrap(), &now, language);
        let ago = |at: &str| ago_in(at, "en-US");
        assert_eq!(ago("2026-12-01T01:59:30Z"), "just now");
        assert_eq!(ago("2026-12-01T01:55:00Z"), "5 min ago");
        assert_eq!(ago("2026-11-30T23:00:00Z"), "3 hr ago"); // 07:00 local, today
        assert_eq!(ago("2026-11-30T15:00:00Z"), "Yesterday"); // 23:00 local, yesterday
        assert_eq!(ago("2026-11-28T02:00:00Z"), "3 days ago");
        assert_eq!(ago("2026-09-01T02:00:00Z"), "3 mo ago");
        assert_eq!(ago("2024-11-20T02:00:00Z"), "2 yr ago");
        let zh = |at: &str| ago_in(at, "zh-CN");
        // Other languages take the catalog's words, with the number in.
        let catalog = |key: &str| crate::i18n::text_in(key, "zh-CN");
        assert_eq!(zh("2026-12-01T01:55:00Z"), catalog("ago_minutes").replace("{n}", "5"));
        assert_ne!(zh("2026-12-01T01:55:00Z"), "5 min ago");
        assert_eq!(zh("2026-11-30T15:00:00Z"), catalog("ago_yesterday"));
    }

    #[test]
    fn shows_utc_times_in_the_local_zone() {
        let at = "2026-11-25T07:30:57.553474Z";
        assert_eq!(format_in(at, &sgt(), "%H:%M"), "15:30");
        assert_eq!(format_in(at, &sgt(), "%m-%d %H:%M"), "11-25 15:30");
        // Crossing midnight moves the date too.
        let late = "2026-11-25T20:05:00Z";
        assert_eq!(format_in(late, &sgt(), "%Y-%m-%d %H:%M"), "2026-11-26 04:05");
        assert_eq!(format_in(late, &sgt(), "%Y-%m-%d"), "2026-11-26");
        // An explicit offset is honored, not assumed UTC.
        assert_eq!(format_in("2026-11-25T15:30:00+08:00", &sgt(), "%H:%M"), "15:30");
    }

    #[test]
    fn leaves_unparseable_text_alone() {
        assert_eq!(format_in("", &sgt(), "%H:%M"), "");
        assert_eq!(format_in("yesterday", &sgt(), "%H:%M"), "yesterday");
    }

    #[test]
    fn chat_times_show_between_messages_far_apart() {
        let tz = sgt();
        assert!(!chat_gap_in("2026-11-25T07:30:00Z", "2026-11-25T07:39:59Z", &tz));
        assert!(chat_gap_in("2026-11-25T07:30:00Z", "2026-11-25T07:40:00Z", &tz));
        // Two minutes apart, but across local midnight (16:00Z is 00:00 SGT).
        assert!(chat_gap_in("2026-11-25T15:59:00Z", "2026-11-25T16:01:00Z", &tz));
        assert!(!chat_gap_in("", "2026-11-25T16:01:00Z", &tz));
    }

    #[test]
    fn chat_dividers_read_like_a_chat_app() {
        let now = sgt().with_ymd_and_hms(2026, 12, 1, 9, 0, 0).unwrap();
        let at = |s| chat_divider_in(s, &now, "en-US");
        assert_eq!(at("2026-12-01T00:05:00Z"), "Today 8:05 AM");
        assert_eq!(at("2026-11-30T11:31:00Z"), "Yesterday 7:31 PM");
        assert_eq!(at("2026-11-27T11:31:00Z"), "Friday 7:31 PM");
        assert_eq!(at("2026-11-20T11:31:00Z"), "Nov 20 7:31 PM");
        assert_eq!(at("2025-11-20T11:31:00Z"), "Nov 20, 2025 7:31 PM");
        assert_eq!(chat_divider_in("2026-11-30T11:31:00Z", &now, "zh-CN"), "\u{6628}\u{5929} 19:31");
        assert_eq!(chat_divider_in("2025-11-20T11:31:00Z", &now, "zh-CN"), "2025\u{5e74}11\u{6708}20\u{65e5} 19:31");
        assert_eq!(at("soon"), "soon");
    }

    #[test]
    fn short_dates_follow_the_apps_language() {
        let d = chrono::NaiveDate::from_ymd_opt(2026, 11, 6).unwrap();
        assert_eq!(month_day_in(&d, "en-US"), "Nov 6");
        assert_eq!(month_day_in(&d, "zh-CN"), "11\u{6708}6\u{65e5}");
    }

    #[test]
    fn day_headings_name_the_weekday_and_add_other_years() {
        let d = chrono::NaiveDate::from_ymd_opt(2026, 12, 7).unwrap();
        assert_eq!(day_heading_in(&d, 2026, "en-US"), "Mon Dec 7");
        assert_eq!(day_heading_in(&d, 2026, "zh-CN"), "12\u{6708}7\u{65e5} \u{5468}\u{4e00}");
        let old = chrono::NaiveDate::from_ymd_opt(2025, 12, 7).unwrap();
        assert_eq!(day_heading_in(&old, 2026, "en-US"), "Sun Dec 7, 2025");
        assert_eq!(day_heading_in(&old, 2026, "zh-CN"), "2025\u{5e74}12\u{6708}7\u{65e5} \u{5468}\u{65e5}");
    }
}
