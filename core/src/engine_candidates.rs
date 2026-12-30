//! 候选列表的组装：自定义编码、双拼、全拼、前缀补全与原样输入。
use super::*;

impl Engine {
    /// 输入正好是某个自定义编码（mail、wdyx）时，把对应的词放在最前面。
    pub(super) fn prepend_custom_codes(&self, raw: &str, at_ms: u64, result: &mut Vec<Candidate>) {
        let words = self.lexicon.custom_code_words(raw.trim());
        let mut learned = self.lexicon.learned_code_words(raw.trim());
        if words.is_empty() && learned.is_empty() {
            return;
        }
        // 输入码没有音节路径，沿用已有热度衰减和词搭配给同码的个人词排序。
        let start = self.start_word();
        let preference = |word: &str| {
            let hot = self
                .history
                .read()
                .ok()
                .and_then(|history| history.get(word).copied())
                .map(|entry| crate::learn::decayed(entry, at_ms))
                .unwrap_or(0.0);
            let pair = start
                .as_ref()
                .and_then(|previous| {
                    self.pairs
                        .read()
                        .ok()
                        .map(|pairs| pairs.bonus(previous, word, at_ms))
                })
                .unwrap_or(0.0);
            (1.0 + hot).ln() + pair
        };
        learned.sort_by(|a, b| {
            preference(&b.1)
                .total_cmp(&preference(&a.1))
                .then_with(|| b.2.total_cmp(&a.2))
        });
        learned.retain(|(_, text, _)| !words.contains(text));
        result.retain(|c| {
            !words.contains(&c.text) && !learned.iter().any(|(_, text, _)| text == &c.text)
        });
        let configured = words.into_iter().map(|text| Candidate {
            long_completion: false,
            pinyin: String::new(),
            score: 0.0,
            features: Feature::default(),
            words: vec![CandidateWord {
                text: text.clone(),
                pinyin: String::new(),
                freq: crate::lexicon::CUSTOM_WORD_FREQ,
                known: true,
            }],
            consumed: raw.len(),
            text,
        });
        let learned = learned.into_iter().map(|(input, text, freq)| Candidate {
            long_completion: false,
            pinyin: input.clone(),
            score: preference(&text),
            features: Feature::default(),
            words: vec![CandidateWord {
                text: text.clone(),
                pinyin: input,
                freq,
                known: true,
            }],
            consumed: raw.len(),
            text,
        });
        let front = configured.chain(learned);
        result.splice(0..0, front);
    }

    /// 双拼：先把键翻成全拼（`vsgo` -> `zhong'guo`），再走全拼那一套，
    /// 最后把候选用掉的全拼字节数换回双拼键的字节数。
    pub(super) fn shuangpin_candidates(&self, raw: &str, at_ms: u64) -> Result<Vec<Candidate>> {
        let display = raw.trim();
        let leading = raw.len() - raw.trim_start().len();
        let scheme = self.config.shuangpin_scheme;
        let variants = crate::shuangpin::decode_fuzzy(
            scheme,
            display,
            if self.config.fuzzy {
                self.config.fuzzy_groups
            } else {
                0
            },
        );
        let Some(first) = variants.first() else {
            // 翻不了（不是双拼）：只给原始串
            let mut result = Vec::new();
            self.append_raw_candidate(display, &mut result);
            for c in &mut result {
                c.consumed = raw.len();
            }
            return Ok(result);
        };
        // 双拼配齐的音节不是全拼前缀；只给未配齐的最后一键补全。
        let completion = display
            .bytes()
            .filter(|b| scheme.is_key(b.to_ascii_lowercase()))
            .count()
            % 2
            == 1;
        let mut result = self.pinyin_candidates(&first.pinyin, Some(display), completion, at_ms)?;
        result.retain_mut(|c| {
            let used = if is_raw_candidate(c) {
                display.len()
            } else {
                first.raw_bytes(c.consumed, display.len())
            };
            c.consumed = if used >= display.len() {
                raw.len()
            } else {
                leading + used
            };
            used > 0
        });
        // 重码读法一起比较整句分数，不让第一种切法的长尾吃掉后续读法。
        let mut extra = Vec::new();
        for other in variants.iter().skip(1) {
            for mut c in self.query_plain(&other.pinyin.to_ascii_lowercase(), completion, at_ms)? {
                c.text = self.shown_text(&c.text);
                c.consumed = raw.len();
                extra.push(c);
            }
        }
        if !extra.is_empty() {
            result.extend(extra);
            result = dedupe_by_text(result);
            result.sort_by(|a, b| {
                b.score
                    .total_cmp(&a.score)
                    .then_with(|| a.text.cmp(&b.text))
            });
            self.promote_custom(&mut result);
            result.truncate(self.config.max_candidates.max(1));
        }
        Ok(result)
    }

    /// 全拼的完整流程。`raw_display` 给了的话（双拼），原始串候选用它而不是 raw。
    pub(super) fn pinyin_candidates(
        &self,
        raw: &str,
        raw_display: Option<&str>,
        completion: bool,
        at_ms: u64,
    ) -> Result<Vec<Candidate>> {
        let display = raw.trim();
        let normalized = display.to_ascii_lowercase();
        let mut result = self.query_plain(&normalized, completion, at_ms)?;

        protect_exact_input(&mut result);
        promote_picked(&mut result);
        pin_single_initial(&normalized, &mut result);
        self.promote_custom(&mut result);
        self.append_raw_candidate(raw_display.unwrap_or(display), &mut result);
        let english_only = drop_forced_chinese(&mut result);
        if self.config.traditional {
            self.apply_traditional(&mut result);
        }
        for candidate in &mut result {
            candidate.consumed = raw.len();
        }
        if english_only {
            // 打的是英文词（iphone、hello）：硬解出来的中文都去掉了，也不补句首词
            return Ok(result);
        }
        if self.config.prefix_candidates > 0 {
            let leading = raw.len() - raw.trim_start().len();
            let mut prefix = self.prefix_candidates(&normalized)?;
            let _ = prefix_on_syllable_boundaries(&result, &normalized, &mut prefix);
            for candidate in &mut prefix {
                candidate.consumed = leading + letters_to_bytes(display, candidate.consumed);
                if self.config.traditional {
                    if let Ok(conv) = self.converter.read() {
                        if !conv.is_empty() {
                            candidate.text = conv.convert(&candidate.text);
                        }
                    }
                }
            }
            if let Some(head) = sentence_head(&result, &normalized) {
                let mut head = head;
                head.text = self.shown_text(&head.text);
                head.consumed = leading + letters_to_bytes(display, head.consumed);
                prefix.insert(0, head);
            }
            let chosen: Vec<String> = self
                .code_choice_words(raw_display.unwrap_or(&normalized), at_ms)
                .into_iter()
                .map(|word| self.shown_text(&word))
                .collect();
            compose_candidates(
                &mut result,
                prefix,
                &chosen,
                self.config.max_candidates.max(1),
            );
        }
        if self.config.more_candidates {
            self.append_more_candidates(raw, display, &normalized, completion, &mut result)?;
        }
        // 双拼每个音节两个键，没有 yuan / yu'an 这种切法歧义
        if raw_display.is_none() {
            promote_split_reading(&mut result, raw.len());
            let tail = self.tail_initials(&normalized, &result, at_ms)?;
            if !tail.is_empty() {
                add_tail_initials(
                    &mut result,
                    tail,
                    raw.len(),
                    self.config.max_candidates.max(1),
                );
            }
        }
        if raw_display.is_none() && self.config.typo_correction {
            lift_typo_word(&mut result, raw);
        }
        self.demote_rare_words(at_ms, &mut result);
        if self.config.fuzzy {
            self.keep_literal_words(&normalized, raw.len(), at_ms, &mut result)?;
        }
        Ok(result)
    }

    /// 模糊音扩大召回时仍给完整拼写的整词保留位置。只查 2–4 音节的索引，
    /// 不再跑束搜索；保留原首选，最多补回三个精确词，避免低频词首次输入就消失。
    pub(super) fn keep_literal_words(
        &self,
        raw: &str,
        consumed: usize,
        at_ms: u64,
        found: &mut Vec<Candidate>,
    ) -> Result<()> {
        let parsed = parse(raw)?;
        let graph = SyllableGraph::build(
            &parsed,
            GraphOptions {
                mode: GraphMode::Full,
                allow_erhua: false,
                typo: false,
                completion: false,
            },
        );
        let mut paths = Vec::new();
        exact_segmentations(&graph, 0, 4, &mut Vec::new(), &mut paths);
        // 只保护按最长音节切出来的那个读音：jiao 的 ji'ao（吉奥、击凹）、shuru 以外的切法
        // 不是用户打的拼写，另一种切法的整词由 promote_split_reading 按词频门槛处理。
        // 以前一个音节的输入也会把别种切法的冷僻词硬塞到第二到第四位，常用字全被挤到后面。
        let Some(syllables) = paths.iter().map(Vec::len).min() else {
            return Ok(());
        };
        if !(2..=4).contains(&syllables) {
            return Ok(());
        }
        let mut entries = Vec::new();
        for path in paths.iter().filter(|p| p.len() == syllables) {
            let query: Vec<_> = path.iter().map(|edge| edge.query()).collect();
            for entry in self.lexicon.lookup_common(&query) {
                // 冷僻词（澍濡、竖儒这类词频 0 的条目）不占保护位，用户用过的照留
                if entry.freq < RARE_WORD_FREQ && self.history_heat(&entry.word, at_ms) <= 0.0 {
                    continue;
                }
                if entries
                    .iter()
                    .any(|(e, _): &(crate::lexicon::LexEntry, String)| e.word == entry.word)
                {
                    continue;
                }
                entries.push((
                    entry,
                    query
                        .iter()
                        .map(|q| q.display())
                        .collect::<Vec<_>>()
                        .join(" "),
                ));
            }
        }
        entries.sort_by(|(a, _), (b, _)| {
            self.history_heat(&b.word, at_ms)
                .total_cmp(&self.history_heat(&a.word, at_ms))
                .then_with(|| b.freq.total_cmp(&a.freq))
        });
        let mut slot = 1;
        for (entry, pinyin) in entries.into_iter().take(3) {
            let text = self.shown_text(&entry.word);
            if let Some(at) = found
                .iter()
                .position(|c| c.text == text && c.consumed == consumed && !c.long_completion)
            {
                if at <= slot {
                    slot = slot.max(at + 1);
                    continue;
                }
                let candidate = found.remove(at);
                found.insert(slot.min(found.len()), candidate);
            } else {
                found.insert(
                    slot.min(found.len()),
                    Candidate {
                        text,
                        pinyin: pinyin.clone(),
                        consumed,
                        score: 0.0,
                        long_completion: false,
                        features: Feature {
                            coverage_score: 1.0,
                            ..Default::default()
                        },
                        words: vec![CandidateWord {
                            text: entry.word,
                            pinyin,
                            freq: entry.freq,
                            known: true,
                        }],
                    },
                );
            }
            slot += 1;
        }
        // 保持后续合并所需的单调分数；原样字母候选仍留在末尾可选。
        for i in 1..found.len() {
            if found[i].score >= found[i - 1].score {
                found[i].score = found[i - 1].score - 1e-3;
            }
        }
        while found.len() > self.config.max_candidates.max(1) {
            if let Some(i) = found.iter().rposition(|c| !is_raw_candidate(c)) {
                found.remove(i);
            } else {
                break;
            }
        }
        Ok(())
    }

    /// 句首词候选：从输入开头起、但没有用完整个输入的词。
    ///
    /// candidate.consumed 先存「用掉的字母数」，由调用方换算成字节。
    pub(super) fn prefix_candidates(&self, normalized: &str) -> Result<Vec<Candidate>> {
        let Ok(parsed) = parse(normalized) else {
            return Ok(Vec::new());
        };
        if parsed.len() < 2 {
            return Ok(Vec::new());
        }
        let typo = self.config.typo_correction && !self.config.shuangpin;
        let full = self.full_input_graph(&parsed, typo, false);
        let graph = if full.has_unambiguous_exact_path() || !self.config.jianpin_fallback {
            full
        } else if full.has_exact_path() {
            full.with_abbreviations()
        } else {
            let completion_explains = SyllableGraph::build(
                &parsed,
                GraphOptions {
                    mode: GraphMode::Full,
                    allow_erhua: true,
                    typo: false,
                    completion: true,
                },
            )
            .has_path_without_erhua_or_typo();
            abbrev_graphs(&parsed, completion_explains)
                .into_iter()
                .last()
                .unwrap_or(full)
        };
        let fuzzy_view;
        let lexicon: &dyn Lexicon = if self.config.fuzzy {
            fuzzy_view = FuzzyLexicon::new(
                self.lexicon.as_ref(),
                self.config.fuzzy_groups,
                self.config.fuzzy_penalty,
            );
            &fuzzy_view
        } else {
            self.lexicon.as_ref()
        };
        let memo = self.memo_view(lexicon, self.config.fuzzy);
        let lexicon: &dyn Lexicon = &memo;
        let words = crate::beam::first_words(
            &graph,
            lexicon,
            &self.config.beam,
            self.config.prefix_candidates,
        );
        Ok(words
            .into_iter()
            .map(|(word, cost)| Candidate {
                long_completion: false,
                text: word.text.clone(),
                pinyin: word.pinyin.clone(),
                score: -cost,
                features: Feature {
                    typo_count: word.typos as f32,
                    typo: if word.typos > 0 { 1.0 } else { 0.0 },
                    ..Feature::default()
                },
                consumed: word.end,
                words: vec![CandidateWord {
                    text: word.text,
                    pinyin: word.pinyin,
                    freq: word.freq,
                    known: true,
                }],
            })
            .collect())
    }

    /// 翻页用的长尾：前面几页之后，把输入能对上的词全补上，直到 `max_candidates`。
    ///
    /// 照着微信输入法：先是整个输入的同音词（按词频），再是句首词（长的在前），
    /// 最后是第一个音节的单字。前面已经有的不重复；排第一的结果没纠错时不补纠错出来的词。
    pub(super) fn append_more_candidates(
        &self,
        raw: &str,
        display: &str,
        normalized: &str,
        completion: bool,
        result: &mut Vec<Candidate>,
    ) -> Result<()> {
        let max = self.config.max_candidates.max(1);
        if result.len() >= max {
            return Ok(());
        }
        let Ok(parsed) = parse(normalized) else {
            return Ok(());
        };
        if parsed.is_empty() {
            return Ok(());
        }
        let typo = self.config.typo_correction && !self.config.shuangpin;
        let full = self.full_input_graph(&parsed, typo, completion);
        let graph = if full.has_unambiguous_exact_path() || !self.config.jianpin_fallback {
            full
        } else if full.has_exact_path() {
            full.with_abbreviations()
        } else {
            let completion_explains = full.has_path_without_erhua_or_typo();
            abbrev_graphs(&parsed, completion_explains)
                .into_iter()
                .last()
                .unwrap_or(full)
        };
        let fuzzy_view;
        let lexicon: &dyn Lexicon = if self.config.fuzzy {
            fuzzy_view = FuzzyLexicon::new(
                self.lexicon.as_ref(),
                self.config.fuzzy_groups,
                self.config.fuzzy_penalty,
            );
            &fuzzy_view
        } else {
            self.lexicon.as_ref()
        };
        let memo = self.memo_view(lexicon, self.config.fuzzy);
        let lexicon: &dyn Lexicon = &memo;
        let words = crate::beam::all_first_words(&graph, lexicon, &self.config.beam, max);
        if words.is_empty() {
            return Ok(());
        }
        let total = graph.len();
        let exact_top = result
            .iter()
            .find(|c| !is_raw_candidate(c))
            .map(|c| c.features.typo_count == 0.0)
            .unwrap_or(false);
        let to_candidate = |word: BeamWord, cost: f64| Candidate {
            long_completion: false,
            text: word.text.clone(),
            pinyin: word.pinyin.clone(),
            score: -cost,
            features: Feature {
                typo_count: word.typos as f32,
                typo: if word.typos > 0 { 1.0 } else { 0.0 },
                ..Feature::default()
            },
            consumed: word.end,
            words: vec![CandidateWord {
                text: word.text,
                pinyin: word.pinyin,
                freq: word.freq,
                known: true,
            }],
        };
        let mut whole = Vec::new();
        let mut heads = Vec::new();
        for (word, cost) in words {
            if exact_top && word.typos > 0 {
                continue;
            }
            if word.end >= total {
                whole.push(to_candidate(word, cost));
            } else if word.completion == 0 {
                heads.push(to_candidate(word, cost));
            }
        }
        // 句首词只留在音节边界上的（不把一个音节拆开）
        let other_splits = prefix_on_syllable_boundaries(result, normalized, &mut heads);
        let leading = raw.len() - raw.trim_start().len();
        let mut seen: HashMap<String, ()> = result.iter().map(|c| (c.text.clone(), ())).collect();
        let converter = if self.config.traditional {
            self.converter.read().ok()
        } else {
            None
        };
        // 首音节常用字不要被几百个替代切分的生僻词压到长尾之后。
        let single = |c: &Candidate| c.text.chars().count() == 1;
        let (chars, words): (Vec<_>, Vec<_>) = heads.into_iter().partition(single);
        let (common, rare): (Vec<_>, Vec<_>) =
            chars.into_iter().partition(|c| c.words[0].freq >= 1.0);
        let (other_chars, other_words): (Vec<_>, Vec<_>) =
            other_splits.into_iter().partition(single);
        // 词库没有词频的整词（公座、工拙）同样排在常用字后面
        let (whole, rare_whole): (Vec<_>, Vec<_>) =
            whole.into_iter().partition(|c| c.words[0].freq >= 1.0);
        for mut candidate in whole
            .into_iter()
            .chain(words)
            .chain(common)
            .chain(other_words)
            .chain(rare_whole)
            .chain(rare)
            .chain(other_chars)
        {
            if result.len() >= max {
                break;
            }
            if let Some(conv) = converter.as_ref().filter(|c| !c.is_empty()) {
                candidate.text = conv.convert(&candidate.text);
            }
            if seen.insert(candidate.text.clone(), ()).is_some() {
                continue;
            }
            candidate.consumed = if candidate.consumed >= total {
                raw.len()
            } else {
                leading + letters_to_bytes(display, candidate.consumed)
            };
            result.push(candidate);
        }
        for i in 1..result.len() {
            if result[i].score >= result[i - 1].score {
                result[i].score = result[i - 1].score - 1e-3;
            }
        }
        Ok(())
    }

    /// 全拼下输入能否不靠纠错、补全切成完整音节。
    pub(super) fn is_plain_pinyin(&self, display: &str) -> bool {
        if self.config.shuangpin {
            return false;
        }
        let Ok(parsed) = parse(&display.to_ascii_lowercase()) else {
            return false;
        };
        SyllableGraph::build(
            &parsed,
            GraphOptions {
                mode: GraphMode::Full,
                allow_erhua: true,
                typo: false,
                completion: false,
            },
        )
        .has_complete_path()
    }

    /// 英文/未登录输入：保证原始输入本身可以作为候选上屏。
    ///
    /// 放在第几位：
    /// - 拼音完整、没纠错的中文排前面，原始串垫底（she -> 社 设 ……）；
    /// - 输入是已知英文词，而中文要靠纠错才凑得出来：英文排第一
    ///   （hello、github、python 不该被改成乱码中文）；中文只差最后一个音节没打完
    ///   （bug、diy）时排第二；拼音本身就完整（she、long）时排第六；
    /// - 不认识的串：中文全是未登录兜底时排第一，中文纠了 2 处以上排第二，其余垫底。
    ///
    /// 原始串一定留在列表里，不会被截断挤掉。
    pub(super) fn append_raw_candidate(&self, display: &str, candidates: &mut Vec<Candidate>) {
        if !self.config.english_candidate || display.is_empty() || display.len() > 32 {
            return;
        }
        if !display.bytes().any(|b| b.is_ascii_alphabetic()) {
            return;
        }
        // 全小写输入且词表里有标准写法时用标准写法（github -> GitHub）
        let english = self
            .english
            .read()
            .ok()
            .and_then(|m| m.get(&display.to_ascii_lowercase()).cloned());
        let text = match &english {
            Some(word) if display.bytes().all(|b| !b.is_ascii_uppercase()) => word.clone(),
            _ => display.to_string(),
        };
        let deliberate = deliberate_case(display, english.is_some());
        if deliberate {
            candidates.retain(|c| c.text != text);
        } else if candidates
            .iter()
            .any(|c| c.text.eq_ignore_ascii_case(&text))
        {
            return;
        }
        // 不认识的串才用：输入本身是不是一串完整的拼音（nihao），或者已经有不靠纠错和
        // 补全的完整中文候选（双拼下只能看后者）
        let exact = self.is_plain_pinyin(display)
            || candidates.iter().any(|c| {
                c.features.coverage_score >= 1.0
                    && c.features.typo_count == 0.0
                    && c.features.prefix_completion == 0.0
                    && !c.words.iter().any(|w| !w.known)
                    && !is_mixed_jianpin(c)
            });
        // 打了大写（Hello、Verah）却只能凑成混简拼、靠纠错或未登录单字：要的是原样上屏
        let literal = display.bytes().any(|b| b.is_ascii_uppercase())
            && candidates.first().is_some_and(|c| {
                is_mixed_jianpin(c)
                    || c.features.typo_count > 0.0
                    || !c.words.iter().any(|w| w.known)
            });
        let top_typos = candidates
            .first()
            .map(|c| c.features.typo_count)
            .unwrap_or(0.0);
        let has_known_word = candidates
            .first()
            .map(|c| c.words.iter().any(|w| w.known))
            .unwrap_or(false);
        let usual = if english.is_some() {
            Some(english_position(candidates, self.config.shuangpin))
        } else if exact {
            if !deliberate {
                return;
            }
            None
        } else if !has_known_word || literal {
            Some(0)
        } else if top_typos >= 2.0 {
            Some(1)
        } else {
            None
        };
        let position = if deliberate { Some(0) } else { usual };
        let max = self.config.max_candidates.max(1);
        let at = position.unwrap_or(candidates.len()).min(candidates.len());
        // 分数夹在前后两个候选之间，后面无论怎么重新排序（繁体转换会重排）位置都不变
        let score = match (
            at.checked_sub(1).and_then(|i| candidates.get(i)),
            candidates.get(at),
        ) {
            (None, None) => -1.0,
            (None, Some(next)) => next.score + 1.0,
            (Some(prev), None) => prev.score - 1.0,
            (Some(prev), Some(next)) => (prev.score + next.score) / 2.0,
        };
        let raw = Candidate {
            long_completion: false,
            text,
            pinyin: if usual == position {
                display.to_ascii_lowercase()
            } else {
                String::new()
            },
            score,
            features: Feature::default(),
            words: vec![CandidateWord {
                text: display.to_string(),
                pinyin: String::new(),
                freq: 0.0,
                known: english.is_some(),
            }],
            consumed: display.len(),
        };
        candidates.insert(at, raw);
        if candidates.len() > max {
            // 截掉的是原始串以外的最后一个
            let drop = if at == candidates.len() - 1 {
                candidates.len() - 2
            } else {
                candidates.len() - 1
            };
            candidates.remove(drop);
        }
    }

    /// 补回被全拼吞掉末尾首字母的常用词（`xinxiaq` 信息安全、`shejifa` 设计方案、`shipaq` 食品安全）。
    fn tail_initials(
        &self,
        normalized: &str,
        found: &[Candidate],
        at_ms: u64,
    ) -> Result<TailInitials> {
        if self.config.shuangpin || !self.config.jianpin_fallback {
            return Ok(TailInitials::default());
        }
        let Ok(parsed) = parse(normalized) else {
            return Ok(TailInitials::default());
        };
        let Some(graph) = SyllableGraph::tail_initials(&parsed) else {
            return Ok(TailInitials::default());
        };
        let full = self.full_input_graph(&parsed, false, true);
        if !(full.typed_in_full(false) || full.explained_by_pinyin(false)) {
            return Ok(TailInitials::default());
        }
        let mut tail = self.query_graph(&graph, at_ms, self.config.fuzzy, false)?;
        tail.retain(|c| {
            c.words.len() == 1 && c.words[0].known && !found.iter().any(|f| f.text == c.text)
        });
        tail.sort_by(|a, b| b.score.total_cmp(&a.score));
        let top = |typed_only: bool| {
            found
                .iter()
                .filter(|c| !is_raw_candidate(c) && (!typed_only || is_typed_reading(c)))
                .max_by(|a, b| a.score.total_cmp(&b.score))
        };
        let best = top(true).or_else(|| top(false));
        let best_score = best.map(|c| c.score);
        let best_freq = best.and_then(word_freq);
        let mut out = TailInitials::default();
        for mut c in tail {
            c.text = self.shown_text(&c.text);
            let close = best_score.is_none_or(|b| b - c.score <= TAIL_NEAR_GAP);
            let commoner = match (word_freq(&c), best_freq) {
                (Some(tf), Some(bf)) => tf > bf,
                (Some(tf), None) => tf >= EXACT_PROTECT_MIN_FREQ,
                _ => false,
            };
            if close && commoner && out.near.len() < TAIL_NEAR_MAX {
                out.near.push(c);
            } else if out.far.len() < TAIL_FAR_MAX {
                out.far.push(c);
            }
            if out.near.len() >= TAIL_NEAR_MAX && out.far.len() >= TAIL_FAR_MAX {
                break;
            }
        }
        out.far.sort_by(|a, b| {
            word_freq(b)
                .unwrap_or(0.0)
                .total_cmp(&word_freq(a).unwrap_or(0.0))
        });
        Ok(out)
    }
}

const BEHIND_CHINESE: usize = 5;
const TAIL_NEAR_GAP: f64 = 6.5;
const TAIL_NEAR_MAX: usize = 2;
const TAIL_FAR_AT: usize = 9;
const TAIL_FAR_MAX: usize = 3;

#[derive(Default)]
struct TailInitials {
    near: Vec<Candidate>,
    far: Vec<Candidate>,
}

impl TailInitials {
    fn is_empty(&self) -> bool {
        self.near.is_empty() && self.far.is_empty()
    }
}

fn is_typed_reading(c: &Candidate) -> bool {
    let f = &c.features;
    f.coverage_score >= 1.0
        && f.typo_count == 0.0
        && f.prefix_completion == 0.0
        && f.full_jianpin == 0.0
}

fn word_freq(c: &Candidate) -> Option<f64> {
    (c.words.len() == 1 && c.words[0].known).then_some(c.words[0].freq)
}

fn add_tail_initials(
    candidates: &mut Vec<Candidate>,
    tail: TailInitials,
    total: usize,
    max: usize,
) {
    let fresh = |c: &Candidate, list: &[Candidate]| !list.iter().any(|r| r.text == c.text);
    let first_typed = candidates
        .iter()
        .position(|c| c.consumed >= total && is_typed_reading(c));
    let mut at = first_typed.map_or(1, |i| i + 1).min(candidates.len());
    for mut c in tail.near {
        if fresh(&c, candidates) {
            c.consumed = total;
            c.score = candidates
                .get(at.wrapping_sub(1))
                .map_or(c.score, |p| p.score);
            candidates.insert(at, c);
            at += 1;
        }
    }
    let mut after = at.max(TAIL_FAR_AT);
    for mut c in tail.far {
        if !fresh(&c, candidates) {
            continue;
        }
        let freq = word_freq(&c).unwrap_or(0.0);
        let start = after.min(candidates.len());
        let last_commoner = candidates[start..].iter().rposition(|x| {
            x.consumed >= total
                && !is_raw_candidate(x)
                && x.features.typo_count == 0.0
                && word_freq(x).unwrap_or(0.0) >= freq
        });
        let pos = last_commoner.map_or(start, |rel| start + rel + 1);
        c.consumed = total;
        c.score = candidates
            .get(pos.wrapping_sub(1))
            .map_or(c.score, |p| p.score);
        candidates.insert(pos, c);
        after = pos + 1;
    }
    for i in 1..candidates.len() {
        if candidates[i].score >= candidates[i - 1].score {
            candidates[i].score = candidates[i - 1].score - 1e-3;
        }
    }
    while candidates.len() > max {
        if let Some(i) = candidates.iter().rposition(|c| !is_raw_candidate(c)) {
            candidates.remove(i);
        } else {
            break;
        }
    }
}

/// 照打全的一个词：用完整个输入，无纠错、无补全、非纯简拼。
fn is_typed_word(c: &Candidate) -> bool {
    let f = &c.features;
    c.words.len() == 1
        && c.words[0].known
        && f.coverage_score >= 1.0
        && f.typo_count == 0.0
        && f.prefix_completion == 0.0
        && f.full_jianpin == 0.0
}

/// 已知英文词放置位置（WowType #417）：不再排在硬凑或纠错中文后面。
fn english_position(candidates: &[Candidate], shuangpin: bool) -> usize {
    let Some(first) = candidates.first() else {
        return 0;
    };
    let f = &first.features;
    let jianpin = f.full_jianpin > 0.0 && !is_mixed_jianpin(first);
    if candidates.iter().any(is_typed_word) {
        BEHIND_CHINESE
    } else if f.typo_count > 0.0
        || !first.words.iter().any(|w| w.known)
        || (is_mixed_jianpin(first) && abbrev_before_last(first))
    {
        0
    } else if is_sentence(first) {
        let typed_out = f.full_jianpin == 0.0 && f.prefix_completion == 0.0;
        usize::from(shuangpin && typed_out)
    } else if jianpin {
        BEHIND_CHINESE
    } else {
        1
    }
}

/// 特意打成大写的串（全大写如 `API`/`HTTP`/`PDF`，或词表内驼峰如 `MySQL`/`GitHub`）。
/// 仅首字母大写（如 `Wo`/`Nihao`）不视为刻意大写，避免打完中文标点 Shift 未松误上屏。
fn deliberate_case(display: &str, known_english: bool) -> bool {
    let letters = || display.bytes().filter(u8::is_ascii_alphabetic);
    if letters().all(|b| b.is_ascii_uppercase()) {
        return letters().next().is_some();
    }
    known_english
        && letters()
            .skip_while(u8::is_ascii_uppercase)
            .any(|b| b.is_ascii_uppercase())
}
