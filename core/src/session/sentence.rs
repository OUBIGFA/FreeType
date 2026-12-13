//! 整句编辑区与可选增强模型的异步结果。
//!
//! 词块、备选和固定的选择都存词库里的写法：学词、切分记录和模型约束按它查。
//! 开着繁体时只在显示（[`Session::sentence_view`]）和上屏时转换一次。
use super::*;

/// 候选在词库里的写法。分词不转繁体，有分词时直接拼回；没有分词时按引擎查。
pub(super) fn plain_text(engine: &Engine, candidate: &Candidate) -> String {
    if engine.config().traditional && !candidate.words.is_empty() {
        candidate
            .words
            .iter()
            .map(|(word, _)| word.as_str())
            .collect()
    } else {
        engine.lexicon_form(&candidate.text)
    }
}

impl<'e> Session<'e> {
    pub fn enhancement_pending(&self) -> bool {
        // Pending means the current visible frame has not consumed the result;
        // a cache hit still requires one refresh. Pause while the user navigates.
        self.stroke_filter.is_none()
            && self.sentence.view.cursor.is_none()
            && self.cursor == 0
            && self.page == 0
            && !self.expanded
            && self.enhancement_key.is_some()
            && self
                .engine
                .and_then(|e| e.enhancement_backend())
                .is_some_and(|b| b.available())
    }

    /// Apply only a ready result for the still-current input; explicit user
    /// confirmation and navigation always take precedence over delayed output.
    pub fn refresh_enhancement(&mut self) -> bool {
        if self.stroke_filter.is_some()
            || self.sentence.view.cursor.is_some()
            || !self.selections.is_empty()
            || self.cursor != 0
            || self.page != 0
            || self.expanded
        {
            return false;
        }
        let Some((engine, key)) = self.engine.zip(self.enhancement_key.as_ref()) else {
            return false;
        };
        let Some(answer) = engine.enhancement_backend().and_then(|b| b.answer(key)) else {
            return false;
        };
        self.enhancement_key = None;
        let Some(first) = self.candidates.first() else {
            return false;
        };
        // 用户固定的首选、在这串输入下选过的首选都优先于模型，不能在异步刷新时改掉。
        if first.pin_position > 0
            || engine.code_choice_heat(&self.input, &first.text, crate::now_ms()) + 1e-3
                >= crate::learn::MIN_PICK_HEAT
        {
            return false;
        }
        let previous = plain_text(engine, first);
        if previous == answer.text && first.words == answer.words {
            return false;
        }
        // 打的是完整、正确的拼音且首选就按它读时，模型改了读音（xide 读成 xi di 的「洗地」）的结果
        // 只排第二：纠错不能盖过打全了的词。首选本身是纠错、模糊音或双拼时照旧让模型排第一。
        let letters = |text: &str| -> String {
            text.chars()
                .filter(char::is_ascii_alphabetic)
                .map(|c| c.to_ascii_lowercase())
                .collect()
        };
        let typed = letters(&self.input);
        let behind_exact = first.kind == CandidateKind::Word
            && first.consumed == self.input.len()
            && letters(&first.pinyin) == typed
            && letters(&answer.pinyin) != typed;
        let previous: Vec<_> = previous.chars().collect();
        let text = engine.shown_text(&answer.text);
        // 模型只能提升已有建议或加入新建议；原首选仍必须可选。按消费长度区分
        // 完整候选与同文本句首候选，避免替换上屏语义；复用已有词的读音与固定排位资格。
        let existing = self.candidates.iter().position(|c| {
            c.text == text
                && c.consumed == self.input.len()
                && c.kind == CandidateKind::Word
                && !c.long_completion
        });
        // 同字只改了读音、首选又是按打全的读音来的：首选保持原样。否则下面先移出再插到
        // 第二位，原来的第二名（常是句首单字）会顶到第一
        if behind_exact && existing == Some(0) {
            return false;
        }
        let mut suggestion = existing
            .map(|i| self.candidates.remove(i))
            .unwrap_or_else(|| Candidate {
                text: text.clone(),
                commit: text,
                consumed: self.input.len(),
                kind: CandidateKind::Word,
                ..Candidate::default()
            });
        suggestion.pinyin = answer.pinyin;
        suggestion.words = answer.words;
        if behind_exact {
            self.candidates
                .insert(1.min(self.candidates.len()), suggestion);
            engine.apply_pins(&self.input, &mut self.candidates);
            self.generation += 1;
            return true;
        }
        self.candidates.insert(0, suggestion);
        engine.apply_pins(&self.input, &mut self.candidates);
        let first = &self.candidates[0];
        self.sentence.accept_model(
            &self.input,
            &plain_text(engine, first),
            &first.pinyin,
            &first.words,
            engine,
        );
        let mut at = 0;
        for b in &mut self.sentence.view.blocks {
            let chars: Vec<_> = b.text.chars().collect();
            let end = at + chars.len();
            b.corrected = previous.get(at..end) != Some(chars.as_slice());
            b.uncertain = answer
                .uncertain
                .get(at..end)
                .is_some_and(|v| v.iter().any(|x| *x));
            at = end;
        }
        self.generation += 1;
        true
    }

    /// Sentence metadata is independent of the optional enhancement model.
    /// 返回显示用的副本：开着繁体时词块、整句和备选都换成候选里的写法。
    pub fn sentence_view(&mut self) -> Option<crate::sentence::View> {
        if !self.config.sentence_editor || self.stroke_filter.is_some() {
            return None;
        }
        self.candidates();
        if self.sentence.view.blocks.is_empty() || !self.selections.is_empty() {
            return None;
        }
        let mut view = self.sentence.view.clone();
        if let Some(engine) = self.engine {
            view.text = engine.shown_text(&view.text);
            for block in &mut view.blocks {
                block.text = engine.shown_text(&block.text);
            }
            for alternative in &mut view.alternatives {
                alternative.text = engine.shown_text(&alternative.text);
            }
        }
        Some(view)
    }

    /// Keyboard and pointer commands share one state transition. Picking a block
    /// keeps composing; only the ordinary commit path writes the final sentence.
    pub fn sentence_action(&mut self, action: crate::sentence::Action) -> Frame {
        if !self.config.sentence_editor || self.stroke_filter.is_some() {
            return self.frame(false);
        }
        self.candidates();
        if let crate::sentence::Action::Caret { at } = action {
            self.caret = Some(at.min(self.input.len()));
        }
        if matches!(action, crate::sentence::Action::Leave) {
            self.caret = None;
        }
        let handled = self
            .engine
            .is_some_and(|engine| self.sentence.action(action, engine));
        if let Some(engine) = self
            .engine
            .filter(|_| handled && !self.sentence.view.text.is_empty())
        {
            if let Some(first) = self.candidates.first_mut() {
                first.text = engine.shown_text(&self.sentence.view.text);
                first.commit = first.text.clone();
                first.pinyin = self
                    .sentence
                    .view
                    .blocks
                    .iter()
                    .map(|b| b.pinyin.as_str())
                    .collect::<Vec<_>>()
                    .join(" ");
                first.words = self
                    .sentence
                    .view
                    .blocks
                    .iter()
                    .map(|b| (b.text.clone(), b.pinyin.clone()))
                    .collect();
                first.pin_key = None;
            }
        }
        if handled {
            self.queue_enhancement();
        }
        self.frame(handled)
    }

    pub(super) fn queue_enhancement(&mut self) {
        self.enhancement_key = None;
        if self.stroke_filter.is_some()
            || self.preview.is_some()
            || !self.selections.is_empty()
            || self.no_learn
            || self.sentence.view.pending_from.is_some()
            || self.sentence.view.blocks.is_empty()
        {
            return;
        }
        if let (Some(engine), Some(top)) = (self.engine, self.candidates.first()) {
            let Some(backend) = engine.enhancement_backend() else {
                return;
            };
            let choices = self
                .candidates
                .iter()
                .filter(|c| {
                    c.consumed == self.input.len()
                        && c.pinyin == top.pinyin
                        && c.kind == CandidateKind::Word
                        && !c.long_completion
                })
                .take(8)
                .map(|c| engine.lexicon_form(&c.text))
                .collect();
            if let Some(mut query) = engine.enhancement_query(&self.input, &top.pinyin, choices) {
                query.blocks = top
                    .words
                    .iter()
                    .map(|(word, _)| engine.lexicon_form(word))
                    .collect();
                query.context = self
                    .context
                    .chars()
                    .rev()
                    .take(30)
                    .collect::<Vec<_>>()
                    .into_iter()
                    .rev()
                    .collect();
                query.key = format!("{}\u{1d}{}", query.context, query.key);
                // 同读音的整句只在首词不同、后文相同时比较该首词的选用次数。
                // 限定模型的这段输入，普通候选和主动编辑的词块仍走原有路径。
                if !self.sentence.edited {
                    if let Some(block) = self.sentence.view.blocks.first().filter(|b| {
                        b.from == 0 && b.to < self.input.len() && b.pinyin.contains(' ')
                    }) {
                        if let Some(tail) = plain_text(engine, top).strip_prefix(&block.text) {
                            let raw = &self.input[..block.to];
                            let at = crate::now_ms();
                            let length = block.pinyin.split_whitespace().count();
                            let preferred = query
                                .candidates
                                .iter()
                                .filter_map(|s| s.strip_suffix(tail))
                                .filter(|s| s.chars().count() == length)
                                .map(|s| (s, engine.code_choice_heat(raw, s, at)))
                                .filter(|(_, heat)| *heat >= crate::learn::MIN_PICK_HEAT)
                                .max_by(|a, b| a.1.total_cmp(&b.1));
                            if let Some((head, _)) = preferred {
                                let head = head.to_owned();
                                for (choices, ch) in query.letters.iter_mut().zip(head.chars()) {
                                    *choices = vec![ch];
                                }
                                query.variants.clear();
                                query.candidates.retain(|s| s.starts_with(&head));
                                query.key.push_str(&format!("\u{1c}{head}"));
                            }
                        }
                    }
                }
                if self.sentence.edited && !self.sentence.constrain(&mut query, engine) {
                    return;
                }
                self.enhancement_key = Some(query.key.clone());
                backend.submit(query);
            }
        }
    }
}
