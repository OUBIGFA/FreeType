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
            Some("正在打开麦克风"),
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
