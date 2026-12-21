//! 设置程序（Go）保存时会把整份 `Config` 发回服务进程，缺一个字段那一项就回到默认值。
//! 这份默认设置夹具是两种语言共用的契约：Rust 端核对它与 `Config::default()` 一致，
//! Go 端（`windows/app/protocol_contract_test.go`）核对读入再写出不丢字段、不改取值。
use freetype_protocol::Config;

const FIXTURE: &str = concat!(
    env!("CARGO_MANIFEST_DIR"),
    "/tests/fixtures/config-default.json"
);

#[test]
fn candidate_spacing_preserves_old_defaults_and_round_trips_compact_values() {
    let old_frame: freetype_protocol::Frame =
        serde_json::from_value(serde_json::json!({"handled":false,"preedit":"","candidates":[]}))
            .unwrap();
    assert_eq!(
        old_frame.candidate_spacing,
        freetype_protocol::CandidateSpacing::default()
    );
    let old: Config = serde_json::from_str("{}").unwrap();
    let old = serde_json::to_value(old).unwrap();
    assert_eq!(
        old["candidate_spacing"],
        serde_json::json!({
            "window_x": 8, "window_y": 8, "item_x": 6, "item_y": 3
        })
    );
    for (input, expected) in [
        (
            serde_json::json!({"window_x":4,"window_y":4,"item_x":3,"item_y":1}),
            serde_json::json!({"window_x":4,"window_y":4,"item_x":3,"item_y":1}),
        ),
        (
            serde_json::json!({"window_x":0,"window_y":90,"item_x":90,"item_y":90}),
            serde_json::json!({"window_x":2,"window_y":24,"item_x":24,"item_y":16}),
        ),
        (
            serde_json::json!({"item_y":0}),
            serde_json::json!({"window_x":8,"window_y":8,"item_x":6,"item_y":0}),
        ),
    ] {
        let cfg: Config =
            serde_json::from_value(serde_json::json!({"candidate_spacing": input})).unwrap();
        let saved = serde_json::to_value(cfg.sanitized()).unwrap();
        assert_eq!(saved["candidate_spacing"], expected);
        let restored: Config = serde_json::from_value(saved.clone()).unwrap();
        assert_eq!(serde_json::to_value(restored).unwrap(), saved);
    }
}

#[test]
fn old_configs_and_frames_keep_the_freetype_candidate_window() {
    // Issue #47: the popup stays on unless the user trusts the host's pbShow answer.
    let old: Config = serde_json::from_str("{}").unwrap();
    assert!(old.force_candidate_window);
    let old_frame: freetype_protocol::Frame =
        serde_json::from_value(serde_json::json!({"handled":false,"preedit":"","candidates":[]}))
            .unwrap();
    assert!(!old_frame.host_candidate_ui);
    let off: Config =
        serde_json::from_value(serde_json::json!({"force_candidate_window": false})).unwrap();
    assert!(
        !serde_json::to_value(off.sanitized()).unwrap()["force_candidate_window"]
            .as_bool()
            .unwrap()
    );
}

#[test]
fn themes_default_to_system_and_round_trip() {
    let old: Config = serde_json::from_str("{}").unwrap();
    assert_eq!(old.theme_mode, "system");
    for mode in ["system", "light", "dark"] {
        let config: Config =
            serde_json::from_value(serde_json::json!({"theme_mode": mode})).unwrap();
        let saved = serde_json::to_string(&config.sanitized()).unwrap();
        let restored: Config = serde_json::from_str(&saved).unwrap();
        assert_eq!(restored.theme_mode, mode);
    }
    let unknown: Config =
        serde_json::from_value(serde_json::json!({"theme_mode": "unknown"})).unwrap();
    assert_eq!(unknown.sanitized().theme_mode, "system");
}

#[test]
fn old_configs_keep_both_symbol_options_off_and_save_them_independently() {
    let old: Config = serde_json::from_str("{}").unwrap();
    assert!(!old.symbol_input && !old.symbol_input_double_press);
    for parent in [false, true] {
        for double in [false, true] {
            let config = Config {
                symbol_input: parent,
                symbol_input_double_press: double,
                ..old.clone()
            };
            let restored: Config =
                serde_json::from_str(&serde_json::to_string(&config).unwrap()).unwrap();
            assert_eq!(restored.sanitized(), config);
        }
    }
}

#[test]
fn voice_strip_trailing_period_defaults_on_for_old_configs_and_round_trips() {
    let old: Config = serde_json::from_str("{}").unwrap();
    assert!(old.voice_strip_trailing_period);
    for enabled in [false, true] {
        let config = Config {
            voice_strip_trailing_period: enabled,
            ..old.clone()
        };
        let saved = serde_json::to_string(&config.sanitized()).unwrap();
        let restored: Config = serde_json::from_str(&saved).unwrap();
        assert_eq!(restored.voice_strip_trailing_period, enabled);
    }
}

#[test]
fn default_config_matches_the_shared_fixture() {
    let actual = serde_json::to_value(Config::default()).unwrap();
    let text = serde_json::to_string_pretty(&actual).unwrap() + "\n";
    // 增删设置字段后设置 FREETYPE_UPDATE_FIXTURES=1 重跑一次即可更新夹具，再同步 Go 结构。
    if std::env::var_os("FREETYPE_UPDATE_FIXTURES").is_some() {
        std::fs::write(FIXTURE, &text).unwrap();
    }
    let expected: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(FIXTURE).unwrap()).unwrap();
    assert_eq!(
        actual, expected,
        "Config 字段或默认值已变化；用 FREETYPE_UPDATE_FIXTURES=1 更新夹具，并同步 windows/app/protocol.go"
    );
}
