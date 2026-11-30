//! 选一次就记住：同一串输入下选过一次的候选下次排第一；分段拼出的词上屏后马上成词，
//! 上屏后紧接着退格删掉则作废；学到的词手快打错一两个键（两键按反、漏打、多打）也能打出来。
use std::sync::Arc;

use wowtype_core::session::{Key, Session};
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

// 「按意群」不在词库里：按、意、群都不是各自读音的首选，整句也凑不出它。
const WORDS: &str = "o\t哦\t9000000000\nhao\t好\t9000000\nhao\t号\t3000000\nhao\t浩\t500000\n\
an\t安\t3000000\nan\t按\t1000000\nan\t暗\t800000\nyi\t一\t9000000\nyi\t以\t5000000\nyi\t意\t1000000\n\
qun\t群\t1000000\nqun\t裙\t900000\nna\t那\t9000000\nna yi\t那一\t500000\nna yi qun\t那一群\t300000\n\
a\t啊\t7000000\nni\t你\t9000000\nan yi\t安逸\t400000\nde\t的\t90000000\ndao\t到\t5000000\n\
chong jian\t重建\t800000\nshi jian\t时间\t3000000\nshi jian zhou\t时间轴\t200000\nzhou\t周\t2000000\n";

fn engine() -> Engine {
    let mut e = Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(WORDS).unwrap()),
        Arc::new(BigramLm::default()),
    );
    // Windows 默认开着长词补全
    e.set_long_word_completion(true);
    e
}

fn texts(e: &Engine, input: &str) -> Vec<String> {
    e.input(input).into_iter().map(|c| c.text).collect()
}

fn type_keys<'e>(e: &'e Engine, input: &str) -> Session<'e> {
    let mut s = Session::with_engine(e);
    for c in input.chars() {
        s.key(&Key::char(c));
    }
    s
}

/// 一段一段地选：每次选用掉当前剩余输入开头 `consumed` 个字母、文字是 `text` 的候选。
fn compose<'e>(e: &'e Engine, input: &str, pieces: &[(&str, usize)]) -> Session<'e> {
    let mut s = type_keys(e, input);
    let mut commit = None;
    for &(text, consumed) in pieces {
        let at = s
            .candidates()
            .iter()
            .position(|c| c.text == text && c.consumed == consumed)
            .unwrap_or_else(|| {
                panic!(
                    "{text} 不在 {:?}",
                    s.candidates()
                        .iter()
                        .map(|c| (&c.text, c.consumed))
                        .collect::<Vec<_>>()
                )
            });
        commit = s.choose(at).commit;
    }
    assert_eq!(
        commit.as_deref(),
        Some(pieces.iter().map(|p| p.0).collect::<String>().as_str())
    );
    s
}

#[test]
fn a_candidate_chosen_once_comes_first_next_time() {
    let e = engine();
    assert_eq!(texts(&e, "hao")[0], "好");
    compose(&e, "hao", &[("浩", 3)]);
    assert_eq!(texts(&e, "hao")[0], "浩", "选过一次就排第一");
    compose(&e, "hao", &[("号", 3)]);
    assert_eq!(texts(&e, "hao")[..2], ["号", "浩"], "最近选的排在前面");
    // 只打一个声母时首字原本固定（d -> 的），选过别的字也照样改成它
    assert_eq!(texts(&e, "d")[0], "的");
    compose(&e, "d", &[("到", 1)]);
    assert_eq!(texts(&e, "d")[0], "到");
}

#[test]
fn a_word_composed_once_is_learned_and_comes_first() {
    let e = engine();
    assert!(!texts(&e, "anyiqun").iter().take(3).any(|t| t == "按意群"));
    compose(&e, "anyiqun", &[("按", 2), ("意", 2), ("群", 3)]);
    assert_eq!(texts(&e, "anyiqun")[0], "按意群");
    assert!(
        e.user_words().iter().any(|(_, w, _)| w == "按意群"),
        "上屏一次就收进个人词"
    );
}

#[test]
fn backspace_right_after_commit_cancels_the_composed_word() {
    let e = engine();
    let mut s = compose(&e, "anyiqun", &[("按", 2), ("意", 2), ("群", 3)]);
    assert!(s.undo_commit_learning());
    assert_ne!(texts(&e, "anyiqun")[0], "按意群");
    assert!(!e.user_words().iter().any(|(_, w, _)| w == "按意群"));
    // 作废后也不算一次拼成：再拼一次和第一次一样直接收录
    compose(&e, "anyiqun", &[("按", 2), ("意", 2), ("群", 3)]);
    assert_eq!(texts(&e, "anyiqun")[0], "按意群");
}

#[test]
fn a_learned_word_survives_one_mistyped_key() {
    let e = engine();
    compose(&e, "anyiqun", &[("按", 2), ("意", 2), ("群", 3)]);
    // 输入本身不是完整拼音，或者只能拆成单字：学过的词排第一
    for typo in ["aniqun", "anyiqn", "anyiqunn", "anyiquj"] {
        assert_eq!(
            texts(&e, typo)[0],
            "按意群",
            "{typo}: {:?}",
            texts(&e, typo)
        );
    }
    // 输入本身就是另一个词的完整拼音（那一群）：照旧排第一，学过的词紧跟在后面
    let found = texts(&e, "nayiqun");
    assert_eq!(found[..2], ["那一群", "按意群"], "{found:?}");
}

#[test]
fn a_long_composed_phrase_is_learned_at_once_and_completes_from_its_prefix() {
    let e = engine();
    let input = "anyiqunchongjianshijianzhou";
    compose(
        &e,
        input,
        &[("按", 2), ("意", 2), ("群", 3), ("重建", 9), ("时间轴", 11)],
    );
    assert_eq!(
        texts(&e, input)[0],
        "按意群重建时间轴",
        "上屏一次就排第一：{:?} {:?}",
        texts(&e, input),
        e.user_words()
    );
    assert!(e
        .user_words()
        .iter()
        .any(|(_, w, _)| w == "按意群重建时间轴"));
    // 打到一半也能补出整个词
    let prefix = texts(&e, "anyiqunchongjianshijian");
    assert!(
        prefix.iter().take(3).any(|t| t == "按意群重建时间轴"),
        "{prefix:?}"
    );
}
