//! 候选顺序的保护规则：完整音节、分词读音、单声母首字与已选词前移。
use super::*;

/// 输入正好是一个完整音节（xian、ji、zhe）时：本音节的字排在补全出来的字（想、就、真）前面，
/// 纠错出来的（gei → 被、飞；si → 是，漏按 h）再往后。
///
/// 补全每个字母只罚 1.4 左右，高频字补全以后常常比本音节的字分还高；已经打全的音节，
/// 用户要的是这个音节的字。多音节输入、没打全的音节不动。
pub(super) fn exact_syllable_first(candidates: Vec<Candidate>) -> Vec<Candidate> {
    let exact = |c: &Candidate| c.features.typo_count == 0.0 && c.features.prefix_completion == 0.0;
    let one_syllable = candidates
        .iter()
        .any(|c| exact(c) && c.words.len() == 1 && c.words[0].known && !c.pinyin.contains(' '));
    if !one_syllable {
        return candidates;
    }
    let (mut out, rest): (Vec<Candidate>, Vec<Candidate>) = candidates.into_iter().partition(exact);
    lift_split_word(&mut out);
    // 补全的在前、纠错的在后，各自按分数
    let (completions, typos): (Vec<Candidate>, Vec<Candidate>) =
        rest.into_iter().partition(|c| c.features.typo_count == 0.0);
    // 分数也压到前面的下面，后面按分数合并、排序的地方不会再把它们换上来
    for c in completions.into_iter().chain(typos) {
        let floor = out.last().map_or(0.0, |last| last.score);
        out.push(Candidate {
            score: c.score.min(floor - 1e-3),
            ..c
        });
    }
    out
}

/// 一个音节也能切成两个音节的整词（xian → 西安）：分数和第一名差得不多时，至少排到第 [`SPLIT_WORD_SLOT`] 位。
/// 单字太多，按分数它常常排在十几位以后，第一页看不到。
pub(super) fn lift_split_word(exact: &mut Vec<Candidate>) {
    let Some(top) = exact.first().map(|c| c.score) else {
        return;
    };
    let found = exact.iter().position(|c| {
        c.words.len() == 1 && c.pinyin.contains(' ') && top - c.score <= SPLIT_WORD_MARGIN
    });
    let Some(at) = found.filter(|&at| at > SPLIT_WORD_SLOT) else {
        return;
    };
    let mut word = exact.remove(at);
    // 分数夹在前后两个之间，后面再按分数排也不会变
    let (above, below) = (
        exact[SPLIT_WORD_SLOT - 1].score,
        exact[SPLIT_WORD_SLOT].score,
    );
    word.score = (above + below) / 2.0;
    exact.insert(SPLIT_WORD_SLOT, word);
}

/// [`lift_split_word`]：最多和第一名差多少（自然对数）。实测 xian 的「西安」差 3.0，
/// 别的音节能切出来的整词（提案、彼岸、立案、堤岸）差 4 以上，不抬。
pub(super) const SPLIT_WORD_MARGIN: f64 = 3.5;

/// [`lift_split_word`]：抬到第几位（从 0 数，4 是第五个）。
pub(super) const SPLIT_WORD_SLOT: usize = 4;

/// 第 k 个字母之后在原始串里的字节位置（跳过紧随其后的隔音符）。
pub(super) fn letters_to_bytes(raw: &str, letters: usize) -> usize {
    let bytes = raw.as_bytes();
    let mut seen = 0usize;
    let mut idx = 0usize;
    while idx < bytes.len() && seen < letters {
        if bytes[idx].is_ascii_alphabetic() {
            seen += 1;
        }
        idx += 1;
    }
    while idx < bytes.len() && bytes[idx] == b'\'' {
        idx += 1;
    }
    idx
}

/// 把句首词候选并入整句候选。
///
/// 整句是一个词时（shijie -> 世界）句首词放在最后；整句由多个词拼成时
/// （长句）第二名往后的整句只是小改动，价值不如句首词，所以句首词紧跟第一名。
/// 词频低于这个数的词不受「精确优先」保护（rime-ice 里约排在 20 万名以后，多是生僻或凑出来的条目）。
pub(crate) const EXACT_PROTECT_MIN_FREQ: f64 = 1000.0;

/// 无上文时，两个音节以上常用整词的句首分只加不扣且封顶（WowType #427/#428）。
pub(crate) const SENTENCE_START_BOOST_CAP: f64 = 0.5;

/// 字级模型词表外单字单独成词时的对数概率补偿（WowType #450，约 ln(1/5600)）。
pub(super) const NNLM_UNKNOWN_CHAR: f64 = -8.6;

/// 至少 5 个音节时对整句启用停顿概率打分（WowType #437）。
pub(super) const NNLM_MIN_SYLLABLES: usize = 5;

/// 神经语言模型特征最低到多少（自然对数），免得一条特别离谱的把分数拉得太开。
pub(super) const NNLM_FLOOR: f64 = 20.0;

/// 拼音打全了、而且正好是一个实在的词时，这个词必须排第一。
///
/// 补全和纠错的分数里带着词频，高频词补出来以后可能比用户打全了的低频词还高：
/// `zhongdi` 会出「重点」（zhong dian）而不是「种地」，`ka` 出「看」，`beiji` 出「北京」。
/// 用户按空格上屏的是第一个——打到一半时补全排第二只是多按一个键，
/// 打全了却被换成别的词就是打错字。所以排在这个词前面的补全/纠错候选都挪到它后面。
///
/// 同理，整个输入就是一个词时，几个单字硬凑出来的候选（`shidan` 拆成「是 | 但」）
/// 也不该压过它（「实弹」）。
///
/// 「实在的词」：精确匹配（不靠纠错和补全）、要么整个输入是一个词，要么最后一个词
/// 至少两个字（这时只和「前面的词一样、只有最后一个词不同」的候选比）；每个词的词频不低于 [`EXACT_PROTECT_MIN_FREQ`]，或者是用户选过的。
/// 最后是个单字的精确结果（`zhonggu` 拆成「中 | 骨」）不算，用户多半还没打完，
/// 补全照常可以排第一。
/// 拆开读法的词排在前几个以内就不用再提。
pub(super) const SPLIT_READING_FIRST_PAGE: usize = 5;

/// 拆开读法的词频至少是第一个候选的 1/这么多，才算真歧义（西安 对 先）而不是罕见重码（激昂 对 将）。
pub(super) const SPLIT_READING_RATIO: f64 = 100.0;

/// 第一个候选超过这么多音节就不管：长输入的别种切法几乎都是凑出来的。
pub(super) const SPLIT_READING_MAX_SYLLABLES: usize = 4;

/// 同一串字母还能切成别的音节时（yuan 也是 yu'an、xian 也是 xi'an），把这种读法里
/// 最好的整词按词频排进第一页，不用翻页或改打隔音符才找得到「预案」「西安」。
///
/// 做法参考水杉输入法（msime-windows）的「备选切分保护位」，没有用它的代码：
/// 主切分（最长音节）照旧排第一；只提精确的单个整词（不是纠错、补全、拼凑的），
/// 词频要过 [`SPLIT_READING_RATIO`] 的门槛。打了隔音符（yu'an）时整音节读法不存在，
/// 这里自然不动。
pub(super) fn promote_split_reading(candidates: &mut Vec<Candidate>, input_len: usize) {
    let exact_word = |c: &Candidate| {
        c.consumed == input_len
            && !is_raw_candidate(c)
            && c.features.typo_count == 0.0
            && c.features.prefix_completion == 0.0
            && c.words.len() == 1
            && c.words[0].known
    };
    let Some(top) = candidates.first().filter(|c| exact_word(c)) else {
        return;
    };
    if top.pinyin.split_whitespace().count() > SPLIT_READING_MAX_SYLLABLES {
        return;
    }
    let letters = |pinyin: &str| pinyin.split_whitespace().collect::<String>();
    let (top_pinyin, top_letters, top_freq) =
        (top.pinyin.clone(), letters(&top.pinyin), top.words[0].freq);
    // 字母一样、音节边界不一样，就是另一种切法
    let split = |c: &Candidate| {
        exact_word(c) && c.pinyin != top_pinyin && letters(&c.pinyin) == top_letters
    };
    let Some(at) = candidates.iter().position(split) else {
        return;
    };
    if at < SPLIT_READING_FIRST_PAGE
        || candidates[at].words[0].freq * SPLIT_READING_RATIO < top_freq
    {
        return;
    }
    let word = candidates.remove(at);
    // 按词频排进第一页：比它常用的字（guai 的「乖」「拐」比「骨癌」常用）留在它前面，
    // 最晚排到第 SPLIT_READING_FIRST_PAGE 个，不用翻页
    let freq = word.words[0].freq;
    let slot = candidates
        .iter()
        .take(SPLIT_READING_FIRST_PAGE - 1)
        .position(|c| {
            !c.words.is_empty()
                && c.words.iter().map(|w| w.freq).fold(f64::INFINITY, f64::min) < freq
        })
        .unwrap_or(SPLIT_READING_FIRST_PAGE - 1)
        .max(1);
    candidates.insert(slot, word);
    // 分数改成单调递减，后面再按分数重排（繁体转换）顺序也不变
    for i in 1..candidates.len() {
        if candidates[i].score >= candidates[i - 1].score {
            candidates[i].score = candidates[i - 1].score - 1e-3;
        }
    }
}

const TYPO_FIRST_RATIO: f64 = 100.0;

/// 只错一个键的常用词排到前两位（weixni → 微信、xianzia → 现在）。
///
/// 全拼对不上的输入会同时按「全拼夹声母」解释，词库越大，这样拼出来的冷僻组合越多
/// （wei x ni 威胁你、xian z i a 仙子啊），能把真正想打的常用词压到几页以后。
/// 不比首选冷僻的整词排第二，常用得多（[`TYPO_FIRST_RATIO`]）的排第一；
/// 能直接读成完整拼音的输入没有打错，不处理。
pub(super) fn lift_typo_word(candidates: &mut Vec<Candidate>, input: &str) {
    let whole = |c: &Candidate| c.consumed == input.len() && !is_raw_candidate(c);
    let full = |c: &Candidate| {
        c.features.prefix_completion == 0.0
            && c.features.full_jianpin == 0.0
            && c.words.iter().all(|w| w.known)
    };
    let typed = |c: &Candidate| whole(c) && full(c) && c.features.typo_count == 0.0;
    let corrected = |c: &Candidate| {
        whole(c)
            && full(c)
            && c.features.typo_count == 1.0
            && c.words.len() == 1
            && c.words[0].freq >= EXACT_PROTECT_MIN_FREQ
            && c.pinyin.contains(' ')
    };
    let Some(at) = candidates.iter().position(corrected) else {
        return;
    };
    // 首选是原样输入或英文词：用户打的就是这串字母
    if at == 0 || is_raw_candidate(&candidates[0]) {
        return;
    }
    let top_freq = candidates[0]
        .words
        .iter()
        .map(|w| w.freq)
        .fold(f64::INFINITY, f64::min);
    let ratio = candidates[at].words[0].freq / top_freq.max(1.0);
    if ratio < 1.0 || candidates.iter().any(typed) {
        return;
    }
    // 词已经打全、后面刚接上一个字母（bushih）是还没打完，不是打错：首选不跟着跳
    let unfinished = {
        let mut letters = input.bytes().filter(u8::is_ascii_alphabetic);
        candidates[at]
            .pinyin
            .bytes()
            .filter(u8::is_ascii_alphabetic)
            .all(|byte| {
                letters
                    .next()
                    .is_some_and(|letter| letter.eq_ignore_ascii_case(&byte))
            })
    };
    let slot = usize::from(unfinished || ratio < TYPO_FIRST_RATIO);
    if at <= slot {
        return;
    }
    let word = candidates.remove(at);
    candidates.insert(slot, word);
    // 分数改成单调递减，后面再按分数重排（繁体转换）顺序也不变
    for index in 1..candidates.len() {
        if candidates[index].score >= candidates[index - 1].score {
            candidates[index].score = candidates[index - 1].score - 1e-3;
        }
    }
}

pub(super) fn protect_exact_input(candidates: &mut Vec<Candidate>) {
    let multi = |w: &CandidateWord| w.pinyin.split_whitespace().count() >= 2;
    let is_exact = |c: &Candidate| {
        c.features.coverage_score >= 1.0
            && c.features.typo_count == 0.0
            && c.features.prefix_completion == 0.0
            && !c.words.is_empty()
            && c.words.iter().all(|w| w.known)
    };
    let solid = |c: &Candidate| {
        is_exact(c)
            && (c.words.len() == 1 || c.words.last().map(multi).unwrap_or(false))
            && (c.features.history_count > 0.0
                || c.words.iter().all(|w| w.freq >= EXACT_PROTECT_MIN_FREQ))
    };
    let Some(anchor) = candidates.iter().position(solid) else {
        return;
    };
    if anchor == 0 {
        return;
    }
    let whole_word = candidates[anchor].words.len() == 1;
    // 精确结果是几个词拼的（我在 | 种地）时，只管开头一样、只是后面换了词的拼凑结果
    // （我 | 在重点）；一个整词盖住全部输入的（从善如流 vs 从善 | 入理）是更强的证据，不动
    let head_text: String = {
        let words = &candidates[anchor].words;
        words[..words.len() - 1]
            .iter()
            .map(|w| w.text.as_str())
            .collect()
    };
    let same_head =
        |c: &Candidate| whole_word || (c.words.len() >= 2 && c.text.starts_with(&head_text));
    let yields = |c: &Candidate| {
        let corrected = c.features.typo_count > 0.0 || c.features.prefix_completion > 0.0;
        (corrected && same_head(c))
            || (whole_word && c.words.len() >= 2 && !c.words.iter().any(multi))
    };
    if !candidates[..anchor].iter().any(yields) {
        return;
    }
    let mut ahead = Vec::new();
    let mut keep = Vec::with_capacity(candidates.len());
    for (i, c) in candidates.drain(..).enumerate() {
        if i < anchor && yields(&c) {
            ahead.push(c);
        } else {
            keep.push(c);
        }
    }
    let at = keep
        .iter()
        .position(solid)
        .map(|i| i + 1)
        .unwrap_or(keep.len());
    keep.splice(at..at, ahead);
    // 分数改成单调递减，后面再按分数重排（繁体转换）顺序也不变
    for i in 1..keep.len() {
        if keep[i].score >= keep[i - 1].score {
            keep[i].score = keep[i - 1].score - 1e-3;
        }
    }
    *candidates = keep;
}

/// 词频低于这个数、用户也没用过的词算冷僻词（莫姓、模芯、牌序这类条目），排在其他候选后面。
/// 比 [`EXACT_PROTECT_MIN_FREQ`] 低一个数量级：殊荣、耕作这类真实的低频词不受影响。
pub(super) const RARE_WORD_FREQ: f64 = 100.0;

impl Engine {
    /// 冷僻的单个词挪到所有常用候选后面，相对顺序不变；第一个候选不动。
    /// 词库估算的词频只是参考，用户用过（有热度）的词照常排序。
    pub(super) fn demote_rare_words(&self, at_ms: u64, candidates: &mut Vec<Candidate>) {
        let rare = |c: &Candidate| {
            c.words.len() == 1
                && c.words[0].known
                && c.words[0].freq < RARE_WORD_FREQ
                && !c.long_completion
                && !is_raw_candidate(c)
                && !self.lexicon.is_custom(&c.words[0].text)
                && self.history_heat(&c.words[0].text, at_ms) <= 0.0
        };
        if candidates.len() < 3 || !candidates[1..].iter().any(rare) {
            return;
        }
        let first = candidates.remove(0);
        let (common, cold): (Vec<_>, Vec<_>) = std::mem::take(candidates)
            .into_iter()
            .partition(|c| !rare(c));
        candidates.push(first);
        candidates.extend(common);
        candidates.extend(cold);
        // 分数改成单调递减，后面再按分数排也不会变
        for i in 1..candidates.len() {
            if candidates[i].score >= candidates[i - 1].score {
                candidates[i].score = candidates[i - 1].score - 1e-3;
            }
        }
    }

    /// 排序的第一条规则：用户在这串输入下选得越多，排得越前。放在所有候选（补全、英文、
    /// 自定义编码）都排好以后，作为最后一层：
    ///
    /// - 在这串输入下选过的词按选用热度（30 天半衰期）从高到低排在最前面，选一次就排到
    ///   没选过的词前面；次数相同时最近选的在前（衰减后热度略高），完全相同时保持原来的顺序；
    /// - 没选过的词保持原来的顺序：词热度、词频、上下文和语言模型算出的通用排序。
    ///
    /// 词热度（[`learn`]）不分输入码：「候选窗」打 `houxuanchuang` 用得多，打 `houxuan`
    /// 时就一直压过用户每次都选的「候选」；「是」在别的输入里也常用，「时」选再多也追不上。
    /// 按输入码记，参照 Rime 用户词典以「编码 + 词」为键记录选择的做法。
    /// 设置里的快捷短语留在最前面；手动固定排位在会话里最后应用，仍然优先。
    pub(super) fn promote_code_choices(
        &self,
        raw: &str,
        at_ms: u64,
        candidates: &mut Vec<Candidate>,
    ) {
        let code = raw.trim().to_ascii_lowercase();
        if candidates.len() < 2 {
            return;
        }
        // 设置里的快捷短语（输入正好等于编码时排第一）留在最前面
        let front = candidates
            .iter()
            .take_while(|c| {
                c.pinyin.is_empty()
                    && c.words.len() == 1
                    && c.words[0].freq == crate::lexicon::CUSTOM_WORD_FREQ
            })
            .count();
        if front >= candidates.len() {
            return;
        }
        let heats: Vec<f64> = {
            let Ok(codes) = self.code_choices.read() else {
                return;
            };
            let Some(chosen) = codes.map_get(&self.code_scope(&code)) else {
                return;
            };
            candidates
                .iter()
                .map(|c| {
                    if c.consumed != raw.len() {
                        return 0.0;
                    }
                    // 记录用的是词库写法（开着繁体时候选显示的是转换后的字）
                    let plain =
                        if self.config.traditional && !is_raw_candidate(c) && !c.words.is_empty() {
                            c.words.iter().map(|w| w.text.as_str()).collect::<String>()
                        } else {
                            c.text.clone()
                        };
                    chosen
                        .get(&plain)
                        .map_or(0.0, |entry| learn::decayed(*entry, at_ms))
                })
                .collect()
        };
        let mut picked: Vec<usize> = (front..candidates.len())
            .filter(|&i| heats[i] + 1e-3 >= learn::MIN_PICK_HEAT)
            .collect();
        if picked.is_empty() {
            return;
        }
        picked.sort_by(|&a, &b| heats[b].total_cmp(&heats[a]).then(a.cmp(&b)));
        let mut order: Vec<usize> = (0..front).collect();
        order.extend(&picked);
        let mut taken = vec![false; candidates.len()];
        for &i in &order {
            taken[i] = true;
        }
        order.extend((0..candidates.len()).filter(|&i| !taken[i]));
        let mut old: Vec<_> = std::mem::take(candidates).into_iter().map(Some).collect();
        candidates.extend(order.into_iter().map(|i| old[i].take().unwrap()));
        // 分数改成单调递减，后面再按分数排也不会变
        for i in 1..candidates.len() {
            if candidates[i].score >= candidates[i - 1].score {
                candidates[i].score = candidates[i - 1].score - 1e-3;
            }
        }
    }

    pub(super) fn promote_custom(&self, candidates: &mut [Candidate]) {
        // 纠错和末音节补全出来的自定义词不顶掉精确候选（WowType #269/#404）。
        let custom = |c: &Candidate| {
            c.words.len() == 1
                && c.features.typo_count == 0.0
                && c.features.prefix_completion == 0.0
                && self.lexicon.is_custom(&c.text)
        };
        if candidates.iter().any(custom) {
            // 稳定排序：自定义词之间、其余候选之间都保持原来的顺序
            candidates.sort_by_key(|c| !custom(c));
        }
    }
}

/// 自定义词的转义：`\n` 换行、`\t` 制表符、`\\` 反斜杠，其余原样。
pub fn unescape_custom(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut chars = text.chars();
    while let Some(c) = chars.next() {
        if c != '\\' {
            out.push(c);
            continue;
        }
        match chars.next() {
            Some('n') => out.push('\n'),
            Some('t') => out.push('\t'),
            Some('\\') => out.push('\\'),
            Some(other) => {
                out.push('\\');
                out.push(other);
            }
            None => out.push('\\'),
        }
    }
    out
}

/// 只打一个声母（l、b、zh）时固定排第一的字：词库按读音分的词频把它们排得太后
/// （了 le 348 万，来 1484 万；不 299 万，把 380 万），而且第一个候选不该随上文、选过的字变来变去
/// （#156）。没列的声母照词频排。
pub(super) const SINGLE_INITIAL_TOP: &[(&str, &str)] = &[
    ("b", "不"),
    ("d", "的"),
    ("g", "个"),
    ("h", "和"),
    ("j", "就"),
    ("l", "了"),
    ("n", "你"),
    ("q", "去"),
    ("r", "人"),
    ("s", "是"),
    ("sh", "是"),
    ("t", "他"),
    ("w", "我"),
    ("y", "一"),
    ("z", "在"),
    ("zh", "这"),
];

/// 输入只是一个声母时，把 [`SINGLE_INITIAL_TOP`] 里的字挪到第一个（在选过最多的字前面；
/// 自定义词、自定义编码之后还会排到它前面）。候选里没有这个字就不动。
pub(super) fn pin_single_initial(input: &str, candidates: &mut Vec<Candidate>) {
    let Some(&(_, top)) = SINGLE_INITIAL_TOP.iter().find(|(key, _)| *key == input) else {
        return;
    };
    if let Some(i) = candidates
        .iter()
        .position(|c| c.text == top && c.words.len() == 1)
    {
        let pinned = candidates.remove(i);
        candidates.insert(0, pinned);
    }
}

pub(super) fn promote_picked(candidates: &mut Vec<Candidate>) {
    let picked = |c: &Candidate| {
        c.features.history_use_count >= learn::MIN_PICK_HEAT as f32
            && c.features.typo_count == 0.0
            && c.features.prefix_completion == 0.0
            && c.features.full_jianpin == 0.0
    };
    let strongest = |single: bool| {
        let mut indices: Vec<_> = candidates
            .iter()
            .enumerate()
            .filter(|(_, c)| picked(c) && (c.text.chars().count() == 1) == single)
            .map(|(index, _)| index)
            .collect();
        indices.sort_by(|&a, &b| {
            candidates[b]
                .features
                .history_use_count
                .total_cmp(&candidates[a].features.history_use_count)
                .then(a.cmp(&b))
        });
        indices
    };
    let word = strongest(false).first().copied().filter(|&i| {
        i != 0
            && candidates[i].features.history_use_count > candidates[0].features.history_use_count
    });
    let mut singles = strongest(true);
    // 候选首位不被单字提权替换；其后最多提升三个足够热的单字。
    singles.retain(|&index| index != 0 || word.is_some());
    singles.truncate(3);
    if word.is_none() && singles.is_empty() {
        return;
    }
    let mut order = Vec::with_capacity(candidates.len());
    order.push(word.unwrap_or(0));
    order.extend(singles);
    let mut taken = vec![false; candidates.len()];
    for &index in &order {
        taken[index] = true;
    }
    order.extend((0..candidates.len()).filter(|&index| !taken[index]));
    let mut old: Vec<_> = std::mem::take(candidates).into_iter().map(Some).collect();
    candidates.extend(order.into_iter().map(|index| old[index].take().unwrap()));
    for i in 1..candidates.len() {
        if candidates[i].score >= candidates[i - 1].score {
            candidates[i].score = candidates[i - 1].score - 1e-3;
        }
    }
}
