//! FEN-441: the owner agent's watcher proposal card in the channel. The
//! owner agent may not start, change or retire a watcher by itself: it posts
//! this card, which says why (the message's text), what the watcher looks
//! at, how often it checks, how often it expects to be woken and when it
//! stops, and the person approves or rejects it with one click. A rejected
//! card offers "Say why", which quote-replies it: the owner agent saves the
//! reason in the project's knowledge so it doesn't propose the same again.
//!
//! #494: creating a watcher needs no approval. Its message is then a
//! restrained notice (`started_notice`): "Added a trigger" and its title,
//! why, one muted line of what it checks and how often, and a small Stop;
//! once stopped, the head reads "Trigger stopped" (FEN-453: people see
//! watchers as **Triggers**).
//! A stop is kept like a rejection and counts against the watcher in the
//! ledger (FEN-442); "Say why" works as on a rejected card.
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
        cx: &Context<Self>,
    ) -> AnyElement {
        let id = m.id;
        let w = &p.watcher;
        if let Some(d) = p.demand.as_ref().filter(|_| p.action == "request") {
            return self.demand_card(project, key, m, p, d, on_link, cx);
        }
        if p.action == "create" && matches!(p.state.as_str(), "started" | "stopped") {
            return self.started_notice(project, key, m, p, on_link, cx);
        }
        let head = match (p.action.as_str(), p.state.as_str()) {
            (_, "auto") => t("watcher_started"),
            ("retire", _) => t("watcher_proposal_retire"),
            ("logic", _) => t("watcher_proposal_logic"),
            ("update", _) => t("watcher_proposal_update"),
            _ => t("watcher_proposal_create"),
        };
        let why = gpui_base::text::TextView::markdown(SharedString::from(format!("proposal:{id}")), SharedString::from(m.body.clone()))
            .style(ui::markdown_style())
            .text_size(px(13.5))
            .text_color(c("f_text"))
            .on_link_click(move |url, _, window, cx| on_link(url, window, cx));
        let mut rows = vec![];
        if let Some(change) = p.logic.as_ref().filter(|_| p.action == "logic") {
            // FEN-442: how the new version judges, and which version it replaces.
            let to = if change.version > 0 { change.version } else { change.from + 1 };
            rows.push((t("watcher_row_version"), format!("v{} → v{to}", change.from)));
            rows.push((t("watcher_row_rule"), logic_lines(&change.logic).join("\n")));
        } else {
            rows.push((t("watcher_row_watches"), watches_line(w, key)));
            rows.push((t("watcher_row_checks"), checks_line(w)));
        }
        if p.action == "retire" {
            rows.push((t("watcher_row_so_far"), fill(&t("watcher_so_far"), &[("checks", w.stats.checks.to_string()), ("wakes", w.stats.wakes.to_string())])));
        } else if p.action != "logic" {
            if !w.expect.trim().is_empty() {
                rows.push((t("watcher_row_wakes"), w.expect.trim().to_owned()));
            }
            rows.push((t("watcher_row_stops"), stops_line(w, key)));
        }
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
        let label_w = if crate::i18n::language() == "zh-CN" { 64.0 } else { 96.0 };
        let details = v_flex().gap(px(5.0)).pt(px(10.0)).mt(px(10.0)).border_t_1().border_color(c("f_text").opacity(0.08)).children(
            rows.into_iter().map(|(label, value)| {
                h_flex()
                    .items_start()
                    .gap(px(10.0))
                    .text_size(px(12.5))
                    .child(div().flex_none().w(px(label_w)).text_color(c("f_muted")).child(label))
                    .child(div().flex_1().min_w_0().text_color(c("f_text")).child(value))
            }),
        );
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
            // FEN-445: the icon the owner agent drew for it, left of its title
            // (a retire card carries only the name: the listed one's icon).
            .child(
                h_flex()
                    .pt(px(2.0))
                    .pb(px(6.0))
                    .gap(px(8.0))
                    .child(
                        h_flex().debug_selector(move || format!("proposal-icon-{id}")).child(ui::watcher_icon(
                            &drawing,
                            builtin,
                            16.0,
                            c("f_text"),
                        )),
                    )
                    .child(div().min_w_0().text_size(px(14.5)).font_weight(FontWeight::SEMIBOLD).text_color(c("f_text")).child(w.title.clone())),
            )
            .child(why)
            .child(details)
            .child(self.proposal_footer(project, key, id, p, cx))
            .into_any_element()
    }

    /// FEN-451: a proposal for a new thread: its title, the one line of
    /// what it does, and where it comes from (a thread or message per row),
    /// then Reject / Approve. Approving files the thread.
    fn demand_card(
        &self,
        project: &str,
        key: &str,
        m: &board::MainMessage,
        p: &board::WatcherProposal,
        d: &board::DemandIdea,
        on_link: bubbles::LinkClick,
        cx: &Context<Self>,
    ) -> AnyElement {
        let id = m.id;
        let what = gpui_base::text::TextView::markdown(SharedString::from(format!("proposal:{id}")), SharedString::from(m.body.clone()))
            .style(ui::markdown_style())
            .text_size(px(13.5))
            .text_color(c("f_text"))
            .on_link_click(move |url, _, window, cx| on_link(url, window, cx));
        let label_w = 64.0;
        let evidence = v_flex().gap(px(5.0)).pt(px(10.0)).mt(px(10.0)).border_t_1().border_color(c("f_text").opacity(0.08)).children(
            d.evidence.iter().take(3).map(|e| {
                h_flex()
                    .items_start()
                    .gap(px(10.0))
                    .text_size(px(12.5))
                    .child(div().flex_none().w(px(label_w)).text_color(c("f_muted")).child(reference(&e.reference, key)))
                    .child(div().flex_1().min_w_0().text_color(c("f_text")).line_clamp(2).child(e.text.trim().to_owned()))
            }),
        );
        v_flex()
            .id(SharedString::from(format!("proposal-{id}")))
            .debug_selector(move || format!("proposal-{id}"))
            .w(px(420.0))
            .max_w_full()
            .px(px(14.0))
            .pt(px(11.0))
            .pb(px(12.0))
            .map(|d| ui::bubble_surface(d, c("f_text").opacity(bubbles::agent_fill()), true))
            .child(div().text_size(px(11.5)).text_color(c("f_muted")).child(t("demand_proposal")))
            .child(div().pt(px(2.0)).pb(px(6.0)).text_size(px(14.5)).font_weight(FontWeight::SEMIBOLD).text_color(c("f_text")).child(d.title.clone()))
            .child(what)
            .child(evidence)
            .child(self.proposal_footer(project, key, id, p, cx))
            .into_any_element()
    }

    /// #494: the notice of a watcher started without asking: no rows, no
    /// approval, one small Stop.
    fn started_notice(
        &self,
        project: &str,
        key: &str,
        m: &board::MainMessage,
        p: &board::WatcherProposal,
        on_link: bubbles::LinkClick,
        cx: &Context<Self>,
    ) -> AnyElement {
        let id = m.id;
        let w = &p.watcher;
        let why = gpui_base::text::TextView::markdown(SharedString::from(format!("proposal:{id}")), SharedString::from(m.body.clone()))
            .style(ui::markdown_style())
            .text_size(px(13.5))
            .text_color(c("f_text"))
            .on_link_click(move |url, _, window, cx| on_link(url, window, cx));
        let stopped = p.state == "stopped";
        let footer = h_flex().w_full().mt(px(8.0)).gap(px(8.0)).items_center().text_size(px(12.0)).text_color(c("f_muted"));
        let footer = if stopped {
            let say_why = p.reason.trim().is_empty().then(|| {
                div()
                    .id(SharedString::from(format!("proposal-why-{id}")))
                    .debug_selector(move || format!("proposal-why-{id}"))
                    .cursor_pointer()
                    .hover(|s| s.text_color(c("f_text")))
                    .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.start_reply(id, window, cx);
                    }))
                    .child(t("watcher_say_why"))
            });
            // FEN-453: the head already says "Trigger stopped".
            footer.debug_selector(move || format!("proposal-state-{id}")).children(say_why)
        } else {
            let project = project.to_owned();
            footer
                .child(div().flex_1().min_w_0().child(fill(&t("watcher_started_line"), &[("what", watches_line(w, key)), ("every", lower_first(&checks_line(w)))])))
                .child(
                    crate::app::secondary_button(SharedString::from(format!("proposal-stop-{id}")), t("watcher_stop"), false)
                        .debug_selector(move || format!("proposal-stop-{id}"))
                        .h(px(22.0))
                        .flex_none()
                        .cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| {
                            cx.stop_propagation();
                            this.decide_proposal(project.clone(), id, "stop", window, cx);
                        })),
                )
        };
        let reason = (stopped && !p.reason.trim().is_empty()).then(|| {
            div().w_full().pt(px(2.0)).text_size(px(12.0)).text_color(c("f_muted")).child(fill(&t("watcher_reason"), &[("reason", p.reason.trim().to_owned())]))
        });
        // #546: a one-off request made standing says where it was learned.
        let learned = learned_line(w, key).map(|line| div().w_full().pt(px(6.0)).text_size(px(12.0)).text_color(c("f_muted")).child(line));
        v_flex()
            .id(SharedString::from(format!("proposal-{id}")))
            .debug_selector(move || format!("proposal-{id}"))
            .w(px(420.0))
            .max_w_full()
            .px(px(14.0))
            .pt(px(10.0))
            .pb(px(10.0))
            .map(|d| ui::bubble_surface(d, c("f_text").opacity(bubbles::agent_fill()), true))
            .child(
                h_flex()
                    .gap(px(6.0))
                    .pb(px(4.0))
                    .items_baseline()
                    .child(div().flex_none().text_size(px(11.5)).text_color(c("f_muted")).child(t(if stopped { "watcher_stopped" } else { "watcher_started" })))
                    .child(div().min_w_0().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(c("f_text")).child(w.title.clone())),
            )
            .child(div().when(stopped, |d| d.opacity(0.6)).child(why))
            .children(learned)
            .child(footer)
            .children(reason)
            .into_any_element()
    }

    fn proposal_footer(&self, project: &str, key: &str, id: u64, p: &board::WatcherProposal, cx: &Context<Self>) -> AnyElement {
        let retire = p.action == "retire";
        let footer = h_flex().w_full().mt(px(12.0)).gap(px(6.0)).items_center();
        if p.state == "pending" {
            let (yes, no) = if retire { (t("watcher_retire"), t("watcher_keep")) } else { (t("watcher_approve"), t("watcher_reject")) };
            let reject = {
                let project = project.to_owned();
                crate::app::secondary_button(SharedString::from(format!("proposal-reject-{id}")), no, false)
                    .debug_selector(move || format!("proposal-reject-{id}"))
                    .cursor_pointer()
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.decide_proposal(project.clone(), id, "reject", window, cx);
                    }))
            };
            let approve = {
                let project = project.to_owned();
                h_flex()
                    .id(SharedString::from(format!("proposal-approve-{id}")))
                    .debug_selector(move || format!("proposal-approve-{id}"))
                    .h(px(25.0))
                    .px(px(10.0))
                    .gap(px(5.0))
                    .rounded(px(7.0))
                    .bg(c("f_text"))
                    .text_color(c("f_card"))
                    .text_size(px(12.0))
                    .font_weight(FontWeight::MEDIUM)
                    .cursor_pointer()
                    .hover(|s| s.bg(c("f_text").opacity(0.9)))
                    .active(|s| s.bg(c("f_text").opacity(0.8)))
                    .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.decide_proposal(project.clone(), id, "approve", window, cx);
                    }))
                    .child(ui::icon("check", 12.0, c("f_card")))
                    .child(yes)
            };
            return footer.justify_end().child(reject).child(approve).into_any_element();
        }
        let (mark, text) = match (p.state.as_str(), p.action.as_str()) {
            ("approved", "retire") => (true, t("watcher_retired")),
            ("approved", "update") => (true, t("watcher_updated")),
            ("approved", "request") => (true, demand_filed(p, key)),
            ("approved", "logic") => (true, fill(&t("watcher_logic_applied"), &[("v", p.logic.as_ref().map(|l| l.version).unwrap_or(0).to_string())])),
            ("approved", _) => (true, t("watcher_approved")),
            ("auto", _) => (true, t("watcher_auto")),
            ("rejected", "retire") => (false, t("watcher_kept")),
            ("rejected", _) => (false, t("watcher_rejected")),
            _ => (false, t("watcher_superseded")),
        };
        let say_why = (p.state == "rejected" && p.reason.trim().is_empty()).then(|| {
            div()
                .id(SharedString::from(format!("proposal-why-{id}")))
                .debug_selector(move || format!("proposal-why-{id}"))
                .text_size(px(12.0))
                .text_color(c("f_muted"))
                .cursor_pointer()
                .hover(|s| s.text_color(c("f_text")))
                .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                .on_click(cx.listener(move |this, _, window, cx| {
                    cx.stop_propagation();
                    this.start_reply(id, window, cx);
                }))
                .child(format!("· {}", t("watcher_say_why")))
        });
        let reason = (!p.reason.trim().is_empty()).then(|| {
            div().w_full().pt(px(4.0)).text_size(px(12.0)).text_color(c("f_muted")).child(fill(&t("watcher_reason"), &[("reason", p.reason.trim().to_owned())]))
        });
        v_flex()
            .w_full()
            .child(
                footer
                    .debug_selector(move || format!("proposal-state-{id}"))
                    .text_size(px(12.0))
                    .text_color(c("f_muted"))
                    .when(mark, |d| d.child(ui::icon("check", 12.0, c("f_text"))))
                    .child(div().text_color(if mark { c("f_text") } else { c("f_muted") }).child(text))
                    .children(say_why),
            )
            .children(reason)
            .into_any_element()
    }

    /// Approves or rejects a card: it shows the decision at once; the
    /// board's answer replaces the card, and a failure puts it back.
    pub(in crate::app) fn decide_proposal(&mut self, project: String, id: u64, decision: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        let Some(scope) = self.board_scope.clone() else { return };
        let state = match decision {
            "approve" => "approved",
            "stop" => "stopped",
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

    /// Sets a card's state where the channel is kept; the card as it was.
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

/// `s` with its first letter in lower case ("Every day" → "every day"),
/// to sit inside a sentence; Chinese is left as it is.
fn lower_first(s: &str) -> String {
    let mut chars = s.chars();
    chars.next().map(|f| f.to_lowercase().chain(chars).collect()).unwrap_or_default()
}

/// `template` with each `{name}` replaced.
fn fill(template: &str, values: &[(&str, String)]) -> String {
    values.iter().fold(template.to_owned(), |s, (k, v)| s.replace(&format!("{{{k}}}"), v))
}

/// FEN-442: the board patrol's stuck logic in plain words, one line per rule.
pub(super) fn logic_lines(logic: &serde_json::Value) -> Vec<String> {
    let stuck = &logic["stuck"];
    let span = |v: &serde_json::Value| span_text(span_minutes(v.as_str().unwrap_or("")));
    let mut out = vec![fill(&t("watcher_logic_after"), &[("after", span(&stuck["after"]))])];
    match stuck["command_running"].as_str() {
        Some("longer") => out.push(fill(&t("watcher_logic_command_longer"), &[("after", span(&stuck["command_after"]))])),
        Some("skip") => out.push(t("watcher_logic_command_skip")),
        _ => {}
    }
    for kind in stuck["slow"].as_array().into_iter().flatten() {
        let words = kind["words"].as_array().into_iter().flatten().filter_map(|w| w.as_str()).collect::<Vec<_>>().join(" / ");
        out.push(fill(&t("watcher_logic_slow"), &[("words", words), ("after", span(&kind["after"]))]));
    }
    out
}

/// Minutes in a span the board wrote ("30m", "24h", "1d12h").
pub(super) fn span_minutes(s: &str) -> u64 {
    let mut total = 0u64;
    let mut n = 0u64;
    for ch in s.trim().chars() {
        match ch {
            '0'..='9' => n = n * 10 + ch as u64 - '0' as u64,
            'd' => (total, n) = (total + n * 1440, 0),
            'h' => (total, n) = (total + n * 60, 0),
            'm' => (total, n) = (total + n, 0),
            's' => n = 0,
            _ => return 0,
        }
    }
    total
}

/// A span for people, in the window's language: "3 days", "1 day 12 h", "90 min".
pub(super) fn span_text(minutes: u64) -> String {
    let (days, hours, mins) = (minutes / 1440, minutes % 1440 / 60, minutes % 60);
    let mut parts = Vec::new();
    if days > 0 {
        parts.push(fill(&t(if days == 1 { "watcher_span_day" } else { "watcher_span_days" }), &[("n", days.to_string())]));
    }
    if hours > 0 {
        parts.push(fill(&t("watcher_span_h"), &[("n", hours.to_string())]));
    }
    if mins > 0 || parts.is_empty() {
        parts.push(fill(&t("watcher_span_min"), &[("n", mins.to_string())]));
    }
    parts.join(" ")
}

/// `a` then `b`, with a space where Chinese meets Latin letters or digits
/// (a Chinese word, a space, then "FEN-412"), as Chinese copy sets them.
fn spaced(a: &str, b: &str) -> String {
    let wide = |c: char| !c.is_ascii() && c.is_alphabetic();
    let latin = |c: char| c.is_ascii_alphanumeric();
    match (a.chars().last(), b.chars().next()) {
        (Some(x), Some(y)) if (wide(x) && latin(y)) || (latin(x) && wide(y)) => format!("{a} {b}"),
        _ => format!("{a}{b}"),
    }
}

/// FEN-451: an approved proposal's line: the thread it filed.
fn demand_filed(p: &board::WatcherProposal, key: &str) -> String {
    match p.demand.as_ref().map(|d| d.thread).filter(|n| *n > 0) {
        Some(n) => fill(&t("demand_filed"), &[("ref", reference(&n.to_string(), key))]),
        None => t("watcher_approved"),
    }
}

/// #546: a standing fix's notice line: where it was learned, and that it
/// files a thread for each new failure.
pub(super) fn learned_line(w: &board::Watcher, key: &str) -> Option<String> {
    let from = (!w.from.trim().is_empty()).then(|| fill(&t("watcher_learned"), &[("ref", reference(&w.from, key))]));
    let fix = w.fix.as_ref().map(|_| t("watcher_fix_line"));
    match (from, fix) {
        (None, None) => None,
        (Some(a), Some(b)) => Some(format!("{a}{}{}", t("watcher_clause_sep"), lower_first(&b))),
        (a, b) => a.or(b),
    }
}

fn reference(r: &str, key: &str) -> String {
    let r = r.trim();
    if !key.is_empty() && r.chars().all(|c| c.is_ascii_digit()) { format!("{key}-{r}") } else { r.to_owned() }
}

/// What it looks at: the agent's own words, else the source.
pub(super) fn watches_line(w: &board::Watcher, key: &str) -> String {
    if !w.what.trim().is_empty() {
        return w.what.trim().to_owned();
    }
    match w.watch.kind.as_str() {
        "thread" => fill(&t("watcher_watch_thread"), &[("ref", reference(&w.watch.reference, key))]),
        "command" => w.watch.run.trim().to_owned(),
        _ => t("watcher_watch_timer"),
    }
}

/// How often it checks, and when first if that differs.
pub(super) fn checks_line(w: &board::Watcher) -> String {
    let every = span_minutes(&w.every);
    let mut line = match every {
        1440 => t("watcher_every_day"),
        60 => t("watcher_every_hour"),
        _ => fill(&t("watcher_every"), &[("span", span_text(every))]),
    };
    let first = span_minutes(&w.first);
    if first > 0 && first != every {
        line += &fill(&t("watcher_first"), &[("span", span_text(first))]);
    }
    line
}

/// When it retires itself: its rules, the first that holds wins.
pub(super) fn stops_line(w: &board::Watcher, key: &str) -> String {
    let r = &w.retire;
    let mut parts = Vec::new();
    match r.wakes {
        0 => {}
        1 => parts.push(t("watcher_stop_once")),
        n => parts.push(fill(&t("watcher_stop_wakes"), &[("n", n.to_string())])),
    }
    let after = span_minutes(&r.after);
    if after > 0 {
        parts.push(fill(&t("watcher_stop_after"), &[("span", span_text(after))]));
    }
    if let Some(until) = r.until.as_deref().filter(|u| u.len() >= 10) {
        parts.push(fill(&t("watcher_stop_until"), &[("date", until[..10].to_owned())]));
    }
    if r.thread_done {
        parts.push(fill(&t("watcher_stop_done"), &[("ref", reference(&w.watch.reference, key))]));
    }
    if parts.is_empty() {
        return t("watcher_stop_never");
    }
    let line = match parts.split_last() {
        Some((last, rest)) if !rest.is_empty() => spaced(&(rest.join(&t("watcher_list_sep")) + &t("watcher_or")), last),
        _ => parts.join(""),
    };
    let mut chars = line.chars();
    chars.next().map(|f| f.to_uppercase().chain(chars).collect()).unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::{checks_line, logic_lines, span_minutes, stops_line, watches_line, lower_first};
    use crate::board;

    fn recheck() -> board::Watcher {
        board::Watcher {
            title: "Recheck FEN-412 tomorrow".into(),
            watch: board::WatchSource { kind: "thread".into(), reference: "FEN-412".into(), run: String::new() },
            every: "1d".into(),
            retire: board::WatcherRetire { wakes: 1, ..Default::default() },
            ..Default::default()
        }
    }

    #[test]
    fn started_notice_line_reads_inside_a_sentence() {
        assert_eq!(lower_first("Every day"), "every day");
        assert_eq!(lower_first("每 6 小时"), "每 6 小时");
        assert_eq!(lower_first(""), "");
    }

    #[test]
    fn spans_read_like_the_board_writes_them() {
        assert_eq!(span_minutes("1d12h"), 36 * 60);
        assert_eq!(span_minutes("90m"), 90);
        assert_eq!(span_minutes("2h30m"), 150);
        assert_eq!(span_minutes("soon"), 0);
    }

    #[test]
    fn card_lines_in_english_and_chinese() {
        let mut w = recheck();
        crate::i18n::set_language("en-US");
        assert_eq!(checks_line(&w), "Every day");
        assert_eq!(watches_line(&w, "FEN"), "FEN-412's status");
        assert_eq!(stops_line(&w, "FEN"), "After it fires once");
        w.every = "6h".into();
        w.first = "1d".into();
        w.retire.after = "7d".into();
        w.retire.thread_done = true;
        assert_eq!(checks_line(&w), "Every 6 h, first in 1 day");
        assert_eq!(stops_line(&w, "FEN"), "After it fires once, after 7 days or when FEN-412 is done");
        crate::i18n::set_language("zh-CN");
        assert_eq!(checks_line(&w), "每 6 小时，首次在 1 天后");
        assert_eq!(stops_line(&w, "FEN"), "触发一次后、7 天后或 FEN-412 完成后");
        w.retire = Default::default();
        assert_eq!(stops_line(&w, "FEN"), "一直运行，直到你停用");
        w.what = "看 FEN-412 部署后是否正常".into();
        assert_eq!(watches_line(&w, "FEN"), "看 FEN-412 部署后是否正常");
        crate::i18n::set_language("system");
    }

    #[test]
    fn logic_reads_in_plain_words() {
        let logic = serde_json::json!({"stuck": {"after": "20m", "command_running": "longer", "command_after": "1h30m",
            "slow": [{"words": ["profil", "CPU"], "after": "2h"}]}});
        let lines = logic_lines(&logic);
        assert_eq!(lines.len(), 3, "{lines:?}");
        assert!(lines[0].contains("20") && lines[1].contains("30") && lines[2].contains("profil / CPU"), "{lines:?}");
        let skip = logic_lines(&serde_json::json!({"stuck": {"after": "30m", "command_running": "skip"}}));
        assert_eq!(skip.len(), 2);
    }
}
