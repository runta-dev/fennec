//! FEN-483: what the Knowledge page has read of a project's notes, kept for
//! the app session. The list arrives as light pages; a note's text and
//! history only when it is opened. Opening the page again asks the board
//! only for what changed since the last read, and a note is read again only
//! when its version moved. Nothing polls.

use crate::board::{Concept, KnowledgeEntry, KnowledgePage};
use std::collections::HashMap;

/// One opened note's text.
#[derive(Clone, Debug)]
pub enum Note {
    Loading,
    Ready(Concept),
    /// Its read failed; the reader says so for this note alone.
    Failed,
}

#[derive(Clone, Debug, Default)]
pub struct Kept {
    pub entries: Vec<KnowledgeEntry>,
    pub total: usize,
    pub deprecated: usize,
    /// The stamp of the first page of the last full read, or of the last
    /// since read: what the next since read asks after.
    pub at: i64,
    /// The offset of the page still to read; 0 once every page is in.
    pub next: usize,
    /// The first page arrived (the page leaves its skeleton).
    pub listed: bool,
    /// The list couldn't be read and there is nothing to show.
    pub failed: bool,
    pub notes: HashMap<String, Note>,
    /// A read of the list is on its way; another open doesn't start one.
    pub busy: bool,
}

impl Kept {
    /// Every page of the list is in, so a since read can bring it up to date.
    pub fn complete(&self) -> bool {
        self.listed && self.next == 0
    }

    /// Takes a page of a full read: the first replaces the list, later ones
    /// add to it. Notes whose version moved are dropped, to be read again.
    pub fn page(&mut self, offset: usize, page: KnowledgePage) {
        self.drop_stale(&page.items, None);
        if offset == 0 {
            self.entries.clear();
            self.at = page.at;
        }
        self.total = page.total;
        self.deprecated = page.deprecated;
        for e in page.items {
            match self.entries.iter_mut().find(|k| k.id == e.id) {
                Some(k) => *k = e,
                None => self.entries.push(e),
            }
        }
        self.next = page.next;
        self.listed = true;
        self.failed = false;
    }

    /// Takes the whole list from a board that predates the pages: every
    /// note arrives with its text.
    pub fn whole(&mut self, list: Vec<Concept>) {
        let entries = list
            .iter()
            .map(|c| KnowledgeEntry {
                id: c.id.clone(),
                title: c.title.clone(),
                description: c.description.clone(),
                status: c.status.clone(),
                generated_at: c.generated_at.clone(),
                sources: c.sources.clone(),
                fixed: c.fixed,
                global: c.global,
                v: c.v.clone(),
            })
            .collect::<Vec<_>>();
        let deprecated = entries.iter().filter(|e| e.status == "deprecated").count();
        self.page(0, KnowledgePage { total: entries.len(), deprecated, items: entries, ..Default::default() });
        self.notes = list.into_iter().map(|c| (c.id.clone(), Note::Ready(c))).collect();
    }

    /// Takes a since read. False when it shows a note this list never saw
    /// that isn't among the changes (a renamed file keeps its time): read
    /// the whole list again.
    pub fn since(&mut self, page: KnowledgePage) -> bool {
        let Some(ids) = page.ids else { return false };
        self.drop_stale(&page.items, Some(&ids));
        self.entries.retain(|k| ids.contains(&k.id));
        for e in page.items {
            match self.entries.iter_mut().find(|k| k.id == e.id) {
                Some(k) => *k = e,
                None => self.entries.push(e),
            }
        }
        if ids.iter().any(|id| !self.entries.iter().any(|k| &k.id == id)) {
            return false;
        }
        self.total = page.total;
        self.deprecated = page.deprecated;
        self.at = page.at;
        true
    }

    /// Forgets the text of notes that changed or are gone.
    fn drop_stale(&mut self, changed: &[KnowledgeEntry], ids: Option<&Vec<String>>) {
        self.notes.retain(|id, note| {
            if ids.is_some_and(|ids| !ids.contains(id)) {
                return false;
            }
            match (note, changed.iter().find(|e| &e.id == id)) {
                (Note::Ready(c), Some(e)) => c.v == e.v,
                (Note::Failed, Some(_)) => false,
                _ => true,
            }
        });
    }

    /// The note `id` should be read: never read, or its read failed and the
    /// person asked again.
    pub fn wants(&self, id: &str) -> bool {
        !self.notes.contains_key(id) && self.entries.iter().any(|e| e.id == id)
    }
}

#[cfg(test)]
mod tests {
    use super::{Kept, Note};
    use crate::board::{Concept, KnowledgeEntry, KnowledgePage};

    fn entry(id: &str, v: &str) -> KnowledgeEntry {
        KnowledgeEntry { id: id.into(), title: id.into(), v: v.into(), ..Default::default() }
    }

    fn page(at: i64, items: Vec<KnowledgeEntry>, next: usize, total: usize) -> KnowledgePage {
        KnowledgePage { at, total, items, next, ..Default::default() }
    }

    fn ready(id: &str, v: &str) -> Note {
        Note::Ready(Concept { id: id.into(), v: v.into(), body: "text".into(), ..Default::default() })
    }

    #[test]
    fn pages_build_the_list_and_the_first_one_shows_it() {
        let mut k = Kept::default();
        assert!(!k.listed && !k.complete());
        k.page(0, page(10, vec![entry("a", "1"), entry("b", "1")], 2, 3));
        assert!(k.listed && !k.complete() && k.total == 3 && k.at == 10);
        k.page(2, page(11, vec![entry("c", "1")], 0, 3));
        assert!(k.complete() && k.at == 10, "the first page's stamp is kept");
        assert_eq!(k.entries.iter().map(|e| e.id.as_str()).collect::<Vec<_>>(), ["a", "b", "c"]);
    }

    #[test]
    fn since_merges_changes_drops_gone_notes_and_stale_text() {
        let mut k = Kept::default();
        k.page(0, page(10, vec![entry("a", "1"), entry("b", "1"), entry("c", "1")], 0, 3));
        k.notes.insert("a".into(), ready("a", "1"));
        k.notes.insert("b".into(), ready("b", "1"));
        k.notes.insert("c".into(), ready("c", "1"));
        let ok = k.since(KnowledgePage {
            at: 20,
            total: 3,
            items: vec![entry("b", "2"), entry("d", "1")],
            ids: Some(vec!["a".into(), "b".into(), "d".into()]),
            ..Default::default()
        });
        assert!(ok);
        assert_eq!(k.entries.iter().map(|e| (e.id.as_str(), e.v.as_str())).collect::<Vec<_>>(), [("a", "1"), ("b", "2"), ("d", "1")]);
        assert!(matches!(k.notes.get("a"), Some(Note::Ready(_))), "unchanged text is kept");
        assert!(!k.notes.contains_key("b") && !k.notes.contains_key("c"));
        assert!(k.wants("b") && k.wants("d") && !k.wants("a") && !k.wants("c"));
        assert_eq!(k.at, 20);
    }

    #[test]
    fn since_asks_for_a_full_read_when_a_note_appears_unannounced() {
        let mut k = Kept::default();
        k.page(0, page(10, vec![entry("a", "1")], 0, 1));
        let renamed = KnowledgePage { at: 20, total: 2, ids: Some(vec!["a".into(), "moved".into()]), ..Default::default() };
        assert!(!k.since(renamed));
        assert!(!k.since(KnowledgePage::default()), "a reply without ids is not a since read");
    }

    #[test]
    fn a_failed_note_is_read_again_after_it_changes() {
        let mut k = Kept::default();
        k.page(0, page(10, vec![entry("a", "1"), entry("b", "1")], 0, 2));
        k.notes.insert("a".into(), Note::Failed);
        assert!(!k.wants("a"), "a failed note waits for the person or a change");
        k.since(KnowledgePage { at: 20, total: 2, items: vec![entry("a", "2")], ids: Some(vec!["a".into(), "b".into()]), ..Default::default() });
        assert!(k.wants("a"));
    }

    #[test]
    fn many_notes_page_in_without_duplicates() {
        let mut k = Kept::default();
        let all: Vec<_> = (0..2000).map(|i| entry(&format!("n{i}"), "1")).collect();
        let mut offset = 0;
        loop {
            let end = (offset + 40).min(all.len());
            let next = if end < all.len() { end } else { 0 };
            k.page(offset, page(1, all[offset..end].to_vec(), next, all.len()));
            if next == 0 {
                break;
            }
            offset = next;
        }
        assert!(k.complete());
        assert_eq!(k.entries.len(), 2000);
    }

    #[test]
    fn an_older_board_gives_the_whole_list_with_its_text() {
        let mut k = Kept::default();
        let note = |id: &str, status: &str| Concept { id: id.into(), title: id.into(), status: status.into(), body: "b".into(), ..Default::default() };
        k.whole(vec![note("a", ""), note("b", "deprecated")]);
        assert!(k.complete() && k.total == 2 && k.deprecated == 1);
        assert!(!k.wants("a") && matches!(k.notes.get("b"), Some(Note::Ready(_))));
    }
}
