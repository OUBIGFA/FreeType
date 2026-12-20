//! 语音个人词典与替换规则（V03）。
//!
//! 识别完成后先用 `aho-corasick` 最长匹配纠正已知误识别专词（ASCII 大小写不敏感、
//! 非 CJK 词边界防误伤单词子串），再按顺序执行用户启用的字面/正则替换规则。
//! 词典中的标准写法同时作为 AI 润色的术语表传入，形成一致的拼写权威。

use std::path::Path;

use aho_corasick::{AhoCorasickBuilder, MatchKind};
use freetype_protocol::{VoiceRule, VoiceTerm, VoiceVocabulary};
use regex::RegexBuilder;

pub const VOCABULARY_FILE: &str = "voice_vocabulary.json";
const MAX_TERMS: usize = 1000;
const MAX_RULES: usize = 200;
const MAX_REGEX_SIZE: usize = 1 << 20;

/// 读取本机语音个人词典；文件不存在时返回空词典。
pub fn load(data_dir: &Path) -> VoiceVocabulary {
    let path = data_dir.join(VOCABULARY_FILE);
    std::fs::read_to_string(&path)
        .ok()
        .and_then(|raw| serde_json::from_str::<VoiceVocabulary>(&raw).ok())
        .map(sanitize)
        .unwrap_or_default()
}

/// 规范化并原子保存语音个人词典。
pub fn save(data_dir: &Path, vocabulary: VoiceVocabulary) -> Result<VoiceVocabulary, String> {
    let clean = sanitize(vocabulary);
    let path = data_dir.join(VOCABULARY_FILE);
    let temp = data_dir.join(format!("{VOCABULARY_FILE}.{}.tmp", std::process::id()));
    let json = serde_json::to_string_pretty(&clean).map_err(|e| e.to_string())? + "\n";
    std::fs::write(&temp, json).map_err(|e| format!("无法保存语音词典：{e}"))?;
    std::fs::rename(&temp, &path).map_err(|e| {
        let _ = std::fs::remove_file(&temp);
        format!("无法更新语音词典：{e}")
    })?;
    Ok(clean)
}

/// 去除空项、重复项及控制字符，限制合理条数。
pub fn sanitize(vocab: VoiceVocabulary) -> VoiceVocabulary {
    let mut terms = Vec::new();
    for entry in vocab.terms {
        let term = entry.term.trim().replace(['\r', '\n'], " ");
        if term.is_empty() || term.chars().count() > 120 {
            continue;
        }
        let mut aliases = Vec::new();
        for alias in entry.aliases {
            let clean = alias.trim().replace(['\r', '\n'], " ");
            if !clean.is_empty()
                && clean.chars().count() <= 120
                && !clean.eq_ignore_ascii_case(&term)
                && !aliases
                    .iter()
                    .any(|a: &String| a.eq_ignore_ascii_case(&clean))
            {
                aliases.push(clean);
            }
        }
        if let Some(existing) = terms
            .iter_mut()
            .find(|t: &&mut VoiceTerm| t.term.eq_ignore_ascii_case(&term))
        {
            for alias in aliases {
                if !existing
                    .aliases
                    .iter()
                    .any(|a| a.eq_ignore_ascii_case(&alias))
                {
                    existing.aliases.push(alias);
                }
            }
        } else if terms.len() < MAX_TERMS {
            terms.push(VoiceTerm { term, aliases });
        }
    }

    let mut rules = Vec::new();
    for rule in vocab.rules {
        if rule.pattern.is_empty() || rule.pattern.chars().count() > 300 {
            continue;
        }
        if rule.replacement.chars().count() > 300 {
            continue;
        }
        if rules.len() < MAX_RULES {
            rules.push(VoiceRule {
                pattern: rule.pattern,
                replacement: rule.replacement,
                regex: rule.regex,
                enabled: rule.enabled,
            });
        }
    }

    VoiceVocabulary { terms, rules }
}

/// 提取供 AI 润色/改写使用的专有名词术语表。
pub fn glossary_terms(vocab: &VoiceVocabulary) -> Vec<String> {
    vocab
        .terms
        .iter()
        .map(|t| t.term.trim().to_string())
        .filter(|t| !t.is_empty())
        .collect()
}

fn is_ascii_word(c: char) -> bool {
    c.is_ascii_alphanumeric() || c == '_'
}

fn respects_word_boundary(text: &str, start: usize, end: usize) -> bool {
    let matched = &text[start..end];
    let first = matched.chars().next();
    let last = matched.chars().next_back();
    if first.is_some_and(is_ascii_word) {
        if let Some(before) = text[..start].chars().next_back() {
            if is_ascii_word(before) {
                return false;
            }
        }
    }
    if last.is_some_and(is_ascii_word) {
        if let Some(after) = text[end..].chars().next() {
            if is_ascii_word(after) {
                return false;
            }
        }
    }
    true
}

/// 先应用个人词典最长匹配纠错，再依次执行启用的替换规则。
pub fn apply(text: &str, vocab: &VoiceVocabulary) -> String {
    if text.is_empty() || (vocab.terms.is_empty() && vocab.rules.is_empty()) {
        return text.to_string();
    }
    let mut current = apply_terms(text, &vocab.terms);
    for rule in &vocab.rules {
        if !rule.enabled || rule.pattern.is_empty() {
            continue;
        }
        if rule.regex {
            if let Ok(re) = RegexBuilder::new(&rule.pattern)
                .size_limit(MAX_REGEX_SIZE)
                .dfa_size_limit(MAX_REGEX_SIZE)
                .build()
            {
                current = re
                    .replace_all(&current, rule.replacement.as_str())
                    .into_owned();
            }
        } else {
            current = current.replace(&rule.pattern, &rule.replacement);
        }
    }
    current
}

fn apply_terms(text: &str, terms: &[VoiceTerm]) -> String {
    let mut patterns: Vec<String> = Vec::new();
    let mut replacements: Vec<&str> = Vec::new();
    for entry in terms {
        let canonical = entry.term.trim();
        if canonical.is_empty() {
            continue;
        }
        // 标准写法本身也登记，便于把小写的 `github` 纠正为 `GitHub`
        if canonical.bytes().any(|b| b.is_ascii_alphabetic()) {
            patterns.push(canonical.to_string());
            replacements.push(canonical);
        }
        for alias in &entry.aliases {
            let alias = alias.trim();
            if !alias.is_empty() {
                patterns.push(alias.to_string());
                replacements.push(canonical);
            }
        }
    }
    if patterns.is_empty() {
        return text.to_string();
    }
    let Ok(ac) = AhoCorasickBuilder::new()
        .ascii_case_insensitive(true)
        .match_kind(MatchKind::LeftmostLongest)
        .build(&patterns)
    else {
        return text.to_string();
    };
    let mut out = String::with_capacity(text.len());
    let mut cursor = 0usize;
    for mat in ac.find_iter(text) {
        if mat.start() < cursor {
            continue;
        }
        if !respects_word_boundary(text, mat.start(), mat.end()) {
            continue;
        }
        out.push_str(&text[cursor..mat.start()]);
        out.push_str(replacements[mat.pattern().as_usize()]);
        cursor = mat.end();
    }
    out.push_str(&text[cursor..]);
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn longest_match_and_ascii_word_boundaries() {
        let vocab = VoiceVocabulary {
            terms: vec![
                VoiceTerm {
                    term: "GitHub".into(),
                    aliases: vec!["给哈布".into(), "git hub".into()],
                },
                VoiceTerm {
                    term: "Cat".into(),
                    aliases: vec!["cat".into()],
                },
                VoiceTerm {
                    term: "FreeType 输入法".into(),
                    aliases: vec!["自由输入法".into()],
                },
            ],
            rules: vec![
                VoiceRule {
                    pattern: "百分之(\\d+)".into(),
                    replacement: "$1%".into(),
                    regex: true,
                    enabled: true,
                },
                VoiceRule {
                    pattern: "禁用规则".into(),
                    replacement: "不应生效".into(),
                    regex: false,
                    enabled: false,
                },
            ],
        };
        assert_eq!(apply("打开给哈布和github", &vocab), "打开GitHub和GitHub");
        assert_eq!(
            apply("concatenate cat 我用cat", &vocab),
            "concatenate Cat 我用Cat"
        );
        assert_eq!(
            apply("自由输入法准确率百分之99，禁用规则", &vocab),
            "FreeType 输入法准确率99%，禁用规则"
        );
    }

    #[test]
    fn invalid_regex_fails_open() {
        let vocab = VoiceVocabulary {
            terms: vec![],
            rules: vec![VoiceRule {
                pattern: "[unclosed".into(),
                replacement: "x".into(),
                regex: true,
                enabled: true,
            }],
        };
        assert_eq!(apply("原文保留", &vocab), "原文保留");
    }
}
