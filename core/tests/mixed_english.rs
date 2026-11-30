//! 中英混输：一串字母里夹着英文词时，整句候选把英文词原样放进句子（zhegeideabucuo -> 这个idea不错）。
//! 词频取自默认词库的真实量级，`eng` 只用来把总词频垫到和完整词库同一数量级，英文词代价才可比。
use std::sync::Arc;

use wowtype_core::session::{Key, Session};
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

const WORDS: &str = "eng\t鞥\t9000000000\no\t哦\t2000000\nke\t可\t3000000\ngan jue\t感觉\t5000000\nde\t的\t452149407\nwo men\t我们\t26837971\nzhe ge\t这个\t18103219\n\
zhe\t这\t9502312\na\t啊\t7114768\nge\t个\t6342862\ngei\t给\t5533382\nwo\t我\t9000000\nmen\t们\t3000000\n\
bu\t不\t9000000\ncuo\t错\t900000\nbu cuo\t不错\t1187036\nhen\t很\t2528995\nhao\t好\t9000000\n\
hen hao\t很好\t3000000\nyong\t用\t3000000\nxie\t写\t1500000\ndai ma\t代码\t614521\nlai\t来\t3000000\n\
dao\t到\t3000000\nlai dao\t来到\t500000\nle\t了\t90000000\nqu\t去\t3000000\n";

fn engine(on: bool) -> Engine {
    let mut e = Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(WORDS).unwrap()),
        Arc::new(BigramLm::default()),
    );
    e.load_english_str("idea\nprompt\nPython\nParis\nwomen\nok\nGitHub\n");
    e.set_mixed_english(on);
    e
}

fn texts(e: &Engine, input: &str) -> Vec<String> {
    e.input(input).into_iter().map(|c| c.text).collect()
}

#[test]
fn english_word_inside_pinyin_becomes_part_of_the_sentence() {
    let e = engine(true);
    for (input, sentence) in [
        ("zhegeideabucuo", "这个idea不错"),
        ("zhegeprompthenhao", "这个prompt很好"),
        ("woyongpythonxiedaima", "我用Python写代码"),
        ("laidaoleparis", "来到了Paris"),
        // 白名单里的两字母英文停在末尾（o + k 像没打完的拼音）也照常认
        ("woganjuehenok", "我感觉很ok"),
    ] {
        let found = e.input(input);
        assert_eq!(found[0].text, sentence, "{input}: {:?}", texts(&e, input));
        assert_eq!(found[0].consumed, input.len(), "整句用完整个输入");
    }
}

#[test]
fn mixed_input_is_off_by_default_and_changes_nothing_when_off() {
    let mut e = engine(false);
    assert!(!e.config().mixed_english, "默认关闭");
    let off = texts(&e, "zhegeideabucuo");
    assert!(!off.iter().any(|t| t == "这个idea不错"), "{off:?}");
    e.set_mixed_english(true);
    e.set_mixed_english(false);
    assert_eq!(texts(&e, "zhegeideabucuo"), off);
}

#[test]
fn english_words_spelled_as_pinyin_keep_the_chinese_reading() {
    let e = engine(true);
    // women 本身是完整拼音：打全的中文词照旧第一，不出 women去
    let found = texts(&e, "womenqu");
    assert_eq!(found[0], "我们去", "{found:?}");
    assert!(!found.iter().any(|t| t.contains("women")), "{found:?}");
    // 纯中文输入不受影响
    assert_eq!(texts(&e, "zhegebucuo"), texts(&engine(false), "zhegebucuo"));
    // 整串就是英文词时仍由原有英文候选处理，不重复
    let whole = texts(&e, "prompt");
    assert_eq!(
        whole
            .iter()
            .filter(|t| t.eq_ignore_ascii_case("prompt"))
            .count(),
        1,
        "{whole:?}"
    );
}

#[test]
fn shuangpin_does_not_guess_english_inside_keys() {
    let mut e = engine(true);
    e.set_shuangpin(true);
    // 原样字母串本身含 idea，只看中英混排的整句
    let found = texts(&e, "zhegeideabucuo");
    assert!(
        !found.iter().any(|t| t.contains("idea") && !t.is_ascii()),
        "{found:?}"
    );
}

#[test]
fn choosing_the_mixed_sentence_commits_it_and_learns_it_for_the_same_input() {
    let e = engine(true);
    let mut session = Session::with_engine(&e);
    for c in "zhegeideabucuo".chars() {
        session.key(&Key::char(c));
    }
    let at = session
        .candidates()
        .iter()
        .position(|c| c.text == "这个idea不错")
        .unwrap();
    assert_eq!(session.choose(at).commit.as_deref(), Some("这个idea不错"));
    assert_eq!(e.history_count("这个idea不错"), 1);
}

/// 字母词（T恤、卡拉OK）是普通词，不靠中英混输开关：整串打出来有它，句子里也能组进去。
#[test]
fn letter_words_work_with_mixed_input_off() {
    // 字母词在默认词库里，读音列就是要打的字母串
    let letters = "txu\tT恤\t100000\nt xu shan\tT恤衫\t100000\nkalaok\t卡拉OK\t100000\n";
    let e = Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(&format!("{WORDS}{letters}")).unwrap()),
        Arc::new(BigramLm::default()),
    );
    assert!(!e.config().mixed_english);
    let alone = texts(&e, "txu");
    assert!(alone.iter().take(5).any(|t| t == "T恤"), "{alone:?}");
    let found = texts(&e, "zhegetxubucuo");
    assert_eq!(found[0], "这个T恤不错", "{found:?}");
    let found = texts(&e, "kalaok");
    assert!(found.iter().take(5).any(|t| t == "卡拉OK"), "{found:?}");
    assert!(texts(&e, "txushan").iter().take(5).any(|t| t == "T恤衫"));
}
