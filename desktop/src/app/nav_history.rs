//! FEN-203: back and forward through the places visited, as in Slack. A
//! place is the route on screen (FEN-316: threads open in the session
//! modal, so they are no place of their own). Every render
//! notes the place, so any way of getting there (rail, cards, search,
//! links, shortcuts) adds to the history without each caller recording it.
use super::*;

/// How many places back are kept.
const LIMIT: usize = 100;

#[derive(Clone, PartialEq)]
pub(crate) struct Place {
    route: Route,
}

#[derive(Default)]
pub(crate) struct History {
    back: Vec<Place>,
    forward: Vec<Place>,
    current: Option<Place>,
}

impl History {
    /// The place now on screen. A new one moves the old one back and drops
    /// the places ahead, as a browser does.
    pub(crate) fn note(&mut self, place: Place) {
        if self.current.as_ref() == Some(&place) {
            return;
        }
        if let Some(old) = self.current.replace(place) {
            self.back.push(old);
            if self.back.len() > LIMIT {
                self.back.remove(0);
            }
        }
        self.forward.clear();
    }

    #[cfg(test)]
    pub(crate) fn can_go_back(&self) -> bool {
        !self.back.is_empty()
    }

    #[cfg(test)]
    pub(crate) fn can_go_forward(&self) -> bool {
        !self.forward.is_empty()
    }

    /// Step back (or forward) one place and return it; the place left is
    /// kept on the other side.
    fn step(&mut self, back: bool) -> Option<Place> {
        let (from, to) = if back {
            (&mut self.back, &mut self.forward)
        } else {
            (&mut self.forward, &mut self.back)
        };
        let place = from.pop()?;
        if let Some(old) = self.current.replace(place.clone()) {
            to.push(old);
        }
        Some(place)
    }

    pub(crate) fn clear(&mut self) {
        *self = Self::default();
    }
}

impl FennecWindow {
    pub(super) fn current_place(&self) -> Option<Place> {
        Some(Place { route: self.route.clone()? })
    }

    /// Called from render: records where the window is now.
    pub(super) fn note_place(&mut self) {
        if let Some(place) = self.current_place() {
            self.history.note(place);
        }
    }

    /// FEN-675: Esc leaves Settings, a project's settings or its knowledge
    /// the way their back arrow does. Not while a text field there has the
    /// cursor (Esc belongs to it); the channel's box counts as none, since
    /// those pages don't show it.
    pub(super) fn escape_page(&mut self, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let focused = window.focused(cx);
        let typing = focused.as_ref().is_some_and(|f| {
            f != &self.focus && f != &self.main.input.read(cx).focus_handle(cx)
        });
        // A dialog over the page (backup, close tabs) keeps Esc to itself.
        if typing || self.archive.is_some() || self.close_others.is_some() {
            return false;
        }
        match self.route.clone() {
            Some(Route::AppSettings) => match self.app_preferences.previous.clone() {
                Some(route) => self.go(route, window, cx),
                None => {
                    self.route = None;
                    cx.notify();
                }
            },
            Some(Route::Settings(id, _) | Route::Knowledge(id)) => self.go(Route::Project(id), window, cx),
            _ => return false,
        }
        true
    }

    /// ⌘[ (FEN-203); `back` false is ⌘]. FEN-318 took the title bar, and
    /// with it the arrows, away; the shortcuts remain.
    pub(super) fn go_history(&mut self, back: bool, window: &mut Window, cx: &mut Context<Self>) {
        // Leave the current place recorded before stepping off it.
        self.note_place();
        let Some(place) = self.history.step(back) else {
            return;
        };
        self.go(place.route, window, cx);
        cx.notify();
    }
}

#[cfg(test)]
mod tests {
    use super::{History, Place, Route, LIMIT};

    fn at(id: &str) -> Place {
        Place { route: Route::Project(id.into()) }
    }

    #[test]
    fn back_and_forward_walk_the_places_visited() {
        let mut h = History::default();
        h.note(at("a"));
        assert!(!h.can_go_back());
        h.note(at("b"));
        h.note(at("b"));
        h.note(at("c"));
        assert!(h.step(true) == Some(at("b")));
        assert!(h.step(true) == Some(at("a")));
        assert!(h.step(true).is_none());
        assert!(h.can_go_forward());
        assert!(h.step(false) == Some(at("b")));
        // Noting the place stepped to keeps what is ahead.
        h.note(at("b"));
        assert!(h.can_go_forward());
        // A new place drops it.
        h.note(at("d"));
        assert!(!h.can_go_forward());
        assert!(h.step(true) == Some(at("b")));
    }

    #[test]
    fn history_keeps_a_bounded_number_of_places() {
        let mut h = History::default();
        for n in 0..(LIMIT + 20) {
            h.note(at(&n.to_string()));
        }
        assert_eq!(h.back.len(), LIMIT);
    }
}
