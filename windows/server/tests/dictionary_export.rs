use freetype_protocol::Request;
use freetype_server::{host::Host, store::Store};
use std::sync::Arc;
use wowtype_core::{BigramLm, Engine, MemoryLexicon};

#[test]
fn dictionary_export_merges_selected_sources_and_preserves_readings_and_codes() {
    let root = std::env::temp_dir().join(format!("freetype-word-export-{}", std::process::id()));
    std::fs::create_dir_all(root.join("dicts")).unwrap();
    std::fs::write(
        root.join("dicts/专业.txt"),
        "重庆\tchong'qing\t100\n重行\tchong xing\t90\n重行\tzhong hang\t80\n",
    )
    .unwrap();
    std::fs::write(root.join("dicts/未选择.txt"), "不导出\tbu dao chu\t1\n").unwrap();
    let mut host = Host::new(Store::new(root.clone()));
    let engine = Engine::new(
        Arc::new(MemoryLexicon::new()),
        Arc::new(BigramLm::default()),
    );
    engine.add_user_word("chong qing", "重庆", 5000.0).unwrap();
    engine.add_user_word("github", "GitHub", 1000.0).unwrap();
    host.install_engine(Ok(engine));
    let output = root.join("export.tsv");
    let request: Request = serde_json::from_value(serde_json::json!({
        "op":"export_dictionary_words", "path":output, "dictionaries":["专业"], "learning":true, "main_lexicon":false
    })).expect("个人词库导出请求应可用");
    let result = host.handle(0, request);
    assert!(result.ok, "{result:?}");
    let content = std::fs::read_to_string(&output).unwrap();
    assert_eq!(content.lines().count(), 4, "同词同读音合并，同词异读保留");
    assert!(content.contains("重庆\tchong qing\t5000\n"));
    assert!(content.contains("重行\tchong xing\t90\n"));
    assert!(content.contains("重行\tzhong hang\t80\n"));
    assert!(content.contains("GitHub\tgithub\t1000\n"));
    assert!(!content.contains("不导出"));
    for names in [vec!["不存在"], vec!["../专业"]] {
        let request = serde_json::from_value(serde_json::json!({
            "op":"export_dictionary_words", "path":output, "dictionaries":names, "learning":false, "main_lexicon":false
        })).unwrap();
        assert!(!host.handle(0, request).ok);
        assert_eq!(
            std::fs::read_to_string(&output).unwrap(),
            content,
            "失败不能破坏已有导出"
        );
    }
}

#[test]
fn dictionary_export_handles_main_lexicon_and_rejects_empty_or_invalid_sources() {
    let root = std::env::temp_dir().join(format!("freetype-main-export-{}", std::process::id()));
    std::fs::create_dir_all(&root).unwrap();
    let main = root.join("main.tsv");
    std::fs::write(&main, "# 自定义主库\nchong qing\t重庆\t1200\n").unwrap();
    let mut host = Host::new(Store::new(root.clone()));
    host.install_engine(Ok(Engine::new(
        Arc::new(MemoryLexicon::new()),
        Arc::new(BigramLm::default()),
    )));
    let mut config = host.config().clone();
    config.lexicon = main.to_string_lossy().into();
    assert!(host.handle(0, Request::SetConfig { config }).ok);
    let output = root.join("words.tsv");
    let export = |main_lexicon| {
        serde_json::from_value(serde_json::json!({"op":"export_dictionary_words","path":output,"dictionaries":[],"learning":false,"main_lexicon":main_lexicon})).unwrap()
    };
    assert!(!host.handle(0, export(false)).ok);
    assert!(host.handle(0, export(true)).ok);
    assert_eq!(
        std::fs::read_to_string(&output).unwrap(),
        "重庆\tchong qing\t1200\n"
    );
    std::fs::write(&main, "chong qing\t重庆\tNaN\n").unwrap();
    assert!(!host.handle(0, export(true)).ok, "无效词频不能写成零");
    assert_eq!(
        std::fs::read_to_string(&output).unwrap(),
        "重庆\tchong qing\t1200\n"
    );
}
