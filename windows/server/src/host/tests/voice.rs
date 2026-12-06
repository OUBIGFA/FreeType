use super::*;

#[test]
fn voice_settings_survive_save_and_shortcut_conflicts_are_rejected() {
    let mut h = host("voice-config");
    let mut value = serde_json::to_value(&h.config).unwrap();
    value["voice_enabled"] = true.into();
    value["voice_model"] = "sense-voice-small".into();
    value["hotkey_voice"] = "ctrl+alt+v".into();
    let response = h.handle(
        1,
        Request::SetConfig {
            config: serde_json::from_value(value).unwrap(),
        },
    );
    assert!(response.ok);
    let saved = serde_json::to_value(h.store.load_config()).unwrap();
    assert_eq!(saved["voice_enabled"], true);
    assert_eq!(saved["voice_model"], "sense-voice-small");
    assert_eq!(saved["hotkey_voice"], "ctrl+alt+v");
    let mut conflict = saved;
    conflict["hotkey_emoji"] = "ctrl+alt+v".into();
    assert!(
        !h.handle(
            1,
            Request::SetConfig {
                config: serde_json::from_value(conflict).unwrap()
            }
        )
        .ok
    );
    cleanup(&h);
}

#[test]
fn voice_poll_requires_the_original_session_and_token() {
    let request: Request =
        serde_json::from_value(serde_json::json!({"op":"poll_voice", "token":37})).unwrap();
    let mut h = host("voice-poll");
    let response = h.handle(1, request);
    assert!(response.ok);
    assert!(response.frame.unwrap().commit.is_none());
    cleanup(&h);
}

fn pending_voice(h: &mut Host) {
    h.focused = Some(1);
    h.voice.owner = Some(1);
    h.voice.token = 37;
    h.voice.key = keysym::F1 + 7;
    h.voice.snapshot = crate::voice::Snapshot {
        state: "done".into(),
        text: "语音结果".into(),
        error: String::new(),
    };
}

#[test]
fn completed_voice_is_committed_once_only_to_its_owner() {
    let mut h = host("voice-owner");
    h.handle(
        2,
        Request::Hello {
            session: true,
            app: "notepad.exe".into(),
        },
    );
    pending_voice(&mut h);
    assert!(h
        .handle(2, Request::PollVoice { token: 37 })
        .frame
        .unwrap()
        .commit
        .is_none());
    assert!(h
        .handle(1, Request::PollVoice { token: 36 })
        .frame
        .unwrap()
        .commit
        .is_none());
    assert_eq!(
        h.handle(1, Request::PollVoice { token: 37 })
            .frame
            .unwrap()
            .commit
            .as_deref(),
        Some("语音结果")
    );
    assert!(h
        .handle(1, Request::PollVoice { token: 37 })
        .frame
        .unwrap()
        .commit
        .is_none());
    cleanup(&h);
}

#[test]
fn focus_reset_sensitive_and_caps_changes_discard_pending_speech() {
    for (name, request) in [
        (
            "focus",
            Request::Focus {
                active: false,
                before: None,
            },
        ),
        ("reset", Request::Reset { commit: false }),
        ("sensitive", Request::SensitiveFocus { active: true }),
        ("caps", Request::CapsLock { on: true }),
    ] {
        let mut h = host(&format!("voice-cancel-{name}"));
        pending_voice(&mut h);
        assert!(h.handle(1, request).ok);
        assert!(h.voice.owner.is_none(), "{name}");
        assert!(h
            .handle(1, Request::PollVoice { token: 37 })
            .frame
            .unwrap()
            .commit
            .is_none());
        cleanup(&h);
    }
}

#[test]
fn continuing_to_type_cancels_speech_and_keeps_new_pinyin() {
    let mut h = host("voice-typing");
    pending_voice(&mut h);
    let result = typing(&mut h, "nihao");
    assert!(h.voice.owner.is_none());
    assert_eq!(result.candidates.first().map(String::as_str), Some("你好"));
    assert!(h
        .handle(1, Request::PollVoice { token: 37 })
        .frame
        .unwrap()
        .commit
        .is_none());
    cleanup(&h);
}
