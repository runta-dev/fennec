//! A queue thread whose agent hasn't started yet ends with a card that says so:
//! that it starts soon (queues have no concurrency limit since FEN-306, so
//! nothing waits for a free agent), that its project is paused, or that the
//! agent is starting. Without it a new request's thread is just the user's message,
//! which reads as a rendering bug (THI-95).
use super::*;

impl FennecWindow {
    /// The card ending a thread whose agent isn't on screen yet: waiting in
    /// the queue, or dispatched and still starting. None otherwise.
    pub(super) fn thread_wait_card(&self, p: &Project, r: &Request) -> Option<AnyElement> {
        let starting = matches!(r.status.as_str(), "working" | "unknown")
            && r.active_session(&self.sessions).is_none()
            && r.runs.last().is_some_and(|run| run.state == "starting");
        if r.status != "queued" && !starting {
            return None;
        }
        // The agent that will take it: the one chosen in the composer (or
        // dispatched), else the queue's first worker. A queued request already
        // carries the composer's pick, so use it, as the request card does (FEN-165).
        let agent = Some(r.agent.clone())
            .filter(|a| !a.is_empty())
            .or_else(|| p.workers.iter().find(|w| w.on).map(|w| w.agent.clone()));
        let (title, detail, hint) = if starting {
            let name = agent
                .as_deref()
                .map(|a| sessions::agent_name(a).to_owned())
                .unwrap_or_default();
            (name, t("queued_starting"), None)
        } else {
            if p.paused {
                (
                    t("queued_wait"),
                    t("queued_paused"),
                    Some(t("queued_hint_paused")),
                )
            } else {
                (t("queued_wait"), t("queued_soon"), Some(t("queued_hint")))
            }
        };
        Some(
            h_flex()
                .id("thread-wait")
                .items_start()
                .gap(px(12.0))
                .py(px(10.0))
                .child(
                    div()
                        .size(px(32.0))
                        .flex_none()
                        .rounded(px(9.0))
                        .bg(c("f_expanded"))
                        .border_1()
                        .border_color(c("f_line"))
                        .flex()
                        .items_center()
                        .justify_center()
                        .child(match (&agent, starting) {
                            (Some(a), true) => ui::agent_icon(a, 19.0),
                            _ => ui::icon("clock", 16.0, c("f_muted")).into_any_element(),
                        }),
                )
                .child(
                    v_flex()
                        .flex_1()
                        .min_w_0()
                        .gap(px(3.0))
                        .child(
                            h_flex()
                                .gap(px(6.0))
                                .min_w_0()
                                .child(
                                    div()
                                        .flex_none()
                                        .text_size(px(13.0))
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(c("f_text"))
                                        .child(title),
                                )
                                .child(
                                    div()
                                        .flex_none()
                                        .size(px(6.0))
                                        .rounded_full()
                                        .bg(if starting { c("ok") } else { c("f_muted") }),
                                )
                                .child(
                                    div()
                                        .min_w_0()
                                        .truncate()
                                        .text_size(px(11.5))
                                        .text_color(c("f_muted"))
                                        .child(detail),
                                ),
                        )
                        .when_some(hint, |d, hint| {
                            d.child(
                                h_flex()
                                    .gap(px(8.0))
                                    .min_w_0()
                                    .when_some(agent.filter(|_| !starting), |d, a| {
                                        d.child(ui::agent_icon(&a, 14.0))
                                    })
                                    .child(
                                        div()
                                            .min_w_0()
                                            .text_size(px(12.5))
                                            .text_color(c("f_muted"))
                                            .child(hint),
                                    ),
                            )
                        }),
                )
                .into_any_element(),
        )
    }
}
