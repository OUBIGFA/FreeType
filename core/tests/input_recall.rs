//! Regression inputs from upstream reports, exercised through the real query and learning paths.
use std::sync::Arc;
use wowtype_core::shuangpin::Scheme;
use wowtype_core::syllable::fuzzy;
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

fn engine(words: &str) -> Engine {
    Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(words).unwrap()),
        Arc::new(BigramLm::default()),
    )
}

// Exact interjections and common abbreviated words coexist in the shipped dictionary.
// Leaving out the interjections would let the old empty-result fallback hide this bug.
const ABBREVIATION_WORDS: &str = "ng\t嗯\t2761977\nng\t㕶\t13\nhm\t噷\t13\nhng\t哼\t13\n\
na ge\t那个\t4612354\nna ge\t哪个\t954604\nhou mian\t后面\t4000000\nhao ma\t好吗\t2000000\n\
hen nan guo\t很难过\t100000\nni geng hao\t你更好\t100000\nhao\t好\t2000000\ne\t额\t300000\n\
shi\t是\t9000000\nshang hai\t上海\t3000000\nhua r\t花儿\t100000\n";

#[test]
fn known_consonant_only_syllables_keep_abbreviated_words_reachable() {
    let mut e = engine(ABBREVIATION_WORDS);
    e.set_max_candidates(100);
    for typo in [false, true] {
        e.set_typo_correction(typo);
        for (input, word, exact) in [
            ("ng", "那个", "嗯"),
            ("hm", "后面", "噷"),
            ("hng", "很难过", "哼"),
        ] {
            let found = e.input(input);
            assert!(
                found.iter().take(3).any(|c| c.text == word),
                "{input}, typo={typo}: {found:?}"
            );
            if input != "hng" {
                assert_eq!(found[0].text, word, "{input}, typo={typo}");
            }
            assert!(found.iter().any(|c| c.text == exact), "{input}: {found:?}");
            assert!(found.iter().filter(|c| c.text == word).count() == 1);
        }
        assert!(e.input("ng").iter().any(|c| c.text == "㕶"));
        for (input, word) in [("shi", "是"), ("shanghai", "上海"), ("huar", "花儿")] {
            assert_eq!(e.input(input)[0].text, word);
        }
    }
}

#[test]
fn interjection_paths_do_not_hide_mixed_or_delimited_abbreviations() {
    let mut e = engine(ABBREVIATION_WORDS);
    e.set_typo_correction(false);
    e.set_max_candidates(100);
    for (input, word) in [
        ("nge", "那个"),
        ("nghao", "你更好"),
        ("n'g", "那个"),
        ("h'm", "后面"),
    ] {
        let found = e.input(input);
        assert!(
            found
                .iter()
                .any(|c| c.text == word && c.consumed == input.len()),
            "{input}: {found:?}"
        );
    }
    // Rare exact entries cannot suppress a frequent two-syllable word either.
    let e = engine("ng\t㕶\t13\nna ge\t那个\t4612354\n");
    assert_eq!(e.input("ng")[0].text, "那个");
}

#[test]
fn ambiguous_abbreviation_choices_keep_exact_candidates_and_input_specific_learning() {
    use wowtype_core::session::{Key, Session};
    let e = engine(ABBREVIATION_WORDS);
    for word in ["哪个", "嗯", "哪个"] {
        let mut s = Session::with_engine(&e);
        for ch in "ng".chars() {
            s.key(&Key::char(ch));
        }
        let at = s.candidates().iter().position(|c| c.text == word).unwrap();
        assert_eq!(s.choose(at).commit.as_deref(), Some(word));
        assert_eq!(e.input("ng")[0].text, word);
    }
    // Selecting the abbreviated reading must not erase the exact interjection.
    assert!(e.input("ng").iter().any(|c| c.text == "嗯"));
    assert!(e.input("nage").iter().any(|c| c.text == "哪个"));
}

#[test]
fn learning_abbreviated_dictionary_words_saves_their_complete_readings() {
    use wowtype_core::session::{Key, Session};
    let e = engine(ABBREVIATION_WORDS);
    for (input, word, reading) in [
        ("ng", "哪个", "na ge"),
        ("hm", "后面", "hou mian"),
        ("shh", "上海", "shang hai"),
        ("nge", "那个", "na ge"),
    ] {
        for _ in 0..3 {
            let mut s = Session::with_engine(&e);
            for ch in input.chars() {
                s.key(&Key::char(ch));
            }
            let at = s.candidates().iter().position(|c| c.text == word).unwrap();
            assert_eq!(s.choose(at).commit.as_deref(), Some(word));
        }
        assert!(
            e.user_words()
                .iter()
                .any(|(p, w, _)| p == reading && w == word),
            "{input}: {:?}",
            e.user_words()
        );
    }
}

#[test]
fn disabling_abbreviation_fallback_keeps_exact_interjections() {
    let e = engine(ABBREVIATION_WORDS).with_config(wowtype_core::EngineConfig {
        jianpin_fallback: false,
        typo_correction: false,
        ..Default::default()
    });
    let found = e.input("ng");
    assert_eq!(found[0].text, "嗯");
    assert!(!found.iter().any(|c| c.text == "那个"));
}

#[test]
fn abbreviated_recall_does_not_remove_the_exact_reading_tail() {
    let mut words = String::from("na ge\t那个\t4612354\n");
    // More exact words than the beam can retain; later pages must still find them.
    for (index, word) in
        "嗯㕶啊阿呵嗄腌锕吖錒是时事市使十石世式师诗试史视士室食实识始示适势释氏饰拾逝誓侍"
            .chars()
            .enumerate()
    {
        words.push_str(&format!("ng\t{word}\t{}\n", 100 + index));
    }
    let mut e = engine(&words);
    e.set_typo_correction(false);
    e.set_max_candidates(100);
    let found = e.input("ng");
    for word in ["那个", "嗯", "㕶", "侍"] {
        assert!(
            found.iter().any(|c| c.text == word && c.consumed == 2),
            "{word}: {found:?}"
        );
    }
}

#[test]
fn rare_exact_words_remain_reachable_among_frequent_fuzzy_words_without_learning() {
    let mut words = String::from("shang ping\t上屏\t323\nshang pin\t商品\t489240\n");
    for i in 0..60 {
        words.push_str(&format!("shan pin\t近音{i}\t100000\n"));
    }
    let mut e = engine(&words);
    e.set_fuzzy(true);
    e.set_fuzzy_groups(0xffff);
    e.set_long_word_completion(true);
    let found = e.input("shangping");
    assert!(
        found.iter().take(5).any(|c| c.text == "上屏"),
        "首次输入的精确词不能被近音词挤掉：{found:?}"
    );
    assert!(e.user_words().is_empty());
}

#[test]
fn invalid_shuangpin_syllables_use_only_enabled_fuzzy_groups() {
    let mut e = engine("ding\t定\t50000\nting\t听\t50000\nzhong\t中\t40000\n");
    e.set_shuangpin(true);
    e.set_shuangpin_scheme(Scheme::Xiaohe);
    e.set_fuzzy(true);
    e.set_fuzzy_groups(fuzzy::IN);
    for (keys, word) in [
        ("db", "定"),
        ("tb", "听"),
        ("dk", "定"),
        ("tk", "听"),
        ("vs", "中"),
    ] {
        assert_eq!(e.input(keys)[0].text, word, "{keys}");
    }
    e.set_fuzzy_groups(fuzzy::AN);
    assert!(!e.input("db").iter().any(|c| c.text == "定"));
    e.set_fuzzy(false);
    assert!(!e.input("tb").iter().any(|c| c.text == "听"));
}

#[test]
fn all_shuangpin_layouts_decode_missing_in_syllables_without_changing_valid_pairs() {
    for (scheme, key) in [
        (Scheme::Ziranma, 'n'),
        (Scheme::Xiaohe, 'b'),
        (Scheme::Microsoft, 'n'),
        (Scheme::Sogou, 'n'),
        (Scheme::Abc, 'c'),
        (Scheme::Ziguang, 'y'),
        (Scheme::PinyinJiajia, 'l'),
    ] {
        let mut e = engine("ding\t定\t10000\nting\t听\t10000\n");
        e.set_shuangpin(true);
        e.set_shuangpin_scheme(scheme);
        e.set_fuzzy(true);
        e.set_fuzzy_groups(fuzzy::IN);
        for (initial, word) in [('d', "定"), ('t', "听")] {
            let input = format!("{initial}{key}");
            assert_eq!(e.input(&input)[0].text, word, "{scheme:?} {input}");
        }
    }
}

#[test]
fn an_unknown_erhua_completion_does_not_hide_a_known_mixed_word() {
    let words = "shu ru fa\t输入法\t50000\nshu\t书\t20000\nfa\t发\t20000\nshu e\t数额\t10000\nhua r\t花儿\t10000\nhao\t好\t20000\nhua rong fu\t华荣府\t10000\n";
    for typo in [false, true] {
        let mut e = engine(words);
        e.set_typo_correction(typo);
        assert_eq!(e.input("shurf")[0].text, "输入法", "typo={typo}");
        assert!(
            e.input("huarhao").iter().any(|c| c.text == "花儿好"),
            "valid medial erhua must remain"
        );
        assert!(e.input("huar").iter().any(|c| c.text == "花儿"));
        assert_eq!(e.input("shurufa")[0].text, "输入法");
    }
}

#[test]
fn known_erhua_completion_preserves_whole_mixed_words_and_legitimate_erhua() {
    let mut e = engine("shu ru fa\t输入法\t50000\nshu r\t数儿\t10000\nfa\t发\t20000\nhua r\t花儿\t10000\nhua rong fu\t华荣府\t50000\nhao\t好\t20000\n");
    for typo in [false, true] {
        e.set_typo_correction(typo);
        for (input, whole, erhua) in [("shurf", "输入法", "数儿发"), ("huarf", "华荣府", "花儿发")]
        {
            let found = e.input(input);
            assert_eq!(found[0].text, whole, "{input}, typo={typo}: {found:?}");
            assert!(
                found.iter().any(|c| c.text == erhua),
                "legitimate erhua + abbreviation remains reachable"
            );
        }
        assert_eq!(e.input("huarhao")[0].text, "花儿好");
        assert_eq!(e.input("huar")[0].text, "花儿");
    }
}

#[test]
fn invalid_full_fuzzy_spellings_compete_without_typo_correction() {
    let mut e = engine("shuang\t双\t100000\nzhuang\t装\t100000\nchuang\t床\t100000\nsuan ge\t算个\t10000\nzuan ge\t赚个\t10000\ncuan ge\t窜个\t10000\nshuang zi\t双子\t200000\n");
    e.set_fuzzy(true);
    e.set_fuzzy_groups(fuzzy::ZH | fuzzy::CH | fuzzy::SH);
    for typo in [false, true] {
        e.set_typo_correction(typo);
        for (input, word) in [
            ("suang", "双"),
            ("zuang", "装"),
            ("cuang", "床"),
            ("suangzi", "双子"),
        ] {
            let found = e.input(input);
            assert_eq!(found[0].text, word, "{input}, typo={typo}: {found:?}");
            assert_eq!(
                found[0].features.typo_count, 0.0,
                "enabled fuzzy reading is not a typo"
            );
        }
    }
    e.set_typo_correction(false);
    e.set_fuzzy_groups(fuzzy::NL);
    assert!(!e.input("suang").iter().any(|c| c.text == "双"));
}

#[test]
fn fuzzy_alias_does_not_chain_two_initial_or_final_changes() {
    let mut e = engine("lin\t林\t1000\nning\t宁\t100000\nleng\t冷\t1000\nlong\t龙\t100000\n");
    e.set_fuzzy(true);
    e.set_typo_correction(false);
    e.set_fuzzy_groups(fuzzy::RL | fuzzy::NL | fuzzy::IN | fuzzy::EN | fuzzy::ENG_ONG);
    let rin = e.input("rin");
    assert!(rin.iter().any(|c| c.text == "林"));
    assert!(
        !rin.iter().any(|c| c.text == "宁"),
        "r/l plus n/l must not become r/n"
    );
    let len = e.input("len");
    assert!(len.iter().any(|c| c.text == "冷"));
    assert!(
        !len.iter().any(|c| c.text == "龙" && c.consumed == 3),
        "en/eng plus eng/ong must not become en/ong: {len:?}"
    );
}

/// 按错一个键的常用词不能被「全拼夹声母」拼出来的冷僻组合挤出第一页。
#[test]
fn one_key_typo_of_a_common_word_beats_rare_mixed_abbreviations() {
    let input = |rare: u32, typo: bool, text: &str| -> Vec<String> {
        let mut e = engine(&format!(
            "wei xin\t微信\t518006\nwei xie ni\t威胁你\t{rare}\nwei xiao ni\t微笑你\t{rare}\n\
             wei xi nan\t为西南\t{rare}\nwei xin nv\t微信女\t{rare}\nwei\t为\t9000\n\
             bu shi\t不是\t9000000\nbu shi he\t不适合\t60000\nke yi\t可以\t14122519\n\
             ke yan\t科研\t200000\nyi xia\t一下\t8000000\n\
             yi ge\t一个\t21209365\nyi ge ge\t一个个\t219978\n"
        ));
        e.set_max_candidates(100);
        e.set_typo_correction(typo);
        e.input(text).into_iter().map(|c| c.text).collect()
    };
    // 常用得多：排第一，原来的首选紧跟其后。
    let plain = input(5000, false, "weixni");
    let found = input(5000, true, "weixni");
    assert_eq!(found[..2], ["微信".into(), plain[0].clone()], "{found:?}");
    // 差距不大：首选不动，纠错的词排第二。
    let plain = input(50_000, false, "weixni");
    let found = input(50_000, true, "weixni");
    assert_eq!(found[..2], [plain[0].clone(), "微信".into()], "{found:?}");
    // 「不是」打全后刚接上一个字母，是没打完，首选不跟着跳。
    assert_eq!(input(5000, true, "bushih")[0], "不适合");
    assert_eq!(input(5000, true, "yigge")[0], "一个个");
    // 打对的输入和正常简拼照旧。
    for (text, word) in [("weixin", "微信"), ("kyi", "可以"), ("yix", "一下")] {
        assert_eq!(input(5000, true, text)[0], word);
    }
}
