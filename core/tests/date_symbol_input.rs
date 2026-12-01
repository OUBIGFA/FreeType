//! 真会话回归：格式偏好跨日期保留；符号来自完整名称词库，保持普通词与预判语义。
use std::sync::Arc;
use wowtype_core::datetime::LocalTime;
use wowtype_core::lm::BigramLm;
use wowtype_core::session::{Key, Session};
use wowtype_core::{Engine, MemoryLexicon};

fn engine() -> Engine {
    Engine::new(Arc::new(MemoryLexicon::from_tsv_str(
        "ri qi\t日期\t1000\nda yu\t大于\t1000\nda yu hao\t大于号\t1000\nping fang mi\t平方米\t1000\nni hao\t你好\t1000\n"
    ).unwrap()), Arc::new(BigramLm::default()))
}
fn today() -> Option<LocalTime> {
    Some(LocalTime {
        year: 2026,
        month: 12,
        day: 1,
        hour: 9,
        minute: 5,
        second: 7,
        weekday: 2,
    })
}
fn tomorrow() -> Option<LocalTime> {
    Some(LocalTime {
        day: 2,
        weekday: 3,
        ..today().unwrap()
    })
}
fn enter(s: &mut Session, code: &str) {
    s.key(&Key::press(wowtype_core::session::keysym::ESCAPE));
    for c in code.chars() {
        s.key(&Key::char(c));
    }
}
fn choose(s: &mut Session, text: &str) {
    let index = s
        .candidates()
        .iter()
        .position(|c| c.text == text)
        .expect(text);
    assert_eq!(s.choose(index).commit.as_deref(), Some(text));
}

#[test]
fn date_format_learning_survives_day_change_and_export() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    s.set_clock(today);
    enter(&mut s, "rq");
    choose(&mut s, "2026/12/01");
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "2026/12/01");
    choose(&mut s, "2026/12/01");
    enter(&mut s, "rq");
    choose(&mut s, "2026-12-01");
    enter(&mut s, "rq");
    assert_eq!(
        s.candidates()[1].text,
        "2026/12/01",
        "次数多的格式先于最近一次所选"
    );
    let restored = engine();
    restored
        .import_learning(&e.export_learning().unwrap())
        .unwrap();
    let mut s = Session::with_engine(&restored);
    s.set_clock(tomorrow);
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "2026/12/02");
    assert!(restored.user_words().is_empty(), "日期正文不进普通词库");
}

#[test]
fn dictionary_symbol_names_and_aliases_work_without_emoji() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    let mut config = *s.config();
    config.emoji_suggest = false;
    s.configure(config);
    for (code, expected) in [
        ("dayu", ">"),
        ("dayuhao", ">"),
        ("dayufuhao", ">"),
        ("dayudengyufuhao", "≥"),
        ("pingfangmi", "m²"),
        ("pingfangmi", "㎡"),
        ("jifen", "∫"),
        ("alpha", "α"),
        ("banquan", "©"),
    ] {
        enter(&mut s, code);
        assert!(
            s.candidates().iter().any(|c| c.text == expected),
            "{code} 缺少 {expected}"
        );
        choose(&mut s, expected);
    }
    assert!(e.user_words().is_empty());
    enter(&mut s, "dayu");
    assert_eq!(s.candidates()[0].text, "大于");
    enter(&mut s, "day");
    assert!(
        !s.candidates().iter().any(|c| c.text == ">"),
        "普通输入不按符号名称前缀匹配"
    );
}

#[test]
fn custom_dates_validate_deduplicate_and_obey_configured_order() {
    use wowtype_core::datetime::{format_date, validate_date_formats};
    assert_eq!(
        format_date("%d/%m/%Y %H:%M 星期{星期}", &today().unwrap()).unwrap(),
        "01/12/2026 09:05 星期二"
    );
    assert_eq!(
        format_date("%-m月%-d日 %%", &today().unwrap()).unwrap(),
        "12月1日 %"
    );
    for invalid in ["%Q", "%", "%n", "%t", "%Z", "", "坏\n格式"] {
        assert!(
            format_date(invalid, &today().unwrap()).is_err(),
            "{invalid}"
        );
    }
    assert!(validate_date_formats(&[]).is_err());
    let e = engine();
    e.set_date_formats(&["%d/%m/%Y".into(), "%Y-%m-%d".into(), "%Y-%-m-%d".into()])
        .unwrap();
    let mut s = Session::with_engine(&e);
    s.set_clock(today);
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "01/12/2026");
    assert_eq!(
        s.candidates()
            .iter()
            .filter(|c| c.text == "2026-12-01")
            .count(),
        1
    );
    assert!(!s.candidates().iter().any(|c| c.text == "2026年12月1日"));
}

#[test]
fn date_preview_sensitive_input_and_undo_do_not_leave_preferences() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    s.set_clock(today);
    enter(&mut s, "rq");
    let mut preview = s.preview();
    choose(&mut preview, "2026/12/01");
    assert!(!preview.accept_preview());
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "2026年12月1日");
    choose(&mut s, "2026/12/01");
    assert!(s.has_commit_learning());
    assert!(s.undo_commit_learning());
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "2026年12月1日");
    s.set_no_learn(true);
    enter(&mut s, "rq");
    choose(&mut s, "2026/12/01");
    s.set_no_learn(false);
    enter(&mut s, "rq");
    assert_eq!(s.candidates()[1].text, "2026年12月1日");
}

#[test]
fn symbol_dictionary_works_in_all_double_pinyin_schemes_and_switches_off() {
    use wowtype_core::shuangpin::{encode, Scheme};
    for scheme in [
        Scheme::Xiaohe,
        Scheme::Ziranma,
        Scheme::Microsoft,
        Scheme::Sogou,
        Scheme::Abc,
        Scheme::Ziguang,
        Scheme::PinyinJiajia,
    ] {
        let mut e = engine();
        e.set_shuangpin(true);
        e.set_shuangpin_scheme(scheme);
        let code: String = ["da", "yu", "fu", "hao"]
            .iter()
            .flat_map(|s| encode(scheme, s)[0])
            .map(char::from)
            .collect();
        let mut s = Session::with_engine(&e);
        s.set_clock(today);
        enter(&mut s, "rq");
        assert!(s.candidates().iter().any(|c| c.text == "2026-12-01"));
        enter(&mut s, &code);
        assert!(
            s.candidates().iter().any(|c| c.text == ">"),
            "{scheme:?} {code}"
        );
        e.set_symbol_suggest(false);
        enter(&mut s, &code);
        assert!(!s.candidates().iter().any(|c| c.text == ">"));
    }
}
