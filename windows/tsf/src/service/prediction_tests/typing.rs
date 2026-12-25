//! 数字占键、Ctrl+空格、单按 Shift 与中英文间自动空格。
use super::*;

#[test]
fn queued_typing_does_not_overwrite_text_after_host_ends_composition() {
    // A delayed preedit, cancellation, or commit all belong to the old composition.
    for pending_key in [b'S', 0x1b, b' '] {
        for select_text in [false, true] {
            in_editor(|editor, state, keys| unsafe {
                use_test_host(&state);
                editor.store.app_insert("前文");
                for key in b"CE" {
                    assert!(keys
                        .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                        .unwrap()
                        .as_bool());
                }
                editor.store.deny_sync_write.set(true);
                editor.store.defer_write.set(true);
                assert!(keys
                    .OnKeyDown(&editor.context, WPARAM(pending_key as usize), LPARAM(0))
                    .unwrap()
                    .as_bool());
                super::super::richedit_tests::pump();
                let pending = editor.store.pending_write.take().expect("queued input");
                editor.store.defer_write.set(false);
                editor.store.deny_sync_write.set(false);
                let owner: ITfContextOwnerCompositionServices = editor.context.cast().unwrap();
                owner
                    .TerminateComposition(None::<&ITfCompositionView>)
                    .unwrap();
                let retained = String::from_utf16_lossy(&editor.store.text.borrow());
                if select_text {
                    // Host-side selection changes can arrive before the postponed lock.
                    editor.store.selection.set(TS_SELECTION_ACP {
                        acpStart: 0,
                        acpEnd: retained.encode_utf16().count() as i32,
                        ..Default::default()
                    });
                }
                let selection = editor.store.selection.get();
                editor
                    .store
                    .as_interface::<ITextStoreACP>()
                    .RequestLock(pending)
                    .unwrap()
                    .ok()
                    .unwrap();
                super::super::richedit_tests::pump();
                assert_eq!(
                    String::from_utf16_lossy(&editor.store.text.borrow()),
                    retained,
                    "a terminated composition must not be revived by its queued write"
                );
                assert!(state.borrow().composition.is_none());
                assert!(!state.borrow().window.as_ref().unwrap().visible());
                assert_eq!(editor.store.selection.get().acpStart, selection.acpStart);
                assert_eq!(editor.store.selection.get().acpEnd, selection.acpEnd);
                editor
                    .store
                    .move_caret(retained.encode_utf16().count() as i32);
                for key in b"CESHI " {
                    assert!(keys
                        .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                        .unwrap()
                        .as_bool());
                }
                assert_eq!(
                    String::from_utf16_lossy(&editor.store.text.borrow()),
                    format!("{retained} 测试"),
                    "new input must work with the normal automatic space after Latin text"
                );
            });
        }
    }
}

#[test]
fn queued_typing_keeps_commits_in_order_when_sync_writes_resume() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        editor.store.app_insert("前文");
        for key in b"CESHI" {
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        editor.store.deny_sync_write.set(true);
        editor.store.defer_write.set(true);
        assert!(keys
            .OnKeyDown(&editor.context, WPARAM(b' ' as usize), LPARAM(0))
            .unwrap()
            .as_bool());
        super::super::richedit_tests::pump();
        let pending = editor.store.pending_write.take().expect("queued commit");
        editor.store.defer_write.set(false);
        editor.store.deny_sync_write.set(false);
        for key in b"CESHI " {
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        editor
            .store
            .as_interface::<ITextStoreACP>()
            .RequestLock(pending)
            .unwrap()
            .ok()
            .unwrap();
        super::super::richedit_tests::pump();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "前文测试测试"
        );
        assert!(state.borrow().composition.is_none());
    });
}

#[test]
fn host_requiring_async_edits_receives_ordinary_typing_and_commit() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        editor.store.deny_sync_write.set(true);
        for key in b"CESHI " {
            assert!(keys
                .OnTestKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                .unwrap()
                .as_bool());
            super::super::richedit_tests::pump();
        }
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试",
            "an accepted key must survive a host that refuses synchronous writes"
        );
        assert!(state.borrow().composition.is_none());
    });
}

#[test]
fn asynchronous_typing_preserves_candidate_window_and_click_geometry() {
    let mut baseline = None;
    for deferred in [false, true] {
        in_editor(|editor, state, keys| unsafe {
            use_test_host(&state);
            editor.store.deny_sync_write.set(deferred);
            editor.store.extent.set(Some(RECT {
                left: 260,
                top: 160,
                right: 262,
                bottom: 182,
            }));
            let mut geometry = Vec::new();
            for key in b"CESHI" {
                assert!(keys
                    .OnTestKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                    .unwrap()
                    .as_bool());
                assert!(keys
                    .OnKeyDown(&editor.context, WPARAM(*key as usize), LPARAM(0))
                    .unwrap()
                    .as_bool());
                super::super::richedit_tests::pump();
                geometry.push(crate::ui::render_tests::candidate_geometry(
                    state.borrow().window.as_ref().unwrap(),
                ));
            }
            if let Some(expected) = &baseline {
                assert_eq!(
                    &geometry, expected,
                    "deferred edits must keep the same candidate rows and hit areas"
                );
            } else {
                baseline = Some(geometry);
            }
        });
    }
}

#[test]
fn delayed_typing_does_not_reopen_composition_after_focus_loss() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        editor.store.deny_sync_write.set(true);
        editor.store.defer_write.set(true);
        assert!(keys
            .OnKeyDown(&editor.context, WPARAM(b'C' as usize), LPARAM(0))
            .unwrap()
            .as_bool());
        super::super::richedit_tests::pump();
        let pending = editor
            .store
            .pending_write
            .take()
            .expect("host postponed the write");
        assert!(editor.store.text.borrow().is_empty());
        on_focus(&state, None);
        editor.store.defer_write.set(false);
        editor
            .store
            .as_interface::<ITextStoreACP>()
            .RequestLock(pending)
            .unwrap()
            .ok()
            .unwrap();
        super::super::richedit_tests::pump();
        assert!(editor.store.text.borrow().is_empty());
        assert!(state.borrow().composition.is_none());
        assert!(!state.borrow().window.as_ref().unwrap().visible());
    });
}

#[test]
fn host_error_after_a_completed_write_does_not_duplicate_the_commit() {
    in_editor(|editor, state, _| {
        editor.store.fail_completed_write.set(true);
        apply(
            &state,
            Some(&editor.context),
            Frame {
                commit: Some("测试".into()),
                ..Frame::default()
            },
            true,
        );
        super::super::richedit_tests::pump();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
    });
}

/// Only a lone Shift switches. Combinations the key sink never sees (a
/// system hotkey such as the Ctrl+Shift input language switch eats Ctrl;
/// Shift+click and Shift+wheel are mouse input) show in the key state while
/// Shift is held, or reach the thread's mouse hook. The private desktop has
/// no physical keyboard, so the test gives the key state the watch reads.
#[test]
fn shift_combinations_the_key_sink_never_sees_do_not_switch() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        let shift = WPARAM(0xa0);
        let tap = |during: &dyn Fn()| {
            // Shift itself always reaches the application.
            assert!(!keys
                .OnTestKeyDown(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(!keys
                .OnKeyDown(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            during();
            assert!(!keys
                .OnTestKeyUp(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(!keys
                .OnKeyUp(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(!state.borrow().shift_watch, "the watch ends with the press");
            state.borrow().mode
        };
        let start = state.borrow().mode;
        let switched = match start {
            Mode::Chinese => Mode::English,
            Mode::English => Mode::Chinese,
        };
        let shift_alone = |vk: u16| matches!(vk, 0x10 | 0xa0);
        assert_eq!(
            tap(&|| {
                watch_shift_with(&state, shift_alone);
                assert!(state.borrow().shift_watch, "a pending tap is watched");
            }),
            switched,
            "a lone Shift switches"
        );
        let ctrl_eaten = |vk: u16| matches!(vk, 0x10 | 0xa0 | 0x11 | 0xa2);
        assert_eq!(
            tap(&|| watch_shift_with(&state, ctrl_eaten)),
            switched,
            "Shift+Ctrl does not switch"
        );
        let space_eaten = |vk: u16| matches!(vk, 0x10 | 0xa0 | 0x20);
        assert_eq!(
            tap(&|| watch_shift_with(&state, space_eaten)),
            switched,
            "Shift+Space does not switch"
        );
        let mouse = Rc::downgrade(&state);
        assert_eq!(
            tap(&|| on_click(&mouse, Click::ShiftMouse)),
            switched,
            "Shift+click or Shift+wheel does not switch"
        );
        // Shift is up: a key pressed after the tap belongs to the next input.
        assert_eq!(
            tap(&|| watch_shift_with(&state, |vk| vk == 0x41)),
            start,
            "typing right after a lone Shift keeps its switch"
        );
    });
}

#[test]
fn shift_tap_survives_non_combo_and_pre_stuck_async_keys() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        let shift = WPARAM(0xa0);
        let start = state.borrow().mode;
        let toggled = |mode: Mode| match mode {
            Mode::Chinese => Mode::English,
            Mode::English => Mode::Chinese,
        };
        let tap_with = |at_down: &dyn Fn(u16) -> bool, during: &dyn Fn(u16) -> bool| {
            note_key_down_with(&state, shift, LPARAM(0), at_down);
            note_key_down_with(&state, shift, LPARAM(0), during);
            watch_shift_with(&state, during);
            assert!(!keys
                .OnTestKeyUp(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(!keys
                .OnKeyUp(&editor.context, shift, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(!state.borrow().shift_watch);
            state.borrow().mode
        };
        // 未分配/OEM/IME/媒体音量/手柄虚键常驻按下时，单按 Shift 照常切换
        let phantom = |vk: u16| matches!(vk, 0x10 | 0xa0 | 0x07 | 0x15 | 0xad | 0xc3 | 0xe8 | 0xfe);
        let after_phantom = tap_with(&phantom, &phantom);
        assert_eq!(
            after_phantom,
            toggled(start),
            "非组合虚键不应阻断单按 Shift"
        );

        // 按下 Shift 前已残留粘滞态的非修饰真实键（如鼠标侧键、F13、空格）不阻断单按 Shift
        let stuck = |vk: u16| matches!(vk, 0x10 | 0xa0 | 0x05 | 0x7c | 0x20);
        let after_stuck = tap_with(&stuck, &stuck);
        assert_eq!(
            after_stuck,
            toggled(after_phantom),
            "按下前已粘滞的非修饰键不应阻断单按 Shift"
        );

        // 即使存在粘滞键，Shift 按下后新按的其它真实键仍判定为组合键、不切换
        let stuck_plus_a = |vk: u16| stuck(vk) || vk == 0x41;
        assert_eq!(
            tap_with(&stuck, &stuck_plus_a),
            after_stuck,
            "Shift 按下后新按的真实键仍取消切换"
        );
        let stuck_plus_ctrl = |vk: u16| stuck(vk) || vk == 0x11;
        assert_eq!(
            tap_with(&stuck, &stuck_plus_ctrl),
            after_stuck,
            "Shift+Ctrl 仍取消切换"
        );

        // 按下 Shift 前已按着鼠标左键（拖选+Shift）仍判定为组合键、不切换
        let drag_shift = |vk: u16| matches!(vk, 0x10 | 0xa0 | 0x01);
        assert_eq!(
            tap_with(&drag_shift, &drag_shift),
            after_stuck,
            "按住鼠标左键拖选再按 Shift 不切换"
        );
    });
}

#[test]
fn ctrl_space_next_press_switches_even_when_the_host_omits_key_up() {
    in_editor(|editor, state, sink| unsafe {
        enable_ctrl_space(&state);
        let space = WPARAM(0x20);
        let mut previous = None;
        for expected in [Mode::English, Mode::Chinese, Mode::English, Mode::Chinese] {
            previous = Some(next_key_message(previous));
            let _pressed = TestKeyboard::ctrl_space();
            assert!(sink
                .OnTestKeyDown(&editor.context, space, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(sink
                .OnTestKeyDown(&editor.context, space, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(sink
                .OnKeyDown(&editor.context, space, LPARAM(0))
                .unwrap()
                .as_bool());
            assert_eq!(
                state.borrow().mode,
                expected,
                "a new press must not inherit the previous press's duplicate guard"
            );
            assert!(sink
                .OnKeyDown(&editor.context, space, LPARAM(0))
                .unwrap()
                .as_bool());
            assert_eq!(
                state.borrow().mode,
                expected,
                "duplicate callbacks must not switch back"
            );
            previous = Some(next_key_message(previous));
            assert!(sink
                .OnKeyDown(&editor.context, space, LPARAM(1 << 30))
                .unwrap()
                .as_bool());
            assert_eq!(
                state.borrow().mode,
                expected,
                "holding Space must not keep switching"
            );
        }
    });
}

#[test]
fn ctrl_space_system_toggle_reopens_the_keyboard_after_notification() {
    use windows::Win32::UI::WindowsAndMessaging::{DispatchMessageW, PeekMessageW, MSG, PM_REMOVE};
    // Inject only the physical Ctrl+Space observation: GetAsyncKeyState is unavailable
    // on a private desktop. The compartment notification, handler and server are real.
    #[implement(ITfCompartmentEventSink)]
    struct SystemCtrlSpace {
        state: Rc<RefCell<State>>,
        compartments: ITfCompartmentMgr,
    }
    impl ITfCompartmentEventSink_Impl for SystemCtrlSpace_Impl {
        fn OnChange(&self, _: *const GUID) -> Result<()> {
            if compartment_value(&self.compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)
                == Some(0)
            {
                system_toggle_closed(
                    &self.state,
                    Key {
                        keysym: 0x20,
                        modifiers: freetype_protocol::modifier::CTRL,
                        test: false,
                    },
                );
            }
            Ok(())
        }
    }
    in_editor(|editor, state, sink| unsafe {
        enable_ctrl_space(&state);
        let manager: ITfThreadMgr = editor.manager.cast().unwrap();
        state.borrow_mut().thread_mgr = Some(manager.clone());
        set_keyboard_open(&manager, editor.client);
        let compartments: ITfCompartmentMgr = manager.cast().unwrap();
        let open = compartments
            .GetCompartment(&GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)
            .unwrap();
        let source: ITfSource = open.cast().unwrap();
        let observer: ITfCompartmentEventSink = SystemCtrlSpace {
            state: state.clone(),
            compartments: compartments.clone(),
        }
        .into();
        let cookie = source
            .AdviseSink(&ITfCompartmentEventSink::IID, &observer)
            .unwrap();
        let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            let mut previous = None;
            for (key_first, expected) in [
                (false, Mode::English),
                (true, Mode::Chinese),
                (false, Mode::English),
                (true, Mode::Chinese),
            ] {
                previous = Some(next_key_message(previous));
                let _pressed = TestKeyboard::ctrl_space();
                if key_first {
                    assert!(sink
                        .OnTestKeyDown(&editor.context, WPARAM(0x20), LPARAM(0))
                        .unwrap()
                        .as_bool());
                    assert!(sink
                        .OnKeyDown(&editor.context, WPARAM(0x20), LPARAM(0))
                        .unwrap()
                        .as_bool());
                    assert_eq!(state.borrow().mode, expected);
                }
                open.SetValue(editor.client, &VARIANT::from(0i32)).unwrap();
                assert_eq!(
                    state.borrow().mode,
                    expected,
                    "the system-consumed press must switch exactly once"
                );
                assert_eq!(
                    compartment_value(&compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE),
                    Some(0),
                    "restoration must wait until the notification returns"
                );
                assert!(sink
                    .OnTestKeyDown(&editor.context, WPARAM(0x20), LPARAM(0))
                    .unwrap()
                    .as_bool());
                assert!(sink
                    .OnKeyDown(&editor.context, WPARAM(0x20), LPARAM(0))
                    .unwrap()
                    .as_bool());
                assert_eq!(
                    state.borrow().mode,
                    expected,
                    "a later key callback must not switch back"
                );
                let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
                let mut message = MSG::default();
                while PeekMessageW(&mut message, Some(hwnd), 0, 0, PM_REMOVE).as_bool() {
                    DispatchMessageW(&message);
                }
                assert_eq!(compartment_value(&compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE), Some(1),
                    "the keyboard must reopen outside OnChange so the next press is not wasted reopening it");
                assert_eq!(
                    state.borrow().mode,
                    expected,
                    "restoring the system state must not switch modes"
                );
            }
            let mut config = state
                .borrow_mut()
                .client
                .call(&Request::GetConfig)
                .unwrap()
                .config
                .unwrap();
            config.hotkey_mode.clear();
            assert!(
                state
                    .borrow_mut()
                    .client
                    .call(&Request::SetConfig { config })
                    .unwrap()
                    .ok
            );
            next_key_message(previous);
            open.SetValue(editor.client, &VARIANT::from(0i32)).unwrap();
            let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
            let mut message = MSG::default();
            while PeekMessageW(&mut message, Some(hwnd), 0, 0, PM_REMOVE).as_bool() {
                DispatchMessageW(&message);
            }
            assert_eq!(
                compartment_value(&compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE),
                Some(0),
                "a disabled shortcut must not take over the system toggle"
            );
            assert_eq!(state.borrow().mode, Mode::Chinese);
        }));
        source.UnadviseSink(cookie).unwrap();
        state.borrow_mut().thread_mgr = None;
        if let Err(error) = result {
            std::panic::resume_unwind(error);
        }
    });
}

#[test]
fn first_digit_after_commit_keeps_the_key_claim_in_composition_only_hosts() {
    for composition_only in [false, true] {
        // Both the number row and keypad use the same host-context boundary.
        for vk in (0x30..=0x39).chain([0x60, 0x69]) {
            in_editor(|editor, state, sink| unsafe {
                editor.store.transitory.set(composition_only);
                editor.store.commit_only.set(composition_only);
                commit_test_word(editor, &state, &sink);
                let buffer = if composition_only {
                    &editor.store.app_text
                } else {
                    &editor.store.text
                };
                assert_eq!(String::from_utf16_lossy(&buffer.borrow()), "测试");
                let digit = char::from(b'0' + if vk >= 0x60 { vk - 0x60 } else { vk - 0x30 });
                for count in 1..=2 {
                    let key = WPARAM(usize::from(vk));
                    let preview = sink
                        .OnTestKeyDown(&editor.context, key, LPARAM(0))
                        .unwrap()
                        .as_bool();
                    assert_eq!(
                        sink.OnTestKeyDown(&editor.context, key, LPARAM(0))
                            .unwrap()
                            .as_bool(),
                        preview,
                        "宿主重复预询问不能改变接管结果"
                    );
                    if preview {
                        assert!(sink.OnKeyDown(&editor.context, key, LPARAM(0)).unwrap().as_bool(),
                            "{digit} 预询问已接管，正式按下却放行；composition_only={composition_only}");
                    } else if composition_only {
                        // CUAS keeps the app's committed text outside its temporary TSF document.
                        editor
                            .store
                            .app_text
                            .borrow_mut()
                            .extend(wide(&digit.to_string()));
                    } else {
                        editor.store.app_insert(&digit.to_string());
                    }
                    let gap = if composition_only { "" } else { " " };
                    assert_eq!(
                        String::from_utf16_lossy(&buffer.borrow()),
                        format!("测试{gap}{}", digit.to_string().repeat(count))
                    );
                }
            });
        }
    }
}

#[test]
fn digit_claim_survives_a_host_that_allows_reading_only_after_preview() {
    in_editor(|editor, state, sink| unsafe {
        editor.store.commit_only.set(true);
        commit_test_word(editor, &state, &sink);
        editor.store.deny_read.set(true);
        let zero = WPARAM(usize::from(b'0'));
        assert!(sink
            .OnTestKeyDown(&editor.context, zero, LPARAM(0))
            .unwrap()
            .as_bool());
        editor.store.deny_read.set(false);
        assert!(
            sink.OnKeyDown(&editor.context, zero, LPARAM(0))
                .unwrap()
                .as_bool(),
            "预询问读不到正文时，正式按下仍须保留已接管的按键"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "测试 0"
        );
    });
}

#[test]
fn autospace_reads_imm32_text_through_document_feed() {
    in_editor(|editor, state, sink| unsafe {
        let _host = Imm32Host::new(editor, true);
        use_test_host(&state);
        // Text the app already had; FreeType never committed it.
        editor.store.app_text.borrow_mut().extend(wide("你好"));
        assert!(
            press_digit(editor, &sink, 5),
            "光标前是汉字，数字前要先补空格"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "你好 5"
        );
    });
}

#[test]
fn autospace_reads_the_full_parent_of_a_transitory_extensions_document() {
    in_editor(|editor, state, sink| unsafe {
        // Edit and RichEdit: the transitory document is empty, the parent has the text.
        editor.store.transitory.set(true);
        editor.store.commit_only.set(true);
        let _parent = ParentDocument::new(editor, false, "你好");
        use_test_host(&state);
        assert!(
            press_digit(editor, &sink, 5),
            "父文档光标前是汉字，数字前要先补空格"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            " 5"
        );
    });
}

#[test]
fn autospace_asks_the_app_when_the_parent_document_is_transitory_too() {
    in_editor(|editor, state, sink| unsafe {
        editor.store.transitory.set(true);
        editor.store.commit_only.set(true);
        let _parent = ParentDocument::new(editor, true, "");
        let _window = Imm32Host::window(editor, true);
        use_test_host(&state);
        editor.store.app_text.borrow_mut().extend(wide("你好"));
        assert!(
            press_digit(editor, &sink, 5),
            "父文档也是临时文档时照 Mozc 改问应用窗口"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "你好 5"
        );
    });
}

#[test]
fn autospace_keeps_committed_text_when_an_imm32_app_has_no_document_feed() {
    in_editor(|editor, state, sink| unsafe {
        let _host = Imm32Host::new(editor, false);
        commit_test_word(editor, &state, &sink);
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "测试"
        );
        assert!(
            press_digit(editor, &sink, 0),
            "读不到正文时沿用刚上屏的字，而不是当成空文档"
        );
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "测试 0"
        );
    });
}
#[test]
fn recorded_custom_hotkeys_translate_shifted_digits_and_punctuation() {
    in_editor(|_editor, _state, _sink| {
        let mut pressed = [0; 256];
        pressed[0x11] = 0x80;
        pressed[0x10] = 0x80;
        let _keyboard = TestKeyboard::with_state(pressed);
        for (vk, expected) in [(0x31, '1'), (0xbe, '.'), (0xbb, '='), (0x41, 'a')] {
            let key = translate(WPARAM(vk), LPARAM(0), false).unwrap();
            assert_eq!(key.keysym, expected as u32, "virtual key {vk:#x}");
            assert_eq!(
                key.modifiers & (modifier::CTRL | modifier::SHIFT),
                modifier::CTRL | modifier::SHIFT
            );
        }
    });
}

#[test]
fn custom_hotkey_runs_through_real_tsf_key_callbacks_once() {
    in_editor(|editor, state, sink| unsafe {
        use_test_host(&state);
        let mut config = state
            .borrow_mut()
            .client
            .call(&Request::GetConfig)
            .unwrap()
            .config
            .unwrap();
        config.hotkey_mode = "ctrl+alt+k".into();
        assert!(
            state
                .borrow_mut()
                .client
                .call(&Request::SetConfig { config })
                .unwrap()
                .ok
        );
        let mut pressed = [0; 256];
        pressed[0x11] = 0x80;
        pressed[0x12] = 0x80;
        let _keyboard = TestKeyboard::with_state(pressed);
        let before = state.borrow().mode;
        assert!(sink
            .OnTestKeyDown(&editor.context, WPARAM(0x4b), LPARAM(0))
            .unwrap()
            .as_bool());
        assert_eq!(state.borrow().mode, before, "preview must not switch");
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0x4b), LPARAM(0))
            .unwrap()
            .as_bool());
        let after = state.borrow().mode;
        assert_ne!(after, before);
        assert!(sink
            .OnTestKeyDown(&editor.context, WPARAM(0x4b), LPARAM(1 << 30))
            .unwrap()
            .as_bool());
        assert!(sink
            .OnKeyDown(&editor.context, WPARAM(0x4b), LPARAM(1 << 30))
            .unwrap()
            .as_bool());
        assert_eq!(state.borrow().mode, after, "repeat must not switch back");
    });
}

#[test]
fn shift_click_keeps_the_emoji_panel_open_without_switching_mode() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        {
            let mut s = state.borrow_mut();
            let mut config = s.client.call(&Request::GetConfig).unwrap().config.unwrap();
            config.shift_keeps_panel = true;
            assert!(s.client.call(&Request::SetConfig { config }).unwrap().ok);
        }
        for key in [b'V', b' ', b'4'] {
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(usize::from(key)), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        super::super::richedit_tests::pump();
        // 测试文档不会像真实应用那样在清空组字后收回选区。
        let end = editor.store.text.borrow().len() as i32;
        editor.store.move_caret(end);
        let text = || String::from_utf16_lossy(&editor.store.text.borrow());
        let window = || state.borrow().window.as_ref().unwrap().visible();
        assert!(window(), "表情面板应已打开");
        let mode = state.borrow().mode;
        let shift = WPARAM(0x10);
        assert!(!keys
            .OnTestKeyDown(&editor.context, shift, LPARAM(0))
            .unwrap()
            .as_bool());
        let _ = keys.OnKeyDown(&editor.context, shift, LPARAM(0));
        for index in [0, 1] {
            let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
            crate::ui::click_item(hwnd, index, true);
            super::super::richedit_tests::pump();
            assert!(window(), "按住 Shift 选择后面板保持打开");
        }
        let _ = keys.OnTestKeyUp(&editor.context, shift, LPARAM(0));
        let _ = keys.OnKeyUp(&editor.context, shift, LPARAM(0));
        assert_eq!(
            state.borrow().mode,
            mode,
            "Shift 点选后松开 Shift 不切换中英文"
        );
        let chosen = text();
        assert_eq!(
            chosen.chars().count(),
            2,
            "两次 Shift 点选各上屏一个表情：{chosen}"
        );
        let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
        crate::ui::click_item(hwnd, 0, false);
        super::super::richedit_tests::pump();
        assert!(!window(), "普通点选上屏后关闭面板");
        assert_eq!(text().chars().count(), 3);
        assert!(text().starts_with(&chosen));
    });
}

#[test]
fn shift_and_ctrl_select_second_and_third_candidates() {
    for (vk, lparam, label) in [
        (0x10usize, 0x2aisize << 16, "left shift"),
        (0x11usize, 0isize, "left ctrl"),
        (0x11usize, 1isize << 24, "right ctrl"),
    ] {
        in_editor(|editor, state, keys| unsafe {
            use_test_host(&state);
            let mut config = state
                .borrow_mut()
                .client
                .call(&Request::GetConfig)
                .unwrap()
                .config
                .unwrap();
            config.select_keys_shift = true;
            config.select_keys_ctrl = true;
            assert!(
                state
                    .borrow_mut()
                    .client
                    .call(&Request::SetConfig { config })
                    .unwrap()
                    .ok
            );
            let _keyboard = TestKeyboard::with_state([0; 256]);
            for &ch in b"NI" {
                let key = WPARAM(usize::from(ch));
                assert!(keys
                    .OnTestKeyDown(&editor.context, key, LPARAM(0))
                    .unwrap()
                    .as_bool());
                assert!(keys
                    .OnKeyDown(&editor.context, key, LPARAM(0))
                    .unwrap()
                    .as_bool());
            }
            let start_mode = state.borrow().mode;
            let count = state.borrow().candidate_count;
            let target = if (vk == 0x11 && (lparam >> 24) & 1 != 0)
                || (vk == 0x10 && ((lparam >> 16) & 0xff) == 0x36)
            {
                2
            } else {
                1
            };
            let _ = keys.OnTestKeyDown(&editor.context, WPARAM(vk), LPARAM(lparam));
            let _ = keys.OnKeyDown(&editor.context, WPARAM(vk), LPARAM(lparam));
            let _ = keys.OnTestKeyUp(&editor.context, WPARAM(vk), LPARAM(lparam));
            let _ = keys.OnKeyUp(&editor.context, WPARAM(vk), LPARAM(lparam));
            super::super::richedit_tests::pump();
            assert_eq!(
                state.borrow().mode,
                start_mode,
                "{label} must not toggle mode while composing"
            );
            if count > target {
                assert!(
                    !state.borrow().busy,
                    "{label} should commit candidate {target}"
                );
                assert!(!editor.store.text.borrow().is_empty());
            } else {
                assert!(
                    state.borrow().busy,
                    "{label} should stay composing when index out of range"
                );
            }
            apply(&state, Some(&editor.context), Frame::default(), true);
        });
    }
}
