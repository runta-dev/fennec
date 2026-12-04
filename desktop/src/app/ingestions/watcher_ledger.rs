//! FEN-442: the watcher review shows its latest reviews in the modal Overview.

use super::*;
use crate::board::WatcherReview;

/// The meta-watcher's name.
pub(super) const REVIEW: &str = "watcher-review";
/// FEN-451: the demand review, beside it among the watchers.
pub(super) const DEMAND: &str = "demand-review";

/// Reviews the Overview lists.
const REVIEWS_SHOWN: usize = 5;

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
