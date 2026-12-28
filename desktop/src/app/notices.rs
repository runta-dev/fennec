//! Session notices and deep links both target live tabs, even after a regroup.
use super::*;
use serde_json::Value;
use sha2::{Digest, Sha256};

#[cfg(test)]
mod tests;

pub(super) struct SessionNotice {
    pub(super) address: String,
    title: String,
    kind: State,
    // Removing or replacing the notice cancels its timer.
    _expiry: Task<()>,
}

// Copy and open derive the Fennec URL from the live tab's stable identity.
// This also works before desktop.layout replies.
pub(super) fn session_link(tab_id: &str) -> String {
    format!("fennec://session/open?id={:x}", Sha256::digest(tab_id))
}

impl FennecWindow {
    // Codex's copy-link command writes a bare thread URL through OSC 52.
    // Use the emitting pane's key, even when another tab has focus.
    pub(super) fn codex_clipboard_link(&self, key: &str, text: &str) -> Option<String> {
        let thread = text.strip_prefix("codex://threads/")?;
        if thread.len() != 36
            || !thread.bytes().enumerate().all(|(i, b)| match i {
                8 | 13 | 18 | 23 => b == b'-',
                _ => b.is_ascii_hexdigit(),
            })
        {
            return None;
        }
        let session = self.layout.members.get(key)?;
        let program = self.program(key.strip_prefix("local:").unwrap_or(key))["name"].as_str();
        if session.internal
            || (sessions::agent_icon(&session.agent) != Some("codex")
                && program.and_then(sessions::agent_icon) != Some("codex"))
        {
            return None;
        }
        Some(session_link(self.layout.tab_ids.get(key)?))
    }

    #[cfg(any(test, target_os = "macos"))]
    pub(super) fn open_session_link(
        &mut self,
        link: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        // On launch the local and cloud listings arrive independently.
        // A newer link or manual navigation cancels this one.
        let expiry = cx.spawn(async move |this, cx| {
            cx.background_executor()
                .timer(Duration::from_secs(10))
                .await;
            let _ = this.update(cx, |this, cx| {
                this.pending_session_link = None;
                this.inform(t("session_unavailable"), cx);
            });
        });
        self.pending_session_link = Some((link, expiry));
        self.resolve_session_link(window, cx);
    }

    pub(super) fn resolve_session_link(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some((link, _)) = &self.pending_session_link else {
            return;
        };
        // Compare the entire URL against the live sessions' links. Never pass
        // a URL parameter to go(), which can fall back to the first session.
        if let Some((key, _)) = self
            .layout
            .tab_ids
            .iter()
            .find(|(_, id)| session_link(id) == *link)
        {
            let address = key.strip_prefix("local:").unwrap_or(key).to_owned();
            self.select_session_tab(&address, window, cx);
            // A live tab's group may still be loading. Retry on layout updates
            // until the link resolves, expires or the user navigates away.
            return;
        }
        if self.events.is_some() && self.cloud_listing["loaded"] == true {
            self.pending_session_link = None;
            self.inform(t("session_unavailable"), cx);
        }
    }

    // Activity uses bare local addresses. A tab can move to another group
    // while its notice is visible, so resolve its current row again on click.
    fn notice_target(&self, address: &str) -> Option<(&Session, String)> {
        if self.activity[address]["session_duplicate_of"].is_string() {
            return None;
        }
        for root in self.search_hits("") {
            for tab in self.group_tabs(&root.address) {
                if tab.strip_prefix("local:").unwrap_or(&tab) == address {
                    let session = self.layout.members.get(&tab).unwrap_or(root);
                    return (!session.internal).then_some((root, tab));
                }
            }
        }
        None
    }

    pub(super) fn update_session_notices(
        &mut self,
        alerts: &Value,
        looking: &str,
        cx: &mut Context<Self>,
    ) -> bool {
        let count = self.session_notices.len();
        self.session_notices.retain(|notice| {
            let word = self.activity[&notice.address]["state"]
                .as_str()
                .unwrap_or_default();
            notice.address != looking && activity::state(word) == notice.kind
        });
        let mut changed = self.session_notices.len() != count;
        let mut chime = false;
        for alert in alerts.as_array().into_iter().flatten() {
            let Some(address) = alert["address"].as_str() else {
                continue;
            };
            let (kind, seconds) = match alert["kind"].as_str() {
                Some("blocked") => (State::NeedsYou, 8),
                Some("done") => (State::Done, 5),
                _ => continue,
            };
            let Some((root, tab)) = self.notice_target(address) else {
                continue;
            };
            // A request for input in the foreground has a sound only. A
            // completion the person has already opened stays silent.
            if kind == State::Done && address == looking {
                continue;
            }
            chime = true;
            if alert["visual"] != true || address == looking {
                continue;
            }
            let session = self.layout.members.get(&tab).unwrap_or(root);
            let title = self.other_row_face(session).0;
            let dismiss = address.to_owned();
            let expiry = cx.spawn(async move |this, cx| {
                cx.background_executor()
                    .timer(Duration::from_secs(seconds))
                    .await;
                let _ = this.update(cx, |this, cx| this.dismiss_session_notice(&dismiss, cx));
            });
            self.session_notices.retain(|n| n.address != address);
            self.session_notices.push(SessionNotice {
                address: address.to_owned(),
                title,
                kind,
                _expiry: expiry,
            });
            if self.session_notices.len() > 4 {
                self.session_notices.remove(0);
            }
            changed = true;
        }
        if chime && self.app_preferences.value.notification_sounds {
            crate::sound::notify();
        }
        changed
    }

    fn dismiss_session_notice(&mut self, address: &str, cx: &mut Context<Self>) {
        self.session_notices.retain(|n| n.address != address);
        cx.notify();
    }

    fn select_session_tab(&mut self, address: &str, window: &mut Window, cx: &mut Context<Self>) {
        self.dismiss_session_notice(address, cx);
        let Some((root, tab)) = self.notice_target(address) else {
            return;
        };
        let root = root.address.clone();
        if self.pending_session_link.is_some() {
            if !self.query(cx).is_empty() {
                self.search.update(cx, |s, cx| s.set_value("", window, cx));
            }
            if let Some(index) = self.rail_rows("").iter().position(|s| s.address == root) {
                self.rail_reorder.scroll.scroll_to_item(index);
            }
        }
        self.go(Route::Session(root.clone()), window, cx);
        if self.shown_tab(&root) != tab {
            self.set_shown_tab(root, tab, cx);
        }
    }

    pub(super) fn session_notice_stack(&self, cx: &Context<Self>) -> impl IntoElement {
        v_flex()
            .absolute()
            .right(px(16.0))
            .bottom(px(usage_panel::HEIGHT + 12.0))
            .gap(px(6.0))
            .children(self.session_notices.iter().map(|notice| {
                let address = notice.address.clone();
                let dismiss = address.clone();
                let blocked = notice.kind == State::NeedsYou;
                h_flex()
                    .id(SharedString::from(format!("session-notice-{address}")))
                    .debug_selector(|| "session-notice".into())
                    .occlude()
                    .max_w(px(360.0))
                    .pl(px(12.0))
                    .pr(px(6.0))
                    .py(px(6.0))
                    .gap(px(8.0))
                    .rounded(px(8.0))
                    .bg(c("popover"))
                    .border_1()
                    .border_color(c("border"))
                    .text_size(px(12.0))
                    .text_color(c("foreground"))
                    .cursor_pointer()
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.select_session_tab(&address, window, cx);
                    }))
                    .child(self.program_icon(&dismiss, "", 14.0))
                    .child(div().min_w_0().truncate().child(notice.title.clone()))
                    .child(
                        div()
                            .flex_none()
                            .text_color(if blocked { c("orange") } else { c("done") })
                            .child(if blocked { t("needs_you") } else { t("done") }),
                    )
                    .child(
                        ui::compact_icon_button(
                            SharedString::from(format!("dismiss-session-{dismiss}")),
                            "close",
                        )
                        .debug_selector(|| "dismiss-session-notice".into())
                        .on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            this.dismiss_session_notice(&dismiss, cx);
                        })),
                    )
            }))
    }
}
