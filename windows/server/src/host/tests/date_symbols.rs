use super::*;

#[test]
fn candidate_options_only_list_crowded_trigger_groups() {
    let mut host = host("candidate-catalogs");
    configure(&mut host, |c| {
        c.date_formats = vec!["%d/%m/%Y".into()];
        c.hidden_candidate_options = vec!["date:%d/%m/%Y".into()];
    });
    let result = host.handle(1, Request::GetCandidateOptions);
    assert!(result.ok, "{result:?}");
    let rows = result.candidate_options.unwrap();
    assert!(rows.iter().any(|r| r.id == "date:%d/%m/%Y"));
    assert_eq!(rows.iter().filter(|r| r.group == "时间").count(), 6);
    for pattern in wowtype_core::datetime::DATETIME_FORMATS {
        assert!(rows
            .iter()
            .any(|r| r.id == format!("datetime:{pattern}") && r.group == "日期和时间"));
    }
    assert_eq!(rows.iter().filter(|r| r.group == "积分").count(), 6);
    assert_eq!(rows.iter().filter(|r| r.group == "括号").count(), 5);
    assert!(!rows
        .iter()
        .any(|r| matches!(r.group.as_str(), "箭头" | "星期" | "表情")));
    assert!(rows.iter().all(|r| !r.id.starts_with("emoji:")));
    let unique: std::collections::HashSet<_> = rows.iter().map(|r| &r.id).collect();
    assert_eq!(unique.len(), rows.len());
    cleanup(&host);
}

#[test]
fn crowded_symbol_choices_keep_words_and_do_not_change_small_groups() {
    let mut host = host("crowded-symbols");
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(wowtype_core::MemoryLexicon::from_tsv_str(
            "ji fen\t积分\t1000\nji fen\t几分\t900\nkuo hao\t括号\t1000\njian tou\t箭头\t1000\n"
        ).unwrap()),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    configure(&mut host, |c| {
        c.page_size = 7;
        c.emoji_suggest = false;
        c.symbol_suggest = true;
    });
    let before = typing(&mut host, "jifen");
    assert!(before.candidates.contains(&"∰".into()));
    assert!(!before.candidates.contains(&"几分".into()));
    press(&mut host, keysym::ESCAPE);
    configure(&mut host, |c| {
        c.hidden_candidate_options = ["∬", "∭", "∮", "∯", "∰"]
            .iter()
            .map(|s| format!("symbol:积分:{s}"))
            .collect()
    });
    let after = typing(&mut host, "jifen");
    assert!(after.candidates.contains(&"积分".into()) && after.candidates.contains(&"几分".into()));
    assert!(after.candidates.contains(&"∫".into()));
    assert!(!after.candidates.contains(&"∰".into()));
    press(&mut host, keysym::ESCAPE);
    let arrows = typing(&mut host, "jiantou");
    for symbol in ["→", "←", "↑", "↓"] {
        assert!(arrows.candidates.contains(&symbol.into()));
    }
    cleanup(&host);
}

#[test]
fn date_time_candidate_selection_survives_save_and_keeps_trigger_words() {
    let mut host = host("datetime-visible");
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(
            wowtype_core::MemoryLexicon::from_tsv_str(
                "ri qi\t日期\t1000\nshi jian\t时间\t1000\nxing qi\t星期\t1000\nri qi shi jian\t日期时间\t1000\n",
            )
            .unwrap(),
        ),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    let mut value = serde_json::to_value(&host.config).unwrap();
    value["date_time"] = true.into();
    value["page_size"] = 9.into();
    value["date_formats"] = serde_json::json!(["%Y-%m-%d", "%Y/%m/%d"]);
    value["hidden_candidate_options"] = serde_json::json!([
        "date:%Y-%m-%d",
        "time:%H:%M:%S",
        "time:%Y-%m-%d %H:%M",
        "time:%Y-%m-%d %H:%M:%S",
        "time:%-H时%-M分",
        "time:%Y年%-m月%-d日 %H:%M",
        "datetime:%Y/%m/%d %H:%M",
        "date:%Y.%m.%d"
    ]);
    let config: Config = serde_json::from_value(value.clone()).unwrap();
    assert!(host.handle(1, Request::SetConfig { config }).ok);
    let saved = serde_json::to_value(host.store.load_config()).unwrap();
    assert_eq!(
        saved["hidden_candidate_options"],
        value["hidden_candidate_options"]
    );
    let now = wowtype_core::session::system_time().unwrap();
    let date = typing(&mut host, "rq");
    assert!(!date
        .candidates
        .contains(&wowtype_core::datetime::format_date("%Y-%m-%d", &now).unwrap()));
    assert!(date
        .candidates
        .contains(&wowtype_core::datetime::format_date("%Y/%m/%d", &now).unwrap()));
    press(&mut host, keysym::ESCAPE);
    let time = typing(&mut host, "shijian");
    assert_eq!(time.candidates[0], "时间");
    assert!(time
        .candidates
        .contains(&wowtype_core::datetime::format_date("%H:%M", &now).unwrap()));
    assert!(!time
        .candidates
        .contains(&wowtype_core::datetime::format_date("%Y-%m-%d %H:%M", &now).unwrap()));
    press(&mut host, keysym::ESCAPE);
    for input in ["rqsj", "riqishijian", "datetime"] {
        let combined = typing(&mut host, input);
        assert!(
            combined
                .candidates
                .iter()
                .any(|s| s.contains('年') && s.contains(':')),
            "{input}: {:?}",
            combined.candidates
        );
        assert!(!combined
            .candidates
            .iter()
            .any(|s| s.contains('/') && s.contains(':')));
        press(&mut host, keysym::ESCAPE);
    }
    let week = typing(&mut host, "xingqi");
    assert_eq!(week.candidates[0], "星期");
    assert!(week
        .candidates
        .contains(&wowtype_core::datetime::format_date("星期{星期}", &now).unwrap()));
    cleanup(&host);
}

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
    assert!(old.hidden_candidate_options.is_empty());
    cleanup(&host);
}

#[test]
fn date_preference_sync_is_retained_without_multiplying_counts() {
    let mut a = host("date-sync-a");
    let mut b = host("date-sync-b");
    configure(&mut a, |c| {
        c.hidden_candidate_options = vec!["time:%H:%M:%S".into(), "symbol:积分:∰".into()]
    });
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
        assert_eq!(
            b.config.hidden_candidate_options,
            a.config.hidden_candidate_options
        );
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
