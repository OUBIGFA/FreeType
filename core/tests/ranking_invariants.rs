//! 排序规则的不变量：用真实词库批量检查，补足单个用例覆盖不到的输入组合。
//!
//! 默认跳过（需要本机词库）。运行：
//!
//! ```text
//! FREETYPE_DATA=.local/data cargo test -p wowtype-core --release --test ranking_invariants -- --ignored --nocapture
//! ```
//!
//! 引擎与会话设置和 Windows 服务进程默认一致（候选上限 1000、长词补全、纠错、符号与日期候选）。
//! `FREETYPE_MODE` 可选 `fuzzy`、`traditional`、`shuangpin`（小鹤），检查非默认设置下的同一组规则。
//! 检查的规则（AGENTS.md「候选排序第一规则」）：
//! 1. 同一输入下没有重复的整串候选；
//! 2. 同一输入连续查两次，候选顺序相同；
//! 3. 选一次就排第一；
//! 4. 两个都选过时，选得多的排在前面。

use std::collections::HashSet;
use std::path::Path;
use std::sync::Arc;

use wowtype_core::session::{CandidateKind, Config, Key, Session};
use wowtype_core::shuangpin::Scheme;
use wowtype_core::{Engine, Lexicon, MemoryLexicon};

fn load_engine(dir: &Path, mode: &str) -> Engine {
    let lexicon: Arc<dyn Lexicon> =
        Arc::new(MemoryLexicon::from_tsv_path_cached(dir.join("lexicon.tsv")).unwrap());
    let lm = wowtype_core::lm::load_lm(dir.join("words.lm")).unwrap();
    let mut engine = Engine::new(lexicon, lm);
    engine.prepare_fuzzy();
    let _ = engine.load_english(dir.join("english.txt"));
    engine.set_symbol_suggest(true);
    engine.set_max_candidates(1000);
    engine.set_long_word_completion(true);
    engine.set_typo_correction(true);
    match mode {
        "fuzzy" => engine.set_fuzzy(true),
        "traditional" => {
            engine
                .load_conversion(Path::new(env!("CARGO_MANIFEST_DIR")).join("data/s2t.tsv"))
                .unwrap();
            engine.set_traditional(true);
        }
        "shuangpin" => {
            engine.set_shuangpin(true);
            engine.set_shuangpin_scheme(Scheme::Xiaohe);
        }
        _ => {}
    }
    engine
}

/// 双拼下把全拼音节换成小鹤的两个键；简拼和少打一个字母的输入不换（双拼另有规则）。
fn to_shuangpin(pinyin: &str) -> Option<String> {
    pinyin
        .split(' ')
        .map(|s| {
            wowtype_core::shuangpin::encode(Scheme::Xiaohe, s)
                .first()
                .map(|k| String::from_utf8_lossy(k).into_owned())
        })
        .collect()
}

/// 词库里最常用的词的输入：全拼、首字母简拼、少打最后一个字母。
fn inputs(dir: &Path, per_length: usize, shuangpin: bool) -> Vec<String> {
    let text = std::fs::read_to_string(dir.join("lexicon.tsv")).unwrap();
    let mut by_len: Vec<Vec<(f64, String)>> = vec![Vec::new(); 5];
    for line in text.lines().filter(|l| !l.starts_with('#')) {
        let mut cols = line.split('\t');
        let (Some(pinyin), Some(word), Some(freq)) = (cols.next(), cols.next(), cols.next()) else {
            continue;
        };
        let n = word.chars().count();
        if !(1..=4).contains(&n) || pinyin.split(' ').count() != n {
            continue;
        }
        by_len[n].push((freq.parse().unwrap_or(0.0), pinyin.to_string()));
    }
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for group in &mut by_len[1..] {
        group.sort_by(|a, b| b.0.total_cmp(&a.0));
        for (_, pinyin) in group.iter().take(per_length) {
            if shuangpin {
                if let Some(keys) = to_shuangpin(pinyin).filter(|k| seen.insert(k.clone())) {
                    out.push(keys);
                }
                continue;
            }
            let full: String = pinyin.split(' ').collect();
            let initials: String = pinyin.split(' ').filter_map(|s| s.chars().next()).collect();
            let short = full[..full.len() - 1].to_string();
            for input in [full, initials, short] {
                if input.len() >= 2 && seen.insert(input.clone()) {
                    out.push(input);
                }
            }
        }
    }
    out
}

fn session(engine: &Engine) -> Session<'_> {
    let mut session = Session::with_engine(engine);
    session.configure(Config::default());
    // The "shijian" candidate includes seconds. Compare both runs at the same instant.
    session.set_clock(|| {
        Some(wowtype_core::datetime::LocalTime {
            year: 2026,
            month: 12,
            day: 2,
            hour: 9,
            minute: 5,
            second: 7,
            weekday: 3,
        })
    });
    session
}

fn type_input(session: &mut Session, input: &str) {
    for c in input.chars() {
        session.key(&Key::char(c));
        session.key(&Key {
            release: true,
            ..Key::char(c)
        });
    }
}

/// 整串、可学习的词候选（能按输入码记住选择的那些）。
fn words(session: &mut Session, input: &str) -> Vec<String> {
    session
        .candidates()
        .iter()
        .filter(|c| c.kind == CandidateKind::Word && c.consumed == input.len())
        .map(|c| c.text.clone())
        .collect()
}

fn choose(engine: &Engine, input: &str, text: &str) -> bool {
    let mut s = session(engine);
    type_input(&mut s, input);
    let Some(index) = s.candidates().iter().position(|c| c.text == text) else {
        return false;
    };
    s.choose(index);
    true
}

#[test]
#[ignore = "需要本机词库：设置 FREETYPE_DATA"]
fn real_lexicon_ranking_invariants() {
    let dir = std::env::var("FREETYPE_DATA").expect("FREETYPE_DATA");
    let dir = Path::new(&dir);
    let mode = std::env::var("FREETYPE_MODE").unwrap_or_default();
    let engine = load_engine(dir, &mode);
    let per_length = std::env::var("FREETYPE_CASES")
        .ok()
        .and_then(|v| v.parse().ok())
        .unwrap_or(150);
    let cases = inputs(dir, per_length, mode == "shuangpin");
    let mut failures = Vec::new();
    for (n, input) in cases.iter().enumerate() {
        let mut s = session(&engine);
        type_input(&mut s, input);
        let first = s.candidates().to_vec();
        let mut keys = HashSet::new();
        for c in &first {
            if c.kind == CandidateKind::Word && !keys.insert((c.text.clone(), c.consumed)) {
                failures.push(format!("重复 {input}: {}", c.text));
            }
        }
        // 学习热度按查询时间衰减，极近分数可能跨过 f32 舍入边界。
        // Session 的 clock 只固定日期候选；排序重复性必须比较同一毫秒。
        let at = wowtype_core::now_ms();
        let ranked = engine.input_at(input, at);
        let again = engine.input_at(input, at);
        let texts = |list: &[wowtype_core::Candidate]| {
            list.iter().map(|c| c.text.clone()).collect::<Vec<_>>()
        };
        if texts(&ranked) != texts(&again) {
            failures.push(format!("两次不同 {input}"));
        }
        let listed = words(&mut s, input);
        if listed.len() < 4 {
            continue;
        }
        // 选第 2–9 个里的一个，再选另一个两次
        let a = listed[1 + n % (listed.len() - 1).min(8)].clone();
        let b = listed[1 + (n + 3) % (listed.len() - 1).min(8)].clone();
        if !choose(&engine, input, &a) {
            continue;
        }
        let mut after = session(&engine);
        type_input(&mut after, input);
        let now = words(&mut after, input);
        if now.first() != Some(&a) {
            failures.push(format!(
                "选一次不在第一 {input}: 选 {a}，现在 {:?}",
                &now[..now.len().min(5)]
            ));
        }
        if a == b || !choose(&engine, input, &b) || !choose(&engine, input, &b) {
            continue;
        }
        let mut after = session(&engine);
        type_input(&mut after, input);
        let now = words(&mut after, input);
        if now.first() != Some(&b) || now.get(1) != Some(&a) {
            failures.push(format!(
                "选两次的不在前 {input}: {b}×2 {a}×1，现在 {:?}",
                &now[..now.len().min(5)]
            ));
        }
    }
    println!(
        "[{mode}] 检查 {} 个输入，发现 {} 处",
        cases.len(),
        failures.len()
    );
    for f in &failures {
        println!("{f}");
    }
    assert!(failures.is_empty());
}
