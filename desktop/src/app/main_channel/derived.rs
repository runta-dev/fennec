//! FEN-368: what the message list works out from each message (its
//! `KEY-n` links, a review list's items, which reply carries which Mark
//! done) is kept between renders instead of worked out on every one. A
//! message's entry is used again while its stamp holds: its id and text,
//! its review data, the project's key and the threads the board knows (a
//! `KEY-n` links only a thread that exists).
use super::*;
use std::collections::{BTreeMap, HashMap, HashSet};
use std::hash::{Hash, Hasher};

/// A message's text as the list draws it.
pub(crate) struct Derived {
    stamp: u64,
    /// The review list's items with their thread and whether it is a reopenable
    /// self-accepted summary item (FEN-338, FEN-688), links made.
    pub sections: Vec<(SharedString, u64, bool)>,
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
            Some((k, map)) if *k == key && super::super::panes::cached() => map.clone(),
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
        let fresh = self.rows.get(&m.id).is_some_and(|d| d.stamp == stamp) && super::super::panes::cached();
        if !fresh {
            let known = m.agent.then(|| known());
            // FEN-316: the owner agent's KEY-n references open those threads.
            let link = |text: &str| -> SharedString {
                match &known {
                    Some(known) => thread_refs::link_refs(text, key, known).into(),
                    None => SharedString::from(text.to_owned()),
                }
            };
            // FEN-338 / FEN-688: a review list's items, each with its Mark done (or Reopen) after it.
            let (parts, rest) = split_items(m, mine);
            let anchored = parts.iter().map(|(_, n, _)| *n).collect();
            let sections = parts.into_iter().map(|(text, n, reopen)| (link(text), n, reopen)).collect();
            let body = if m.agent && m.author == "owner" && matches!(m.notice.as_str(), "reply_failed" | "reply_retrying") {
                crate::i18n::t(&m.notice).into()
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

    /// FEN-667: the parsed text of message `id`'s sections and then its
    /// body, for `bubbles::Row::texts`; made once per entry (`row` makes a
    /// new entry when the text changes). Call after `row` for the message.
    pub(crate) fn texts(&mut self, id: u64, cx: &mut App) -> Vec<Option<Entity<gpui_base::text::TextViewState>>> {
        let Some(d) = self.rows.get_mut(&id) else { return Vec::new() };
        d.texts
            .get_or_insert_with(|| {
                let parse = |text: &SharedString, cx: &mut App| {
                    (!text.trim().is_empty()).then(|| cx.new(|cx| gpui_base::text::TextViewState::markdown(text, cx)))
                };
                let mut texts: Vec<_> = d.sections.iter().map(|(text, _, _)| parse(text, cx)).collect();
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
