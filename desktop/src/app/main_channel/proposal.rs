//! FEN-441: the owner agent's trigger cards in the channel. The owner agent
//! may not change or retire a trigger (a watcher, in code) by itself: it
//! posts a proposal card saying why (the message's text), and the person
//! approves or rejects it with one click. #494: creating one needs no
//! approval; its message is a notice (`started_notice`). FEN-451: a
//! proposal for a new thread is drawn here too (`demand_card`).
//!
//! FEN-456 (#588, #598, #600): every trigger card is the same few things and
//! nothing else: a muted line naming the card, the trigger's icon and title,
//! and the why. No fixed fields (what it checks, how often, when it fires or
//! stops): triggers are becoming arbitrary scripts that those fields don't
//! describe; the detail page has the rest. A pending card ends in Reject /
//! Approve; a decided one only in "✓ Approved" (or a quiet "Rejected") at
//! its bottom right, the Done label of review replies (`state_badge`). The
//! notice has no Stop (people tapped it by accident): a trigger is stopped
//! from its detail page in the Triggers tab, and the notice then ends in a
//! quiet "Stopped". FEN-477 (#713): a card's own words (its head, buttons
//! and settled label) are the app's, in the app's language, like every
//! other label; only what the owner agent wrote (title, why, lists) keeps
//! the language it was written in. (FEN-456 had them follow the card's
//! text, so an English app showed a Chinese "Approved".)
//!
//! The card is drawn once per change like any message (no animation, so no
//! idle cost), on the agent's side, in the bubble's fill with a hairline
//! edge, in both themes. A decision changes the card at once (the board's
//! answer replaces it); a failed write puts the buttons back.
use super::*;

impl FennecWindow {
    pub(super) fn proposal_card(
        &self,
        project: &str,
        key: &str,
        m: &board::MainMessage,
        p: &board::WatcherProposal,
        on_link: bubbles::LinkClick,
        window: &mut Window,
        cx: &Context<Self>,
    ) -> AnyElement {
        let w = &p.watcher;
        if let Some(d) = p.demand.as_ref().filter(|_| p.action == "request") {
            return self.card(m, t("demand_proposal"), None, d.title.clone(), on_link)
                .child(self.demand_evidence(d, key))
                .child(self.proposal_footer(project, key, m.id, p, window, cx))
                .into_any_element();
        }
        // FEN-471: an agenda card: the week's plan, or one aligning the
        // priorities. No icon; the body is the two lists; it ends in Approve
        // alone (the person changes it by answering in a few words).
        if let Some(a) = p.agenda.as_ref().filter(|_| p.action == "agenda") {
            // FEN-475: the agenda alignment's question, what to measure.
            let head = match (a.kind.as_str(), a.topic.as_str()) {
                ("align", "metrics") => "agenda_metrics",
                ("align", _) => "agenda_align",
                _ => "agenda_week",
            };
            return self.card(m, t(head), None, w.title.clone(), on_link)
                .child(self.proposal_footer(project, key, m.id, p, window, cx))
                .into_any_element();
        }
        let head = match (p.action.as_str(), p.state.as_str()) {
            ("create", "started" | "stopped") | (_, "auto") => "watcher_started",
            ("retire", _) => "watcher_proposal_retire",
            ("logic", _) => "watcher_proposal_logic",
            ("update", _) => "watcher_proposal_update",
            _ => "watcher_proposal_create",
        };
        let card = self.card(m, t(head), Some((project, w)), w.title.clone(), on_link);
        if p.action == "create" && matches!(p.state.as_str(), "started" | "stopped") {
            return self.started_notice(card, m.id, p);
        }
        card.child(self.proposal_footer(project, key, m.id, p, window, cx)).into_any_element()
    }

    /// What every card shares: the muted line naming it, the icon (a
    /// trigger's; a thread proposal has none) and title, and the why.
    fn card(
        &self,
        m: &board::MainMessage,
        head: String,
        trigger: Option<(&str, &board::Watcher)>,
        title: String,
        on_link: bubbles::LinkClick,
    ) -> Stateful<Div> {
        let id = m.id;
        let why = gpui_base::text::TextView::markdown(SharedString::from(format!("proposal:{id}")), SharedString::from(m.body.clone()))
            .style(ui::markdown_style())
            .text_size(px(13.5))
            .text_color(c("f_text"))
            .on_link_click(move |url, _, window, cx| on_link(url, window, cx));
        // FEN-445: the icon the owner agent drew for it, left of its title
        // (a retire card carries only the name: the listed one's icon).
        let icon = trigger.map(|(project, w)| {
            let drawing = if w.icon.is_empty() {
                self.ingestion_feeds.get(project).and_then(|f| f.faces.get(&w.name)).map(|f| f.icon.clone()).unwrap_or_default()
            } else {
                w.icon.clone()
            };
            let builtin = match w.name.as_str() {
                "board-patrol" => "watcher-board-patrol",
                "watcher-review" => "watcher-review",
                _ => "watcher-default",
            };
            h_flex().debug_selector(move || format!("proposal-icon-{id}")).child(ui::watcher_icon(&drawing, builtin, 16.0, c("f_text")))
        });
        v_flex()
            .id(SharedString::from(format!("proposal-{id}")))
            .debug_selector(move || format!("proposal-{id}"))
            .w(px(420.0))
            .max_w_full()
            .px(px(14.0))
            .pt(px(11.0))
            .pb(px(12.0))
            // FEN-426: the agent bubble's surface (fill, radius, 0.5 px edge).
            .map(|d| ui::bubble_surface(d, c("f_text").opacity(bubbles::agent_fill()), true))
            .child(div().text_size(px(11.5)).text_color(c("f_muted")).child(head))
            .child(
                h_flex()
                    .pt(px(2.0))
                    .pb(px(6.0))
                    .gap(px(8.0))
                    .children(icon)
                    .child(div().min_w_0().text_size(px(14.5)).font_weight(FontWeight::SEMIBOLD).text_color(c("f_text")).child(title)),
            )
            .child(why)
    }

    /// FEN-451: where a thread proposal comes from (a thread or message per
    /// row), under a hairline. FEN-461: one line each, ending in "…" when
    /// too long, like the rows of the other cards (`line_clamp` alone clipped
    /// the text without one); the whole text is in the thread it names.
    fn demand_evidence(&self, d: &board::DemandIdea, key: &str) -> Div {
        v_flex().gap(px(5.0)).pt(px(10.0)).mt(px(10.0)).border_t_1().border_color(c("f_text").opacity(0.08)).children(d.evidence.iter().take(3).map(|e| {
            h_flex()
                .gap(px(10.0))
                .text_size(px(12.5))
                .child(div().flex_none().w(px(64.0)).text_color(c("f_muted")).child(reference(&e.reference, key)))
                .child(div().flex_1().min_w_0().truncate().text_color(c("f_text")).child(e.text.split_whitespace().collect::<Vec<_>>().join(" ")))
        }))
    }

    /// #494: a trigger started without asking. No buttons (FEN-456); once
    /// stopped from its detail page, its why dims and it ends in a quiet
    /// "Stopped" at its bottom right.
    fn started_notice(&self, card: Stateful<Div>, id: u64, p: &board::WatcherProposal) -> AnyElement {
        if p.state != "stopped" {
            return card.into_any_element();
        }
        card.child(
            h_flex()
                .debug_selector(move || format!("proposal-state-{id}"))
                .w_full()
                .mt(px(12.0))
                .justify_end()
                .child(self.state_badge(false, t("ingestion_stopped"), None, 12.0)),
        )
        .into_any_element()
    }

    /// FEN-456: a stop from the trigger's detail page shows on its notice at
    /// once (the board changed it too).
    pub(in crate::app) fn mark_notice_stopped(&mut self, project: &str, name: &str) {
        let channel = if self.main.project.as_deref() == Some(project) {
            &mut self.main.channel
        } else if let Some(kept) = self.main.kept.get_mut(project) {
            &mut kept.channel
        } else {
            return;
        };
        for m in channel.messages.iter_mut() {
            if let Some(p) = m.proposal.as_mut().filter(|p| p.action == "create" && p.state == "started" && p.watcher.name == name) {
                p.state = "stopped".into();
            }
        }
    }

    fn proposal_footer(&self, project: &str, key: &str, id: u64, p: &board::WatcherProposal, window: &mut Window, cx: &Context<Self>) -> AnyElement {
        let retire = p.action == "retire";
        let footer = h_flex().w_full().mt(px(12.0)).gap(px(6.0)).items_center().justify_end();
        if p.state == "pending" {
            let (yes, no) = if retire { ("watcher_retire", "watcher_keep") } else { ("watcher_approve", "watcher_reject") };
            // FEN-477 (#689): Approve is Mark done's button (`message_button`),
            // not a filled one; #723: Reject (Keep on a retire card) is the
            // quiet one, like an agenda card's Ignore.
            let reject = {
                let project = project.to_owned();
                let forget = SharedString::from(format!("proposal-reject-{id}"));
                crate::app::mark_done::quiet_message_button(forget.clone(), t(no), window)
                    .debug_selector(move || format!("proposal-reject-{id}"))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        crate::app::hover_fade::forget(&forget);
                        this.decide_proposal(project.clone(), id, "reject", window, cx);
                    }))
            };
            let approve = {
                let project = project.to_owned();
                let forget = SharedString::from(format!("proposal-approve-{id}"));
                crate::app::mark_done::message_button(forget.clone(), Some("check"), t(yes), window)
                    .debug_selector(move || format!("proposal-approve-{id}"))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        crate::app::hover_fade::forget(&forget);
                        this.decide_proposal(project.clone(), id, "approve", window, cx);
                    }))
            };
            // FEN-477 (#716): an agenda card can also be closed without
            // approving it: a quiet Ignore left of Approve.
            if p.action == "agenda" {
                let project = project.to_owned();
                let forget = SharedString::from(format!("proposal-ignore-{id}"));
                let ignore = crate::app::mark_done::quiet_message_button(forget.clone(), t("agenda_ignore"), window)
                    .debug_selector(move || format!("proposal-ignore-{id}"))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        crate::app::hover_fade::forget(&forget);
                        this.decide_proposal(project.clone(), id, "ignore", window, cx);
                    }));
                return footer.child(ignore).child(approve).into_any_element();
            }
            return footer.child(reject).child(approve).into_any_element();
        }
        // FEN-456 (#598): decided, the card ends in the Done label of review
        // replies and nothing else: "✓ Approved" (with the thread a thread
        // proposal filed), a quiet "Rejected" without the check.
        let (mark, label, filed) = match p.state.as_str() {
            "approved" | "auto" => (true, "proposal_approved", (p.action == "request").then(|| demand_ref(p, key)).flatten()),
            "rejected" if p.action == "agenda" => (false, "agenda_answered", None),
            "ignored" => (false, "agenda_ignored", None),
            "rejected" => (false, "proposal_rejected", None),
            _ => (false, "watcher_superseded", None),
        };
        footer
            .debug_selector(move || format!("proposal-state-{id}"))
            .child(self.state_badge(mark, t(label), filed, 12.0))
            .into_any_element()
    }

    /// Approves or rejects a card: it shows the decision at once; the
    /// board's answer replaces the card, and a failure puts it back.
    pub(in crate::app) fn decide_proposal(&mut self, project: String, id: u64, decision: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        // "stop" (a started notice) is the detail page's path since FEN-456,
        // through the same board call.
        let state = match decision {
            "approve" => "approved",
            "stop" => "stopped",
            "ignore" => "ignored",
            _ => "rejected",
        };
        let Some(before) = self.set_proposal_state(&project, id, state) else { return };
        cx.notify();
        let me = self.me.clone();
        self._tasks.push(cx.spawn_in(window, async move |this, cx| {
            let posting = project.clone();
            let answer = cx
                .background_spawn(async move { scope.run(|| board::decide_proposal(&posting, id, decision, &me, "")) })
                .await;
            let _ = this.update_in(cx, |this, _, cx| {
                // FEN-457: a stopped or approved trigger leaves or joins the
                // Triggers list now.
                if answer.is_ok() {
                    this.triggers_changed(project.clone(), cx);
                }
                let card = this.main_message_mut(&project, id);
                match (answer, card) {
                    (Ok(m), Some(card)) => card.proposal = m.proposal,
                    (Err(e), Some(card)) => {
                        tracing::warn!("watcher proposal {id}: {decision} failed: {e:#}");
                        card.proposal = Some(before);
                    }
                    _ => {}
                }
                cx.notify();
            });
        }));
    }

    /// Sets an undecided card's state where the channel is kept; the card
    /// as it was.
    fn set_proposal_state(&mut self, project: &str, id: u64, state: &str) -> Option<board::WatcherProposal> {
        let p = self.main_message_mut(project, id)?.proposal.as_mut()?;
        if p.state != "pending" && p.state != "started" {
            return None;
        }
        let before = p.clone();
        p.state = state.to_owned();
        Some(before)
    }

    fn main_message_mut(&mut self, project: &str, id: u64) -> Option<&mut board::MainMessage> {
        let channel = if self.main.project.as_deref() == Some(project) {
            &mut self.main.channel
        } else {
            &mut self.main.kept.get_mut(project)?.channel
        };
        channel.messages.iter_mut().find(|m| m.id == id)
    }
}

/// FEN-451: the thread an approved thread proposal filed, for its label.
fn demand_ref(p: &board::WatcherProposal, key: &str) -> Option<String> {
    p.demand.as_ref().map(|d| d.thread).filter(|n| *n > 0).map(|n| reference(&n.to_string(), key))
}

fn reference(r: &str, key: &str) -> String {
    let r = r.trim();
    if !key.is_empty() && r.chars().all(|c| c.is_ascii_digit()) { format!("{key}-{r}") } else { r.to_owned() }
}

#[cfg(test)]
mod tests {
    use super::reference;

    /// FEN-477 (#713): every word a card draws itself comes from the app's
    /// catalog, in both languages, so an English app shows "Approved" under
    /// a Chinese card and a Chinese app its Chinese label.
    #[test]
    fn card_labels_are_the_apps_in_both_languages() {
        let keys = [
            "demand_proposal", "agenda_align", "agenda_week", "watcher_started", "watcher_proposal_retire",
            "watcher_proposal_logic", "watcher_proposal_update", "watcher_proposal_create", "watcher_retire",
            "watcher_keep", "watcher_approve", "watcher_reject", "proposal_approved", "agenda_answered",
            "proposal_rejected", "watcher_superseded", "ingestion_stopped", "resolve", "resolved", "agenda_ignore", "agenda_ignored",
        ];
        let han = |s: &str| s.chars().any(|ch| ('\u{4E00}'..='\u{9FFF}').contains(&ch));
        for key in keys {
            let (en, zh) = (crate::i18n::text_in(key, "en-US"), crate::i18n::text_in(key, "zh-CN"));
            assert!(en != key && !han(&en), "{key}: {en}");
            assert!(han(&zh), "{key}: {zh}");
        }
    }

    #[test]
    fn thread_numbers_get_the_project_key() {
        assert_eq!(reference("257", "FEN"), "FEN-257");
        assert_eq!(reference("FEN-257", "FEN"), "FEN-257");
        assert_eq!(reference("12", ""), "12");
    }
}
