//! 用真实按键、候选和下一次空格上屏的结果检查学习撤销。
use super::*;

const WORDS: &str = "pin\t拼\t900\npin\t频\t500\nce shi\t测试\t1000\nce shi\t侧视\t500\n";

fn type_keys(editor: &Editor, keys: &ITfKeyEventSink, input: &[u8]) {
    for &vk in input {
        let key = WPARAM(vk as usize);
        unsafe {
            assert!(keys
                .OnTestKeyDown(&editor.context, key, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, key, LPARAM(0))
                .unwrap()
                .as_bool());
        }
    }
}

fn backspace(editor: &Editor, keys: &ITfKeyEventSink, edit: impl FnOnce(), release: bool) {
    unsafe {
        let key = WPARAM(8);
        assert!(!keys
            .OnTestKeyDown(&editor.context, key, LPARAM(0))
            .unwrap()
            .as_bool());
        edit();
        if release {
            assert!(!keys
                .OnTestKeyUp(&editor.context, key, LPARAM(0))
                .unwrap()
                .as_bool());
        }
    }
}

#[test]
fn deleted_first_character_does_not_become_the_default() {
    for (transitory, release) in [(false, true), (true, true), (false, false)] {
        in_editor(|editor, state, keys| {
            use_test_lexicon(&state, WORDS);
            editor.store.transitory.set(transitory);
            type_keys(editor, &keys, b"PIN2");
            assert_eq!(*editor.store.text.borrow(), wide("频"));
            if transitory {
                // Chromium 等宿主在提交结束后自行更新网页光标。
                editor.store.move_caret(1);
            }
            backspace(
                editor,
                &keys,
                || editor.store.app_replace(0, 1, ""),
                release,
            );
            type_keys(editor, &keys, b"PIN ");
            assert_eq!(
                *editor.store.text.borrow(),
                wide("拼"),
                "transitory={transitory}, release={release}"
            );
        });
    }
}

#[test]
fn direct_key_down_without_preview_or_release_confirms_before_the_next_key() {
    in_editor(|editor, state, keys| unsafe {
        use_test_lexicon(&state, WORDS);
        let down = |vk: u8| {
            keys.OnKeyDown(&editor.context, WPARAM(vk as usize), LPARAM(0))
                .unwrap()
                .as_bool()
        };
        assert!(b"PIN2".iter().copied().all(down));
        assert_eq!(*editor.store.text.borrow(), wide("频"));
        assert!(!down(8));
        editor.store.app_replace(0, 1, "");
        assert!(b"PIN ".iter().copied().all(down));
        assert_eq!(*editor.store.text.borrow(), wide("拼"));
    });
}

#[test]
fn backspace_checks_the_app_document_instead_of_the_temporary_composition() {
    for imm in [false, true] {
        in_editor(|editor, state, keys| unsafe {
            use_test_lexicon(&state, WORDS);
            editor.store.transitory.set(true);
            editor.store.commit_only.set(true);
            let _host = imm.then(|| Imm32Host::new(editor, true));
            let parent = (!imm).then(|| ParentDocument::new(editor, false, "前文"));
            editor.store.app_text.borrow_mut().extend(wide("前文"));
            type_keys(editor, &keys, b"CESHI2");
            assert_eq!(*editor.store.app_text.borrow(), wide("前文侧视"));
            if let Some(parent) = &parent {
                parent._store.app_insert("侧视");
            }
            backspace(
                editor,
                &keys,
                || {
                    editor.store.app_text.borrow_mut().pop();
                    if let Some(parent) = &parent {
                        parent._store.app_replace(3, 4, "");
                    }
                },
                true,
            );
            type_keys(editor, &keys, b"CESHI ");
            assert_eq!(
                *editor.store.app_text.borrow(),
                wide("前文侧测试"),
                "imm={imm}"
            );
        });
    }
}

#[test]
fn deleting_an_earlier_copy_in_the_app_document_keeps_the_new_choice() {
    for imm in [false, true] {
        in_editor(|editor, state, keys| unsafe {
            use_test_lexicon(&state, WORDS);
            editor.store.transitory.set(true);
            editor.store.commit_only.set(true);
            let _host = imm.then(|| Imm32Host::new(editor, true));
            let parent = (!imm).then(|| ParentDocument::new(editor, false, "频前文"));
            editor.store.app_text.borrow_mut().extend(wide("频前文"));
            type_keys(editor, &keys, b"PIN2");
            assert_eq!(*editor.store.app_text.borrow(), wide("频前文频"));
            if let Some(parent) = &parent {
                parent._store.app_insert("频");
                parent._store.move_caret(1);
            }
            editor.store.app_selection.set(Some((1, 1)));
            backspace(
                editor,
                &keys,
                || {
                    if let Some(parent) = &parent {
                        parent._store.app_replace(0, 1, "");
                    }
                    editor.store.app_text.borrow_mut().remove(0);
                    editor.store.app_selection.set(Some((0, 0)));
                },
                true,
            );
            type_keys(editor, &keys, b"PIN ");
            assert_eq!(
                *editor.store.app_text.borrow(),
                wide("频前文频"),
                "imm={imm}"
            );
        });
    }
}

#[test]
fn repeated_space_mistakes_do_not_outweigh_a_single_correction() {
    in_editor(|editor, state, keys| {
        use_test_lexicon(&state, WORDS);
        for _ in 0..2 {
            type_keys(editor, &keys, b"PIN ");
            assert_eq!(*editor.store.text.borrow(), wide("拼"));
            backspace(editor, &keys, || editor.store.app_replace(0, 1, ""), true);
        }
        type_keys(editor, &keys, b"PIN2PIN ");
        assert_eq!(*editor.store.text.borrow(), wide("频频"));
    });
}

#[test]
fn repeated_text_checks_the_caret_and_preserves_the_rest_of_the_line() {
    for (temporary, moved) in [(false, false), (false, true), (true, false), (true, true)] {
        in_editor(|editor, state, keys| {
            use_test_lexicon(&state, WORDS);
            editor.store.transitory.set(temporary);
            editor.store.firefox_text_store.set(true);
            let prefix = "频".repeat(25);
            editor.store.app_insert(&format!("{prefix}后文"));
            editor.store.move_caret(25);
            type_keys(editor, &keys, b"PIN2");
            assert_eq!(
                *editor.store.text.borrow(),
                wide(&format!("{prefix}频后文"))
            );
            let at = if moved { 23 } else { 26 };
            if moved {
                editor.store.move_caret(at);
            }
            backspace(
                editor,
                &keys,
                || editor.store.app_replace(at - 1, at, ""),
                true,
            );
            editor.store.move_caret(25);
            type_keys(editor, &keys, b"PIN ");
            let expected = if moved { "频" } else { "拼" };
            assert_eq!(
                *editor.store.text.borrow(),
                wide(&format!("{prefix}{expected}后文")),
                "temporary={temporary}, moved={moved}"
            );
        });
    }
}

#[test]
fn moving_left_in_a_run_of_identical_characters_is_not_deletion() {
    in_editor(|editor, state, keys| {
        use_test_lexicon(&state, WORDS);
        let rest = "频".repeat(25);
        editor.store.app_insert(&rest);
        editor.store.move_caret(0);
        type_keys(editor, &keys, b"PIN2");
        backspace(editor, &keys, || editor.store.move_caret(0), true);
        type_keys(editor, &keys, b"PIN ");
        assert_eq!(*editor.store.text.borrow(), wide(&format!("频频{rest}")));
    });
}

#[test]
fn imm32_without_document_text_keeps_the_choice() {
    in_editor(|editor, state, keys| unsafe {
        let _host = Imm32Host::new(editor, false);
        use_test_lexicon(&state, WORDS);
        type_keys(editor, &keys, b"PIN2");
        assert_eq!(*editor.store.app_text.borrow(), wide("频"));
        backspace(
            editor,
            &keys,
            || editor.store.app_text.borrow_mut().clear(),
            true,
        );
        type_keys(editor, &keys, b"PIN ");
        assert_eq!(*editor.store.app_text.borrow(), wide("频"));
    });
}

#[test]
fn a_backspace_without_verified_deletion_must_keep_the_choice() {
    for case in [
        "ignored",
        "moved",
        "selected",
        "unreadable",
        "enter",
        "blur",
        "thread",
    ] {
        in_editor(|editor, state, keys| {
            use_test_lexicon(&state, WORDS);
            editor.store.app_insert("前");
            type_keys(editor, &keys, b"PIN2");
            assert_eq!(*editor.store.text.borrow(), wide("前频"));
            match case {
                "selected" => editor.store.select(1, 2),
                "unreadable" => editor.store.deny_read.set(true),
                "blur" => unsafe {
                    keys.OnSetFocus(false.into()).unwrap();
                    keys.OnSetFocus(true.into()).unwrap();
                },
                "thread" => unsafe {
                    let thread: ITfThreadFocusSink = keys.cast().unwrap();
                    thread.OnKillThreadFocus().unwrap();
                    thread.OnSetThreadFocus().unwrap();
                },
                "enter" => unsafe {
                    assert!(!keys
                        .OnTestKeyDown(&editor.context, WPARAM(13), LPARAM(0))
                        .unwrap()
                        .as_bool());
                },
                _ => {}
            }
            backspace(
                editor,
                &keys,
                || match case {
                    "ignored" => {}
                    "moved" => editor.store.move_caret(1),
                    _ => editor.store.app_replace(1, 2, ""),
                },
                true,
            );
            editor.store.deny_read.set(false);
            let end = editor.store.text.borrow().len() as i32;
            editor.store.move_caret(end);
            type_keys(editor, &keys, b"PIN ");
            assert!(editor.store.text.borrow().ends_with(&wide("频")), "{case}");
        });
    }
}
