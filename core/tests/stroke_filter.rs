//! Candidate filtering must preserve the pinyin, learning and selection boundaries.
use std::sync::Arc;
use wowtype_core::session::{keysym, Key, Session};
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

fn engine() -> Engine {
    Engine::new(
        Arc::new(MemoryLexicon::from_tsv_str("shi\t是\t900000\nshi\t十\t80000\nshi\t时\t70000\nshi\t石\t60000\nshi\t使\t50000\nshi jie\t世界\t100000\njie\t界\t90000\n").unwrap()),
        Arc::new(BigramLm::default()),
    )
}
fn type_text(s: &mut Session<'_>, text: &str) {
    for ch in text.chars() {
        s.key(&Key::char(ch));
    }
}
fn words(s: &mut Session<'_>) -> Vec<String> {
    s.candidates().iter().map(|c| c.text.clone()).collect()
}

#[test]
fn filters_all_candidates_by_first_character_without_changing_pinyin() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    type_text(&mut s, "shi");
    let original = words(&mut s);
    assert!(s.key(&Key::char('`')).handled);
    type_text(&mut s, "h");
    assert_eq!(s.input(), "shi");
    let filtered = words(&mut s);
    assert!(filtered.contains(&"十".to_string()), "{filtered:?}");
    assert!(!filtered.contains(&"是".to_string()));
    assert_eq!(
        filtered,
        original
            .iter()
            .filter(|w| ["十", "石", "世界"].contains(&w.as_str()))
            .cloned()
            .collect::<Vec<_>>()
    );
    s.key(&Key::press(keysym::ESCAPE));
    assert_eq!(words(&mut s), original);
    assert_eq!(s.input(), "shi");
}

#[test]
fn backspace_empty_result_and_selection_keep_the_original_learning_code() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    type_text(&mut s, "shi`hhhhhhhh");
    assert!(words(&mut s).is_empty());
    assert!(s.key(&Key::press(keysym::SPACE)).commit.is_none());
    assert_eq!(s.input(), "shi");
    s.key(&Key::press(keysym::ESCAPE));
    type_text(&mut s, "`hp");
    assert_eq!(words(&mut s), ["石"]);
    s.key(&Key::press(keysym::BACKSPACE));
    assert!(words(&mut s).contains(&"十".into()));
    type_text(&mut s, "p");
    assert_eq!(
        s.key(&Key::press(keysym::SPACE)).commit.as_deref(),
        Some("石")
    );
    assert_eq!(e.input("shi")[0].text, "石");
    type_text(&mut s, "shi");
    assert!(words(&mut s).contains(&"是".into()));
}

#[test]
fn selecting_sentence_prefix_leaves_the_remaining_pinyin_unfiltered() {
    let e = engine();
    let mut s = Session::with_engine(&e);
    type_text(&mut s, "shijie`hp");
    let at = words(&mut s).iter().position(|s| s == "石").unwrap();
    assert!(s.choose(at).commit.is_none());
    assert!(words(&mut s).contains(&"界".into()));
    assert_eq!(
        s.key(&Key::press(keysym::SPACE)).commit.as_deref(),
        Some("石界")
    );
}
