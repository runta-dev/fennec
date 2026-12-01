//! FEN-334: the Ingestions tab beside a channel. On top, each ingestion of
//! the project with its health (as the cloud's supervisor judges it, never
//! self-reported); below, the feed, newest first: patrol findings ("FEN-318
//! stuck 12 min"), what the owner agent did ("→ nudged"), health changes.
//! The channel only gets what the person needs to see; this is the rest.
use super::*;
use crate::ui::c;

/// Events shown at most.
const SHOWN: usize = 100;

impl FennecWindow {
    /// Polls the shown project's feed every 10 s while its tab is open.
    pub(super) fn follow_ingestions(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self._tasks.push(cx.spawn_in(window, async move |this, cx| loop {
            let Ok(want) = this.update(cx, |this, _| {
                let project = this.channel_project().map(str::to_owned);
                match (this.board_scope.clone(), project) {
                    (Some(s), Some(p)) if this.side_tab == SideTab::Ingestions => Some((s, p)),
                    _ => None,
                }
            }) else {
                return;
            };
            if let Some((scope, project)) = want {
                let p = project.clone();
                let feed = cx.background_spawn(async move { scope.run(|| board::ingestions(&p)) }).await;
                let alive = this.update(cx, |this, cx| {
                    if let Ok(feed) = feed {
                        if this.ingestion_feeds.get(&project) != Some(&feed) {
                            this.ingestion_feeds.insert(project, feed);
                            cx.notify();
                        }
                    }
                });
                if alive.is_err() {
                    return;
                }
            }
            cx.background_executor().timer(Duration::from_secs(10)).await;
        }));
    }

    pub(super) fn ingestions_view(&self, project: &str, now: u64) -> AnyElement {
        let Some(feed) = self.ingestion_feeds.get(project) else {
            return muted_note(t("ingestions_loading"));
        };
        if feed.ingestions.is_empty() && feed.events.is_empty() {
            return muted_note(t("nothing_here"));
        }
        let health = feed.ingestions.iter().map(|st| {
            let color = health_color(&st.health);
            let mut detail = st.reason.clone();
            if detail.is_empty() {
                if let Some(b) = &st.last {
                    detail = if b.ok {
                        crate::i18n::tf("ingestion_last_ok", &[("n", &b.items.to_string()), ("ago", &sessions::age(sessions::rfc3339_ms(&b.at), now))])
                    } else {
                        b.error.clone()
                    };
                }
            }
            v_flex()
                .gap(px(2.0))
                .px(px(10.0))
                .py(px(8.0))
                .child(
                    h_flex()
                        .gap(px(8.0))
                        .child(div().size(px(7.0)).rounded_full().bg(color))
                        .child(div().flex_1().text_size(px(13.0)).text_color(c("f_text")).child(st.title.clone()))
                        .child(div().text_size(px(12.0)).text_color(color).child(health_word(&st.health))),
                )
                .when(!detail.is_empty(), |d| {
                    d.child(div().pl(px(15.0)).text_size(px(12.0)).text_color(c("f_muted")).child(detail))
                })
        });
        let events = feed.events.iter().rev().take(SHOWN).map(|e| {
            let dot = if e.kind == "health" { health_color(&e.health) } else if e.kind == "action" { c("ok") } else { c("orange") };
            h_flex()
                .items_start()
                .gap(px(8.0))
                .px(px(10.0))
                .py(px(5.0))
                .child(div().mt(px(6.0)).size(px(6.0)).flex_none().rounded_full().bg(dot))
                .child(div().flex_1().min_w_0().text_size(px(12.5)).text_color(c("f_text")).child(e.text.clone()))
                .child(div().flex_none().text_size(px(11.5)).text_color(c("f_muted")).child(sessions::age(sessions::rfc3339_ms(&e.at), now)))
        });
        v_flex()
            .gap(px(10.0))
            .child(v_flex().rounded(px(10.0)).bg(c("f_card")).py(px(2.0)).children(health))
            .when(!feed.events.is_empty(), |d| d.child(v_flex().rounded(px(10.0)).bg(c("f_card")).py(px(4.0)).children(events)))
            .into_any_element()
    }
}

fn muted_note(text: String) -> AnyElement {
    div().py(px(40.0)).flex().justify_center().text_size(px(12.5)).text_color(c("f_muted")).child(text).into_any_element()
}

fn health_color(health: &str) -> Hsla {
    match health {
        "ok" => c("ok"),
        "down" => c("blocked"),
        "degraded" | "suspicious" => c("orange"),
        _ => c("f_muted"),
    }
}

fn health_word(health: &str) -> String {
    match health {
        "ok" | "down" | "degraded" | "suspicious" | "starting" => t(&format!("ingestion_{health}")),
        other => other.to_owned(),
    }
}
