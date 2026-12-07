//! Voice shortcut feedback through real TSF key callbacks and the candidate window.
use super::*;

fn enable_voice(state: &Rc<RefCell<State>>, mouse: bool) {
    use_test_host(state);
    let mut s = state.borrow_mut();
    let mut config = s.client.call(&Request::GetConfig).unwrap().config.unwrap();
    config.voice_enabled = true;
    config.hotkey_voice = "f8".into();
    config.voice_mouse_hold = mouse;
    config.voice_mouse_hold_ms = 900;
    config.voice_sound = false;
    assert!(s.client.call(&Request::SetConfig { config }).unwrap().ok);
}

#[test]
fn voice_shortcut_shows_a_listening_hint_and_escape_cancels_it() {
    in_editor(|editor, state, keys| unsafe {
        enable_voice(&state, false);
        let f8 = WPARAM(0x77);
        // The client never reported Focus, as after a service restart.
        assert!(keys
            .OnTestKeyDown(&editor.context, f8, LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(keys
            .OnKeyDown(&editor.context, f8, LPARAM(0))
            .unwrap()
            .as_bool());
        super::super::richedit_tests::pump();
        let task = state.borrow().voice.clone().expect("recording task");
        assert_ne!(task.token, 0);
        assert_eq!(task.key, freetype_protocol::keysym::F1 + 7);
        let hint = state.borrow().window.as_ref().unwrap().shown_hint();
        assert_eq!(
            hint.as_deref(),
            Some("正在聆听 ▁▁▁▁▁"),
            "pressing the shortcut is visible at once"
        );
        let esc = WPARAM(0x1b);
        assert!(keys
            .OnTestKeyDown(&editor.context, esc, LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(keys
            .OnKeyDown(&editor.context, esc, LPARAM(0))
            .unwrap()
            .as_bool());
        super::super::richedit_tests::pump();
        assert!(state.borrow().voice.is_none());
        let hint = state.borrow().window.as_ref().unwrap().shown_hint();
        assert_eq!(hint.as_deref(), Some("已取消语音输入"));
        assert!(String::from_utf16_lossy(&editor.store.text.borrow()).is_empty());
    });
}

#[test]
fn mouse_long_press_hook_follows_the_setting() {
    in_editor(|editor, state, keys| unsafe {
        enable_voice(&state, true);
        for vk in [b'C', b'E'] {
            assert!(keys
                .OnTestKeyDown(&editor.context, WPARAM(vk as usize), LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, WPARAM(vk as usize), LPARAM(0))
                .unwrap()
                .as_bool());
        }
        assert!(
            crate::ui::voice_press_hooked(),
            "enabled trigger installs the thread hook"
        );
        enable_voice(&state, false);
        assert!(keys
            .OnTestKeyDown(&editor.context, WPARAM(b'S' as usize), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(keys
            .OnKeyDown(&editor.context, WPARAM(b'S' as usize), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(
            !crate::ui::voice_press_hooked(),
            "disabled trigger removes it"
        );
    });
}

#[test]
fn system_input_method_hotkey_ctrl_shift_space_still_starts_speech() {
    use windows::Win32::UI::WindowsAndMessaging::{DispatchMessageW, PeekMessageW, MSG, PM_REMOVE};
    // Windows lets users move the "input method on/off" hotkey from Ctrl+Space
    // to Ctrl+Shift+Space (registry: Control Panel / Input Method / Hot Keys / 00000010).
    // The system then consumes the press before any text service sees it and
    // only closes the keyboard compartment. The held chord is injected because
    // GetAsyncKeyState does not see this private desktop's keyboard.
    #[implement(ITfCompartmentEventSink)]
    struct SystemHotkey {
        state: Rc<RefCell<State>>,
        compartments: ITfCompartmentMgr,
    }
    impl ITfCompartmentEventSink_Impl for SystemHotkey_Impl {
        fn OnChange(&self, _: *const GUID) -> Result<()> {
            if compartment_value(&self.compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)
                == Some(0)
            {
                let chord = Key {
                    keysym: 0x20,
                    modifiers: freetype_protocol::modifier::CTRL
                        | freetype_protocol::modifier::SHIFT,
                    test: false,
                };
                system_toggle_closed(&self.state, chord);
            }
            Ok(())
        }
    }
    in_editor(|editor, state, _| unsafe {
        use_test_host(&state);
        {
            let mut s = state.borrow_mut();
            let mut config = s.client.call(&Request::GetConfig).unwrap().config.unwrap();
            config.voice_enabled = true;
            config.voice_sound = false;
            config.hotkey_voice = "ctrl+shift+space".into();
            assert!(s.client.call(&Request::SetConfig { config }).unwrap().ok);
        }
        let manager: ITfThreadMgr = editor.manager.cast().unwrap();
        state.borrow_mut().thread_mgr = Some(manager.clone());
        set_keyboard_open(&manager, editor.client);
        let compartments: ITfCompartmentMgr = manager.cast().unwrap();
        let open = compartments
            .GetCompartment(&GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)
            .unwrap();
        let source: ITfSource = open.cast().unwrap();
        let observer: ITfCompartmentEventSink = SystemHotkey {
            state: state.clone(),
            compartments: compartments.clone(),
        }
        .into();
        let cookie = source
            .AdviseSink(&ITfCompartmentEventSink::IID, &observer)
            .unwrap();
        let _message = next_key_message(None);
        open.SetValue(editor.client, &VARIANT::from(0i32)).unwrap();
        let task = state.borrow().voice.clone();
        let hint = state.borrow().window.as_ref().unwrap().shown_hint();
        let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
        let mut message = MSG::default();
        while PeekMessageW(&mut message, Some(hwnd), 0, 0, PM_REMOVE).as_bool() {
            DispatchMessageW(&message);
        }
        let reopened = compartment_value(&compartments, &GUID_COMPARTMENT_KEYBOARD_OPENCLOSE);
        source.UnadviseSink(cookie).unwrap();
        let task = task.expect("the consumed chord must start speech");
        assert_eq!(task.key, 0x20);
        assert_eq!(hint.as_deref(), Some("正在聆听 ▁▁▁▁▁"));
        assert_eq!(
            reopened,
            Some(1),
            "FreeType stays on after the system hotkey"
        );
    });
}

#[test]
fn ctrl_shift_space_shortcut_starts_speech() {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        {
            let mut s = state.borrow_mut();
            let mut config = s.client.call(&Request::GetConfig).unwrap().config.unwrap();
            config.voice_enabled = true;
            config.hotkey_voice = "ctrl+shift+space".into();
            assert!(s.client.call(&Request::SetConfig { config }).unwrap().ok);
        }
        let mut pressed = [0u8; 256];
        for vk in [0x10, 0x11, 0xa0, 0xa2, 0x20] {
            pressed[vk] = 0x80;
        }
        let _keyboard = TestKeyboard::with_state(pressed);
        let space = WPARAM(0x20);
        let test = keys
            .OnTestKeyDown(&editor.context, space, LPARAM(0))
            .unwrap()
            .as_bool();
        let real = keys
            .OnKeyDown(&editor.context, space, LPARAM(0))
            .unwrap()
            .as_bool();
        super::super::richedit_tests::pump();
        assert!(test && real, "test={test} real={real}");
        assert!(state.borrow().voice.is_some());
    });
}

#[test]
fn system_toggle_chord_requires_ctrl_or_alt() {
    use freetype_protocol::modifier::{ALT, CTRL, SHIFT};
    let chord =
        |held: &[u16]| system_chord(|vk| held.contains(&vk)).map(|k| (k.keysym, k.modifiers));
    assert_eq!(chord(&[0x11, 0x10, 0x20]), Some((0x20, CTRL | SHIFT)));
    assert_eq!(chord(&[0x11, 0x20]), Some((0x20, CTRL)));
    assert_eq!(chord(&[0x12, 0x20]), Some((0x20, ALT)));
    // Shift+letter is ordinary typing, not a system input method hotkey.
    assert_eq!(chord(&[0x10, 0x41]), None);
    assert_eq!(chord(&[0x10, 0x20]), None);
    assert_eq!(
        chord(&[0x5b, 0x11, 0x20]),
        None,
        "Win chords are never forwarded"
    );
    assert_eq!(chord(&[0x11]), None, "a modifier alone is no chord");
}
