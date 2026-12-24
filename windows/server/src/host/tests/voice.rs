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
        ..Default::default()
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

#[test]
fn shortcut_starts_speech_for_a_reconnected_client_without_a_new_focus_report() {
    // The TSF client only says Hello after reconnecting; Focus is sent on the
    // next field change. The key itself proves which field owns the keyboard.
    let mut h = host("voice-reconnect");
    configure(&mut h, |config| {
        config.voice_enabled = true;
        config.hotkey_voice = "ctrl+shift+space".into();
    });
    let chord = modifier::CTRL | modifier::SHIFT;
    let preview = h
        .handle(
            1,
            Request::Key {
                key: Key {
                    keysym: 0x20,
                    modifiers: chord,
                    test: true,
                },
                before: None,
            },
        )
        .frame
        .unwrap();
    assert!(
        preview.handled,
        "the shortcut must be taken, not passed to the app"
    );
    let frame = key_with(&mut h, 1, 0x20, chord);
    assert!(frame.handled);
    assert_ne!(
        frame.voice_token, 0,
        "TSF needs a token to poll the recorder"
    );
    assert!(frame.hint.is_some(), "starting speech must be visible");
    h.voice.cancel();
    cleanup(&h);
}

fn enable_voice(h: &mut Host, change: impl FnOnce(&mut Config)) {
    configure(h, |config| {
        config.voice_enabled = true;
        config.hotkey_voice = "f8".into();
        change(config);
    });
}

#[test]
fn password_fields_never_start_speech() {
    let mut h = host("voice-sensitive");
    enable_voice(&mut h, |_| {});
    assert!(h.handle(1, Request::SensitiveFocus { active: true }).ok);
    let frame = press(&mut h, keysym::F1 + 7);
    assert_eq!(frame.voice_token, 0);
    assert!(h.voice.owner.is_none());
    cleanup(&h);
}

#[test]
fn private_focus_allows_chinese_typing_without_learning_stats_diagnostics_or_voice() {
    let mut h = host("private-focus");
    configure(&mut h, |config| {
        config.typing_stats = true;
        config.candidate_diagnostics = true;
        config.voice_enabled = true;
        config.hotkey_voice = "f8".into();
        config.voice_ai_enabled = true;
        config.hotkey_ai_edit = "ctrl+alt+r".into();
    });
    assert!(h.handle(1, Request::PrivateFocus { active: true }).ok);
    let frame = typing(&mut h, "nihao");
    assert_eq!(frame.candidates.first().map(String::as_str), Some("你好"));
    let committed = press(&mut h, 0x20);
    assert_eq!(committed.commit.as_deref(), Some("你好"));
    assert!(!h.dirty, "隐私窗口上屏不得标记学习脏位或触发同步");
    assert!(
        h.handle(1, Request::ListTypingStats)
            .typing_stats
            .unwrap_or_default()
            .is_empty(),
        "隐私窗口输入不得写入按键统计"
    );
    assert_eq!(
        h.handle(1, Request::GetCandidateDiagnostics)
            .candidate_diagnostics
            .unwrap()
            .bytes,
        0,
        "隐私窗口输入不得写入候选诊断"
    );
    let voice_frame = press(&mut h, keysym::F1 + 7);
    assert_eq!(voice_frame.voice_token, 0);
    assert!(h.voice.owner.is_none());
    let ai_frame = key_with(&mut h, 1, b'r' as u32, modifier::CTRL | modifier::ALT);
    assert!(!ai_frame.capture_ai_selection);
    assert!(h.voice.owner.is_none());

    // 离开隐私窗口后恢复正常学习与语音能力。
    assert!(h.handle(1, Request::PrivateFocus { active: false }).ok);
    let _ = typing(&mut h, "nihao");
    let committed = press(&mut h, 0x20);
    assert_eq!(committed.commit.as_deref(), Some("你好"));
    assert!(h.dirty);
    cleanup(&h);
}

#[test]
fn mouse_long_press_starts_speech_only_when_enabled() {
    let mut h = host("voice-mouse");
    enable_voice(&mut h, |_| {});
    let frame = h.handle(1, Request::StartVoice).frame.unwrap();
    assert_eq!((frame.voice_token, frame.voice_press_ms), (0, 0));
    enable_voice(&mut h, |config| {
        config.voice_mouse_hold = true;
        config.voice_mouse_hold_ms = 1200;
    });
    assert_eq!(press(&mut h, b'n' as u32).voice_press_ms, 1200);
    h.handle(1, Request::Reset { commit: false });
    let frame = h.handle(1, Request::StartVoice).frame.unwrap();
    assert_ne!(frame.voice_token, 0);
    assert_eq!(
        frame.voice_key, 0,
        "keyboard releases must not end a mouse recording"
    );
    assert_eq!(frame.voice_press_ms, 1200);
    h.voice.cancel();
    cleanup(&h);
}

#[test]
fn finished_speech_reports_errors_and_follows_traditional_output() {
    let mut h = host("voice-result");
    enable_voice(&mut h, |config| config.traditional = true);
    h.engine.as_deref().unwrap().install_converter(
        wowtype_core::Converter::from_tsv_str("语\t語\n音\t音\n结\t結\n果\t果\n").unwrap(),
    );
    pending_voice(&mut h);
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("語音結果"));
    assert!(frame.hint.is_some(), "completion is visible");
    pending_voice(&mut h);
    h.voice.snapshot = crate::voice::Snapshot {
        state: "error".into(),
        error: "没有听到声音；请检查麦克风".into(),
        ..Default::default()
    };
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert!(frame.commit.is_none());
    assert_eq!(frame.hint.as_deref(), Some("没有听到声音；请检查麦克风"));
    assert!(h.voice.owner.is_none());
    cleanup(&h);
}

#[test]
fn finished_speech_strips_trailing_period_by_default_and_respects_setting_and_selection_edit() {
    let mut h = host("voice-strip-period");
    assert!(h.config.voice_strip_trailing_period);

    pending_voice(&mut h);
    h.voice.snapshot.text = "今天天气不错。".into();
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("今天天气不错"));

    pending_voice(&mut h);
    h.voice.snapshot.text = "第一句。第二句。".into();
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("第一句。第二句"));

    pending_voice(&mut h);
    h.voice.snapshot.text = "Wait...".into();
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("Wait..."));

    // 选区改写保持原有句子标点，不受语音听写移除句末句号影响。
    pending_voice(&mut h);
    h.voice.replace_selection = true;
    h.voice.snapshot.text = "改写后的完整句子。".into();
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("改写后的完整句子。"));
    assert!(frame.replace_selection);

    // 关闭开关后，常规语音听写保留句末句号。
    configure(&mut h, |config| config.voice_strip_trailing_period = false);
    pending_voice(&mut h);
    h.voice.replace_selection = false;
    h.voice.snapshot.text = "今天天气不错。".into();
    let frame = h.handle(1, Request::PollVoice { token: 37 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("今天天气不错。"));
    cleanup(&h);
}

#[test]
fn escape_cancels_speech_with_visible_feedback() {
    let mut h = host("voice-escape");
    pending_voice(&mut h);
    h.voice.snapshot.state = "recording".into();
    let frame = press(&mut h, keysym::ESCAPE);
    assert!(frame.handled);
    assert!(frame.hint.is_some());
    assert!(h.voice.owner.is_none());
    cleanup(&h);
}
