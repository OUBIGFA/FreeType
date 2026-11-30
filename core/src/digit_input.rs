//! 输入串里夹着数字（小键盘数字当正文时，zhe100nianlishi）：按数字切开，拼音段照常转换，
//! 数字原样保留，拼成一条整句（这100年历史）。
//!
//! 第一段另外给出它自己的候选（只用掉这一段），选完以后剩下的输入以数字开头，
//! 再选一次就接着往下走；和长句先选句首词的用法一样。数字和汉字之间的空格由外壳的
//! 自动加空格设置决定，这里不加。
use super::*;

impl Engine {
    pub(super) fn digit_candidates(&self, raw: &str, at_ms: u64) -> Result<Vec<Candidate>> {
        let leading = raw.len() - raw.trim_start().len();
        let display = raw.trim();
        let runs = digit_runs(display);
        let mut text = String::new();
        let mut pinyin = Vec::new();
        let mut words = Vec::new();
        let mut first = Vec::new();
        for (index, &(start, end, digits)) in runs.iter().enumerate() {
            let run = &display[start..end];
            if digits {
                text.push_str(run);
                pinyin.push(run.to_string());
                words.push(CandidateWord {
                    text: run.to_string(),
                    pinyin: run.to_string(),
                    freq: 0.0,
                    known: true,
                });
                continue;
            }
            let found = self.letter_run_candidates(run, at_ms)?;
            // 这一段转不出中文（只剩原样字母）时照原样拼进整句
            match found
                .iter()
                .find(|c| c.consumed >= run.len() && !is_raw_candidate(c))
            {
                Some(best) => {
                    text.push_str(&best.text);
                    pinyin.push(best.pinyin.clone());
                    words.extend(best.words.iter().cloned());
                }
                None => {
                    text.push_str(run);
                    pinyin.push(run.to_ascii_lowercase());
                    words.push(CandidateWord {
                        text: run.to_string(),
                        pinyin: run.to_ascii_lowercase(),
                        freq: 0.0,
                        known: false,
                    });
                }
            }
            if index == 0 {
                first = found;
            }
        }
        let whole = Candidate {
            text,
            pinyin: pinyin.join(" "),
            score: 0.0,
            features: Feature {
                coverage_score: 1.0,
                ..Feature::default()
            },
            words,
            consumed: raw.len(),
            long_completion: false,
        };
        let mut result = vec![whole];
        match runs.first() {
            Some(&(start, end, true)) if runs.len() > 1 => {
                let digits = &display[start..end];
                result.push(Candidate {
                    text: digits.to_string(),
                    pinyin: digits.to_string(),
                    score: -1.0,
                    features: Feature {
                        coverage_score: 1.0,
                        ..Feature::default()
                    },
                    words: vec![CandidateWord {
                        text: digits.to_string(),
                        pinyin: digits.to_string(),
                        freq: 0.0,
                        known: true,
                    }],
                    consumed: leading + end,
                    long_completion: false,
                });
            }
            _ => {
                for mut candidate in first {
                    // 第一段的候选只用掉第一段：剩下的数字和拼音留在编辑区接着选
                    candidate.consumed = leading + candidate.consumed.min(runs[0].1);
                    if !result.iter().any(|c| c.text == candidate.text) {
                        result.push(candidate);
                    }
                }
            }
        }
        Ok(result)
    }

    /// 一段不含数字的输入的候选，和单独打这一段时一样（全拼或双拼，全拼也含中英混输）。
    fn letter_run_candidates(&self, run: &str, at_ms: u64) -> Result<Vec<Candidate>> {
        if self.config.shuangpin {
            return self.shuangpin_candidates(run, at_ms);
        }
        let mut found = self.pinyin_candidates(run, None, true, at_ms)?;
        self.add_mixed_english(run, at_ms, &mut found)?;
        Ok(found)
    }
}

/// 按数字和非数字切成几段：(起, 止, 是不是数字)。
fn digit_runs(input: &str) -> Vec<(usize, usize, bool)> {
    let mut runs: Vec<(usize, usize, bool)> = Vec::new();
    for (at, b) in input.bytes().enumerate() {
        let digit = b.is_ascii_digit();
        match runs.last_mut() {
            Some(run) if run.2 == digit => run.1 = at + 1,
            _ => runs.push((at, at + 1, digit)),
        }
    }
    runs
}
