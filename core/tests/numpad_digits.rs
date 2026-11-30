//! 小键盘数字当正文：开关打开后，打字途中按小键盘数字进入输入串，不再选词；
//! 主键盘数字照常选词（zhe100nianlishi -> 这100年历史，外壳再按设置在汉字和数字之间补空格）。
use std::sync::Arc;

use wowtype_core::session::{keysym, Config, Key, Session};
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

const WORDS: &str = "zhe\t这\t9502312\nzhe\t着\t5000000\nnian\t年\t5000000\nnian\t念\t300000\n\
li shi\t历史\t2000000\nli\t里\t3000000\nshi\t是\t9000000\nge\t个\t6342862\nren\t人\t5000000\n";

fn engine() -> Engine {
    Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str(WORDS).unwrap()),
        Arc::new(BigramLm::default()),
    )
}

fn session(engine: &Engine, numpad_digits: bool) -> Session<'_> {
    let mut session = Session::with_engine(engine);
    session.configure(Config {
        numpad_digits,
        ..Config::default()
    });
    session
}

/// 字母照常打，数字用小键盘打。
fn type_numpad(session: &mut Session, keys: &str) {
    for c in keys.chars() {
        let key = match c.to_digit(10) {
            Some(d) => Key::press(keysym::KP_0 + d),
            None => Key::char(c),
        };
        assert!(session.key(&key).handled, "{c} 应被输入法处理");
    }
}

#[test]
fn numpad_digits_join_the_pinyin_and_the_sentence_keeps_them() {
    let e = engine();
    let mut s = session(&e, true);
    type_numpad(&mut s, "zhe100nianlishi");
    assert_eq!(s.remaining(), "zhe100nianlishi", "小键盘数字不选词");
    assert_eq!(s.candidates()[0].text, "这100年历史");
    assert_eq!(s.choose(0).commit.as_deref(), Some("这100年历史"));
}

#[test]
fn the_first_word_can_be_chosen_and_the_digits_lead_the_rest() {
    let e = engine();
    let mut s = session(&e, true);
    type_numpad(&mut s, "zhe100nian");
    let at = s
        .candidates()
        .iter()
        .position(|c| c.text == "这" && c.consumed == 3)
        .expect("第一段可以单独选");
    assert_eq!(s.choose(at).commit, None);
    assert_eq!(s.remaining(), "100nian");
    assert_eq!(s.candidates()[0].text, "100年");
    assert_eq!(s.choose(0).commit.as_deref(), Some("这100年"));
}

#[test]
fn main_row_digits_still_choose_candidates() {
    let e = engine();
    let mut s = session(&e, true);
    type_numpad(&mut s, "zhe");
    assert_eq!(s.key(&Key::char('1')).commit.as_deref(), Some("这"));
}

#[test]
fn numpad_digits_choose_candidates_when_the_switch_is_off() {
    let e = engine();
    assert!(!Config::default().numpad_digits, "默认关闭");
    let mut s = session(&e, false);
    type_numpad(&mut s, "zhe");
    assert_eq!(
        s.key(&Key::press(keysym::KP_0 + 1)).commit.as_deref(),
        Some("这")
    );
}

#[test]
fn numpad_digits_outside_composition_go_to_the_application() {
    let e = engine();
    let mut s = session(&e, true);
    assert!(!s.key(&Key::press(keysym::KP_0 + 5)).handled);
    assert!(!s.composing());
}
