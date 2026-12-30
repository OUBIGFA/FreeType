//! 组字、选词翻页、标点、补全、计算器、工具栏与其他按键处理。
use super::*;

#[test]
fn lagging_surrounding_text_cannot_change_chinese_punctuation_after_commit() {
    let mut host = host("lagging-punctuation");
    host.handle(
        1,
        Request::Focus {
            active: true,
            before: Some("1:1".into()),
        },
    );
    typing(&mut host, "nihao");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some(" 你好"));
    let dot = host
        .handle(
            1,
            Request::Key {
                key: Key {
                    keysym: '.' as u32,
                    modifiers: 0,
                    test: false,
                },
                before: Some("1:1".into()),
            },
        )
        .frame
        .unwrap();
    assert_eq!(
        dot.commit.as_deref(),
        Some("。"),
        "宿主迟报的数字不能盖掉刚上屏的汉字"
    );
    let dot = host
        .handle(
            1,
            Request::Key {
                key: Key {
                    keysym: '.' as u32,
                    modifiers: 0,
                    test: false,
                },
                before: Some("3".into()),
            },
        )
        .frame
        .unwrap();
    assert!(
        dot.commit.as_deref() == Some(".") || !dot.handled,
        "真挪到其他数字后仍输出半角"
    );
    cleanup(&host);
}

#[test]
fn lookup_modes_commit_only_selected_text_and_keep_raw_enter_unchanged() {
    let Some(resources) = std::env::var_os("FREETYPE_TEST_INPUT_TOOLS") else {
        return;
    };
    let mut host = host("lookup-modes");
    host.engine_ref()
        .unwrap()
        .load_input_tools(resources)
        .unwrap();
    let open = |host: &mut Host, command: &str| {
        let request = serde_json::from_value(serde_json::json!({"op":"command","command":command}))
            .expect("查询模式入口");
        let response = host.handle(1, request);
        assert!(response.ok);
        response.frame.unwrap()
    };
    assert!(open(&mut host, "english_candidates")
        .title
        .as_deref()
        .unwrap()
        .contains("英文"));
    let frame = typing(&mut host, "inspiteof");
    assert!(
        frame.vertical,
        "带音标和释义的候选按行显示，不能撑成超长横条"
    );
    assert!(frame.annotations.iter().any(|text| !text.is_empty()));
    let index = frame
        .candidates
        .iter()
        .position(|text| text == "in spite of")
        .expect("短语候选");
    let selected = host.handle(1, Request::Select { index }).frame.unwrap();
    assert_eq!(selected.commit.as_deref(), Some("in spite of "));
    assert!(
        selected.title.as_deref().unwrap().contains("英文"),
        "英文模式持续输入，Esc 或快捷键退出"
    );
    typing(&mut host, "conectivity");
    assert_eq!(
        press(&mut host, keysym::RETURN).commit.as_deref(),
        Some("conectivity")
    );
    press(&mut host, keysym::ESCAPE);
    open(&mut host, "radical_lookup");
    let frame = typing(&mut host, "ririri");
    let index = frame
        .candidates
        .iter()
        .position(|text| text == "晶")
        .unwrap();
    assert_eq!(
        host.handle(1, Request::Select { index })
            .frame
            .unwrap()
            .commit
            .as_deref(),
        Some("晶")
    );
    assert!(
        press(&mut host, 'n' as u32).preedit.starts_with('n'),
        "查字上屏后返回普通拼音"
    );
    cleanup(&host);
}

#[test]
fn inline_space_separator_changes_only_display_and_preserves_selection() {
    let mut host = host("inline-spaces");
    configure(&mut host, |c| c.inline_preedit = "spaces".into());
    let frame = typing(&mut host, "nihao");
    assert_eq!(frame.inline_preedit.as_deref(), Some("ni hao"));
    assert_eq!(frame.preedit, "ni'hao", "候选窗仍展示原来的拼音分词");
    assert_eq!(frame.inline_cursor, 6);
    assert_eq!(
        key_with(&mut host, 1, 0x20, 0).commit.as_deref(),
        Some("你好")
    );
    assert_eq!(
        Host::new(Store::new(host.data_dir().to_path_buf()))
            .config()
            .inline_preedit,
        "spaces"
    );
    cleanup(&host);
}

#[test]
fn long_word_completion_shows_plain_candidates_commits_and_persists_its_switch() {
    let mut host = host("long-completion");
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(wowtype_core::MemoryLexicon::from_tsv_str(
            "zhong hua ren min\t中华人民\t3000\nzhong hua ren min gong he guo\t中华人民共和国\t6000\n").unwrap()),
        std::sync::Arc::new(wowtype_core::BigramLm::default()))));
    configure(&mut host, |config| {
        config.typo_mark = false;
        config.pin_badge = "off".into();
    });
    let frame = typing(&mut host, "zhonghuarenmin");
    assert_eq!(frame.candidates[0], "中华人民");
    assert_eq!(frame.candidates[1], "中华人民共和国");
    assert!(
        frame.badges.is_empty(),
        "补全候选应和普通候选一样显示，不附加标记"
    );
    assert!(frame.pin_slots[1].is_none());
    assert_eq!(
        press(&mut host, '2' as u32).commit.as_deref(),
        Some("中华人民共和国")
    );
    configure(&mut host, |config| config.long_word_completion = false);
    assert!(!typing(&mut host, "zhonghuarenmin")
        .candidates
        .contains(&"中华人民共和国".into()));
    assert!(
        !Host::new(Store::new(host.data_dir().to_path_buf()))
            .config()
            .long_word_completion
    );
    cleanup(&host);
}

#[test]
fn letters_compose_and_space_commits() {
    let mut host = host("compose");
    let frame = typing(&mut host, "nihao");
    assert!(frame.handled);
    assert_eq!(frame.candidates[0], "你好");
    assert!(frame.forgettable);
    assert_eq!(frame.font_family, freetype_protocol::DEFAULT_FONT);
    assert_eq!(
        frame.candidate_style, "pink",
        "候选窗拿到设置里的强调色，默认粉色"
    );
    assert_eq!(frame.candidate_skin, None, "内置样式不下发自定义皮肤颜色");
    let frame = press(&mut host, 0x20);
    assert_eq!(frame.commit.as_deref(), Some("你好"));
    assert!(frame.preedit.is_empty());
    assert!(frame.candidates.is_empty());
    cleanup(&host);
}

#[test]
fn custom_candidate_skin_is_sent_only_when_selected_and_preserved_in_config() {
    let mut host = host("custom-skin");
    configure(&mut host, |c| {
        c.candidate_style = "custom".into();
        c.candidate_skin = freetype_protocol::CandidateSkin {
            background: " #FBF8F1 ".into(),
            border: "#E2D9C8".into(),
            text: "#2C261F".into(),
            muted: "#7A7062".into(),
            accent: "#B45309".into(),
            accent_text: "#FFFFFF".into(),
            accent_fill: false,
        };
    });
    let frame = typing(&mut host, "ni");
    assert_eq!(frame.candidate_style, "custom");
    let skin = frame
        .candidate_skin
        .expect("选择自定义配色时应下发皮肤颜色");
    assert_eq!(skin.background, "#fbf8f1");
    assert_eq!(skin.accent, "#b45309");
    assert!(!skin.accent_fill);

    configure(&mut host, |c| c.candidate_style = "blue".into());
    let frame = typing(&mut host, "h");
    assert_eq!(frame.candidate_style, "blue");
    assert_eq!(frame.candidate_skin, None);
    assert_eq!(
        host.config.candidate_skin.background, "#fbf8f1",
        "切回内置样式后应保留自定义配色"
    );
    cleanup(&host);
}

#[test]
fn punctuation_commits_candidate_then_mark() {
    let mut host = host("punct");
    typing(&mut host, "nihao");
    let frame = press(&mut host, ',' as u32);
    assert!(frame.handled);
    assert_eq!(frame.commit.as_deref(), Some("你好，"));
    assert_eq!(press(&mut host, '.' as u32).commit.as_deref(), Some("。"));
    let frame = press(&mut host, '1' as u32);
    assert!(!frame.handled, "没在组字时数字交给应用");
    assert_eq!(
        press(&mut host, '.' as u32).commit.as_deref(),
        Some("."),
        "数字后面原样"
    );
    press(&mut host, '1' as u32);
    assert_eq!(
        press(&mut host, '\\' as u32).commit.as_deref(),
        Some("、"),
        "数字后面顿号默认仍为全角"
    );
    cleanup(&host);
}

#[test]
fn digit_punctuation_options_and_exceptions() {
    let mut host = host("digit-punct");
    // 默认开启数字标点保持半角与例外，且默认仅勾选顿号
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, ':' as u32).commit.as_deref(), Some(":"));
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, '\\' as u32).commit.as_deref(), Some("、"));

    // 勾选冒号、圆括号作为数字后全角例外
    configure(&mut host, |c| {
        c.digit_punct_fullwidth = digit_punct::DUNHAO | digit_punct::COLON | digit_punct::PAREN;
    });
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, ':' as u32).commit.as_deref(), Some("："));
    press(&mut host, '2' as u32);
    let frame = press(&mut host, '(' as u32);
    assert_eq!(
        (frame.commit.as_deref(), frame.caret_back),
        (Some("（）"), 1)
    );
    press(&mut host, '3' as u32);
    assert_eq!(
        press(&mut host, '.' as u32).commit.as_deref(),
        Some("."),
        "未勾选的句号仍保持半角"
    );

    // 关掉例外开关：数字后面的顿号、冒号也全部保持半角
    configure(&mut host, |c| c.digit_punct_exceptions = false);
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, '\\' as u32).commit.as_deref(), Some("\\"));
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, ':' as u32).commit.as_deref(), Some(":"));

    // 关掉数字标点保持半角：数字后面的标点一律按全角输出
    configure(&mut host, |c| c.digit_halfwidth_punct = false);
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, '.' as u32).commit.as_deref(), Some("。"));
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, ',' as u32).commit.as_deref(), Some("，"));
    cleanup(&host);
}

#[test]
fn numeric_halfwidth_punct_retyped_after_backspace_becomes_fullwidth() {
    let mut host = host("punct-retype");
    press(&mut host, '1' as u32);
    assert_eq!(press(&mut host, ',' as u32).commit.as_deref(), Some(","));
    press_with_before(&mut host, freetype_protocol::keysym::BACKSPACE, "1,");
    assert_eq!(
        press_with_before(&mut host, ',' as u32, "1")
            .commit
            .as_deref(),
        Some("，"),
        "紧接退格后重打同一标点应输出中文全角"
    );
    // 换成别的标点或中间按了其他键不触发
    press(&mut host, '2' as u32);
    assert_eq!(press(&mut host, '.' as u32).commit.as_deref(), Some("."));
    press_with_before(&mut host, freetype_protocol::keysym::BACKSPACE, "2.");
    assert_eq!(
        press_with_before(&mut host, ',' as u32, "2")
            .commit
            .as_deref(),
        Some(",")
    );
    cleanup(&host);
}

#[test]
fn corner_quotes_replace_curved_double_quotes() {
    let mut host = host("corner-quotes");
    configure(&mut host, |c| c.corner_quotes = true);
    let frame = press(&mut host, '"' as u32);
    assert_eq!(
        (frame.commit.as_deref(), frame.caret_back),
        (Some("「」"), 1)
    );
    let single = press(&mut host, '\'' as u32);
    assert_eq!(
        (single.commit.as_deref(), single.caret_back),
        (Some("‘’"), 1)
    );

    configure(&mut host, |c| c.auto_pair = false);
    assert_eq!(press(&mut host, '"' as u32).commit.as_deref(), Some("「"));
    typing(&mut host, "nihao");
    assert_eq!(
        press(&mut host, '"' as u32).commit.as_deref(),
        Some("你好」")
    );
    assert_eq!(press(&mut host, '"' as u32).commit.as_deref(), Some("「"));

    configure(&mut host, |c| c.fullwidth_punct = false);
    assert_eq!(press(&mut host, '"' as u32).commit.as_deref(), Some("\""));
    cleanup(&host);
}

#[test]
fn auto_pair_puts_caret_inside() {
    let mut host = host("pair");
    let frame = press(&mut host, '(' as u32);
    assert_eq!(frame.commit.as_deref(), Some("（）"));
    assert_eq!(frame.caret_back, 1);
    let frame = press(&mut host, '"' as u32);
    assert_eq!(frame.commit.as_deref(), Some("“”"));
    typing(&mut host, "nihao");
    let frame = press(&mut host, '<' as u32);
    assert_eq!(frame.commit.as_deref(), Some("你好《》"));
    assert_eq!(frame.caret_back, 1);

    configure(&mut host, |c| c.auto_pair = false);
    assert_eq!(press(&mut host, '"' as u32).commit.as_deref(), Some("“"));
    assert_eq!(
        press(&mut host, '"' as u32).commit.as_deref(),
        Some("”"),
        "左右交替"
    );
    let frame = press(&mut host, '(' as u32);
    assert_eq!((frame.commit.as_deref(), frame.caret_back), (Some("（"), 0));
    configure(&mut host, |c| c.fullwidth_punct = false);
    assert_eq!(press(&mut host, ',' as u32).commit.as_deref(), Some(","));
    cleanup(&host);
}

/// 「连打两半时不重复右标点」默认关闭，开启后随成对标点一起告诉 DLL；关掉补全时不生效。
#[test]
fn absorbing_a_typed_closing_mark_follows_its_switch() {
    let mut host = host("pair-absorb");
    let frame = press(&mut host, '(' as u32);
    assert!(frame.pair_enabled && !frame.pair_absorb_closing);
    configure(&mut host, |c| c.auto_pair_absorb_closing = true);
    assert!(press(&mut host, '(' as u32).pair_absorb_closing);
    configure(&mut host, |c| c.auto_pair = false);
    assert!(!press(&mut host, '(' as u32).pair_absorb_closing);
    cleanup(&host);
}

/// 终端里不插入右引号，默认设置下也要能打出右引号。
#[test]
fn terminals_alternate_quotes_while_auto_pair_is_on() {
    let mut host = host("terminal-quotes");
    host.connect(2, "windowsterminal.exe".into());
    for (key, open, close) in [('"', "“", "”"), ('\'', "‘", "’")] {
        for want in [open, close, open, close] {
            let frame = key_with(&mut host, 2, key as u32, 0);
            assert_eq!(frame.commit.as_deref(), Some(want));
            assert_eq!(frame.caret_back, 0);
        }
        // 其他应用照常补全一对。
        let pair = press(&mut host, key as u32);
        assert_eq!(pair.commit, Some(format!("{open}{close}")));
    }
    for want in ["你好“", "你好”"] {
        for c in "nihao".chars() {
            key_with(&mut host, 2, c as u32, 0);
        }
        let frame = key_with(&mut host, 2, '"' as u32, 0);
        assert_eq!(frame.commit.as_deref(), Some(want));
    }
    cleanup(&host);
}

#[test]
fn wrap_selection_only_for_direct_chinese_pairs() {
    let mut host = host("pair-wrap");
    assert!(!press(&mut host, '(' as u32).pair_wrap_selection);
    configure(&mut host, |config| config.auto_pair_wrap_selection = true);
    host.connect(2, "windowsterminal.exe".into());
    assert!(!key_with(&mut host, 2, '(' as u32, 0).pair_wrap_selection);
    for (key, pair) in [
        ('(', "（）"),
        ('[', "【】"),
        ('<', "《》"),
        ('{', "「」"),
        ('"', "“”"),
        ('\'', "‘’"),
    ] {
        let frame = press(&mut host, key as u32);
        assert!(frame.pair_wrap_selection && frame.pair_enabled);
        assert_eq!(frame.commit.as_deref(), Some(pair));
    }
    for key in [')', ']', '>', '}', ','] {
        assert!(!press(&mut host, key as u32).pair_wrap_selection);
    }
    configure(&mut host, |config| config.corner_quotes = true);
    let frame = press(&mut host, '"' as u32);
    assert!(frame.pair_wrap_selection);
    assert_eq!(frame.commit.as_deref(), Some("「」"));
    typing(&mut host, "nihao");
    let frame = press(&mut host, '<' as u32);
    assert_eq!(frame.commit.as_deref(), Some("你好《》"));
    assert!(!frame.pair_wrap_selection);
    configure(&mut host, |config| config.auto_pair = false);
    assert!(!press(&mut host, '(' as u32).pair_wrap_selection);
    configure(&mut host, |config| {
        config.auto_pair = true;
        config.fullwidth_punct = false;
    });
    assert!(!press(&mut host, '(' as u32).pair_wrap_selection);
    cleanup(&host);
}

#[test]
fn test_then_real_key_uses_one_result() {
    let mut host = host("test-key");
    let key = Key {
        keysym: 'n' as u32,
        modifiers: 0,
        test: true,
    };
    let tested = host
        .handle(1, Request::Key { key, before: None })
        .frame
        .unwrap();
    assert!(tested.handled);
    let real = host
        .handle(
            1,
            Request::Key {
                key: Key { test: false, ..key },
                before: None,
            },
        )
        .frame
        .unwrap();
    assert_eq!(tested.page_revision, 0, "按键预判不能发布候选页");
    assert_ne!(real.page_revision, 0);
    assert_eq!(
        Frame {
            page_revision: 0,
            ..real
        },
        tested
    );
    assert_eq!(press(&mut host, 'i' as u32).candidates[0], "你");
    cleanup(&host);
}

#[test]
fn quotes_are_not_flipped_twice_by_test_then_real() {
    let mut host = host("quote-test");
    configure(&mut host, |c| c.auto_pair = false);
    for expected in ["“", "”", "“"] {
        let key = Key {
            keysym: '"' as u32,
            modifiers: 0,
            test: true,
        };
        host.handle(1, Request::Key { key, before: None });
        let frame = host
            .handle(
                1,
                Request::Key {
                    key: Key { test: false, ..key },
                    before: Some("好".into()),
                },
            )
            .frame
            .unwrap();
        assert_eq!(frame.commit.as_deref(), Some(expected));
    }
    cleanup(&host);
}

#[test]
fn test_alone_does_not_change_state() {
    let mut host = host("test-only");
    let key = Key {
        keysym: 'n' as u32,
        modifiers: 0,
        test: true,
    };
    host.handle(1, Request::Key { key, before: None });
    assert!(host.handle(1, Request::Status).ok);
    assert!(
        !press(&mut host, keysym::ESCAPE).handled,
        "没有真的进编辑区，Esc 交给应用"
    );
    cleanup(&host);
}

#[test]
fn emoji_shortcut_toggles_the_panel_like_upstream() {
    let mut host = host("emoji-toggle");
    configure(&mut host, |c| c.hotkey_emoji = "ctrl+shift+e".into());
    let modifiers = modifier::CTRL | modifier::SHIFT;
    let opened = key_with(&mut host, 1, 'e' as u32, modifiers);
    assert!(!opened.candidates.is_empty());
    let repeated = key_with(&mut host, 1, 'e' as u32, modifiers | modifier::REPEAT);
    assert_eq!(
        repeated.candidates, opened.candidates,
        "holding the shortcut must keep the visible panel"
    );
    let key = Key {
        keysym: 'e' as u32,
        modifiers,
        test: true,
    };
    host.handle(1, Request::Key { key, before: None });
    let closed = key_with(&mut host, 1, 'e' as u32, modifiers);
    assert!(
        closed.preedit.is_empty() && closed.candidates.is_empty() && closed.title.is_none(),
        "与上游一样，再按一次表情快捷键应关闭面板"
    );
    cleanup(&host);
}

#[test]
fn shift_click_keeps_the_emoji_panel_only_when_enabled() {
    let mut host = host("emoji-shift-keep");
    configure(&mut host, |c| c.hotkey_emoji = "ctrl+shift+e".into());
    let open = |host: &mut Host| key_with(host, 1, 'e' as u32, modifier::CTRL | modifier::SHIFT);
    let shift_click = |host: &mut Host, revision: u64| {
        host.handle(
            1,
            Request::CandidateAction {
                revision,
                action: CandidateAction::ShiftSelect { index: 1 },
            },
        )
        .frame
        .unwrap()
    };
    let opened = open(&mut host);
    let closed = shift_click(&mut host, opened.page_revision);
    assert_eq!(
        closed.commit.as_deref(),
        Some(opened.candidates[1].as_str())
    );
    assert!(
        closed.candidates.is_empty(),
        "默认关闭：Shift 点选后照常关掉面板"
    );

    configure(&mut host, |c| c.shift_keeps_panel = true);
    let opened = open(&mut host);
    let kept = shift_click(&mut host, opened.page_revision);
    assert_eq!(kept.commit.as_deref(), Some(opened.candidates[1].as_str()));
    assert!(
        !kept.candidates.is_empty(),
        "开启后面板保持打开，可以接着选"
    );
    let again = shift_click(&mut host, kept.page_revision);
    assert!(again.commit.is_some() && !again.candidates.is_empty());
    let last = host
        .handle(
            1,
            Request::CandidateAction {
                revision: again.page_revision,
                action: CandidateAction::Select { index: 0 },
            },
        )
        .frame
        .unwrap();
    assert!(
        last.commit.is_some() && last.candidates.is_empty(),
        "不按 Shift 选择照常关掉面板"
    );
    cleanup(&host);
}

#[test]
fn email_completion_page_keys_match_the_visible_page_arrows() {
    let mut host = host("email-page-keys");
    let first = typing(&mut host, "abc@");
    assert!(first.title.is_none(), "邮箱输入也不能用说明行撑大候选窗");
    let at_top = press(&mut host, keysym::LEFT);
    assert_eq!(at_top.cursor, Some(0), "邮箱补全开头按左键应停在第一项");
    assert!(first.has_next);
    let next = press(&mut host, keysym::PAGE_DOWN);
    assert!(next.has_prev, "邮箱候选显示下一页按钮时 PgDn 也必须翻页");
    assert_ne!(next.candidates, first.candidates);
    let previous = press(&mut host, keysym::PAGE_UP);
    assert_eq!(previous.candidates, first.candidates);
    assert!(!previous.has_prev);
    cleanup(&host);
}

#[test]
fn symbol_strings_default_off_preserves_minus_paging() {
    let mut host = host("symbol-default-off");
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str(
        "ni hao\t你好\t1000\nni hao\t拟好\t900\nni hao\t尼好\t800\nni hao\t逆好\t700\n",
    )
    .unwrap();
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    configure(&mut host, |c| c.page_size = 3);
    let first = typing(&mut host, "nihao");
    assert!(press(&mut host, '=' as u32).has_prev);
    let previous = press(&mut host, '-' as u32);
    assert_eq!(
        previous.candidates, first.candidates,
        "默认按减号应后退翻页"
    );
    assert!(previous.commit.is_none());
    cleanup(&host);
}

#[test]
fn symbol_strings_removing_trigger_restores_pinyin_selection() {
    let mut host = host("symbol-restore-pinyin");
    configure(&mut host, |c| {
        c.symbol_input = true;
        c.autospace = false;
    });
    for mark in ['-', '_'] {
        let first = typing(&mut host, "nihao");
        assert_eq!(
            press(&mut host, mark as u32).preedit,
            format!("nihao{mark}")
        );
        let restored = press(&mut host, keysym::BACKSPACE);
        assert_eq!(
            restored.candidates, first.candidates,
            "删除 {mark} 后恢复中文候选"
        );
        assert_eq!(restored.mode, Mode::Chinese);
        assert_eq!(press(&mut host, '1' as u32).commit.as_deref(), Some("你好"));
    }
    cleanup(&host);
}

#[test]
fn symbol_strings_double_press_only_applies_to_minus() {
    let mut host = host("symbol-double-press");
    configure(&mut host, |c| {
        c.symbol_input = true;
        c.symbol_input_double_press = true;
    });
    for mark in ['-', '_'] {
        let first = typing(&mut host, "nihao");
        if mark == '_' {
            assert_eq!(press(&mut host, mark as u32).preedit, "nihao_");
            assert_eq!(press(&mut host, mark as u32).preedit, "nihao__");
            press(&mut host, keysym::BACKSPACE);
            assert_eq!(
                press(&mut host, keysym::BACKSPACE).candidates,
                first.candidates
            );
            assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("你好"));
            continue;
        }
        // TSF 可重复预判同一个键，预判本身不能算第二次按下。
        let key = Key {
            keysym: mark as u32,
            modifiers: if mark == '_' { modifier::SHIFT } else { 0 },
            test: true,
        };
        for _ in 0..2 {
            let preview = host
                .handle(
                    1,
                    Request::Key {
                        key: key.clone(),
                        before: None,
                    },
                )
                .frame
                .unwrap();
            assert_eq!(
                preview.candidates, first.candidates,
                "mark={mark}, preview={preview:?}"
            );
            assert!(preview.commit.is_none());
        }
        let first_press = key_with(&mut host, 1, key.keysym, key.modifiers);
        assert_eq!(first_press.candidates, first.candidates);
        let second = key_with(&mut host, 1, key.keysym, key.modifiers);
        assert_eq!(second.preedit, format!("nihao{mark}"));
        assert!(second.commit.is_none());
        // 整串输入期间也遵守同一个开关，不悄悄变回单按。
        assert_eq!(
            press(&mut host, mark as u32).preedit,
            format!("nihao{mark}")
        );
        assert_eq!(
            press(&mut host, mark as u32).preedit,
            format!("nihao{mark}{mark}")
        );
        press(&mut host, keysym::BACKSPACE);
        let restored = press(&mut host, keysym::BACKSPACE);
        assert_eq!(restored.candidates, first.candidates);
        assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("你好"));
    }
    cleanup(&host);
}

#[test]
fn symbol_strings_double_press_expires_and_other_actions_interrupt_it() {
    let mut host = host("symbol-double-interrupted");
    configure(&mut host, |c| {
        c.symbol_input = true;
        c.symbol_input_double_press = true;
    });
    for mark in ['-'] {
        typing(&mut host, "nihao");
        press(&mut host, mark as u32);
        std::thread::sleep(std::time::Duration::from_millis(450));
        let slow = press(&mut host, mark as u32);
        assert_eq!(slow.candidates[0], "你好", "慢按不能进入连接串");
        let repeated = key_with(&mut host, 1, mark as u32, modifier::REPEAT);
        assert_eq!(repeated.candidates[0], "你好", "长按不能代替第二次按下");
        assert_eq!(press(&mut host, mark as u32).candidates[0], "你好");
        press(&mut host, keysym::LEFT);
        assert_eq!(
            press(&mut host, mark as u32).candidates[0],
            "你好",
            "移动候选后不能组成双按"
        );
        host.handle(1, Request::Page { next: false });
        assert_eq!(
            press(&mut host, mark as u32).candidates[0],
            "你好",
            "鼠标翻页打断连按"
        );
        press(&mut host, 'a' as u32);
        press(&mut host, keysym::BACKSPACE);
        assert_eq!(
            press(&mut host, mark as u32).candidates[0],
            "你好",
            "其他按键打断连按"
        );
        press(&mut host, keysym::ESCAPE);
    }
    // 关闭父项时即使保存过双按偏好，也不得接管下划线标点。
    configure(&mut host, |c| c.symbol_input = false);
    typing(&mut host, "nihao");
    assert_eq!(
        press(&mut host, '_' as u32).commit.as_deref(),
        Some("你好——")
    );
    cleanup(&host);
}

#[test]
fn symbol_strings_restore_case_and_shuangpin_and_ignore_disabled_page_key() {
    let mut host = host("symbol-restore-codes");
    for shuangpin in [false, true] {
        configure(&mut host, |c| {
            c.shuangpin = shuangpin;
            c.shuangpin_scheme = "xiaohe".into();
            c.symbol_input = true;
            c.symbol_input_double_press = true;
            c.page_keys = 0;
        });
        for code in if shuangpin {
            ["nihc", "NiHc"]
        } else {
            ["nihao", "NiHao"]
        } {
            for mark in ['-', '_'] {
                let first = typing(&mut host, code);
                if mark == '-' {
                    let waiting = press(&mut host, mark as u32);
                    assert_eq!(waiting.candidates, first.candidates);
                    assert!(waiting.commit.is_none(), "关闭翻页键也不能提前提交标点");
                }
                assert_eq!(
                    press(&mut host, mark as u32).preedit,
                    format!("{code}{mark}")
                );
                press(&mut host, '4' as u32);
                press(&mut host, keysym::BACKSPACE);
                let restored = press(&mut host, keysym::BACKSPACE);
                assert_eq!(restored.preedit, first.preedit);
                assert_eq!(restored.candidates, first.candidates);
                assert_eq!(restored.labels, first.labels);
                assert_eq!(
                    press(&mut host, keysym::RETURN).commit.as_deref(),
                    Some(code)
                );
            }
        }
    }
    cleanup(&host);
}

#[test]
fn symbol_strings_keep_case_digits_and_symbols_until_commit() {
    let mut host = host("symbol-strings");
    for shuangpin in [false, true] {
        configure(&mut host, |c| {
            c.shuangpin = shuangpin;
            c.symbol_input = true;
            c.autospace = false;
            // 连续输入不依赖邮箱补全或中英混输，也不靠英文词表命中。
            c.email_completion = false;
            c.mixed_english = false;
        });
        for text in [
            "GPT-4",
            "gpt-4",
            "Gpt_4",
            "foo_bar",
            "xzq-7_A",
            "nihao_",
            "GPT-4.1",
            "foo_bar@1",
        ] {
            let mut typed = String::new();
            for ch in text.chars() {
                typed.push(ch);
                let key = Key {
                    keysym: ch as u32,
                    modifiers: if ch.is_ascii_uppercase() || ch == '_' {
                        modifier::SHIFT
                    } else {
                        0
                    },
                    test: true,
                };
                let preview = host
                    .handle(
                        1,
                        Request::Key {
                            key: key.clone(),
                            before: None,
                        },
                    )
                    .frame
                    .unwrap();
                let actual = host
                    .handle(
                        1,
                        Request::Key {
                            key: Key { test: false, ..key },
                            before: None,
                        },
                    )
                    .frame
                    .unwrap();
                assert!(preview.handled && actual.handled, "{text}: {typed}");
                assert!(
                    actual.commit.is_none(),
                    "{text} 提前上屏: {:?}",
                    actual.commit
                );
                if typed.contains(['-', '_']) {
                    assert_eq!(actual.preedit, typed, "shuangpin={shuangpin}");
                    assert_eq!(actual.candidates[0], typed);
                    assert!(actual.title.is_none(), "连续输入不能向普通候选窗加说明行");
                    assert_eq!(actual.panel, Panel::Normal);
                    assert!(
                        actual.labels.iter().all(String::is_empty),
                        "数字是正文，不标选词序号"
                    );
                    assert_eq!(preview.preedit, actual.preedit, "预判不能重复插入字符");
                }
            }
            assert_eq!(
                press(&mut host, keysym::RETURN).commit.as_deref(),
                Some(text)
            );
        }
    }
    cleanup(&host);
}

#[test]
fn symbol_strings_support_backspace_space_and_cancel() {
    let mut host = host("symbol-edit");
    configure(&mut host, |c| {
        c.autospace = false;
        c.symbol_input = true;
    });
    typing(&mut host, "GPT-41");
    assert_eq!(press(&mut host, keysym::BACKSPACE).preedit, "GPT-4");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("GPT-4"));
    typing(&mut host, "foo_bar");
    let cancel = press(&mut host, keysym::ESCAPE);
    assert!(cancel.preedit.is_empty() && cancel.candidates.is_empty());
    assert!(cancel.commit.is_none());
    typing(&mut host, "a_");
    assert_eq!(press(&mut host, keysym::BACKSPACE).preedit, "a");
    assert!(press(&mut host, keysym::BACKSPACE).preedit.is_empty());
    assert_eq!(typing(&mut host, "nihao").candidates[0], "你好");
    assert_eq!(press(&mut host, '1' as u32).commit.as_deref(), Some("你好"));
    cleanup(&host);
}

#[test]
fn symbol_strings_preserve_chinese_paging_punctuation_and_selected_text() {
    let mut host = host("symbol-chinese");
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str(
        "ni hao\t你好\t1000\nni hao\t拟好\t900\nni hao\t尼好\t800\nni hao\t逆好\t700\nshi jie\t世界\t1000\n",
    ).unwrap();
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    configure(&mut host, |c| {
        c.symbol_input = true;
        c.autospace = false;
        c.page_size = 3;
    });
    let first = typing(&mut host, "nihao");
    assert!(first.has_next);
    let next = press(&mut host, '=' as u32);
    assert!(next.has_prev);
    assert_eq!(
        press(&mut host, keysym::PAGE_UP).candidates,
        first.candidates
    );
    assert_eq!(
        press(&mut host, ',' as u32).commit.as_deref(),
        Some("你好，")
    );
    configure(&mut host, |c| c.page_size = 9);
    let frame = typing(&mut host, "nihaoshijie");
    let index = frame.candidates.iter().position(|s| s == "你好").unwrap();
    let selected = host.handle(1, Request::Select { index }).frame.unwrap();
    assert!(selected.preedit.starts_with("你好"));
    assert_eq!(
        press(&mut host, '_' as u32).commit.as_deref(),
        Some("你好世界——")
    );
    // 没有字母前缀时仍按普通中文标点处理。
    assert_eq!(press(&mut host, '_' as u32).commit.as_deref(), Some("——"));
    cleanup(&host);
}

#[test]
fn symbol_strings_do_not_replace_a_focused_sentence_block() {
    let mut host = host("symbol-sentence-focus");
    configure(&mut host, |c| {
        c.sentence_editor = true;
        c.symbol_input = true;
        c.symbol_input_double_press = true;
    });
    let frame = typing(&mut host, "nihaoshijie");
    let focused = host
        .handle(
            1,
            Request::CandidateAction {
                revision: frame.page_revision,
                action: CandidateAction::SentenceFocus { at: 5 },
            },
        )
        .frame
        .unwrap();
    assert_eq!(focused.sentence.as_ref().unwrap().cursor, Some(5));
    let after = press(&mut host, '-' as u32);
    assert_eq!(
        after.preedit, focused.preedit,
        "正在编辑词块时负号仍是编辑区翻页"
    );
    assert_eq!(after.sentence.as_ref().unwrap().cursor, Some(5));
    assert!(after.commit.is_none());
    cleanup(&host);
}

#[test]
fn composing_swallows_ctrl_combinations() {
    let mut host = host("ctrl");
    typing(&mut host, "ni");
    let frame = key_with(&mut host, 1, 'c' as u32, modifier::CTRL);
    assert!(frame.handled);
    assert!(frame.commit.is_none());
    cleanup(&host);
}

#[test]
fn select_and_page_and_reset() {
    let mut host = host("select");
    configure(&mut host, |c| c.autospace = false);
    typing(&mut host, "ni");
    let frame = host.handle(1, Request::Select { index: 0 }).frame.unwrap();
    assert_eq!(frame.commit.as_deref(), Some("你"));
    typing(&mut host, "hao");
    let frame = host
        .handle(1, Request::Reset { commit: true })
        .frame
        .unwrap();
    assert_eq!(frame.commit.as_deref(), Some("hao"));
    assert!(host.handle(1, Request::Page { next: true }).ok);
    cleanup(&host);
}

#[test]
fn keys_before_engine_loads_still_compose() {
    let dir = std::env::temp_dir().join(format!("freetype-host-noengine-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir.clone()));
    host.handle(
        7,
        Request::Hello {
            session: true,
            app: String::new(),
        },
    );
    assert!(key_with(&mut host, 7, 'n' as u32, 0).handled);
    assert!(!host.handle(7, Request::Status).status.unwrap().ready);
    let _ = std::fs::remove_dir_all(dir);
}

#[test]
fn v_space_opens_toolbar_and_phrases_commit() {
    let mut host = host("toolbar");
    host.handle(
        1,
        Request::SetCommonPhrases {
            phrases: vec!["海淀区".into()],
        },
    );
    typing(&mut host, "v");
    let frame = press(&mut host, 0x20);
    assert!(frame.handled);
    assert_eq!(frame.title.as_deref(), Some("工具栏"));
    assert_eq!(
        frame.candidates,
        vec!["剪贴板", "常用语", "符号", "表情", "英文候选", "拆字查字"]
    );
    assert!(!frame.forgettable);
    let frame = press(&mut host, '2' as u32);
    assert_eq!(frame.panel, Panel::List);
    assert_eq!(frame.candidates, vec!["海淀区"]);
    let frame = press(&mut host, '1' as u32);
    assert_eq!(frame.commit.as_deref(), Some("海淀区"));
    assert!(frame.title.is_none() && frame.candidates.is_empty());

    configure(&mut host, |c| c.toolbar = false);
    typing(&mut host, "v");
    let frame = press(&mut host, 0x20);
    assert_ne!(frame.title.as_deref(), Some("工具栏"));
    cleanup(&host);
}

#[test]
fn emoji_panel_hotkey_records_recent() {
    let mut host = host("emoji");
    configure(&mut host, |c| c.hotkey_emoji = "ctrl+shift+e".into());
    let test = Key {
        keysym: 'E' as u32,
        modifiers: modifier::CTRL | modifier::SHIFT,
        test: true,
    };
    let frame = host
        .handle(
            1,
            Request::Key {
                key: test,
                before: None,
            },
        )
        .frame
        .unwrap();
    assert!(frame.handled && frame.title.is_none(), "test 只说要这个键");
    let frame = key_with(&mut host, 1, 'E' as u32, modifier::CTRL | modifier::SHIFT);
    assert_eq!(frame.panel, Panel::Grid);
    let first = frame.candidates[0].clone();
    let frame = press(&mut host, '1' as u32);
    assert_eq!(frame.commit.as_deref(), Some(first.as_str()));
    let frame = host
        .handle(
            1,
            Request::Command {
                command: Command::EmojiPanel,
            },
        )
        .frame
        .unwrap();
    assert_eq!(frame.candidates[0], first, "最近用过的排最前");
    cleanup(&host);
}

#[test]
fn at_sign_offers_mail_domains() {
    let mut host = host("email");
    let frame = press(&mut host, '@' as u32);
    assert_eq!(frame.preedit, "@");
    assert_eq!(frame.candidates[0], "@qq.com");
    assert_eq!(frame.candidates[1], "@163.com");
    assert_eq!(frame.labels[0], "1", "补全候选支持按序号选择");
    let frame = typing(&mut host, "g");
    assert_eq!(frame.candidates, vec!["@gmail.com"]);
    assert_eq!(frame.labels, vec!["1"]);
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("@gmail.com"));

    let frame = typing(&mut host, "abc@");
    assert_eq!(frame.preedit, "abc@");
    assert_eq!(frame.candidates[0], "@qq.com");
    assert_eq!(
        press(&mut host, keysym::RETURN).commit.as_deref(),
        Some("abc@"),
        "回车原样上屏已输入地址"
    );

    let frame = typing(&mut host, "abc@g");
    assert_eq!(frame.candidates, vec!["@gmail.com"]);
    assert_eq!(frame.labels, vec!["1"]);
    assert_eq!(
        press(&mut host, '1' as u32).commit.as_deref(),
        Some("abc@gmail.com")
    );

    typing(&mut host, "ni");
    let frame = press(&mut host, '@' as u32);
    assert_eq!(frame.preedit, "ni@");
    press(&mut host, keysym::KP_0 + 1);
    press(&mut host, keysym::KP_0 + 2);
    let frame = press(&mut host, keysym::KP_0 + 3);
    assert_eq!(frame.preedit, "ni@123", "数字进编辑区");
    assert_eq!(
        press(&mut host, keysym::RETURN).commit.as_deref(),
        Some("ni@123")
    );
    cleanup(&host);
}

#[test]
fn email_digits_select_visible_candidates_and_keep_literal_digits_available() {
    let mut host = host("email-digits");
    configure(&mut host, |c| {
        c.autospace = false;
        c.page_size = 5;
    });
    let frame = typing(&mut host, "aifreeorg@");
    assert_eq!(
        frame.candidates,
        vec![
            "@qq.com",
            "@163.com",
            "@gmail.com",
            "@outlook.com",
            "@126.com"
        ]
    );
    assert_eq!(frame.labels, ["1", "2", "3", "4", "5"]);
    assert_eq!(
        press(&mut host, '1' as u32).commit.as_deref(),
        Some("aifreeorg@qq.com")
    );
    typing(&mut host, "other@");
    let page = press(&mut host, keysym::PAGE_DOWN);
    assert_eq!(
        press(&mut host, '2' as u32).commit.as_deref(),
        Some(format!("other{}", page.candidates[1]).as_str())
    );
    typing(&mut host, "other@");
    assert_eq!(press(&mut host, keysym::KP_0 + 1).preedit, "other@1");
    press(&mut host, keysym::ESCAPE);
    let frame = typing(&mut host, "other@custom");
    assert_eq!(frame.candidates, vec!["other@custom"]);
    assert_eq!(frame.labels, [""]);
    assert_eq!(press(&mut host, '2' as u32).preedit, "other@custom2");
    cleanup(&host);
}

#[test]
fn site_name_then_period_completes_tld() {
    let mut host = host("tld");
    configure(&mut host, |c| c.autospace = false);
    typing(&mut host, "gmail");
    let frame = press(&mut host, '.' as u32);
    assert_eq!(frame.preedit, "gmail.");
    assert_eq!(frame.candidates[0], ".com");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("gmail.com"));

    let frame = typing(&mut host, "www.baidu.c");
    assert_eq!(frame.preedit, "www.baidu.c");
    assert_eq!(frame.candidates, vec![".com", ".cn", ".com.cn", ".co"]);
    assert_eq!(
        press(&mut host, 0x20).commit.as_deref(),
        Some("www.baidu.com")
    );

    let frame = typing(&mut host, "www.baidu.");
    assert_eq!(frame.candidates[0], ".com");
    assert_eq!(
        press(&mut host, keysym::RETURN).commit.as_deref(),
        Some("www.baidu.")
    );

    // 英文单词也算（引擎首选就是它）
    typing(&mut host, "github");
    assert_eq!(press(&mut host, '.' as u32).preedit, "github.");
    press(&mut host, keysym::ESCAPE);
    // 普通拼音照常是句号
    typing(&mut host, "nihao");
    assert_eq!(
        press(&mut host, '.' as u32).commit.as_deref(),
        Some("你好。")
    );

    configure(&mut host, |c| c.email_completion = false);
    let frame = press(&mut host, '@' as u32);
    assert_eq!(frame.commit.as_deref(), Some("@"));
    cleanup(&host);
}

#[test]
fn calculator_decimals_do_not_start_address_completion() {
    let mut host = host("calculator-decimals");
    for shuangpin in [false, true] {
        configure(&mut host, |c| {
            c.shuangpin = shuangpin;
            c.autospace = false;
        });
        let prefix = if shuangpin { 'V' } else { 'v' };
        for numpad in [true, false] {
            for (expression, expected) in [
                ("1.5+2", "3.5"),
                ("0.1+0.2", "0.3"),
                (".5*2", "1"),
                ("-1.5+2", "0.5"),
                ("(1.5-0.5)/4", "0.25"),
                ("1+2.5", "3.5"),
            ] {
                let input = format!("{prefix}{expression}");
                let mut typed = String::new();
                for c in input.chars() {
                    let sym = match (numpad, c) {
                        (true, '0'..='9') => keysym::KP_0 + c as u32 - '0' as u32,
                        (true, '.') => keysym::KP_DECIMAL,
                        (true, '+') => keysym::KP_ADD,
                        (true, '-') => keysym::KP_SUBTRACT,
                        (true, '*') => keysym::KP_MULTIPLY,
                        (true, '/') => keysym::KP_DIVIDE,
                        _ => c as u32,
                    };
                    typed.push(c);
                    let frame = press(&mut host, sym);
                    assert!(frame.handled, "{input}, numpad={numpad}, at {typed}");
                    assert!(
                        frame.commit.is_none(),
                        "{input} committed early at {typed}: {:?}",
                        frame.commit
                    );
                    assert_eq!(frame.preedit, typed);
                }
                let frame = press(&mut host, '=' as u32);
                assert_eq!(
                    frame.commit.as_deref(),
                    Some(expected),
                    "{input}, numpad={numpad}"
                );
            }
        }
    }
    cleanup(&host);
}

#[test]
fn calculator_labels_and_preview_match_letter_selection() {
    let mut host = host("calculator-letters");
    for shuangpin in [false, true] {
        configure(&mut host, |c| {
            c.shuangpin = shuangpin;
            c.autospace = false;
        });
        let prefix = if shuangpin { "V" } else { "v" };
        let frame = typing(&mut host, &format!("{prefix}1+2"));
        assert_eq!(frame.labels[..3], ["a", "b", "c"]);
        let key = Key {
            keysym: 'b' as u32,
            test: true,
            ..Key::default()
        };
        let preview = host
            .handle(
                1,
                Request::Key {
                    key: key.clone(),
                    before: None,
                },
            )
            .frame
            .unwrap();
        assert_eq!(preview.commit.as_deref(), Some("1+2=3"));
        let actual = host
            .handle(
                1,
                Request::Key {
                    key: Key { test: false, ..key },
                    before: None,
                },
            )
            .frame
            .unwrap();
        assert_eq!(actual.commit, preview.commit);
        let frame = typing(&mut host, &format!("{prefix}123.456"));
        assert!(!frame.labels.is_empty());
        assert_eq!(
            press(&mut host, '$' as u32).commit.as_deref(),
            Some("壹佰贰拾叁元肆角陆分")
        );
    }
    typing(&mut host, "nihao");
    assert!(
        press(&mut host, keysym::LEFT).labels.is_empty(),
        "ordinary candidates retain numeric labels"
    );
    cleanup(&host);
}

#[test]
fn numpad_dot_is_plain_or_starts_completion() {
    let mut host = host("numpad");
    assert_eq!(
        press(&mut host, keysym::KP_DECIMAL).commit.as_deref(),
        Some(".")
    );
    typing(&mut host, "qq");
    let frame = press(&mut host, keysym::KP_DECIMAL);
    assert_eq!(frame.preedit, "qq.");
    assert_eq!(frame.candidates[0], ".com");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("qq.com"));

    // 关闭计算器时，v 仍按普通字母补全网址。
    configure(&mut host, |c| c.calculator = false);
    typing(&mut host, "v");
    let frame = press(&mut host, keysym::KP_DECIMAL);
    assert_eq!(frame.preedit, "v.");
    assert_eq!(frame.candidates[0], ".com");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("v.com"));
    cleanup(&host);
}

#[test]
fn autospace_between_han_and_ascii() {
    let mut host = host("autospace");
    configure(&mut host, |c| c.autospace = true);
    typing(&mut host, "nihao");
    let frame = press(&mut host, 0x20);
    assert_eq!(frame.commit.as_deref(), Some("你好"));
    assert!(frame.want_before);
    host.handle(1, Request::ToggleMode { shift: None });
    let frame = press(&mut host, 'a' as u32);
    assert!(frame.handled);
    assert_eq!(frame.commit.as_deref(), Some(" a"));
    assert!(
        !press(&mut host, 'b' as u32).handled,
        "字母后面的字母照常交给应用"
    );
    host.handle(1, Request::ToggleMode { shift: None });
    typing(&mut host, "shijie");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some(" 世界"));
    // DLL 读到的光标前文字优先
    let key = Key {
        keysym: 'n' as u32,
        modifiers: 0,
        test: false,
    };
    host.handle(
        1,
        Request::Key {
            key,
            before: Some(String::new()),
        },
    );
    typing(&mut host, "i");
    assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some("你"));
    cleanup(&host);
}

#[test]
fn autospace_formats_boundaries_inside_a_single_commit() {
    // 一条中英混合候选会整段上屏，不能只检查它与光标前文字的交界。
    let cases = [
        (
            true,
            true,
            true,
            "自由输入法FreeType第5版",
            "自由输入法 FreeType 第 5 版",
        ),
        (true, true, false, "FreeType第5版", "FreeType 第5版"),
        (true, false, true, "FreeType第5版", "FreeType第 5 版"),
        (
            false,
            true,
            true,
            "自由输入法FreeType第5版",
            "自由输入法FreeType第5版",
        ),
        (
            true,
            true,
            true,
            "你好 FreeType\n第 5 版\tOK，𠀀A",
            "你好 FreeType\n第 5 版\tOK，𠀀 A",
        ),
    ];
    for (i, (enabled, letters, digits, text, expected)) in cases.into_iter().enumerate() {
        let mut host = host(&format!("autospace-inside-{i}"));
        configure(&mut host, |c| {
            c.autospace = enabled;
            c.autospace_letters = letters;
            c.autospace_digits = digits;
        });
        assert!(
            host.handle(
                1,
                Request::SetQuickPhrases {
                    phrases: vec![freetype_protocol::QuickPhrase {
                        code: "dz".into(),
                        text: text.into(),
                        weight: 10
                    }],
                }
            )
            .ok
        );
        typing(&mut host, "dz");
        assert_eq!(press(&mut host, 0x20).commit.as_deref(), Some(expected));
        cleanup(&host);
    }
}

#[test]
fn expanded_panel_marks_cursor_row() {
    let mut host = host("grid");
    let frame = typing(&mut host, "pin");
    assert!(frame.candidates.len() > 1);
    let frame = press(&mut host, keysym::DOWN);
    assert_eq!(frame.panel, Panel::Grid);
    assert_eq!(frame.columns, wowtype_core::session::GRID_COLS);
    assert_eq!(frame.labels[0], "1");
    cleanup(&host);
}

#[test]
fn new_fuzzy_groups_and_yong_iong_match() {
    use freetype_protocol::fuzzy;
    let mut host = host("fuzzy-new");
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str(
        "gai\t改\t100\nwang\t望\t100\nxiong\t兄\t100\ndeng\t灯\t100\nyong\t用\t100\n",
    )
    .unwrap();
    let engine = Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    );
    host.install_engine(Ok(engine));
    configure(&mut host, |c| {
        c.fuzzy = true;
        c.fuzzy_groups = fuzzy::AN_AI | fuzzy::HUANG_WANG | fuzzy::UN_IONG | fuzzy::ENG_ONG;
    });

    assert!(typing(&mut host, "gan")
        .candidates
        .iter()
        .any(|c| c == "改"));
    press(&mut host, keysym::ESCAPE);
    assert!(typing(&mut host, "huang")
        .candidates
        .iter()
        .any(|c| c == "望"));
    press(&mut host, keysym::ESCAPE);
    assert!(typing(&mut host, "xun")
        .candidates
        .iter()
        .any(|c| c == "兄"));
    press(&mut host, keysym::ESCAPE);
    assert!(typing(&mut host, "dong")
        .candidates
        .iter()
        .any(|c| c == "灯"));
    press(&mut host, keysym::ESCAPE);
    assert!(typing(&mut host, "yun")
        .candidates
        .iter()
        .any(|c| c == "用"));
    cleanup(&host);
}

#[test]
fn arrow_keys_caret_and_shuangpin_show_keys() {
    let mut host = host("caret-shuangpin");
    configure(&mut host, |c| c.arrow_keys = "caret".into());

    let f = typing(&mut host, "nihao");
    assert_eq!(f.preedit, "ni'hao");
    assert_eq!(f.preedit_cursor, 6);

    // 左移三次依次越过 o、a、h，回到 ni 后面（' 会随分节缩回去）
    let f = press(&mut host, keysym::LEFT);
    assert_eq!(f.preedit_cursor, 5);
    let f = press(&mut host, keysym::LEFT);
    assert_eq!(f.preedit_cursor, 4);
    let f = press(&mut host, keysym::LEFT);
    assert_eq!(f.preedit_cursor, 2);
    assert_eq!(f.candidates.first().map(String::as_str), Some("你好"));

    // OnTestKeyDown 预判也必须接收 Home / End / Delete
    let preview_home = host
        .handle(
            1,
            Request::Key {
                key: Key {
                    keysym: keysym::HOME,
                    modifiers: 0,
                    test: true,
                },
                before: None,
            },
        )
        .frame
        .unwrap();
    assert!(preview_home.handled);
    let f = press(&mut host, keysym::HOME);
    assert_eq!(f.preedit_cursor, 0);
    let f = press(&mut host, keysym::DELETE);
    assert_eq!(f.preedit, "ihao");
    assert_eq!(f.preedit_cursor, 0);
    let f = press(&mut host, keysym::END);
    assert_eq!(f.preedit_cursor, 4);
    press(&mut host, keysym::ESCAPE);

    // 双拼展示键位 + 双拼下大写 V 计算器
    configure(&mut host, |c| {
        c.shuangpin = true;
        c.shuangpin_show_keys = false;
    });
    let plain = typing(&mut host, "nihc");
    assert_eq!(plain.preedit, "ni'hao");
    press(&mut host, keysym::ESCAPE);

    configure(&mut host, |c| c.shuangpin_show_keys = true);
    let with_keys = typing(&mut host, "nihc");
    assert_eq!(with_keys.preedit, "nihc");
    press(&mut host, keysym::ESCAPE);

    let calc = typing(&mut host, "V1+2");
    assert!(
        calc.candidates.iter().any(|c| c == "3"),
        "cands={:?}",
        calc.candidates
    );
    cleanup(&host);
}

#[test]
fn mixed_english_switch_adds_the_mixed_sentence_and_commits_it_with_spaces() {
    let mut host = host("mixed-english");
    let engine = Engine::new(
        std::sync::Arc::new(
            wowtype_core::MemoryLexicon::from_tsv_str(
                "o\t哦\t9000000000\nzhe ge\t这个\t18103219\nzhe\t这\t9502312\ngei\t给\t5533382\n\
de\t的\t452149407\na\t啊\t7114768\nbu cuo\t不错\t1187036\n",
            )
            .unwrap(),
        ),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    );
    engine.load_english_str("idea\n");
    host.install_engine(Ok(engine));
    assert!(!host.config().mixed_english, "默认关闭");
    assert!(!typing(&mut host, "zhegeideabucuo")
        .candidates
        .iter()
        .any(|c| c.contains("idea")));
    press(&mut host, keysym::ESCAPE);
    configure(&mut host, |c| {
        c.mixed_english = true;
        c.autospace = true;
    });
    let frame = typing(&mut host, "zhegeideabucuo");
    assert_eq!(frame.candidates[0], "这个idea不错");
    assert_eq!(
        press(&mut host, 0x20).commit.as_deref(),
        Some("这个 idea 不错")
    );
    assert!(
        Host::new(Store::new(host.data_dir().to_path_buf()))
            .config()
            .mixed_english
    );
    cleanup(&host);
}

#[test]
fn numpad_digits_switch_keeps_digits_in_the_pinyin_and_main_digits_still_choose() {
    let mut host = host("numpad-digits");
    host.install_engine(Ok(Engine::new(
        std::sync::Arc::new(
            wowtype_core::MemoryLexicon::from_tsv_str(
                "zhe\t这\t9502312\nnian\t年\t5000000\nli shi\t历史\t2000000\n",
            )
            .unwrap(),
        ),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    configure(&mut host, |c| {
        c.numpad_digits = true;
        c.autospace = true;
    });
    let numpad = |host: &mut Host, digits: &str| {
        for d in digits.chars() {
            assert!(press(host, keysym::KP_0 + d.to_digit(10).unwrap()).handled);
        }
    };
    typing(&mut host, "zhe");
    numpad(&mut host, "100");
    let frame = typing(&mut host, "nianlishi");
    assert_eq!(frame.candidates[0], "这100年历史");
    assert_eq!(
        press(&mut host, 0x20).commit.as_deref(),
        Some("这 100 年历史")
    );
    typing(&mut host, "zhe");
    assert_eq!(press(&mut host, '1' as u32).commit.as_deref(), Some("这"));
    configure(&mut host, |c| c.numpad_digits = false);
    typing(&mut host, "zhe");
    assert_eq!(
        press(&mut host, keysym::KP_0 + 1).commit.as_deref(),
        Some("这"),
        "关掉后小键盘数字照常选词"
    );
    cleanup(&host);
}

#[test]
fn backtick_stroke_filter_runs_through_the_service_key_path() {
    let mut h = host("stroke-filter");
    typing(&mut h, "pin");
    let entered = press(&mut h, u32::from(b'`'));
    assert!(entered.handled);
    assert!(
        entered.commit.is_none(),
        "the backtick must not commit punctuation"
    );
    // 拼 starts with a horizontal stroke, 频 with a vertical one.
    assert_eq!(press(&mut h, u32::from(b'h')).candidates, ["拼"]);
    press(&mut h, keysym::BACKSPACE);
    assert_eq!(press(&mut h, u32::from(b's')).candidates, ["频"]);
    let done = press(&mut h, 0x20);
    assert_eq!(done.commit.as_deref(), Some("频"));
    cleanup(&h);
}
