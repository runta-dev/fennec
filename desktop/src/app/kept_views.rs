//! FEN-1122: a cloud session opened once keeps its `fen attach` and its
//! terminal view while another one is on screen. Switching sessions only
//! changes what is drawn (the hidden view's output is held by the cloud,
//! FEN-468), so the screen, scroll position and search come back as they
//! were, with no second attach and no replayed history. A view is let go
//! when too many are kept, when its session ends, or when its window's
//! cloud computer changes; an attach that drops while its session is still
//! running is started again by itself.
use super::*;
use std::time::Instant;

/// Cloud sessions kept attached at once. Each holds one local `fen attach`
/// and its screen with history; past this, the least recently shown hidden
/// one is let go (its agent keeps running; showing it attaches again).
pub(super) const KEEP_CLOUD_VIEWS: usize = 8;

/// An attach that ends while its session is still running is started again
/// at most this many times a minute before "try again" is shown.
const RECONNECTS_PER_MINUTE: u32 = 3;

impl FennecWindow {
    /// `key` is drawn now: it becomes the most recently shown cloud view, and
    /// hidden views past `KEEP_CLOUD_VIEWS` are let go, oldest first.
    pub(super) fn touch_cloud_view(&mut self, key: &str, window: &Window, cx: &mut Context<Self>) {
        if self.cloud_seen.last().map(String::as_str) != Some(key) {
            self.cloud_seen.retain(|k| k != key);
            self.cloud_seen.push(key.to_owned());
        }
        if self.cloud_views.len() <= KEEP_CLOUD_VIEWS {
            return;
        }
        let open: Vec<String> = self.cloud_views.keys().cloned().collect();
        let evict = kept_view_evictions(&self.cloud_seen, &open, KEEP_CLOUD_VIEWS, |k| {
            self.is_cloud_view_hidden(k, window)
        });
        for key in evict {
            self.forget_cloud_view(&key, cx);
        }
    }

    /// Ends `key`'s `fen attach` and drops everything kept for it.
    pub(super) fn forget_cloud_view(&mut self, key: &str, cx: &mut Context<Self>) {
        self.detach_cloud_view(key, cx);
        self.cloud_seen.retain(|k| k != key);
        self.cloud_reconnects.remove(key);
        self.cloud_reconnect_at.remove(key);
    }

    /// The listing changed: sessions that stopped or were removed let their
    /// kept views go (FEN-1122).
    pub(super) fn drop_gone_cloud_views(&mut self, cx: &mut Context<Self>) {
        let live: std::collections::HashSet<String> = live_cloud_keys(&self.cloud_listing);
        let gone: Vec<String> = self
            .cloud_views
            .keys()
            .chain(self.terms.keys().filter(|k| k.starts_with("cloud:")))
            .filter(|k| !live.contains(*k))
            .cloned()
            .collect::<std::collections::BTreeSet<_>>()
            .into_iter()
            .collect();
        for key in gone {
            self.forget_cloud_view(&key, cx);
        }
    }

    /// A kept view's `fen attach` exited. A hidden one is just let go (it
    /// attaches again when shown). A shown one whose session is still running
    /// lost its connection: it attaches again by itself, into a new view, so
    /// nothing is drawn twice. Only an attach that keeps failing shows
    /// "try again" with what it printed.
    pub(super) fn cloud_view_ended(&mut self, key: String, window: &mut Window, cx: &mut Context<Self>) {
        let selected = matches!(&self.route, Some(Route::Session(root)) if self.shown_tab(root) == key);
        if selected {
            self.focus.focus(window, cx);
        }
        let shown = !self.is_cloud_view_hidden(&key, window);
        self.terms.remove(&key);
        let local = self.cloud_views.remove(&key);
        if let Some((path, _)) = self.view_states.remove(&key) {
            let _ = std::fs::remove_file(path);
        }
        let live = live_cloud_keys(&self.cloud_listing).contains(&key);
        if !live {
            self.cloud_seen.retain(|k| k != &key);
        }
        if !shown || (live && self.may_reconnect(&key)) {
            if shown {
                let attempt = self.cloud_reconnects.get(&key).map_or(1, |r| r.0);
                let wait = Duration::from_millis(400 * u64::from(attempt));
                self.cloud_reconnect_at.insert(key.clone(), Instant::now() + wait);
                tracing::warn!("cloud view {key} ended while its session runs; attaching again (attempt {attempt})");
                self._tasks.push(cx.spawn(async move |this, cx| {
                    cx.background_executor().timer(wait).await;
                    let _ = this.update(cx, |this, cx| {
                        this.cloud_reconnect_at.remove(&key);
                        cx.notify();
                    });
                }));
            }
            cx.notify();
            return;
        }
        if let Some(local) = local {
            self.read_attach_error(key.clone(), local, window, cx);
        }
        self.cloud_attach_failed.insert(key);
        cx.notify();
    }

    fn may_reconnect(&mut self, key: &str) -> bool {
        let now = Instant::now();
        let entry = self.cloud_reconnects.entry(key.to_owned()).or_insert((0, now));
        if now.duration_since(entry.1) > Duration::from_secs(60) {
            *entry = (0, now);
        }
        if entry.0 >= RECONNECTS_PER_MINUTE {
            return false;
        }
        entry.0 += 1;
        true
    }

    /// An ended view waits a moment before attaching again.
    pub(super) fn cloud_reconnect_waiting(&self, key: &str) -> bool {
        self.cloud_reconnect_at.get(key).is_some_and(|at| Instant::now() < *at)
    }
}

/// `cloud:<address>` of every running session in a cloud listing.
fn live_cloud_keys(listing: &serde_json::Value) -> std::collections::HashSet<String> {
    listing["terminals"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|r| r["finished_ms"].is_null() && !matches!(r["state"].as_str(), Some("exited" | "finished" | "killed")))
        .filter_map(|r| r["address"].as_str().map(|a| format!("cloud:{a}")))
        .collect()
}

/// Which of the `open` views to let go so at most `keep` stay: views never
/// shown since this window opened first, then the least recently shown.
/// A view on screen is never let go.
pub(super) fn kept_view_evictions(
    seen: &[String],
    open: &[String],
    keep: usize,
    hidden: impl Fn(&str) -> bool,
) -> Vec<String> {
    let mut order: Vec<&String> = open.iter().filter(|k| !seen.contains(k)).collect();
    order.sort();
    order.extend(seen.iter().filter(|k| open.contains(k)));
    let mut over = open.len().saturating_sub(keep);
    let mut out = Vec::new();
    for key in order {
        if over == 0 {
            break;
        }
        if hidden(key) {
            out.push(key.clone());
            over -= 1;
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::{kept_view_evictions, live_cloud_keys};

    fn keys(v: &[&str]) -> Vec<String> {
        v.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn lets_the_least_recently_shown_hidden_views_go() {
        let seen = keys(&["cloud:a", "cloud:b", "cloud:c", "cloud:d"]);
        let open = keys(&["cloud:d", "cloud:c", "cloud:b", "cloud:a"]);
        assert!(kept_view_evictions(&seen, &open, 4, |_| true).is_empty());
        assert_eq!(kept_view_evictions(&seen, &open, 2, |_| true), keys(&["cloud:a", "cloud:b"]));
        // The shown one stays even when it is the oldest.
        assert_eq!(kept_view_evictions(&seen, &open, 3, |k| k != "cloud:a"), keys(&["cloud:b"]));
        // Views recovered from before a restart, never shown here, go first.
        let open = keys(&["cloud:x", "cloud:a", "cloud:d"]);
        assert_eq!(kept_view_evictions(&seen, &open, 2, |_| true), keys(&["cloud:x"]));
    }

    #[test]
    fn running_sessions_are_the_listed_unfinished_ones() {
        let listing = serde_json::json!({"terminals": [
            {"address": "t1", "state": "live", "finished_ms": null},
            {"address": "t2", "state": "exited", "finished_ms": 5},
            {"address": "t3", "state": "live", "finished_ms": 9},
        ]});
        let live = live_cloud_keys(&listing);
        assert!(live.contains("cloud:t1"));
        assert!(!live.contains("cloud:t2") && !live.contains("cloud:t3"));
        assert!(live_cloud_keys(&serde_json::json!({})).is_empty());
    }
}
