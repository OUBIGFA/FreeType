use freetype_protocol::{keysym, modifier, normalize_hotkey, Config, Hotkey, Key};

#[test]
fn custom_hotkeys_survive_sanitizing_and_json_roundtrip() {
    let config = Config {
        hotkey_emoji: "Ctrl+Alt+K".into(),
        hotkey_mode: "f8".into(),
        hotkey_punct: "ctrl+shift+period".into(),
        ..Config::default()
    }
    .sanitized();
    assert_eq!(config.hotkey_emoji, "ctrl+alt+k");
    assert_eq!(config.hotkey_mode, "f8");
    assert_eq!(config.hotkey_punct, "ctrl+shift+period");
    let restored: Config = serde_json::from_str(&serde_json::to_string(&config).unwrap()).unwrap();
    assert_eq!(restored.sanitized(), config);
}

#[test]
fn custom_hotkeys_do_not_capture_typing_or_system_combinations() {
    for invalid in [
        "a",
        "shift+a",
        "win+e",
        "alt+tab",
        "alt+f4",
        "ctrl+alt+delete",
        "ctrl+backspace",
        "ctrl+ctrl+k",
        "ctrl+banana",
    ] {
        let config = Config {
            hotkey_mode: invalid.into(),
            ..Config::default()
        }
        .sanitized();
        assert_eq!(config.hotkey_mode, "off", "{invalid}");
    }
}

#[test]
fn custom_hotkey_matching_is_exact_and_duplicates_are_reported() {
    let chord = Hotkey::parse("ctrl+alt+k").unwrap();
    for (mods, want) in [
        (modifier::CTRL | modifier::ALT, true),
        (modifier::CTRL | modifier::ALT | modifier::CAPS, true),
        (modifier::CTRL | modifier::ALT | modifier::SHIFT, false),
        (modifier::CTRL, false),
    ] {
        assert_eq!(
            chord.matches(&Key {
                keysym: 'K' as u32,
                modifiers: mods,
                test: false
            }),
            want
        );
    }
    assert!(Hotkey::parse("f8").unwrap().matches(&Key {
        keysym: keysym::F1 + 7,
        modifiers: 0,
        test: false
    }));
    assert_eq!(
        normalize_hotkey(" Shift+Ctrl+K ").as_deref(),
        Some("ctrl+shift+k")
    );
    assert!(normalize_hotkey("f4294967295").is_none());
    assert_eq!(normalize_hotkey("f08").as_deref(), Some("f8"));
    let config = Config {
        hotkey_emoji: "ctrl+alt+k".into(),
        hotkey_mode: "ALT+CTRL+K".into(),
        ..Config::default()
    };
    assert!(config.validate_hotkeys().unwrap_err().contains("表情面板"));
    assert_eq!(config.sanitized().hotkey_mode, "off");
}
