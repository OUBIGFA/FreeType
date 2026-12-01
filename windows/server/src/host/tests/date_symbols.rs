use super::*;

#[test]
fn custom_date_settings_preview_validation_and_restart() {
    let mut host = host("date-symbol-settings");
    let formats = vec!["%d/%m/%Y".to_string(), "%Y年%-m月%-d日".into()];
    let result = host.handle(
        1,
        Request::PreviewDateFormats {
            formats: formats.clone(),
        },
    );
    assert!(result.ok, "{result:?}");
    assert_eq!(result.date_format_preview.unwrap().len(), 2);
    configure(&mut host, |c| {
        c.date_formats = formats.clone();
        c.symbol_suggest = false;
    });
    let saved = host.store.load_config();
    assert_eq!(saved.date_formats, formats);
    assert!(!saved.symbol_suggest);
    let mut invalid = saved.clone();
    invalid.date_formats = vec!["%Q".into()];
    assert!(!host.handle(1, Request::SetConfig { config: invalid }).ok);
    assert_eq!(host.config.date_formats, formats);
    assert_eq!(host.store.load_config().date_formats, formats);
    let old: Config = serde_json::from_str("{}").unwrap();
    assert_eq!(
        old.date_formats,
        wowtype_core::datetime::default_date_formats()
    );
    assert!(old.symbol_suggest);
    cleanup(&host);
}

#[test]
fn date_preference_sync_is_retained_without_multiplying_counts() {
    let mut a = host("date-sync-a");
    let mut b = host("date-sync-b");
    let engine = a.engine.as_ref().unwrap();
    let mut session = wowtype_core::session::Session::with_engine(engine);
    for _ in 0..2 {
        session.append("rq");
        let index = session
            .candidates()
            .iter()
            .position(|c| c.date_format.as_deref() == Some("%Y/%m/%d"))
            .unwrap();
        session.choose(index);
    }
    let file = a.data_dir().join("date-sync.json").display().to_string();
    assert!(
        a.handle(1, Request::ExportSyncSettings { path: file.clone() })
            .ok
    );
    for _ in 0..2 {
        let expected = b.data_dir().join("date-before.json").display().to_string();
        assert!(
            b.handle(
                1,
                Request::ExportSyncSettings {
                    path: expected.clone()
                }
            )
            .ok
        );
        let request: Request = serde_json::from_value(
            serde_json::json!({"op":"merge_sync_settings", "path":file, "expected_path":expected}),
        )
        .unwrap();
        let result = b.handle(1, request);
        assert!(result.ok, "{result:?}");
    }
    let exported: serde_json::Value =
        serde_json::from_str(&b.engine.as_ref().unwrap().export_learning().unwrap()).unwrap();
    let rows = exported["codes"].as_array().unwrap();
    let row = rows
        .iter()
        .find(|r| r[0] == "datetime:date" && r[1] == "%Y/%m/%d")
        .expect("同步不能丢掉格式偏好");
    assert_eq!(row[2], 2.0);
    // Old exports included codes in the payload but no per-code journal records.
    let mut legacy: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(&file).unwrap()).unwrap();
    legacy["sync_records"]["records"]
        .as_object_mut()
        .unwrap()
        .retain(|key, _| !key.starts_with("[\"codes\","));
    let old_file = a.data_dir().join("old-date-sync.json");
    std::fs::write(&old_file, legacy.to_string()).unwrap();
    let expected = b.data_dir().join("date-before.json").display().to_string();
    assert!(
        b.handle(
            1,
            Request::ExportSyncSettings {
                path: expected.clone()
            }
        )
        .ok
    );
    let result = b.handle(1, serde_json::from_value(serde_json::json!({"op":"merge_sync_settings", "path":old_file, "expected_path":expected})).unwrap());
    assert!(result.ok, "{result:?}");
    // Clearing learning must travel as deletion, and replaying the old snapshot must not revive it.
    assert!(a.handle(1, Request::ClearLearned).ok);
    assert!(
        a.handle(1, Request::ExportSyncSettings { path: file.clone() })
            .ok
    );
    assert!(
        b.handle(
            1,
            Request::ExportSyncSettings {
                path: expected.clone()
            }
        )
        .ok
    );
    let result = b.handle(
        1,
        serde_json::from_value(
            serde_json::json!({"op":"merge_sync_settings", "path":file, "expected_path":expected}),
        )
        .unwrap(),
    );
    assert!(result.ok, "{result:?}");
    let exported: serde_json::Value =
        serde_json::from_str(&b.engine.as_ref().unwrap().export_learning().unwrap()).unwrap();
    assert!(exported["codes"].as_array().unwrap().is_empty());
    cleanup(&a);
    cleanup(&b);
}
