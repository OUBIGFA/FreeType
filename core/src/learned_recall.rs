//! 学到的词总能打出来：读音比束搜索单个词的上限更长的（按意群重建时间轴），打全了就给出；
//! 打错一个键也能打出来：按意群学过以后，打成 nayiqun（两键按反）、aniqun（漏打）、
//! anyiqunn（多打）、anyiquj（按到相邻键）仍给出它。
//!
//! 做法参照水杉的全拼纠错表（metasequoiaime/msime-windows `generate_quanpin_autocorrect.py`）：
//! 只认一处错，分两键按反、相邻键、漏一个键、多一个键四类，各自沿用纠错设置里的开关；多出来的键
//! 必须和左右某个键相同或相邻。音节图里的纠错只在音节内部改字母，按意群打成 aniqun 时漏掉的
//! y 在 yi 的开头，音节图补不出来；学到的词不多，这里直接把整串和每个词的读音逐字母比较。
//!
//! 放在第几位：输入本身就是另一个词的完整拼音（nayiqun = 那一群）时照旧让它第一，学到的词
//! 排第二；否则（只能拆成单字，或者根本切不成拼音）学到的词排第一。只加候选或往前挪，不删候选。
use super::*;
use crate::graph::{is_neighbor, typo};

/// 输入至少几个字母才找：两三个字母的串差一个键就能对上一大片词，而且大多是简拼。
const MIN_LETTERS: usize = 4;
/// 一次最多补几个学到的词。
const MAX_RECALLED: usize = 2;

/// 学到的中文词按读音字母数分组，词库代数变了才重建（学到新词、导入词库以后的下一个键）。
#[derive(Default)]
pub(crate) struct LearnedIndex {
    generation: Option<u64>,
    by_len: std::collections::HashMap<usize, Vec<LearnedEntry>>,
}

struct LearnedEntry {
    letters: Box<[u8]>,
    syllables: usize,
    pinyin: String,
    word: String,
    freq: f64,
}

impl LearnedIndex {
    fn refresh(&mut self, lexicon: &crate::lexicon::UserLexicon) {
        let generation = lexicon.generation();
        if self.generation == Some(generation) {
            return;
        }
        self.generation = Some(generation);
        self.by_len.clear();
        lexicon.visit_words(|pinyin, word, freq| {
            // 只管中文词；英文和混输的学习词另有英文纠错
            if word.chars().any(|c| c.is_ascii_alphabetic()) {
                return;
            }
            let letters: Box<[u8]> = pinyin
                .bytes()
                .filter(u8::is_ascii_alphabetic)
                .map(|b| b.to_ascii_lowercase())
                .collect();
            if letters.len() < MIN_LETTERS {
                return;
            }
            self.by_len
                .entry(letters.len())
                .or_default()
                .push(LearnedEntry {
                    letters,
                    syllables: pinyin.split_whitespace().count(),
                    pinyin: pinyin.to_string(),
                    word: word.to_string(),
                    freq,
                });
        });
    }
}

impl Engine {
    pub(super) fn add_learned_typo_recall(
        &self,
        raw: &str,
        at_ms: u64,
        result: &mut Vec<Candidate>,
    ) {
        let kinds = self.config.typo_kinds;
        if self.config.shuangpin {
            return;
        }
        let typo_on = self.config.typo_correction && kinds != 0;
        let typed = raw.trim();
        if typed.len() < MIN_LETTERS || !typed.bytes().all(|b| b.is_ascii_lowercase()) {
            return;
        }
        let mut found: Vec<(String, String, f64)> = Vec::new();
        // 读音正好是整串、但音节比束搜索一个词的上限还多（按意群重建时间轴是 8 个音节）的学到的词，
        // 束搜索查不到，也在这里补上；音节少的照常由束搜索给出，这里不动它们的位置。
        let max_syllables = self.config.beam.max_word_syllables;
        let mut exact: Vec<(String, String, f64)> = Vec::new();
        let Ok(mut index) = self.learned_index.lock() else {
            return;
        };
        index.refresh(&self.lexicon);
        // 只看字母数差一个以内的词，每个键不必扫全部学到的词
        for len in typed.len() - 1..=typed.len() + 1 {
            for entry in index.by_len.get(&len).into_iter().flatten() {
                let item = || (entry.pinyin.clone(), entry.word.clone(), entry.freq);
                if &*entry.letters == typed.as_bytes() {
                    if entry.syllables > max_syllables {
                        exact.push(item());
                    }
                } else if typo_on && one_typo(typed.as_bytes(), &entry.letters, kinds) {
                    found.push(item());
                }
            }
        }
        drop(index);
        // 打全了读音的学到的词排在纠错补出的前面
        for (pinyin, word, freq) in exact.into_iter().rev() {
            let text = self.shown_text(&word);
            if result.iter().any(|c| c.text == text) {
                continue;
            }
            let at = usize::from(result.first().is_some_and(|c| reads_as_word(c, raw.len())));
            result.insert(
                at.min(result.len()),
                learned_candidate(text, word, pinyin, freq, raw.len(), false),
            );
        }
        if found.is_empty() {
            keep_descending(result);
            return;
        }
        // 用得多的在前
        found.sort_by(|a, b| {
            let heat = |w: &str| self.history_heat(w, at_ms);
            heat(&b.1)
                .total_cmp(&heat(&a.1))
                .then_with(|| b.2.total_cmp(&a.2))
        });
        found.truncate(MAX_RECALLED);
        let mut at = if result.first().is_some_and(|c| reads_as_word(c, raw.len())) {
            1
        } else {
            0
        };
        for (pinyin, word, freq) in found {
            let text = self.shown_text(&word);
            match result.iter().position(|c| c.text == text) {
                // 已经在前面了就不动；在后面就挪上来
                Some(i) if i <= at => {
                    at += 1;
                    continue;
                }
                Some(i) => {
                    let candidate = result.remove(i);
                    result.insert(at.min(result.len()), candidate);
                }
                None => result.insert(
                    at.min(result.len()),
                    learned_candidate(text, word, pinyin, freq, raw.len(), true),
                ),
            }
            at += 1;
        }
        keep_descending(result);
    }
}

/// 学到的词做成的候选；`corrected` 表示是按错键补出来的（带纠错标记）。
fn learned_candidate(
    text: String,
    word: String,
    pinyin: String,
    freq: f64,
    consumed: usize,
    corrected: bool,
) -> Candidate {
    let typo = if corrected { 1.0 } else { 0.0 };
    Candidate {
        text,
        pinyin: pinyin.clone(),
        score: 0.0,
        features: Feature {
            coverage_score: 1.0,
            typo_count: typo,
            typo,
            ..Feature::default()
        },
        words: vec![CandidateWord {
            text: word,
            pinyin,
            freq,
            known: true,
        }],
        consumed,
        long_completion: false,
    }
}

/// 分数改成单调递减，后面再按分数排也不会变（同 promote_code_choices）。
fn keep_descending(result: &mut [Candidate]) {
    for i in 1..result.len() {
        if result[i].score >= result[i - 1].score {
            result[i].score = result[i - 1].score - 1e-3;
        }
    }
}

/// 首选是用完整个输入、没纠错没补全、至少有一个多字词的中文（那一群）：输入本身就是它的拼音。
fn reads_as_word(c: &Candidate, len: usize) -> bool {
    !is_raw_candidate(c)
        && c.consumed >= len
        && c.features.typo_count == 0.0
        && c.features.prefix_completion == 0.0
        && c.words.iter().all(|w| w.known)
        && c.words.iter().any(|w| w.text.chars().count() >= 2)
}

/// `typed` 与 `target` 是否只差一处：两键按反、按到相邻键、漏一个键（不在开头）或多一个键
///（和左右某个键相同或相邻）。`kinds` 是纠错设置里打开的错因（[`typo`]）。
fn one_typo(typed: &[u8], target: &[u8], kinds: u8) -> bool {
    use std::cmp::Ordering;
    match typed.len().cmp(&target.len()) {
        Ordering::Equal => {
            let diff: Vec<usize> = (0..typed.len())
                .filter(|&i| typed[i] != target[i])
                .collect();
            match diff[..] {
                [i] => kinds & typo::NEIGHBOR != 0 && is_neighbor(typed[i], target[i]),
                [i, j] => {
                    kinds & typo::SWAP != 0
                        && j == i + 1
                        && typed[i] == target[j]
                        && typed[j] == target[i]
                }
                _ => false,
            }
        }
        Ordering::Less if target.len() == typed.len() + 1 => {
            kinds & typo::MISSING != 0
                && (1..target.len())
                    .any(|i| target[..i] == typed[..i] && target[i + 1..] == typed[i..])
        }
        Ordering::Greater if typed.len() == target.len() + 1 => {
            kinds & typo::EXTRA != 0
                && (0..typed.len()).any(|i| {
                    let stray = typed[i];
                    let beside = [i.checked_sub(1), Some(i + 1)]
                        .into_iter()
                        .flatten()
                        .filter_map(|j| typed.get(j))
                        .any(|&o| o == stray || is_neighbor(o, stray));
                    beside && typed[..i] == target[..i] && typed[i + 1..] == target[i..]
                })
        }
        _ => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn one_typo_covers_each_kind_and_respects_its_switch() {
        let target = b"anyiqun";
        for (typed, kind) in [
            (&b"nayiqun"[..], typo::SWAP),
            (b"anyiquj", typo::NEIGHBOR),
            (b"aniqun", typo::MISSING),
            (b"anyiqunn", typo::EXTRA),
        ] {
            assert!(
                one_typo(typed, target, kind),
                "{}",
                String::from_utf8_lossy(typed)
            );
            assert!(!one_typo(typed, target, typo::ALL & !kind));
        }
        // 两处错、漏掉第一个键、多出一个远处的键都不算
        for typed in [&b"naiyqun"[..], b"nyiqun", b"anyiqunp", b"anyiqun"] {
            assert!(
                !one_typo(typed, target, typo::ALL),
                "{}",
                String::from_utf8_lossy(typed)
            );
        }
    }
}
