//! FEN-442: a watcher's ledger as people see it. (FEN-445: the list row
//! is only icon, title and description now, so no ledger line there.) The modal's
//! Overview has a Ledger section with the four numbers and, for a watcher
//! whose actions are judged (the board patrol's nudges), what they led to
//! under its logic version in force. The watcher review shows its latest
//! reviews instead of "Recently handled".
//!
//! Restrained on purpose (the user removed text they found redundant):
//! nothing is shown for a watcher with no ledger yet, and the counts of
//! proposals only once a proposal was answered.

use super::*;
use crate::board::WatcherReview;

/// The meta-watcher's name.
pub(super) const REVIEW: &str = "watcher-review";

/// Reviews the Overview lists.
const REVIEWS_SHOWN: usize = 5;

/// The Overview's Ledger section: four numbers, and what the watcher's
/// actions led to under its logic in force.
pub(super) fn ledger_section(d: &IngestionDetail, _now: u64) -> Option<AnyElement> {
    let l = d.ledger.clone().unwrap_or_default();
    if d.ledger.is_none() && d.logic.is_none() {
        return None;
    }
    let stat = |id: &'static str, n: u64, label: String| {
        v_flex()
            .debug_selector(move || id.into())
            .flex_1()
            .min_w_0()
            .gap(px(2.0))
            .px(px(12.0))
            .py(px(10.0))
            .child(div().text_size(px(18.0)).font_weight(FontWeight::MEDIUM).text_color(c("f_text")).child(n.to_string()))
            .child(div().truncate().text_size(px(11.5)).text_color(c("f_muted")).child(label))
    };
    let tiles = h_flex()
        .rounded(px(10.0))
        .overflow_hidden()
        .bg(c("f_card"))
        .child(stat("ledger-fired", l.fired, t("ingestion_ledger_fired")))
        .child(stat("ledger-acted", l.acted, t("ingestion_ledger_acted")))
        .child(stat("ledger-accepted", l.accepted, t("ingestion_ledger_accepted")))
        .child(stat("ledger-rejected", l.rejected, t("ingestion_ledger_rejected")));
    let mut body = v_flex().gap(px(8.0)).child(tiles);
    if let Some(logic) = &d.logic {
        let v = logic.active.max(1);
        let tally = logic.tally.get(&v.to_string()).cloned().unwrap_or_default();
        if tally.positive + tally.negative + tally.unclear > 0 {
            body = body.child(
                div()
                    .debug_selector(|| "ledger-outcomes".into())
                    .text_size(px(12.5))
                    .line_height(relative(1.5))
                    .text_color(c("f_muted"))
                    .child(tf(
                        "ingestion_outcomes",
                        &[
                            ("v", &v.to_string()),
                            ("pos", &tally.positive.to_string()),
                            ("neg", &tally.negative.to_string()),
                            ("unclear", &tally.unclear.to_string()),
                        ],
                    )),
            );
        }
    }
    Some(section(t("ingestion_ledger"), body).into_any_element())
}

/// The watcher review's latest reviews: when, and how each ended.
pub(super) fn reviews_section(d: &IngestionDetail, now: u64) -> Option<AnyElement> {
    if d.status.name != REVIEW {
        return None;
    }
    if d.reviews.is_empty() {
        return Some(section(t("ingestion_recent_reviews"), para(t("ingestion_reviews_none"))).into_any_element());
    }
    let shown: Vec<&WatcherReview> = d.reviews.iter().take(REVIEWS_SHOWN).collect();
    let last = shown.len() - 1;
    let mut list = v_flex().rounded(px(10.0)).overflow_hidden().bg(c("f_card"));
    for (i, r) in shown.into_iter().enumerate() {
        list = list.child(
            h_flex()
                .debug_selector(move || format!("review-row-{i}"))
                .gap(px(10.0))
                .px(px(12.0))
                .py(px(9.0))
                .when(i != last, |d| d.border_b_1().border_color(c("f_field")))
                .child(div().w(px(92.0)).flex_none().text_size(px(12.5)).text_color(c("f_muted")).child(ago(&r.at, now)))
                .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(c("f_text")).child(review_words(r))),
        );
    }
    Some(section(t("ingestion_recent_reviews"), list).into_any_element())
}

fn review_words(r: &WatcherReview) -> String {
    match r.outcome.as_str() {
        "silent" | "proposed" | "skipped" | "pending" => t(&format!("ingestion_review_{}", r.outcome)),
        other => other.to_owned(),
    }
}

#[cfg(test)]
mod tests {

    #[test]
    fn the_cloud_sends_ledgers() {
        let feed: crate::board::IngestionFeed = serde_json::from_str(
            r#"{"ingestions": [{"name": "board-patrol"}], "ledger": {"board-patrol": {"fired": 4, "acted": 3, "ignored": 1}}}"#,
        )
        .unwrap();
        assert_eq!(feed.ledger["board-patrol"].fired, 4);
        let d: crate::board::IngestionDetail = serde_json::from_str(
            r#"{"status": {"name": "board-patrol"}, "events": [], "ledger": {"fired": 4},
                "logic": {"active": 2, "tally": {"1": {"negative": 6, "positive": 2}, "2": {"positive": 5, "unclear": 1}}}}"#,
        )
        .unwrap();
        assert_eq!(d.logic.unwrap().tally["2"].positive, 5);
    }
}
