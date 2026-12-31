//! 成对标点：补全、跳过、延迟左移与快速连打。
use super::*;

fn press_opening(editor: &Editor, keys: &ITfKeyEventSink) {
    unsafe {
        assert!(keys
            .OnTestKeyDown(&editor.context, WPARAM(0xdb), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(keys
            .OnKeyDown(&editor.context, WPARAM(0xdb), LPARAM(0))
            .unwrap()
            .as_bool());
    }
}

#[test]
fn wrap_selection_preserves_text_and_places_caret_after_closing() {
    for transitory in [false, true] {
        in_editor(|editor, state, keys| {
            editor.store.transitory.set(transitory);
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_insert("前文\r\n😀字后");
            editor.store.select(1, 7);
            editor.store.composition_start.set(transitory.then_some(1));
            press_opening(editor, &keys);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前【文\r\n😀字】后"
            );
            let at = editor.store.selection.get();
            assert_eq!((at.acpStart, at.acpEnd), (9, 9));
            assert!(state.borrow().caret_move.is_none());
            assert!(state.borrow().pairs.is_empty());
            editor.store.app_insert("续");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前【文\r\n😀字】续后"
            );
        });
    }
}

#[test]
fn wrap_selection_uses_the_selected_range_in_a_chromium_text_store() {
    in_editor(|editor, state, keys| {
        editor.store.transitory.set(true);
        use_test_host(&state);
        enable_wrap_selection(&state);
        editor.store.app_insert("前文😀后");
        editor.store.select(1, 4);
        editor.store.composition_start.set(Some(1));
        press_opening(editor, &keys);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "前【文😀】后"
        );
        assert_eq!(editor.store.selection_sets.get(), 0);
        assert!(state.borrow().caret_move.is_none());
        assert!(state.borrow().pairs.is_empty());
    });
}

#[test]
fn wrap_selection_works_in_a_firefox_text_store_including_private_browsing() {
    for private_scope in [false, true] {
        in_editor(|editor, state, keys| {
            editor.store.transitory.set(false);
            editor.store.firefox_text_store.set(true);
            if private_scope {
                editor.store.scope.set(Some(IS_PRIVATE));
            }
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_insert("前文😀字后");
            editor.store.select(1, 5);
            press_opening(editor, &keys);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前【文😀字】后",
                "Firefox TSFTextStore 非临时文档应支持选区两端添加标点 (private={private_scope})"
            );
            let at = editor.store.selection.get();
            assert_eq!((at.acpStart, at.acpEnd), (7, 7));
            assert!(state.borrow().caret_move.is_none());
            assert!(state.borrow().pairs.is_empty());
            editor.store.app_insert("续");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前【文😀字】续后"
            );
        });
    }
}

#[test]
fn wrap_selection_in_firefox_text_store_does_not_overwrite_changed_text() {
    in_editor(|editor, state, keys| {
        editor.store.transitory.set(false);
        editor.store.firefox_text_store.set(true);
        use_test_host(&state);
        enable_wrap_selection(&state);
        editor.store.app_insert("原文");
        editor.store.select(0, 2);
        editor.store.deny_sync_write.set(true);
        editor.store.defer_write.set(true);
        press_opening(editor, &keys);
        editor.store.app_replace(0, 2, "新文");
        editor.store.select(0, 2);
        finish_deferred_write(editor);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "新文"
        );
        assert!(state.borrow().caret_move.is_none());
    });
}

#[test]
fn wrap_selection_uses_the_imm32_app_range_instead_of_the_empty_bridge() {
    in_editor(|editor, state, keys| unsafe {
        let _host = Imm32Host::new(editor, true);
        use_test_host(&state);
        enable_wrap_selection(&state);
        editor.store.app_text.replace(wide("前文😀后"));
        editor.store.app_selection.set(Some((1, 4)));
        press_opening(editor, &keys);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "前【文😀】后"
        );
        assert_eq!(editor.store.app_selection.get(), Some((6, 6)));
        assert!(editor.store.text.borrow().is_empty());
        assert!(state.borrow().caret_move.is_none());
        assert!(state.borrow().pairs.is_empty());
    });
}

#[test]
fn wrap_selection_handles_shift_quote_in_transitory_editors() {
    for imm32 in [false, true] {
        in_editor(|editor, state, keys| unsafe {
            let _host = imm32.then(|| Imm32Host::new(editor, true));
            use_test_host(&state);
            enable_wrap_selection(&state);
            if imm32 {
                editor.store.app_text.replace(wide("测试"));
                editor.store.app_selection.set(Some((0, 2)));
            } else {
                editor.store.transitory.set(true);
                editor.store.app_insert("测试");
                editor.store.select(0, 2);
                editor.store.composition_start.set(Some(0));
            }
            let mut pressed = [0; 256];
            pressed[0x10] = 0x80;
            let _keyboard = TestKeyboard::with_state(pressed);
            let quote = WPARAM(0xde);
            assert!(keys
                .OnTestKeyDown(&editor.context, quote, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, quote, LPARAM(0))
                .unwrap()
                .as_bool());
            let text = if imm32 {
                &editor.store.app_text
            } else {
                &editor.store.text
            };
            assert_eq!(String::from_utf16_lossy(&text.borrow()), "“测试”");
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn wrap_selection_does_not_overwrite_changed_transitory_text() {
    in_editor(|editor, state, keys| {
        editor.store.transitory.set(true);
        use_test_host(&state);
        enable_wrap_selection(&state);
        editor.store.app_insert("原文");
        editor.store.select(0, 2);
        editor.store.deny_sync_write.set(true);
        editor.store.defer_write.set(true);
        press_opening(editor, &keys);
        editor.store.app_replace(0, 2, "新文");
        editor.store.select(0, 2);
        finish_deferred_write(editor);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "新文"
        );
        assert!(state.borrow().caret_move.is_none());
    });
}

#[test]
fn wrap_selection_refuses_partial_or_ambiguous_imm32_text() {
    for (text, selection) in [
        (wide(&"文".repeat(1024)), (0, 1024)),
        (wide(&"文".repeat(1024)), (1, 1024)),
        (wide("前😀后"), (2, 3)),
        (wide("前\u{fffc}后"), (1, 2)),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_text.replace(text.clone());
            editor.store.app_selection.set(Some(selection));
            press_opening(editor, &keys);
            assert_eq!(*editor.store.app_text.borrow(), text);
            assert_eq!(editor.store.app_selection.get(), Some(selection));
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn wrap_selection_keeps_normal_imm32_pairing_at_an_empty_caret() {
    for answers in [true, false] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, answers);
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_text.replace(wide("前后"));
            editor.store.app_selection.set(Some((1, 1)));
            press_opening(editor, &keys);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.app_text.borrow()),
                "前【】后"
            );
            assert!(state.borrow().caret_move.is_some());
        });
    }
}

#[test]
fn wrap_selection_rechecks_imm32_text_and_range_after_a_delayed_lock() {
    for (initial, current, text, expected) in [
        ((0, 2), (0, 2), "原文新文", "【原文】新文"),
        ((0, 2), (0, 2), "改动新文", "改动新文"),
        ((0, 2), (2, 4), "原文原文", "原文原文"),
        ((0, 0), (0, 2), "原文新文", "原文新文"),
        ((0, 2), (0, 0), "原文新文", "原文新文"),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_text.replace(wide("原文新文"));
            editor.store.app_selection.set(Some(initial));
            editor.store.deny_sync_write.set(true);
            editor.store.defer_write.set(true);
            press_opening(editor, &keys);
            editor.store.app_selection.set(Some(current));
            editor.store.app_text.replace(wide(text));
            finish_deferred_write(editor);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.app_text.borrow()),
                expected
            );
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_pairs_reach_the_editor_even_when_the_temporary_document_keeps_writes() {
    for (wrap, start, end, expected) in [
        (false, 1, 1, "前【】测试后"),
        (true, 1, 1, "前【】测试后"),
        (true, 1, 3, "前【测试】后"),
        (true, 0, 4, "【前测试后】"),
        (false, 1, 3, "前【】后"),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            set_wrap_selection(&state, wrap);
            // Excel 接受临时文档的写入，并不保证把它转交给单元格。
            editor.store.commit_only.set(false);
            editor.store.app_text.replace(wide("前测试后"));
            editor.store.app_selection.set(Some((start, end)));
            let _edit = excel::test_edit(editor.store.window.get(), "前测试后", start, end);
            press_opening(editor, &keys);
            assert_eq!(*editor.store.app_text.borrow(), wide(expected));
            assert!(
                editor.store.text.borrow().is_empty(),
                "不能再写一次临时文档"
            );
            assert_eq!(state.borrow().caret_move.is_some(), start == end || !wrap);
        });
    }
}

#[test]
fn excel_wrap_writes_to_the_editor_when_the_sheet_accepts_but_keeps_tsf_writes() {
    for (transitory, vk, expected) in [
        (false, 0x39, "（什么意思）"),
        (false, 0xde, "“什么意思”"),
        (true, 0x39, "（什么意思）"),
        (true, 0xde, "“什么意思”"),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.transitory.set(transitory);
            // 编辑期间工作表的视图没有窗口，焦点仍在实际编辑器内。
            editor.store.fail_window.set(!transitory);
            editor.store.commit_only.set(false);
            editor.store.app_text.replace(wide("什么意思"));
            editor.store.app_selection.set(Some((0, 4)));
            let _edit = excel::test_edit(editor.store.window.get(), "什么意思", 0, 4);
            let mut keyboard = [0; 256];
            keyboard[0x10] = 0x80;
            keyboard[0xa0] = 0x80;
            let _shift = TestKeyboard::with_state(keyboard);
            assert!(keys
                .OnTestKeyDown(&editor.context, WPARAM(vk), LPARAM(1))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(vk), LPARAM(1))
                .unwrap()
                .as_bool());
            assert_eq!(*editor.store.app_text.borrow(), wide(expected));
            assert_eq!(editor.store.app_selection.get(), Some((6, 6)));
            assert!(editor.store.text.borrow().is_empty());
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_wrap_uses_full_formula_offsets_and_never_truncates_the_cell() {
    for (length, fits) in [(3004, true), (32765, true), (32766, false), (32767, false)] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            let prefix = "甲".repeat(length - 4);
            let text = format!("{prefix}测😀后");
            let window = editor.store.window.get();
            editor.store.app_text.replace(wide(&text));
            editor
                .store
                .app_selection
                .set(Some((length - 4, length - 1)));
            let _edit = excel::test_edit(window, &text, length - 4, length - 1);
            // Excel 的 IMR_DOCUMENTFEED 实测只返回 256 个单元，不能拿它定位末尾的选区。
            editor.store.fail_window.set(true);
            press_opening(editor, &keys);
            let expected = if fits {
                format!("{prefix}【测😀】后")
            } else {
                text
            };
            assert_eq!(*editor.store.app_text.borrow(), wide(&expected));
            assert!(editor.store.text.borrow().is_empty());
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_full_cell_rejects_pair_inserts_before_writing_to_the_editor() {
    for (start, end) in [(0, 0), (32_765, 32_767)] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            let text = "甲".repeat(32_767);
            let window = editor.store.window.get();
            editor.store.app_text.replace(wide(&text));
            editor.store.app_selection.set(Some((start, end)));
            let _edit = excel::test_edit(window, &text, start, end);
            press_opening(editor, &keys);
            assert_eq!(*editor.store.app_text.borrow(), wide(&text));
            assert_eq!(editor.store.app_selection.get(), Some((start, end)));
            assert!(editor.store.text.borrow().is_empty());
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_sends_multiline_and_long_selections_as_a_single_replacement() {
    for text in ["一\n二\t三".to_owned(), "文".repeat(1024)] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            let units = wide(&text);
            let len = units.len();
            editor.store.commit_only.set(false);
            editor.store.app_text.replace(units);
            editor.store.app_selection.set(Some((0, len)));
            editor.store.completed_writes.replace(Some(Vec::new()));
            let _edit = excel::test_edit(editor.store.window.get(), &text, 0, len);
            press_opening(editor, &keys);
            assert_eq!(*editor.store.app_text.borrow(), wide(&text));
            assert_eq!(
                editor.store.completed_writes.take().unwrap(),
                [(format!("【{text}】"), false)]
            );
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_keeps_the_move_when_shift_is_released_before_the_character_messages() {
    in_editor(|editor, state, keys| unsafe {
        let _host = Imm32Host::new(editor, true);
        use_test_host(&state);
        let _edit = excel::test_edit(editor.store.window.get(), "", 0, 0);
        press_opening(editor, &keys);
        assert!(state.borrow().caret_move.is_some());
        assert!(!keys
            .OnTestKeyUp(&editor.context, WPARAM(0x10), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(state.borrow().caret_move.is_some());
        assert!(!state.borrow().pair_delivery.sent);
    });
}

#[test]
fn excel_pair_does_not_follow_a_delayed_write_into_another_editor_or_caret() {
    for same_editor in [false, true] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            let window = editor.store.window.get();
            editor.store.app_text.replace(wide("前后"));
            let _initial = excel::test_edit(window, "前后", 1, 1);
            editor.store.deny_sync_write.set(true);
            editor.store.defer_write.set(true);
            press_opening(editor, &keys);
            let _live = if same_editor {
                excel::test_edit(window, "前后", 2, 2)
            } else {
                excel::test_edit(HWND::default(), "前后", 1, 1)
            };
            finish_deferred_write(editor);
            assert_eq!(*editor.store.app_text.borrow(), wide("前后"));
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_wrap_rechecks_the_editor_when_imm32_reports_no_selection() {
    for (start, end, text, expected) in [
        (1, 3, "前测试后", "前【测试】后"),
        (1, 3, "前修改后", "前修改后"),
        (0, 2, "前测试后", "前测试后"),
        (1, 1, "前测试后", "前测试后"),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            enable_wrap_selection(&state);
            let window = editor.store.window.get();
            editor.store.app_text.replace(wide("前测试后"));
            let _initial = excel::test_edit(window, "前测试后", 1, 3);
            editor.store.deny_sync_write.set(true);
            editor.store.defer_write.set(true);
            press_opening(editor, &keys);
            let _live = excel::test_edit(window, text, start, end);
            editor.store.app_text.replace(wide(text));
            editor.store.app_selection.set(Some((start, end)));
            finish_deferred_write(editor);
            assert_eq!(*editor.store.app_text.borrow(), wide(expected));
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn excel_only_keeps_a_pending_move_in_the_same_editor_with_the_same_pair() {
    for (same_window, text, keep) in [
        (true, "【】", true),
        (true, "【字", false),
        (false, "【】", false),
    ] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            let window = editor.store.window.get();
            let _initial = excel::test_edit(window, "", 0, 0);
            press_opening(editor, &keys);
            assert!(state.borrow().caret_move.is_some());
            let next = ParentDocument::new(editor, true, "");
            let live = if same_window { window } else { HWND::default() };
            let _live = excel::test_edit(live, text, 2, 2);
            editor.store.app_text.replace(wide(text));
            on_focus(&state, Some(&next.document));
            assert_eq!(state.borrow().caret_move.is_some(), keep);
            assert_eq!(state.borrow().excel_pair.is_some(), keep);
        });
    }
}

#[test]
fn excel_closing_depends_on_the_switch_and_verified_caret_even_after_tsf_empties() {
    for (enabled, moved) in [(false, false), (true, false), (true, true)] {
        in_editor(|editor, state, keys| unsafe {
            let _host = Imm32Host::new(editor, true);
            use_test_host(&state);
            let window = editor.store.window.get();
            let _initial = excel::test_edit(window, "", 0, 0);
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    commit: Some("【】".into()),
                    caret_back: 1,
                    pair_enabled: true,
                    pair_absorb_closing: enabled,
                    ..Frame::default()
                },
                true,
            );
            assert!(editor.store.text.borrow().is_empty());
            assert!(state.borrow().excel_pair.is_some());
            let caret = if moved { 1 } else { 2 };
            let _live = excel::test_edit(window, "【】", caret, caret);
            if moved {
                state.borrow_mut().pair_delivery.sent = true;
                assert!(pair::placement(&state) == pair::Placement::Inside);
                pair::finish(&state, true);
            }
            let closing = Key {
                keysym: b']' as u32,
                test: true,
                ..Default::default()
            };
            assert_eq!(
                verified_pair_key(&state, Some(&editor.context), closing).is_some(),
                enabled
            );
            if enabled {
                assert!(keys
                    .OnKeyDown(&editor.context, WPARAM(0xdd), LPARAM(0))
                    .unwrap()
                    .as_bool());
                assert!(verified_pair_key(&state, Some(&editor.context), closing).is_none());
                assert_eq!(*editor.store.app_text.borrow(), wide("【】"));
            }
            assert_eq!(state.borrow().caret_move.is_some(), !moved);
        });
    }
}

#[test]
fn wrap_selection_in_full_parent_skips_the_empty_transitory_document() {
    in_editor(|editor, state, keys| unsafe {
        editor.store.transitory.set(true);
        editor.store.commit_only.set(true);
        let parent = ParentDocument::new(editor, false, "正文");
        parent._store.select(0, 2);
        use_test_host(&state);
        enable_wrap_selection(&state);
        press_opening(editor, &keys);
        assert_eq!(
            String::from_utf16_lossy(&parent._store.text.borrow()),
            "【正文】"
        );
        assert!(editor.store.app_text.borrow().is_empty());
        assert!(state.borrow().caret_move.is_none());
    });
}

#[test]
fn wrap_selection_keeps_original_pair_behavior_when_disabled_or_empty() {
    for enabled in [false, true] {
        in_editor(|editor, state, keys| {
            use_test_host(&state);
            editor.store.app_insert("正文");
            if enabled {
                enable_wrap_selection(&state);
            } else {
                editor.store.select(0, 2);
            }
            press_opening(editor, &keys);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                if enabled { "正文【】" } else { "【】" }
            );
            assert!(state.borrow().caret_move.is_some());
            assert_eq!(state.borrow().pairs.len(), 1);
        });
    }
}

#[test]
fn wrap_selection_does_not_replay_or_leave_a_partial_pair() {
    for failure in [1, 3] {
        in_editor(|editor, state, keys| {
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_insert("前正文后");
            editor.store.select(1, 3);
            editor.store.fail_insert_at.set(Some(failure));
            press_opening(editor, &keys);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前正文后"
            );
            let at = editor.store.selection.get();
            assert_eq!((at.acpStart, at.acpEnd), (1, 3));
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn wrap_selection_protects_read_only_sensitive_and_disjoint_selections() {
    for condition in ["read-only", "sensitive", "multiple", "read denied"] {
        in_editor(|editor, state, keys| unsafe {
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_insert("原文新文");
            editor.store.select(0, 2);
            match condition {
                "read-only" => editor.store.read_only.set(true),
                "sensitive" => editor.store.scope.set(Some(IS_PASSWORD)),
                "multiple" => editor.store.extra_selection.set(Some(TS_SELECTION_ACP {
                    acpStart: 2,
                    acpEnd: 4,
                    ..Default::default()
                })),
                _ => editor.store.deny_read.set(true),
            }
            let handled = keys
                .OnKeyDown(&editor.context, WPARAM(0xdb), LPARAM(0))
                .unwrap()
                .as_bool();
            if condition == "sensitive" {
                assert!(!handled);
            }
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "原文新文",
                "{condition}"
            );
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn wrap_selection_can_insert_at_an_empty_caret_with_only_a_write_lock() {
    in_editor(|editor, state, keys| {
        use_test_host(&state);
        enable_wrap_selection(&state);
        editor.store.deny_read.set(true);
        press_opening(editor, &keys);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "【】"
        );
        assert!(state.borrow().caret_move.is_some());
    });
}

fn finish_deferred_write(editor: &Editor) {
    super::super::richedit_tests::pump();
    let pending = editor.store.pending_write.take().unwrap();
    editor.store.defer_write.set(false);
    editor.store.deny_sync_write.set(false);
    unsafe {
        editor
            .store
            .as_interface::<ITextStoreACP>()
            .RequestLock(pending)
            .unwrap()
            .ok()
            .unwrap();
    }
    super::super::richedit_tests::pump();
}

#[test]
fn wrap_selection_rechecks_the_exact_range_on_delayed_writes() {
    for (start, end, expected) in [
        (0, 2, "【原文】新文"),
        (2, 4, "原文新文"),
        (0, 0, "原文新文"),
    ] {
        in_editor(|editor, state, keys| {
            use_test_host(&state);
            enable_wrap_selection(&state);
            editor.store.app_insert("原文新文");
            editor.store.select(0, 2);
            editor.store.deny_sync_write.set(true);
            editor.store.defer_write.set(true);
            press_opening(editor, &keys);
            editor.store.select(start, end);
            finish_deferred_write(editor);
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                expected
            );
            assert!(state.borrow().caret_move.is_none());
        });
    }
}

#[test]
fn inline_commit_before_a_terminal_pair_finishes_preedit_before_inserting_the_word() {
    for (transient, suffix, split) in [
        (true, "", true),
        (true, "\n\n", true),
        (true, "乙", false),
        (true, "\n乙", false),
        (false, "", false),
    ] {
        in_editor(|editor, state, _| {
            editor.store.transitory.set(transient);
            editor.store.app_insert(&format!("甲{suffix}"));
            editor.store.move_caret(1);
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    handled: true,
                    commit: Some("「」".into()),
                    caret_back: 1,
                    pair_enabled: true,
                    ..Frame::default()
                },
                true,
            );
            editor.store.move_caret(2);
            pair::finish(&state, true);
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    handled: true,
                    preedit: "shen me".into(),
                    preedit_cursor: 7,
                    pair_enabled: true,
                    ..Frame::default()
                },
                true,
            );
            assert!(editor.store.composing.get());
            *editor.store.completed_writes.borrow_mut() = Some(Vec::new());
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    handled: true,
                    commit: Some("什么".into()),
                    candidates: vec!["意思".into()],
                    predict: true,
                    pair_enabled: true,
                    ..Frame::default()
                },
                true,
            );
            let writes = editor.store.completed_writes.borrow_mut().take().unwrap();
            let base = format!("甲「」{suffix}");
            assert_eq!(writes.iter().any(|(text, composing)| text == &base && !composing), split,
                "only a composing transient editor at its terminal closing mark needs separate host writes: {writes:?}");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                format!("甲「什么」{suffix}")
            );
            assert_eq!(editor.store.selection.get().acpStart, 4);
            assert!(state.borrow().predicting && !editor.store.composing.get());
            editor.store.app_insert("好");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                format!("甲「什么好」{suffix}")
            );
        });
    }
}

#[test]
fn paired_quote_survives_same_field_refocus_and_the_next_letter_preview() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        editor.store.transitory.set(true);
        editor.store.app_insert("前文后文");
        editor.store.move_caret(2);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                handled: true,
                commit: Some("“”".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        editor.store.move_caret(4);
        on_focus(&state, Some(&editor.document));
        assert!(
            state.borrow().caret_move.is_some(),
            "the same field did not lose focus"
        );
        assert!(sink
            .OnTestKeyDown(&editor.context, WPARAM(0x43), LPARAM(0))
            .unwrap()
            .as_bool());
        let pending = state
            .borrow_mut()
            .caret_move
            .take()
            .expect("a preview must not cancel the posted arrow");
        assert_eq!(
            pending.step(now_ms(), true, false),
            keys::CaretStep::Send(1)
        );
        editor
            .store
            .move_caret(editor.store.selection.get().acpStart - 1);
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0x43), LPARAM(0))
            .unwrap()
            .as_bool());
        for vk in [0x45, 0x53, 0x48, 0x49, 0x20] {
            assert!(sink
                .OnTestKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(sink
                .OnKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "前文“测试”后文"
        );
    });
}

#[test]
fn prepared_terminal_commit_survives_a_lock_refusal_without_writing_at_a_moved_caret() {
    in_editor(|editor, state, _| {
        editor.store.transitory.set(true);
        editor.store.app_insert("甲");
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("「」".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        editor.store.move_caret(2);
        pair::finish(&state, true);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                preedit: "shen me".into(),
                preedit_cursor: 7,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        let frame = Rc::new(Frame {
            handled: true,
            commit: Some("什么".into()),
            pair_enabled: true,
            ..Frame::default()
        });
        let pair = pair::prepare_commit(&state, &editor.context, &frame, editor.client).unwrap();
        editor.store.move_caret(0);
        editor.store.deny_next_write.set(true);
        pair::commit_prepared(&state, pair, frame, editor.client);
        assert!(!editor.store.deny_next_write.get());
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "甲「什么」"
        );
        assert_eq!(editor.store.selection.get().acpStart, 0);
    });
}

#[test]
fn terminal_pair_release_waits_if_the_text_store_still_places_the_caret_outside() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        editor.store.transitory.set(true);
        editor.store.app_insert("甲");
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("「」".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        editor.store.move_caret(3);
        assert!(sink
            .OnTestKeyDown(&editor.context, WPARAM(0x43), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0x43), LPARAM(0))
            .unwrap()
            .as_bool());
        state.borrow_mut().pair_delivery.sent = true;
        let release = || {
            let old = windows::Win32::UI::WindowsAndMessaging::SetMessageExtraInfo(LPARAM(
                keys::CARET_END_TAG as isize,
            ));
            let result = sink.OnTestKeyUp(&editor.context, WPARAM(0x25), LPARAM(0));
            windows::Win32::UI::WindowsAndMessaging::SetMessageExtraInfo(old);
            assert!(!result.unwrap().as_bool());
        };
        release();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "甲「」",
            "KeyUp is not a renderer acknowledgement"
        );
        editor.store.move_caret(2);
        release();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "甲「c」"
        );
    });
}

#[test]
fn fast_typing_cannot_write_preedit_or_commit_ahead_of_the_pair_arrow() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        editor.store.transitory.set(true);
        editor.store.app_insert("前文后文");
        editor.store.move_caret(2);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("“”".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        editor.store.move_caret(4);
        for vk in [0x43, 0x45, 0x53, 0x48, 0x49, 0x20] {
            assert!(sink
                .OnTestKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(sink
                .OnKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "前文“”后文",
                "the renderer has not received Left yet"
            );
            if vk == 0x43 {
                assert!(
                    state.borrow().window.as_ref().unwrap().visible(),
                    "candidates must not wait for Left"
                );
            }
        }
        editor.store.move_caret(3);
        assert!(
            pair::placement(&state) == pair::Placement::Inside,
            "a renderer that omits KeyUp can acknowledge through its actual caret"
        );
        state.borrow_mut().pair_delivery.sent = true;
        let previous = windows::Win32::UI::WindowsAndMessaging::SetMessageExtraInfo(LPARAM(
            keys::CARET_END_TAG as isize,
        ));
        let released = sink.OnTestKeyUp(&editor.context, WPARAM(0x25), LPARAM(0));
        windows::Win32::UI::WindowsAndMessaging::SetMessageExtraInfo(previous);
        assert!(!released.unwrap().as_bool());
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "前文“测试”后文"
        );
    });
}

#[test]
fn pending_pair_movement_never_follows_navigation_or_a_lost_thread() {
    in_editor(|editor, state, sink| unsafe {
        for leave in [false, true] {
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    handled: true,
                    commit: Some("（）".into()),
                    caret_back: 1,
                    pair_enabled: true,
                    ..Frame::default()
                },
                true,
            );
            assert!(state.borrow().caret_move.is_some());
            if leave {
                sink.OnSetFocus(false).unwrap();
            } else {
                note_key_down(&state, WPARAM(0x23), LPARAM(0));
            }
            assert!(
                state.borrow().caret_move.is_none(),
                "no arrow may land at a different caret"
            );
        }
    });
}

#[test]
fn deferred_pair_commit_survives_a_host_that_refuses_synchronous_writes() {
    use windows::Win32::UI::WindowsAndMessaging::{DispatchMessageW, PeekMessageW, MSG, PM_REMOVE};
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("（）".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        for vk in [0x43, 0x45, 0x53, 0x48, 0x49, 0x20] {
            assert!(sink
                .OnTestKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(sink
                .OnKeyDown(&editor.context, WPARAM(vk), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        editor.store.move_caret(1);
        // Timer/KeyUp delivery is outside the synchronous OnKeyDown guarantee.
        editor.store.deny_sync_write.set(true);
        pair::finish(&state, true);
        let mut message = MSG::default();
        while PeekMessageW(&mut message, None, 0, 0, PM_REMOVE).as_bool() {
            DispatchMessageW(&message);
        }
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "（测试）",
            "already accepted keys must not disappear when the host requires asynchronous delivery"
        );
    });
}

#[test]
fn passed_through_typing_cancels_the_pending_pair_arrow() {
    for preview in [true, false] {
        in_editor(|editor, state, sink| unsafe {
            use_test_host(&state);
            apply(
                &state,
                Some(&editor.context),
                Frame {
                    commit: Some("（）".into()),
                    caret_back: 1,
                    pair_enabled: true,
                    ..Frame::default()
                },
                true,
            );
            assert!(state.borrow().caret_move.is_some());
            let handled = if preview {
                sink.OnTestKeyDown(&editor.context, WPARAM(0x31), LPARAM(0))
            } else {
                sink.OnKeyDown(&editor.context, WPARAM(0x31), LPARAM(0))
            };
            assert!(
                !handled.unwrap().as_bool(),
                "a plain digit outside composition belongs to the application"
            );
            editor.store.app_insert("1");
            assert!(
                state.borrow().caret_move.is_none(),
                "a delayed Left must not move the caret after passed-through text"
            );
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "（）1"
            );
        });
    }
}

/// Issue #13：习惯连打左右两半的用户，在补全的左移键送达前就按下右半标点。
/// 这时光标还在补全的右标点后面：右键只被吞掉，不插入第二个右标点；
/// 待发的左移键照常保留，光标最后仍回到两半之间。同一次补全只吞一次右键。
#[test]
fn closing_key_before_the_pair_arrow_lands_keeps_a_single_closing_mark() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("【】".into()),
                caret_back: 1,
                pair_enabled: true,
                pair_absorb_closing: true,
                ..Frame::default()
            },
            true,
        );
        assert!(state.borrow().caret_move.is_some());
        assert_eq!(
            editor.store.selection.get().acpStart,
            2,
            "Left not delivered yet"
        );
        let tested = sink
            .OnTestKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap()
            .as_bool();
        let handled = sink
            .OnKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap()
            .as_bool();
        assert!(
            tested && handled,
            "the closing key must not reach the application"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "【】"
        );
        assert!(
            state.borrow().caret_move.is_some(),
            "the pending Left must still bring the caret between the halves"
        );
        let closing = Key {
            keysym: u32::from(b']'),
            ..Key::default()
        };
        assert!(
            verified_pair_key(&state, Some(&editor.context), closing).is_none(),
            "a second closing key is ordinary input"
        );
        // 左移键送达：光标回到两半之间，成对标点的位置仍在，之后的右键照常跳过。
        editor.store.move_caret(1);
        pair::finish(&state, true);
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap()
            .as_bool());
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "【】"
        );
        assert_eq!(editor.store.selection.get().acpStart, 2);
    });
}

/// 左移键已送达、光标在两半之间时，按右半标点只跳过已有的右标点。
#[test]
fn closing_key_inside_a_pair_skips_the_existing_closing_mark() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("【】".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        editor.store.move_caret(1);
        pair::finish(&state, true);
        assert!(sink
            .OnTestKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap()
            .as_bool());
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "【】"
        );
        assert_eq!(editor.store.selection.get().acpStart, 2);
    });
}

/// 「连打两半时不重复右标点」默认关闭：关闭时右键照常交给服务进程，不撤销待发的左移键。
#[test]
fn closing_key_before_the_pair_arrow_is_ordinary_input_when_the_switch_is_off() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        assert!(!freetype_protocol::Config::default().auto_pair_absorb_closing);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("【】".into()),
                caret_back: 1,
                pair_enabled: true,
                ..Frame::default()
            },
            true,
        );
        let _ = sink
            .OnTestKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap();
        let _ = sink
            .OnKeyDown(&editor.context, WPARAM(0xDD), LPARAM(0))
            .unwrap();
        assert!(
            state.borrow().caret_move.is_some(),
            "without the switch the pending Left stays scheduled"
        );
    });
}
