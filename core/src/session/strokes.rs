//! Fcitx-style explicit filtering. The original candidates and reading survive
//! every filter edit, including no-match states and cancellation.
use super::*;

#[derive(Clone)]
pub(super) struct StrokeFilter {
    pub codes: String,
    pub original: Vec<Candidate>,
    view: View,
}

impl Session<'_> {
    pub fn stroke_filter_active(&self) -> bool {
        self.stroke_filter.is_some()
    }

    pub(super) fn stroke_key(&mut self, key: &Key) -> Option<bool> {
        let sym = key.keysym;
        if self.stroke_filter.is_none() {
            if sym != u32::from(b'`') || !self.composing() || self.calc_active() {
                return None;
            }
            if !self
                .candidates()
                .iter()
                .any(|c| crate::strokes::matches(&c.text, ""))
            {
                return None;
            }
            self.stroke_filter = Some(StrokeFilter {
                codes: String::new(),
                original: self.candidates.clone(),
                view: self.view(),
            });
            self.enhancement_key = None;
            self.page = 0;
            self.cursor = 0;
            self.expanded = false;
            return Some(true);
        }
        if sym == keysym::ESCAPE
            || sym == u32::from(b'`')
            || (sym == keysym::BACKSPACE && self.stroke_filter.as_ref().unwrap().codes.is_empty())
        {
            let saved = self.stroke_filter.take().unwrap();
            self.candidates = saved.original;
            self.page = saved.view.page;
            self.cursor = saved.view.cursor;
            self.expanded = saved.view.expanded;
            self.grid_cursor = saved.view.grid_cursor;
            self.generation += 1;
            self.queue_enhancement();
            return Some(true);
        }
        let filter = self.stroke_filter.as_mut().unwrap();
        if sym == keysym::BACKSPACE {
            filter.codes.pop();
        } else if sym < 128 && b"hspnz".contains(&(sym as u8)) {
            // A character cannot need more than this many strokes. Holding a key
            // must not grow an unbounded preedit or allocation.
            if filter.codes.len() < 64 {
                filter.codes.push(sym as u8 as char);
            }
        } else {
            if matches!(sym, keysym::SPACE | keysym::RETURN | keysym::KP_ENTER) {
                if !self.candidates.is_empty() {
                    self.commit_current();
                }
                return Some(true);
            }
            // Existing selection, paging and cursor keys keep their normal roles.
            if key.digit().is_some()
                || key.action != KeyAction::None
                || matches!(
                    sym,
                    keysym::PAGE_UP
                        | keysym::PAGE_DOWN
                        | keysym::MINUS
                        | keysym::EQUAL
                        | keysym::COMMA
                        | keysym::PERIOD
                        | keysym::BRACKET_LEFT
                        | keysym::BRACKET_RIGHT
                        | keysym::TAB
                        | keysym::ISO_LEFT_TAB
                        | keysym::UP
                        | keysym::DOWN
                        | keysym::LEFT
                        | keysym::RIGHT
                        | keysym::SEMICOLON
                        | keysym::APOSTROPHE
                )
            {
                return None;
            }
            return Some(true);
        }
        self.candidates = filter
            .original
            .iter()
            .filter(|c| filter.codes.is_empty() || crate::strokes::matches(&c.text, &filter.codes))
            .cloned()
            .collect();
        self.page = 0;
        self.cursor = 0;
        self.expanded = false;
        self.generation += 1;
        Some(true)
    }
}
