// SPDX-License-Identifier: MPL-2.0
// Adapted from metasequoiaime/msime e0953abd4501c293eaffcbbf63dce598951308c4
// crates/engine/src/local/symbol_candidates.rs. Modifications by FreeType:
// use the existing shuangpin decoder, add dictionary-wide suffix aliases,
// and place rows into FreeType sessions. The complete upstream data is unchanged.
//! Exact symbol-name lookup; indices are prepared once outside the key path.
use std::collections::{HashMap, HashSet};
use std::sync::OnceLock;
const TABLE: &str = include_str!("../data/symbol-names.tsv");

pub fn prepare() {
    let _ = table();
}

/// 一次最多给出几行符号，各名称合计，沿用水杉的普通候选上限。
pub const MIXED_SYMBOL_LIMIT: usize = 8;
/// 一个名称最多几个符号，由表检查保证。
#[cfg(test)]
pub const SYMBOLS_PER_NAME: usize = 6;
/// 拉丁名称至少几个字母；不到 `LATIN_SPELLING_FREE_LENGTH` 个字母的还不能整段拆成拼音：`phi`、`psi`、`rho`、`tau` 收，`pi`、`mu`、`xi`、`nu`、`chi`、`eta` 是常用拼音（`eta` 拆成 e'ta），这些希腊字母走中文名，符号模式里另有 LaTeX 命令名。
#[cfg(test)]
pub const LATIN_NAME_MINIMUM: usize = 3;
/// 至少这么多字母的拉丁名称不再检查能否拆成拼音，`beta`、`zeta` 这类表里原有的名称照收。
#[cfg(test)]
pub const LATIN_SPELLING_FREE_LENGTH: usize = 4;
/// 单音节名称只收有依据的派、度、点（间隔号 ·）、一至十、希腊字母的单字读音（缪 μ、纽 ν、柔 ρ、套 τ、斐 φ、凯 χ），以及 MSIME-Windows#928 列出的运算、方位与图形单字（加 +、乘 ×、角 ∠、分 ′、左 ←、圆 ○ 等）：常用音节必须有名称锚定词，且最早排第 4 位（`SymbolRow::ambiguous`），避免序号和字母挤动前三个普通词。
#[cfg(test)]
pub const SINGLE_SYLLABLE_NAMES: [&str; 33] = [
    "派", "度", "点", "一", "二", "三", "四", "五", "六", "七", "八", "九", "十", "缪", "纽", "柔",
    "套", "斐", "凯", "加", "正", "乘", "叉", "错", "角", "分", "秒", "左", "右", "上", "下", "圆",
    "圈",
];

/// 不收作名称的常用连词：它们是全拼主库里最常打的词（所以、因为 在 dict-v2.0.55 的多字词里按权重排第 6、第 8），符号会紧跟在它们后面排第 2，打首字母 `sy`、`yw` 时也挤进第一页。∵ ∴ 用 因为号、所以号 打。
#[cfg(test)]
const FUNCTION_WORD_NAMES: [&str; 10] = [
    "因为", "所以", "因此", "但是", "如果", "那么", "并且", "或者", "而且", "虽然",
];

/// 混排的一行符号，带着决定它位置的信息，规则见 [`insert`]。
#[derive(Debug, Clone, PartialEq)]
pub struct SymbolRow {
    pub text: &'static str,
    /// 锚定词：中文名称就是那个词，拉丁名称是英文混输给出的同名英文行（`gamma`）。同一次查询里几个名称给出同一个符号时（`dg` 的对钩、打钩都给 √）每个名称都在，按表的先后；符号跟在其中排得最靠前的那个后面。
    pub anchors: Vec<&'static str>,
    /// 输入含糊：只有一个音节（派、度），或者是两个字母的首字母（`ax` 爱心、`jf` 积分）。这样的输入能指的词太多，符号跟在锚定词后面时最早排第 4 位，不挤动前三个词。
    pub ambiguous: bool,
    /// 锚定词不在候选里时也出现（排在第一页最后一位）。全拼两个音节以上和拉丁名称是，单音节和首字母匹配不是。
    pub unanchored: bool,
}

/// 表里的一行。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct SymbolEntry {
    pub name: &'static str,
    /// 带 `'` 的全拼；拉丁名称为 `None`。
    pub pinyin: Option<&'static str>,
    /// 空格分隔的符号。
    pub symbols: &'static str,
}

impl SymbolEntry {
    pub fn symbols(&self) -> impl Iterator<Item = &'static str> {
        self.symbols.split(' ')
    }

    pub fn syllables(&self) -> usize {
        self.pinyin.map_or(0, |pinyin| pinyin.split('\'').count())
    }
}

struct SymbolTable {
    entries: Vec<SymbolEntry>,
    names: HashSet<&'static str>,
    /// 全拼去掉 `'` → 行号，按表中先后。
    quanpin: HashMap<String, Vec<usize>>,
    /// 两个音节以上中文名称的首字母 → 行号。
    initials: HashMap<String, Vec<usize>>,
    /// 拉丁名称 → 行号。
    latin: HashMap<&'static str, Vec<usize>>,
}

fn table() -> &'static SymbolTable {
    static TABLE_CELL: OnceLock<SymbolTable> = OnceLock::new();
    TABLE_CELL.get_or_init(|| SymbolTable::parse(TABLE))
}

/// Keep a compound symbol name intact when looking for sentence-ending emoji.
pub(crate) fn is_symbol_name(text: &str) -> bool {
    table().names.contains(text)
}

impl SymbolTable {
    fn parse(text: &'static str) -> Self {
        let entries: Vec<SymbolEntry> = parse_entries(text);
        let mut quanpin: HashMap<String, Vec<usize>> = HashMap::new();
        let mut initials: HashMap<String, Vec<usize>> = HashMap::new();
        let mut latin: HashMap<&'static str, Vec<usize>> = HashMap::new();
        for (index, entry) in entries.iter().enumerate() {
            let Some(pinyin) = entry.pinyin else {
                latin.entry(entry.name).or_default().push(index);
                continue;
            };
            quanpin
                .entry(pinyin.replace('\'', ""))
                .or_default()
                .push(index);
            // 数字名称的首字母高度重合（十三、十四、三十、四十都是 ss），只接受完整拼音，避免混入其他数字或耗尽符号上限。
            let number_name = entry
                .name
                .chars()
                .all(|character| "一二三四五六七八九十".contains(character));
            if entry.syllables() >= 2 && !number_name {
                let first_letters = pinyin
                    .split('\'')
                    .filter_map(|syllable| syllable.chars().next())
                    .collect();
                initials.entry(first_letters).or_default().push(index);
            }
        }
        Self {
            names: entries.iter().map(|entry| entry.name).collect(),
            entries,
            quanpin,
            initials,
            latin,
        }
    }
}

/// 解析整张表，跳过空行和 `#` 注释；列数不对的行也跳过（表检查会把它们报出来）。
fn parse_entries(text: &'static str) -> Vec<SymbolEntry> {
    text.lines()
        .filter(|line| !line.is_empty() && !line.starts_with('#'))
        .filter_map(|line| {
            let mut fields = line.split('\t');
            let (Some(name), Some(pinyin), Some(symbols), None) =
                (fields.next(), fields.next(), fields.next(), fields.next())
            else {
                return None;
            };
            Some(SymbolEntry {
                name,
                pinyin: (pinyin != "-").then_some(pinyin),
                symbols,
            })
        })
        .collect()
}

/// 表里的全部行，供数据检查使用。
#[cfg(test)]
pub fn symbol_entries() -> &'static [SymbolEntry] {
    &table().entries
}

/// 五种及以上的写法才需要收拢；四种及以下保持原样，避免把设置页变成符号库。
pub fn crowded_entries() -> impl Iterator<Item = &'static SymbolEntry> {
    table()
        .entries
        .iter()
        .filter(|entry| entry.symbols().count() > 4)
}

/// 名称怎么命中的，决定行的位置。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Match {
    Quanpin,
    Latin,
    Initials,
}

/// 全拼查完整名称、首字母或拉丁名称；双拼复用现有解码器后查完整名称。
/// 只做精确查询，按符号去重，不把尚未输入完的名称作为候选。
pub fn query_mixed_symbols(code: &str, scheme: Option<crate::shuangpin::Scheme>) -> Vec<SymbolRow> {
    let mut keys = String::with_capacity(code.len());
    for byte in code.bytes() {
        match byte {
            b'\'' | b' ' => {}
            b if b.is_ascii_alphabetic() => keys.push(b.to_ascii_lowercase() as char),
            b';' if scheme.is_some_and(|s| s.uses_semicolon()) => keys.push(';'),
            _ => return Vec::new(),
        }
    }
    if keys.len() < 2 {
        return Vec::new();
    }
    let table = table();
    let mut hits = Vec::new();
    let mut add = |key: &str| {
        // Shared suffix aliases apply to every dictionary name, never individual symbols.
        let base = key
            .strip_suffix("fuhao")
            .or_else(|| key.strip_suffix("hao"));
        for lookup in std::iter::once(key).chain(base) {
            hits.extend(
                table
                    .quanpin
                    .get(lookup)
                    .into_iter()
                    .flatten()
                    .map(|&i| (i, Match::Quanpin)),
            );
        }
    };
    if let Some(scheme) = scheme {
        for decoded in crate::shuangpin::decode(scheme, &keys) {
            add(&decoded.pinyin.replace('\'', ""));
        }
    } else {
        add(&keys);
    }
    hits.extend(
        table
            .latin
            .get(keys.as_str())
            .into_iter()
            .flatten()
            .map(|&i| (i, Match::Latin)),
    );
    if scheme.is_none() {
        hits.extend(
            table
                .initials
                .get(&keys)
                .into_iter()
                .flatten()
                .map(|&i| (i, Match::Initials)),
        );
    }
    rows_for(table, &hits, code)
}

/// 整串（已转小写）正好是某个拉丁名称时它的符号，按表的先后：符号模式先给这些正文用的字母，再给 LaTeX 命令名的字形变体。
pub fn latin_name_symbols(code: &str) -> impl Iterator<Item = &'static str> {
    let table = table();
    table
        .latin
        .get(code)
        .into_iter()
        .flatten()
        .flat_map(move |&index| table.entries[index].symbols())
}

/// 同一个符号又由另一个名称给出：记下新的锚定词，位置规则取两者中宽的那个（任一个不含糊就不含糊，任一个能脱离锚定词出现就能）。
fn merge_anchors(row: &mut SymbolRow, anchors: &[&'static str], ambiguous: bool, unanchored: bool) {
    for &anchor in anchors {
        if !row.anchors.contains(&anchor) {
            row.anchors.push(anchor);
        }
    }
    row.ambiguous &= ambiguous;
    row.unanchored |= unanchored;
}

fn rows_for(table: &SymbolTable, hits: &[(usize, Match)], _code: &str) -> Vec<SymbolRow> {
    let mut rows: Vec<SymbolRow> = Vec::new();
    for &(index, kind) in hits {
        let entry = &table.entries[index];
        let single_syllable = kind == Match::Quanpin && entry.syllables() == 1;
        let ambiguous = single_syllable || (kind == Match::Initials && entry.syllables() == 2);
        let unanchored = kind != Match::Initials && !single_syllable;
        for symbol in entry.symbols() {
            if let Some(known) = rows.iter_mut().find(|row| row.text == symbol) {
                merge_anchors(known, &[entry.name], ambiguous, unanchored);
                continue;
            }
            if rows.len() == MIXED_SYMBOL_LIMIT {
                continue;
            }
            rows.push(SymbolRow {
                text: symbol,
                anchors: vec![entry.name],
                ambiguous,
                unanchored,
            });
        }
    }
    rows
}

/// Names anchor symbols after their ordinary word; short inputs protect the first three words.
pub(crate) fn insert(
    all: &mut Vec<crate::session::Candidate>,
    input: &str,
    scheme: Option<crate::shuangpin::Scheme>,
    page_size: usize,
    hidden: &HashSet<String>,
) {
    use crate::session::{Candidate, CandidateKind};
    let rows = query_mixed_symbols(input, scheme);
    let mut placed = Vec::new();
    for row in rows {
        // 选择属于触发词；共享同一符号的其他名称不受影响。
        if row
            .anchors
            .iter()
            .all(|name| hidden.contains(&format!("symbol:{name}:{}", row.text)))
        {
            continue;
        }
        let anchor = all
            .iter()
            .position(|c| c.consumed == input.len() && row.anchors.iter().any(|a| *a == c.text));
        if anchor.is_none() && !row.unanchored {
            continue;
        }
        let at = anchor
            .map_or(page_size.saturating_sub(1).max(1), |i| i + 1)
            .max(if row.ambiguous { 3 } else { 1 })
            .min(all.len());
        placed.push((
            at,
            Candidate {
                text: row.text.into(),
                commit: row.text.into(),
                consumed: input.len(),
                kind: CandidateKind::Plain,
                ..Candidate::default()
            },
        ));
    }
    // Insert from the end so equal-position variants keep their dictionary order.
    placed.sort_by_key(|(at, _)| *at);
    for (at, candidate) in placed.into_iter().rev() {
        // A dictionary can already contain this symbol farther down. Move that
        // original candidate up to its name instead of suppressing the suggestion.
        let candidate = match all
            .iter()
            .position(|c| c.text == candidate.text && c.consumed == input.len())
        {
            Some(i) if i <= at => continue,
            Some(i) => all.remove(i),
            None => candidate,
        };
        all.insert(at, candidate);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn complete_upstream_table_is_parsed_and_queryable() {
        let entries = symbol_entries();
        assert!(entries.len() > 400);
        assert_eq!(
            entries.len(),
            TABLE
                .lines()
                .filter(|s| !s.is_empty() && !s.starts_with('#'))
                .count()
        );
        for entry in entries {
            assert!((1..=SYMBOLS_PER_NAME).contains(&entry.symbols().count()));
            assert!(!FUNCTION_WORD_NAMES.contains(&entry.name));
            let key = if let Some(pinyin) = entry.pinyin {
                if entry.syllables() == 1 {
                    assert!(SINGLE_SYLLABLE_NAMES.contains(&entry.name));
                }
                pinyin.replace('\'', "")
            } else {
                assert!(entry.name.len() >= LATIN_NAME_MINIMUM);
                if entry.name.len() < LATIN_SPELLING_FREE_LENGTH {
                    assert!(matches!(entry.name, "phi" | "psi" | "rho" | "tau"));
                }
                entry.name.into()
            };
            let found = query_mixed_symbols(&key, None);
            for symbol in entry.symbols() {
                assert!(
                    found.iter().any(|r| r.text == symbol),
                    "{} {symbol}",
                    entry.name
                );
            }
        }
    }

    #[test]
    fn a_symbol_from_another_dictionary_keeps_its_metadata_and_named_position() {
        use crate::session::Candidate;
        let mut words = ["不等于", "不等于不", "不等", "≠"]
            .map(|s| Candidate {
                text: s.into(),
                commit: s.into(),
                consumed: "budengyu".len(),
                pinyin: "bu deng yu".into(),
                ..Candidate::default()
            })
            .to_vec();
        insert(&mut words, "budengyu", None, 3, &HashSet::new());
        assert_eq!(
            words.iter().map(|c| c.text.as_str()).collect::<Vec<_>>(),
            ["不等于", "≠", "不等于不", "不等"]
        );
        assert_eq!(words[1].pinyin, "bu deng yu");
    }

    #[test]
    fn common_short_input_keeps_ordinary_words_before_symbols() {
        use crate::session::Candidate;
        let mut candidates: Vec<_> = ["加", "家", "佳", "嘉"]
            .into_iter()
            .map(|s| Candidate {
                text: s.into(),
                consumed: 3,
                ..Candidate::default()
            })
            .collect();
        insert(&mut candidates, "jia", None, 7, &HashSet::new());
        assert_eq!(
            candidates
                .iter()
                .take(3)
                .map(|c| c.text.as_str())
                .collect::<Vec<_>>(),
            ["加", "家", "佳"]
        );
        assert_eq!(candidates[3].text, "+");
        let mut no_anchor = vec![Candidate {
            text: "你好".into(),
            consumed: 3,
            ..Candidate::default()
        }];
        insert(&mut no_anchor, "jia", None, 7, &HashSet::new());
        assert_eq!(no_anchor.len(), 1);
    }
}
