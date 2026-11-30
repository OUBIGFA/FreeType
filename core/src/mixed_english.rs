//! 中英混输与字母词：全拼里夹着英文词时，给出中英混排的整句（zhegeideabucuo -> 这个idea不错）；
//! 字母词（T恤、卡拉OK）不受中英混输开关限制，整串或句中（zhejiantxu -> 这件T恤）都能打出。
//!
//! 做法取自三家输入法（2026-11-30 核查）：
//! - 水杉把 T恤、卡拉OK 这类字母词直接放进词格的跨度里，和中文词一起解整句；这里同样把英文词
//!   当成词格里的一个词，交给原有束搜索按词库代价和语言模型比较，不另写一套切分规则。
//!   英文词可以从音节中间开始（zhegeideabucuo 的 idea 横跨 gei），整句仍然解得出来。
//! - Nova 的判断：本身就能切成完整拼音的英文词（women、make）按中文处理；两个字母的只认常用缩写。
//!   这里让这类词至少 5 个字母、另加代价才进词格，并且永远不占第二位。
//! - 整串就是英文词时，原有英文候选（[`Engine::append_raw_candidate`]）已经处理，这里只管
//!   中文和英文都有的整句。
//!
//! 只在开关打开、全拼、整串都是小写字母、并且确实找到英文词时才多跑一次束搜索；其余输入
//! 一个字母都不多查。混排整句只加进候选，不删除、不改写已有候选。
use super::*;
use crate::beam::ExtraWord;

/// 英文词在词格里的代价（自然对数），和一个相对词频约万分之一的中文词相当（想法、代码）。
/// 词表没有词频，所有英文词同一个代价：比常用单字拼凑（这给的啊）便宜，比常用多字词贵。
const ENGLISH_WORD_COST: f64 = 9.5;
/// 字母词在词格里的代价：和英文词一样按一个常用词算，词表没有词频。
const LATIN_WORD_COST: f64 = ENGLISH_WORD_COST;
/// 读起来像拼音的英文词，按能读成的每个音节另加的代价：本身能切成完整拼音（women -> wo men），
/// 或停在输入末尾、像是拼音还没打完（lush -> lu sh）。读成的音节越多，越要中文明显解不通才用；
/// 固定加一份代价不够，一个长英文词吃掉的字母多，比好几个中文词加起来还便宜。
const PINYIN_LIKE_COST: f64 = 3.0;
/// 能切成完整拼音的英文词至少几个字母才考虑（Nova 的经验值：短的多半是在打中文）。
const SPELLED_AS_PINYIN_MIN_LEN: usize = 5;
/// 混排整句比同一次搜索里最好的纯中文整句差多少以内，仍放在第二位。
const SECOND_PLACE_MARGIN: f64 = 3.0;
/// 单个英文词最长几个字母（与英文词表收录范围一致）。
const MAX_ENGLISH_LEN: usize = 32;
/// 两个字母的英文词只认这些：其余两字母词（my、do、by）大多也是常用简拼。来自 Nova 的 SHORT 表。
const SHORT_WORDS: &[&str] = &[
    "ok", "ai", "ui", "ux", "os", "io", "db", "js", "ts", "py", "go", "ci", "cd", "pr", "mr", "id",
    "ip", "vm", "ml", "dl", "cv", "qa", "vs", "ws", "uv", "tv", "pc",
];

impl Engine {
    /// 把带英文的整句加进全拼候选：比纯中文整句好就排第一，接近时排第二。字母词（T恤、卡拉OK）
    /// 是普通词，总是参与；英文词（idea、prompt）只在中英混输开关打开时参与。
    pub(super) fn add_mixed_english(
        &self,
        raw: &str,
        at_ms: u64,
        result: &mut Vec<Candidate>,
    ) -> Result<()> {
        if self.config.shuangpin {
            return Ok(());
        }
        let display = raw.trim();
        // 大写开头、带隔音符或数字的输入另有处理（原样上屏、强制切分），这里不猜
        if display.len() < 2 || !display.bytes().all(|b| b.is_ascii_lowercase()) {
            return Ok(());
        }
        let (mut extra, mut pinyin_like) = if self.config.mixed_english && display.len() >= 4 {
            self.english_spans(display)
        } else {
            (Vec::new(), Vec::new())
        };
        let latin_from = extra.len();
        // 字母词的编码本身读得成拼音（nka = n + ka），或停在末尾像没打完的拼音（dongl）时，
        // 不加代价，但和英文词一样不占第二位：只有比纯中文整句更好时才排第一
        for word in self.latin_spans(display) {
            pinyin_like.push(
                pinyin_reading(&word.code).is_some_and(|r| r.complete || word.end == display.len()),
            );
            extra.push(word);
        }
        if extra.is_empty() {
            return Ok(());
        }
        let parsed = parse(display)?;
        let graph = self.full_input_graph(&parsed, self.config.typo_correction, true);
        let paths = self.search_paths(&graph, at_ms, self.config.fuzzy, &extra)?;
        let extra_at = |w: &BeamWord| {
            extra
                .iter()
                .position(|e| e.start == w.start && e.end == w.end && e.text == w.text)
        };
        let english = |w: &BeamWord| extra_at(w).is_some_and(|i| i < latin_from);
        let latin = |w: &BeamWord| extra_at(w).is_some_and(|i| i >= latin_from);
        let plain = paths.iter().find(|p| {
            p.coverage >= 1.0 && p.words.iter().all(|w| w.known && extra_at(w).is_none())
        });
        // 束搜索结果已按分数从高到低排好；取第一条没纠错、用了英文词或字母词的整句。
        // 英文词要夹在中文里（整串英文由原有英文候选处理）；字母词本身就是中文词，可以单独成句。
        // 两个英文词紧挨着（fences + his）多半是把拼音硬拆成了英文，不要
        let Some(mixed) = paths.iter().find(|p| {
            p.typos == 0
                && p.words.iter().all(|w| w.known)
                && (p.words.iter().any(|w| latin(w))
                    || (p.words.iter().any(|w| english(w))
                        && p.words.iter().any(|w| extra_at(w).is_none())))
                && !p
                    .words
                    .windows(2)
                    .any(|pair| pair.iter().all(|w| english(w)))
        }) else {
            return Ok(());
        };
        let english_at = extra_at;
        let text = self.shown_text(&mixed.text);
        if result.iter().any(|c| c.text == text) {
            return Ok(());
        }
        let uses_pinyin_like = mixed
            .words
            .iter()
            .any(|w| english_at(w).is_some_and(|i| pinyin_like[i]));
        let first = match plain {
            Some(plain) => mixed.score >= plain.score,
            // 全拼解不通（prompt 切不成音节）：只有原来的首选是像样的中文时才让它
            None => !result
                .first()
                .is_some_and(|c| reads_as_chinese(c, raw.len())),
        };
        let close = plain.is_none_or(|plain| mixed.score + SECOND_PLACE_MARGIN >= plain.score);
        // 打全的整个词（输入正好是一个词）必须排第一，混排整句最多第二
        let exact_top = result.first().is_some_and(|c| is_exact_word(c, raw.len()));
        let at = if first && !exact_top {
            0
        } else if close && !uses_pinyin_like {
            1
        } else {
            return Ok(());
        };
        let mut candidate = self.make_candidate(mixed.clone(), mixed.score, at_ms, 0.0);
        candidate.text = text;
        candidate.consumed = raw.len();
        let at = at.min(result.len());
        // 分数夹在前后两个候选之间，后面重新排序时位置不变（同 append_raw_candidate）
        candidate.score = match (
            at.checked_sub(1).and_then(|i| result.get(i)),
            result.get(at),
        ) {
            (None, None) => 0.0,
            (None, Some(next)) => next.score + 1.0,
            (Some(prev), None) => prev.score - 1.0,
            (Some(prev), Some(next)) => (prev.score + next.score) / 2.0,
        };
        result.insert(at, candidate);
        Ok(())
    }

    /// 输入里能当字母词的每一段（可以是整串）：编码是要打的字母串，至少两个键（单敲 t 不出 T恤）。
    fn latin_spans(&self, input: &str) -> Vec<ExtraWord> {
        let Some(latin) = self.latin.read().ok().map(|m| m.clone()) else {
            return Vec::new();
        };
        let mut out = Vec::new();
        if latin.is_empty() {
            return out;
        }
        let n = input.len();
        for start in 0..n {
            for end in start + 2..=(start + MAX_ENGLISH_LEN).min(n) {
                let key = &input[start..end];
                for word in latin.get(key).into_iter().flatten() {
                    out.push(ExtraWord {
                        start,
                        end,
                        text: word.clone(),
                        code: key.to_string(),
                        cost: LATIN_WORD_COST,
                    });
                }
            }
        }
        out
    }

    /// 输入里能当英文词的每一段（不含整串），以及它读起来是不是像拼音（见 [`PINYIN_LIKE_COST`]）。
    fn english_spans(&self, input: &str) -> (Vec<ExtraWord>, Vec<bool>) {
        let Some(english) = self.english.read().ok().map(|m| m.clone()) else {
            return (Vec::new(), Vec::new());
        };
        let mut extra = Vec::new();
        let mut pinyin_like = Vec::new();
        if english.is_empty() {
            return (extra, pinyin_like);
        }
        let n = input.len();
        for start in 0..n {
            for end in start + 2..=(start + MAX_ENGLISH_LEN).min(n) {
                if start == 0 && end == n {
                    continue;
                }
                let key = &input[start..end];
                let Some(word) = english.get(key) else {
                    continue;
                };
                if key.len() == 2 && !SHORT_WORDS.contains(&key) {
                    continue;
                }
                // 读起来像拼音的英文词：本身能切成完整拼音（women = wo men），或者停在输入末尾、
                // 只差最后一个音节没打完（lush = lu + sh、dad = da + d，用户多半还在打中文）。
                // 按能读成几个音节加代价、不占第二位，免得逐键打字时首选来回跳。
                // 两字母的白名单词（ok = o + k）本来就是专门挑出的常用英文，停在末尾也不当没打完的拼音
                let reading =
                    pinyin_reading(key).filter(|r| r.complete || (end == n && key.len() > 2));
                if reading.is_some_and(|r| r.complete && key.len() < SPELLED_AS_PINYIN_MIN_LEN) {
                    continue;
                }
                let guarded = reading.is_some();
                let penalty = reading.map_or(0.0, |r| PINYIN_LIKE_COST * r.syllables as f64);
                extra.push(ExtraWord {
                    start,
                    end,
                    text: word.clone(),
                    code: key.to_string(),
                    cost: ENGLISH_WORD_COST + penalty,
                });
                pinyin_like.push(guarded);
            }
        }
        (extra, pinyin_like)
    }
}

/// 一串字母读成拼音的方式：最少几个音节，以及是否不靠补全就能切完。
#[derive(Clone, Copy)]
struct PinyinReading {
    complete: bool,
    syllables: usize,
}

/// 把字母当全拼读（不纠错，末尾允许没打完）；读不通返回 None。
fn pinyin_reading(letters: &str) -> Option<PinyinReading> {
    let parsed = parse(letters).ok()?;
    let graph = SyllableGraph::build(
        &parsed,
        GraphOptions {
            mode: GraphMode::Full,
            allow_erhua: false,
            typo: false,
            completion: true,
        },
    );
    // 最少音节数：从后往前的最短路
    let n = graph.len();
    let mut fewest = vec![usize::MAX; n + 1];
    fewest[n] = 0;
    for pos in (0..n).rev() {
        fewest[pos] = graph
            .edges_from(pos)
            .iter()
            .filter(|e| fewest[e.end] != usize::MAX)
            .map(|e| fewest[e.end] + 1)
            .min()
            .unwrap_or(usize::MAX);
    }
    (fewest[0] != usize::MAX).then(|| PinyinReading {
        complete: graph.has_exact_path(),
        syllables: fewest[0],
    })
}

/// 输入正好是词库里的一个词，没纠错、没补全（打全了的词）。
fn is_exact_word(c: &Candidate, len: usize) -> bool {
    c.words.len() == 1
        && c.words[0].known
        && !is_raw_candidate(c)
        && c.consumed >= len
        && c.features.typo_count == 0.0
        && c.features.prefix_completion == 0.0
}

/// 原首选是像样的中文整句：用完整个输入、全是认识的词、没纠错，最多一个音节只打了声母
///（zhegebughenyanzhong -> 这个不过很严重）。声母凑出来的（这个骗人哦买葡萄）不算。
fn reads_as_chinese(c: &Candidate, len: usize) -> bool {
    let abbreviated = c
        .pinyin
        .split_whitespace()
        .filter(|s| crate::syllable::Syllable::from_text(s).is_none())
        .count();
    !is_raw_candidate(c)
        && c.consumed >= len
        && c.words.iter().all(|w| w.known)
        && c.features.typo_count == 0.0
        && abbreviated <= 1
}
