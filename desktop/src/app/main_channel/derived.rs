//! FEN-368: what the message list works out from each message (its
//! `KEY-n` links, a review list's items, which reply carries which Mark
//! done) is kept between renders instead of worked out on every one. A
//! message's entry is used again while its stamp holds: its id and text,
//! its review data, the project's key and the threads the board knows (a
//! `KEY-n` links only a thread that exists).
use super::*;
use std::collections::{BTreeMap, HashMap, HashSet};
use std::hash::{Hash, Hasher};

/// One derived review-list or daily-summary section (FEN-338, FEN-688, FEN-698).
#[derive(Clone)]
pub(crate) enum DerivedSection {
    Review {
        text: SharedString,
        number: u64,
    },
    Reopen {
        /// Optional intro paragraph preceding the first item (separated by `\n\n`).
        lead: Option<SharedString>,
        number: u64,
        reference: SharedString,
        summary: SharedString,
    },
}

/// A message's text as the list draws it.
pub(crate) struct Derived {
    stamp: u64,
    /// The review list's items with their thread and whether it is a reopenable
    /// self-accepted summary item (FEN-338, FEN-688, FEN-698), links made.
    pub sections: Vec<DerivedSection>,
    /// The text after the last item, links made.
    pub body: SharedString,
    /// The threads whose Mark done follows an item (the rest go under the
    /// message).
    pub anchored: Vec<u64>,
    /// FEN-667: the parsed Markdown of each section and of the body (None
    /// when it's blank), made the first time the message is built in full
    /// and kept with the entry. A view keyed by its element id lost its
    /// state whenever the message was a spacer (FEN-452), so each notify of
    /// the window, which builds every message, parsed them all again.
    texts: Option<Vec<Option<Entity<gpui_base::text::TextViewState>>>>,
}

/// Splits a reopen section's text into an optional leading intro block (before
/// the last blank line `\n\n`) and the item's own summary text (FEN-698).
pub(crate) fn split_reopen_lead(text: &str) -> (&str, &str) {
    let trimmed = text.trim();
    if let Some(pos) = trimmed.rfind("\n\n") {
        (trimmed[..pos].trim(), trimmed[pos + 2..].trim())
    } else {
        ("", trimmed)
    }
}

/// Formats a reopen summary item into `(reference, one_line_summary)` by
/// collapsing whitespace/newlines, stripping Markdown markers and any leading
/// bullet or duplicate thread reference (FEN-698).
pub(crate) fn compact_reopen_line(raw: &str, key: &str, number: u64) -> (String, String) {
    let reference = if key.is_empty() { format!("#{number}") } else { format!("{key}-{number}") };
    let mut single = raw
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty())
        .collect::<Vec<_>>()
        .join(" ");
    for bullet in ["- ", "* ", "• "] {
        if let Some(rest) = single.strip_prefix(bullet) {
            single = rest.trim_start().to_owned();
            break;
        }
    }
    let cleaned = strip_inline_markdown(&single);
    let summary = strip_leading_ref(&cleaned, &reference);
    (reference, summary)
}

fn strip_inline_markdown(input: &str) -> String {
    let mut out = String::with_capacity(input.len());
    let bytes = input.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'[' {
            if let Some(close_bracket) = input[i + 1..].find(']') {
                let label_end = i + 1 + close_bracket;
                if bytes.get(label_end + 1) == Some(&b'(')
                    && let Some(close_paren) = input[label_end + 2..].find(')')
                {
                    out.push_str(&strip_inline_markdown(&input[i + 1..label_end]));
                    i = label_end + 2 + close_paren + 1;
                    continue;
                }
            }
        }
        if input[i..].starts_with("**") || input[i..].starts_with("__") {
            i += 2;
            continue;
        }
        if bytes[i] == b'`' {
            i += 1;
            continue;
        }
        let ch = input[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }
    out.trim().to_owned()
}

fn strip_leading_ref(text: &str, reference: &str) -> String {
    let trimmed = text.trim();
    if trimmed.get(..reference.len()).is_some_and(|prefix| prefix.eq_ignore_ascii_case(reference)) {
        let rest = &trimmed[reference.len()..];
        let boundary = rest.chars().next().is_none_or(|c| !c.is_ascii_alphanumeric() && c != '-');
        if boundary {
            return rest
                .trim_start_matches(|c: char| c.is_whitespace() || matches!(c, ':' | '：' | '·' | '—' | '–' | '-' | '|' | '•'))
                .trim()
                .to_owned();
        }
    }
    trimmed.to_owned()
}

#[derive(Default)]
pub(crate) struct DerivedCache {
    rows: HashMap<u64, Derived>,
    /// `review_replies` for the channel as (first id, last id, count,
    /// reviews fingerprint).
    accepts: Option<((u64, u64, usize, u64), std::rc::Rc<BTreeMap<u64, Vec<u64>>>)>,
}

/// The threads the board knows for a project, as a fingerprint.
pub(crate) fn known_stamp(known: &[u64]) -> u64 {
    let mut h = std::collections::hash_map::DefaultHasher::new();
    known.hash(&mut h);
    h.finish()
}

impl DerivedCache {
    /// Which reply carries each thread's Mark done (`review_replies`), kept
    /// while the channel holds the same messages and reviews. A message's
    /// reviews only grow, when the board anchors an item it had dropped
    /// (FEN-412), so their count catches that.
    pub(crate) fn accepts(&mut self, messages: &[board::MainMessage]) -> std::rc::Rc<BTreeMap<u64, Vec<u64>>> {
        let mut h = std::collections::hash_map::DefaultHasher::new();
        for m in messages {
            if !m.reviews.is_empty() {
                (m.id, &m.reviews).hash(&mut h);
            }
        }
        let reviews = h.finish();
        let key = (messages.first().map_or(0, |m| m.id), messages.last().map_or(0, |m| m.id), messages.len(), reviews);
        match &self.accepts {
            Some((k, map)) if *k == key => map.clone(),
            _ => {
                let map = std::rc::Rc::new(review_replies(messages));
                self.accepts = Some((key, map.clone()));
                map
            }
        }
    }

    /// `m`'s derived text, from the cache when nothing it depends on
    /// changed. `known` is only built when something has to be worked out.
    pub(crate) fn row(
        &mut self,
        m: &board::MainMessage,
        mine: &[u64],
        key: &str,
        known_stamp: u64,
        known: &mut dyn FnMut() -> std::rc::Rc<HashSet<u64>>,
    ) -> &Derived {
        let stamp = {
            let mut h = std::collections::hash_map::DefaultHasher::new();
            (m.agent, &m.body, &m.notice, crate::i18n::language(), mine, key, known_stamp).hash(&mut h);
            for item in &m.review_items {
                (item.number, item.end, item.reopen).hash(&mut h);
            }
            h.finish()
        };
        let fresh = self.rows.get(&m.id).is_some_and(|d| d.stamp == stamp);
        if !fresh {
            let known = m.agent.then(|| known());
            // FEN-316: the owner agent's KEY-n references open those threads.
            let link = |text: &str| -> SharedString {
                match &known {
                    Some(known) => thread_refs::link_refs(text, key, known).into(),
                    None => SharedString::from(text.to_owned()),
                }
            };
            // FEN-338 / FEN-688 / FEN-698: a review list's items, each with its Mark done
            // after it, or compact single-line Reopen items for the daily summary.
            let (parts, rest) = split_items(m, mine);
            let anchored = parts.iter().map(|(_, n, _)| *n).collect();
            let sections = parts
                .into_iter()
                .map(|(text, n, reopen)| {
                    if reopen {
                        let (lead, item_raw) = split_reopen_lead(text);
                        let (reference, summary) = compact_reopen_line(item_raw, key, n);
                        DerivedSection::Reopen {
                            lead: (!lead.is_empty()).then(|| link(lead)),
                            number: n,
                            reference: SharedString::from(reference),
                            summary: SharedString::from(summary),
                        }
                    } else {
                        DerivedSection::Review { text: link(text), number: n }
                    }
                })
                .collect();
            let body = if m.agent && m.author == "owner" && matches!(m.notice.as_str(), "reply_failed" | "reply_retrying") {
                crate::i18n::t(&m.notice).into()
            } else if m.agent && m.author == "owner" && m.notice == "agent_sign_in" {
                // FEN-902: no agent account can answer on the cloud computer.
                crate::i18n::t("channel_sign_in_agent_hint").into()
            } else if !m.agent {
                // FEN-675: the person's own lines stay as they typed them.
                super::bubbles::keep_typed_lines(rest).into()
            } else {
                link(rest)
            };
            self.rows.insert(m.id, Derived { stamp, sections, body, anchored, texts: None });
        }
        &self.rows[&m.id]
    }

    /// FEN-667: the parsed text of message `id`'s sections (or reopen lead) and
    /// then its body; made once per entry (`row` makes a new entry when the text
    /// changes). Call after `row` for the message.
    pub(crate) fn texts(&mut self, id: u64, cx: &mut App) -> Vec<Option<Entity<gpui_base::text::TextViewState>>> {
        let Some(d) = self.rows.get_mut(&id) else { return Vec::new() };
        d.texts
            .get_or_insert_with(|| {
                let parse = |text: &SharedString, cx: &mut App| {
                    (!text.trim().is_empty()).then(|| cx.new(|cx| gpui_base::text::TextViewState::markdown(text, cx)))
                };
                let mut texts: Vec<_> = d
                    .sections
                    .iter()
                    .map(|section| match section {
                        DerivedSection::Review { text, .. } => parse(text, cx),
                        DerivedSection::Reopen { lead, .. } => lead.as_ref().and_then(|l| parse(l, cx)),
                    })
                    .collect();
                texts.push(parse(&d.body, cx));
                texts
            })
            .clone()
    }

    /// The kept parses of message `id`, if any were made (tests).
    #[cfg(test)]
    pub(crate) fn kept_texts(&self, id: u64) -> Option<Vec<Option<gpui::EntityId>>> {
        let texts = self.rows.get(&id)?.texts.as_ref()?;
        Some(texts.iter().map(|t| t.as_ref().map(Entity::entity_id)).collect())
    }

    /// Forgets messages no longer in the channel (another project shown,
    /// a page dropped), once the cache is well past the list's size.
    pub(crate) fn prune(&mut self, messages: &[board::MainMessage]) {
        if self.rows.len() > messages.len() * 2 + 64 {
            let ids: HashSet<u64> = messages.iter().map(|m| m.id).collect();
            self.rows.retain(|id, _| ids.contains(id));
        }
    }
}

#[cfg(test)]
mod reopen_compact_tests {
    use super::{compact_reopen_line, split_reopen_lead};

    #[test]
    fn preserves_unicode_summaries_without_a_duplicate_reference() {
        for summary in ["\u{4fee}\u{590d}\u{9879}\u{76ee}\u{542f}\u{52a8}", "✅\u{4fee}\u{590d}\u{542f}\u{52a8}", "éééé summary"] {
            assert_eq!(
                compact_reopen_line(summary, "FEN", 123),
                ("FEN-123".into(), summary.into())
            );
        }
        assert_eq!(
            compact_reopen_line("fen-123\u{ff1a}\u{4fee}\u{590d}\u{542f}\u{52a8}", "FEN", 123),
            ("FEN-123".into(), "\u{4fee}\u{590d}\u{542f}\u{52a8}".into())
        );
        assert_eq!(
            compact_reopen_line("FEN-1234 summary", "FEN", 123),
            ("FEN-123".into(), "FEN-1234 summary".into())
        );
    }

    #[test]
    fn splits_intro_paragraph_from_first_reopen_item() {
        let raw = "Today's self-accepted work is live on main.\n\n**BLO-11** · Performance guard";
        assert_eq!(split_reopen_lead(raw), ("Today's self-accepted work is live on main.", "**BLO-11** · Performance guard"));
        assert_eq!(split_reopen_lead("BLO-12 JSON-LD metadata"), ("", "BLO-12 JSON-LD metadata"));
    }

    #[test]
    fn compacts_reopen_item_and_strips_duplicate_ref_and_markdown() {
        assert_eq!(
            compact_reopen_line("**BLO-11** · First-paint guard: CI budget check", "BLO", 11),
            ("BLO-11".into(), "First-paint guard: CI budget check".into())
        );
        assert_eq!(
            compact_reopen_line("- [BLO-12](fennec://thread/12): Article `JSON-LD` metadata", "BLO", 12),
            ("BLO-12".into(), "Article JSON-LD metadata".into())
        );
        assert_eq!(
            compact_reopen_line("Line one\nLine two", "FEN", 6),
            ("FEN-6".into(), "Line one Line two".into())
        );
        assert_eq!(
            compact_reopen_line("BLO-11", "BLO", 11),
            ("BLO-11".into(), String::new())
        );
    }
}
