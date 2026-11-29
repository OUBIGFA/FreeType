//! 按输入码记住用户的选择：同一串输入下反复选的词能排到前面，补全和英文词不挡住打全的读音。
use std::sync::{Arc, Mutex};

use wowtype_core::enhancement::{Answer, Backend, Query};
use wowtype_core::session::{Key, Session};
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

// 「是」的词频远高于「时」，单靠词热度选一两次翻不过来，便于单独检验按输入码的记录。
// 两个单字让增强模型能为 houxuan 组出查询。
const WORDS: &str = "shi\t是\t10000000\nshi\t时\t90000\nshi\t事\t80000\nshi\t使\t70000\n\
hou\t后\t1000\nxuan\t选\t1000\nhou xuan\t候选\t5000\nhou xuan\t后选\t4000\nhou xuan chuang\t候选窗\t3000\n";

fn engine() -> Engine {
    let mut e = Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(WORDS).unwrap()),
        Arc::new(BigramLm::default()),
    );
    e.set_long_word_completion(true);
    e.load_english_str("ship\nshift\nshin\n");
    e
}

fn texts(e: &Engine, input: &str) -> Vec<String> {
    e.input(input).into_iter().map(|c| c.text).collect()
}

/// 像用户一样打字，再点名选一个候选；返回它选之前排在第几个。
fn pick(e: &Engine, input: &str, word: &str) -> usize {
    let mut s = Session::with_engine(e);
    for c in input.chars() {
        s.key(&Key::char(c));
    }
    let at = s.candidates().iter().position(|c| c.text == word).unwrap();
    assert_eq!(s.choose(at).commit.as_deref(), Some(word));
    at
}

#[test]
fn english_completions_stay_behind_exact_pinyin_homophones() {
    let e = engine();
    let result = texts(&e, "shi");
    let english = result.iter().position(|t| t.starts_with("sh")).unwrap();
    for word in ["是", "时", "事", "使"] {
        let at = result.iter().position(|t| t == word).unwrap();
        assert!(at < english, "{word} 应排在英文补全前面：{result:?}");
    }
    // 不是拼音的输入照常第二位给英文补全
    assert_eq!(texts(&e, "shif").iter().position(|t| t == "shift"), Some(1));
}

#[test]
fn english_word_typed_in_full_is_completed_from_its_prefixes_by_usage() {
    let e = engine();
    pick(&e, "shi", "是");
    for _ in 0..3 {
        pick(&e, "shift", "shift");
    }
    // 用过 3 次的 shift 排在用得更多的「是」后面、没用过的同音字前面
    let shi = texts(&e, "shi");
    let at = |list: &[String], word: &str| list.iter().position(|t| t == word).unwrap();
    assert_eq!(at(&shi, "shift"), 1, "{shi:?}");
    assert!(
        at(&shi, "ship") > at(&shi, "使"),
        "没用过的英文词仍在同音中文后面：{shi:?}"
    );
    // 常用的英文词打两个字母也能补出来
    let sh = texts(&e, "sh");
    assert!(sh.iter().take(5).any(|t| t == "shift"), "{sh:?}");
    assert_eq!(at(&texts(&e, "shif"), "shift"), 1);
}

#[test]
fn candidates_follow_how_often_they_were_chosen_for_this_input() {
    let e = engine();
    assert_eq!(texts(&e, "shi")[..2], ["是", "时"]);
    assert_eq!(pick(&e, "shi", "时"), 1);
    assert_eq!(texts(&e, "shi")[0], "时", "选过的排在没选过的前面");
    pick(&e, "shi", "是");
    pick(&e, "shi", "是");
    assert_eq!(texts(&e, "shi")[..2], ["是", "时"], "选得多的在前");
    // 次数各不相同，结果不依赖两次选择之间隔了多少毫秒
    for _ in 0..3 {
        pick(&e, "shi", "事");
    }
    assert_eq!(texts(&e, "shi")[..3], ["事", "是", "时"]);
    for _ in 0..3 {
        pick(&e, "shi", "时");
    }
    assert_eq!(texts(&e, "shi")[..3], ["时", "事", "是"]);
    // 单个声母也按用户的选择排
    pick(&e, "s", "时");
    assert_eq!(texts(&e, "s")[0], "时");
}

#[test]
fn exact_word_regains_first_place_from_a_frequently_used_completion() {
    let e = engine();
    // 「候选窗」在别处用得多（打全拼、整句），词热度远高于「候选」
    for _ in 0..12 {
        pick(&e, "houxuanchuang", "候选窗");
    }
    assert_eq!(texts(&e, "houxuan")[0], "候选窗");
    pick(&e, "houxuan", "候选");
    let result = texts(&e, "houxuan");
    assert_eq!(result[0], "候选");
    assert!(result.contains(&"候选窗".to_string()), "补全仍可选");
    // 全拼打的输入码不受影响
    assert_eq!(texts(&e, "houxuanchuang")[0], "候选窗");
}

#[test]
fn choices_survive_restart_backup_and_can_be_forgotten() {
    let e = engine();
    pick(&e, "shi", "时");
    pick(&e, "shi", "时");
    let dir = std::path::Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("../_temp/code-choice-tests")
        .join(std::process::id().to_string());
    std::fs::create_dir_all(&dir).unwrap();
    let history = dir.join("history.tsv");
    e.save_history(&history).unwrap();
    let restarted = engine();
    restarted.load_history(&history).unwrap();
    assert_eq!(texts(&restarted, "shi")[0], "时");

    let imported = engine();
    imported
        .import_learning(&e.export_learning().unwrap())
        .unwrap();
    assert_eq!(texts(&imported, "shi")[0], "时");
    // 旧备份没有输入码记录也能导入
    let mut old: serde_json::Value = serde_json::from_str(&e.export_learning().unwrap()).unwrap();
    old.as_object_mut().unwrap().remove("codes");
    engine().import_learning(&old.to_string()).unwrap();

    assert!(e.forget_word("时"));
    assert_eq!(texts(&e, "shi")[0], "是");
    std::fs::remove_dir_all(&dir).unwrap();
}

#[test]
fn shuangpin_and_full_pinyin_choices_are_separate() {
    let mut e = engine();
    pick(&e, "shi", "时");
    pick(&e, "shi", "时");
    e.set_shuangpin(true);
    e.set_shuangpin_scheme(wowtype_core::shuangpin::Scheme::Xiaohe);
    assert_eq!(
        texts(&e, "ui")[0],
        "是",
        "小鹤 ui 是 shi，但全拼的记录不搬过来"
    );
}

#[derive(Default)]
struct Fixed {
    query: Mutex<Option<Query>>,
}

impl Backend for Fixed {
    fn submit(&self, q: Query) {
        *self.query.lock().unwrap() = Some(q);
    }
    fn answer(&self, key: &str) -> Option<Answer> {
        Some(Answer {
            key: key.into(),
            text: "后选".into(),
            pinyin: "hou xuan".into(),
            words: vec![("后选".into(), "hou xuan".into())],
            uncertain: Vec::new(),
        })
    }
}

#[test]
fn enhancement_does_not_replace_a_first_choice_learned_for_this_input() {
    let e = engine();
    let backend = Arc::new(Fixed::default());
    e.set_enhancement(Some(backend.clone()));
    let typed = |s: &mut Session| {
        for c in "houxuan".chars() {
            s.key(&Key::char(c));
        }
    };
    // 没学过时模型结果照常提为首选
    let mut s = Session::with_engine(&e);
    typed(&mut s);
    assert!(s.refresh_enhancement());
    assert_eq!(s.candidates()[0].text, "后选");
    s.key(&Key::press(wowtype_core::session::keysym::ESCAPE));
    pick(&e, "houxuan", "候选");
    pick(&e, "houxuan", "候选");
    let mut s = Session::with_engine(&e);
    typed(&mut s);
    assert!(!s.refresh_enhancement());
    assert_eq!(s.candidates()[0].text, "候选");
}
