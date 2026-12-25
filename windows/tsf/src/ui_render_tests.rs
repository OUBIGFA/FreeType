//! 在私有桌面离屏绘制真实候选窗；不注册输入法，不接触用户窗口或输入焦点。
use super::*;
use windows::Win32::Graphics::Gdi::{
    CreateDIBSection, GdiFlush, BITMAPINFO, BITMAPINFOHEADER, BI_RGB, DIB_RGB_COLORS,
};
use windows::Win32::System::StationsAndDesktops::{
    CreateDesktopW, GetThreadDesktop, SetThreadDesktop, DESKTOP_CONTROL_FLAGS, DESKTOP_CREATEMENU,
    DESKTOP_CREATEWINDOW, DESKTOP_HOOKCONTROL, DESKTOP_READOBJECTS, DESKTOP_WRITEOBJECTS, HDESK,
};
use windows::Win32::System::Threading::GetCurrentThreadId;

#[path = "ui_mascot_tests.rs"]
mod mascot_tests;

#[test]
fn candidate_spacing_reaches_real_input_layout_and_clicks_on_private_desktop() {
    use freetype_protocol::{CandidateSpacing, Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let _desktop = PrivateDesktop::new();
    let root = std::env::var_os("FREETYPE_TEST_TEMP")
        .map(std::path::PathBuf::from)
        .unwrap_or_else(|| {
            std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR"))
                .join("../../_temp/issue41-spacing-tests")
        });
    let dir = root.join(format!("freetype-spacing-window-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir));
    let lexicon =
        wowtype_core::MemoryLexicon::from_tsv_str("ni\t你\t1000\nni\t拟\t900\nni\t泥\t800\n")
            .unwrap();
    host.install_engine(Ok(wowtype_core::Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "spacing-test.exe".into(),
        },
    );
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let captured = clicks.clone();
    set_click_handler(Some(Box::new(move |click| {
        captured.borrow_mut().push(click)
    })));
    let compact = CandidateSpacing {
        window_x: 4,
        window_y: 4,
        item_x: 3,
        item_y: 1,
    };
    for horizontal in [true, false] {
        for preedit in [true, false] {
            for size in [12, 18, 36] {
                let mut baseline = None;
                for spacing in [CandidateSpacing::default(), compact] {
                    let mut cfg = host.config().clone();
                    cfg.candidate_spacing = spacing;
                    cfg.horizontal = horizontal;
                    cfg.candidate_preedit = preedit;
                    cfg.font_size = size;
                    assert!(host.handle(1, Request::SetConfig { config: cfg }).ok);
                    host.handle(1, Request::Reset { commit: false });
                    let mut frame = Frame::default();
                    for ch in "ni".chars() {
                        frame = host
                            .handle(
                                1,
                                Request::Key {
                                    key: Key {
                                        keysym: ch as u32,
                                        modifiers: 0,
                                        test: false,
                                    },
                                    before: None,
                                },
                            )
                            .frame
                            .unwrap();
                        window.update(&frame, Some(rect(300, 250, 2, 20)));
                    }
                    assert_eq!(frame.candidate_spacing, spacing);
                    let data = data_of(window.hwnd).unwrap();
                    let mut bounds = RECT::default();
                    unsafe {
                        GetWindowRect(window.hwnd, &mut bounds).unwrap();
                    }
                    let items = data.layout.items.clone();
                    if let Some((old_bounds, old_candidates)) = &baseline {
                        let old_bounds: &RECT = old_bounds;
                        assert_eq!((bounds.left, bounds.top), (old_bounds.left, old_bounds.top));
                        assert!(bounds.right - bounds.left < old_bounds.right - old_bounds.left);
                        assert!(bounds.bottom - bounds.top < old_bounds.bottom - old_bounds.top);
                        assert_eq!(&frame.candidates, old_candidates);
                    } else {
                        baseline = Some((bounds, frame.candidates.clone()));
                    }
                    for (i, item) in items.iter().enumerate() {
                        assert_eq!(hit(data, item.left, item.top), Some(Hover::Item(i)));
                        assert_eq!(
                            hit(data, item.right - 1, item.bottom - 1),
                            Some(Hover::Item(i))
                        );
                    }
                    for scale in [1.0, 1.25, 2.0] {
                        let (layout, pixels) = rendered(data.view.clone(), scale);
                        for piece in &layout.parts {
                            if let Part::Candidate(i) | Part::Label(i) = piece.part {
                                let area = layout.items[i];
                                let top = piece.ink.top as f32;
                                let bottom = piece.ink.bottom as f32;
                                assert!(
                                    top >= area.top as f32 - 1.0
                                        && bottom <= area.bottom as f32 + 1.0,
                                    "candidate ink clipped at {size}px, {scale}x"
                                );
                            }
                        }
                        if size == 18 && preedit && scale == 1.0 {
                            save_render(
                                &format!("spacing-{horizontal}-{}", spacing.window_x),
                                &layout,
                                &pixels,
                            );
                        }
                    }
                    window.update(&frame, Some(rect(300, 250, 2, 20)));
                    let mut repeated = RECT::default();
                    unsafe {
                        GetWindowRect(window.hwnd, &mut repeated).unwrap();
                    }
                    assert_eq!(repeated, bounds);
                    assert_eq!(data_of(window.hwnd).unwrap().layout.items, items);
                    let item = items[0];
                    let point = LPARAM(
                        (((item.top + item.bottom) / 2) << 16 | ((item.left + item.right) / 2))
                            as isize,
                    );
                    clicks.borrow_mut().clear();
                    unsafe {
                        SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(point));
                        SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(point));
                    }
                    assert_eq!(
                        *clicks.borrow(),
                        vec![Click::Candidate {
                            action: CandidateAction::Select { index: 0 },
                            revision: frame.page_revision,
                        }]
                    );
                }
            }
        }
    }
    set_click_handler(None);
    window.hide();
}

#[test]
fn candidate_spacing_extremes_keep_ink_inside_and_fixed_surfaces_unchanged() {
    use freetype_protocol::CandidateSpacing;
    let _desktop = PrivateDesktop::new();
    for scale in [1.0, 1.25, 1.5, 2.0] {
        for vertical in [false, true] {
            for spacing in [
                CandidateSpacing {
                    window_x: 2,
                    window_y: 2,
                    item_x: 0,
                    item_y: 0,
                },
                CandidateSpacing {
                    window_x: 24,
                    window_y: 24,
                    item_x: 24,
                    item_y: 16,
                },
            ] {
                let view = View {
                    candidates: vec!["你好".into(), "😀".into(), "gyp".into()],
                    preedit: "ni hao".into(),
                    font_family: "Microsoft YaHei".into(),
                    font_size: 36,
                    vertical,
                    candidate_spacing: spacing,
                    has_next: true,
                    ..View::default()
                };
                let (layout, _) = rendered(view.clone(), scale);
                for piece in &layout.parts {
                    assert!(piece.ink.left >= 0 && piece.ink.top >= 0);
                    assert!(piece.ink.right <= layout.width && piece.ink.bottom <= layout.height);
                }
                for fixed in [
                    View {
                        panel: Panel::Grid,
                        columns: 3,
                        tool_grid_rows: 3,
                        ..view.clone()
                    },
                    View {
                        hint: Some("中".into()),
                        ..view.clone()
                    },
                ] {
                    let (actual, _) = rendered(fixed.clone(), scale);
                    let (original, _) = rendered(
                        View {
                            candidate_spacing: CandidateSpacing::default(),
                            ..fixed
                        },
                        scale,
                    );
                    assert_eq!(
                        (actual.width, actual.height, actual.items),
                        (original.width, original.height, original.items)
                    );
                }
            }
        }
    }
}

#[test]
fn theme_selection_reaches_real_candidates_without_changing_geometry() {
    use freetype_protocol::{Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let dir = std::env::temp_dir().join(format!("freetype-theme-window-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir));
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str("ni\t你\t1000\nni\t拟\t900\n").unwrap();
    host.install_engine(Ok(wowtype_core::Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "theme-test.exe".into(),
        },
    );
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let mut geometry = None;
    for mode in ["light", "dark", "system"] {
        let mut cfg = host.config().clone();
        cfg.theme_mode = mode.into();
        assert!(host.handle(1, Request::SetConfig { config: cfg }).ok);
        host.handle(1, Request::Reset { commit: false });
        for ch in "ni".chars() {
            let frame = host
                .handle(
                    1,
                    Request::Key {
                        key: Key {
                            keysym: ch as u32,
                            modifiers: 0,
                            test: false,
                        },
                        before: None,
                    },
                )
                .frame
                .unwrap();
            assert_eq!(frame.theme_mode, mode);
            window.update(&frame, Some(rect(400, 300, 2, 20)));
        }
        let data = data_of(window.hwnd).unwrap();
        let mut bounds = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut bounds).unwrap();
        }
        let current = (bounds, data.layout.items.clone());
        if let Some(previous) = &geometry {
            assert_eq!(
                previous, &current,
                "theme must preserve window and click areas"
            );
        } else {
            geometry = Some(current);
        }
        let (layout, pixels) = rendered(data.view.clone(), data.scale);
        let light = mode == "light" || (mode == "system" && light_mode());
        let expected = if light { [255, 255, 255] } else { [43, 43, 43] };
        assert_eq!(pixel_at(&layout, &pixels, 2, 2), expected);
        save_render(&format!("theme-{mode}"), &layout, &pixels);
    }
}

#[test]
fn selected_faces_render_distinct_candidates_on_private_desktop() {
    use freetype_protocol::{Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let dir = std::env::temp_dir().join(format!("freetype-face-window-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir));
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str("ni\t你\t1000\n").unwrap();
    host.install_engine(Ok(wowtype_core::Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "font-test.exe".into(),
        },
    );
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let oppo = std::env::var_os("FREETYPE_TEST_OPPOSANS").is_some();
    let (family, names): (&str, &[&str]) = if oppo {
        ("OPPOSans", &["Light", "Regular", "Medium", "Bold", "Heavy"])
    } else {
        ("Microsoft YaHei", &["Regular", "Bold"])
    };
    let mut images = Vec::new();
    for name in names.iter().copied().chain([""]) {
        let mut cfg = host.config().clone();
        cfg.font_family = family.into();
        cfg.font_face = name.into();
        cfg.font_size = 28;
        host.handle(1, Request::SetConfig { config: cfg });
        host.handle(1, Request::Reset { commit: false });
        let mut frame = Frame::default();
        for ch in "ni".chars() {
            frame = host
                .handle(
                    1,
                    Request::Key {
                        key: Key {
                            keysym: ch as u32,
                            modifiers: 0,
                            test: false,
                        },
                        before: None,
                    },
                )
                .frame
                .unwrap();
            window.update(&frame, Some(rect(200, 200, 2, 20)));
        }
        assert_eq!(frame.candidates[0], "你");
        let data = data_of(window.hwnd).unwrap();
        assert_eq!(data.view.font_face, name);
        let bounds = || unsafe {
            let mut r = RECT::default();
            GetWindowRect(window.hwnd, &mut r).unwrap();
            r
        };
        let old = bounds();
        let item = data.layout.items[0];
        let (layout, pixels) = rendered(data.view.clone(), data.scale);
        save_render(&format!("face-{family}-{name}"), &layout, &pixels);
        assert_eq!(hit(data, item.left, item.top), Some(Hover::Item(0)));
        assert_eq!(
            hit(data, item.right - 1, item.bottom - 1),
            Some(Hover::Item(0))
        );
        window.update(&frame, Some(rect(200, 200, 2, 20)));
        assert_eq!(bounds(), old);
        assert_eq!(data_of(window.hwnd).unwrap().layout.items[0], item);
        if name.is_empty() {
            assert!(images.iter().find(|(n, _)| *n == "Regular").unwrap().1 == pixels);
        } else {
            assert!(
                images.iter().all(|(_, p)| p != &pixels),
                "{family} {name} duplicated another face"
            );
            images.push((name, pixels));
        }
    }
}

// Replay real input and a settled dual-model answer into the native window.
// The fixture is prepared by the offline model acceptance run.
#[test]
fn enhanced_first_choice_preserves_row_geometry_on_private_desktop() {
    use freetype_protocol::{Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let Some(root) = std::env::var_os("FREETYPE_TEST_MODEL_WINDOW_DATA") else {
        return;
    };
    let dir = std::path::PathBuf::from(root);
    let _desktop = PrivateDesktop::new();
    let mut host = Host::new(Store::new(dir.clone()));
    let resources =
        std::path::PathBuf::from(std::env::var_os("FREETYPE_TEST_REAL_RESOURCES").unwrap());
    host.finish_loading(freetype_server::host::load_engine(&resources, &dir, ""));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "model-window-test.exe".into(),
        },
    );
    for name in ["nova", "supernova"] {
        host.handle(
            1,
            Request::SetEnhancement {
                model: Some(name.into()),
                enabled: true,
            },
        );
        let start = std::time::Instant::now();
        loop {
            let status = host
                .handle(
                    1,
                    Request::EnhancementStatus {
                        model: Some(name.into()),
                    },
                )
                .enhancement
                .unwrap();
            assert_ne!(status.state, "error", "{}", status.error);
            if status.state == "ready" {
                break;
            }
            assert!(start.elapsed().as_secs() < 45);
            std::thread::sleep(std::time::Duration::from_millis(20));
        }
    }
    host.handle(
        1,
        Request::Focus {
            active: true,
            before: Some("政府不得滥用".into()),
        },
    );
    let mut frame = "quanli"
        .chars()
        .map(|ch| {
            host.handle(
                1,
                Request::Key {
                    key: Key {
                        keysym: ch as u32,
                        modifiers: 0,
                        test: false,
                    },
                    before: None,
                },
            )
            .frame
            .unwrap()
        })
        .last()
        .unwrap();
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let geometry = |f: &freetype_protocol::Frame| {
        window.update(f, Some(rect(200, 200, 2, 20)));
        let data = data_of(window.hwnd).unwrap();
        let mut bounds = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut bounds).unwrap();
        }
        let item = data.layout.items[0];
        (
            bounds.left,
            bounds.top,
            item.left,
            item.top,
            item.right,
            item.bottom,
        )
    };
    let original = geometry(&frame);
    let old = frame.candidates[0].clone();
    let start = std::time::Instant::now();
    while frame.enhancement_pending {
        assert!(start.elapsed().as_secs() < 45);
        std::thread::sleep(std::time::Duration::from_millis(25));
        frame = host
            .handle(
                1,
                Request::RefreshEnhancement {
                    revision: frame.page_revision,
                },
            )
            .frame
            .unwrap();
    }
    assert_ne!(old, frame.candidates[0]);
    assert_eq!(frame.candidates[0], "权力");
    assert_eq!(geometry(&frame), original);
    let commit = host
        .handle(
            1,
            Request::CandidateAction {
                revision: frame.page_revision,
                action: CandidateAction::Select { index: 0 },
            },
        )
        .frame
        .unwrap();
    assert_eq!(commit.commit.as_deref(), Some("权力"));
}

#[test]
fn email_numbered_completion_keeps_native_geometry_and_click_targets() {
    use freetype_protocol::{Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let dir = std::env::temp_dir().join(format!("freetype-email-window-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir));
    host.install_engine(Ok(wowtype_core::Engine::new(
        std::sync::Arc::new(wowtype_core::MemoryLexicon::from_tsv_str("ni\t你\t1000\n").unwrap()),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "email-window-test.exe".into(),
        },
    );
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    for vertical in [false, true] {
        let mut config = host.handle(1, Request::GetConfig).config.unwrap();
        config.horizontal = !vertical;
        config.page_size = 5;
        config.autospace = false;
        host.handle(1, Request::SetConfig { config });
        host.handle(1, Request::Reset { commit: false });
        window.hide();
        let mut before = None;
        for ch in "aifreeorg@".chars() {
            let frame = host
                .handle(
                    1,
                    Request::Key {
                        key: Key {
                            keysym: ch as u32,
                            modifiers: 0,
                            test: false,
                        },
                        before: None,
                    },
                )
                .frame
                .unwrap();
            window.update(&frame, Some(rect(200, 200, 2, 20)));
            let data = data_of(window.hwnd).unwrap();
            let mut bounds = RECT::default();
            unsafe {
                GetWindowRect(window.hwnd, &mut bounds).unwrap();
            }
            let item = data.layout.items[0];
            if ch != '@' {
                before = Some((bounds.left, bounds.top, item.top, item.bottom - item.top));
                continue;
            }
            assert_eq!(
                (bounds.left, bounds.top, item.top, item.bottom - item.top),
                before.unwrap()
            );
            assert!(frame.title.is_none() && frame.hint.is_none());
            assert_eq!(frame.preedit, "aifreeorg@");
            assert_eq!(
                frame.candidates,
                [
                    "@qq.com",
                    "@163.com",
                    "@gmail.com",
                    "@outlook.com",
                    "@126.com"
                ]
            );
            assert_eq!(frame.labels, ["1", "2", "3", "4", "5"]);
            let items = data.layout.items.clone();
            let (layout, pixels) = rendered(data.view.clone(), data.scale);
            save_render(&format!("email-numbered-{vertical}"), &layout, &pixels);
            window.update(&frame, Some(rect(200, 200, 2, 20)));
            assert_eq!(data_of(window.hwnd).unwrap().layout.items, items);
            let clicks = Rc::new(RefCell::new(Vec::new()));
            let captured = clicks.clone();
            set_click_handler(Some(Box::new(move |action| {
                captured.borrow_mut().push(action)
            })));
            let area = items[1];
            let position = LPARAM(
                (((area.top + area.bottom) / 2) << 16 | ((area.left + area.right) / 2)) as isize,
            );
            unsafe {
                use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
                SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(position));
                SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(position));
            }
            assert_eq!(
                *clicks.borrow(),
                vec![Click::Candidate {
                    action: CandidateAction::Select { index: 1 },
                    revision: frame.page_revision
                }]
            );
            let result = host
                .handle(
                    1,
                    Request::Key {
                        key: Key {
                            keysym: '2' as u32,
                            modifiers: 0,
                            test: false,
                        },
                        before: None,
                    },
                )
                .frame
                .unwrap();
            assert_eq!(result.commit.as_deref(), Some("aifreeorg@163.com"));
            set_click_handler(None);
        }
    }
}

#[test]
fn symbol_input_keeps_the_normal_candidate_layout_on_a_private_desktop() {
    use freetype_protocol::{Key, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let _desktop = PrivateDesktop::new();
    let dir = std::env::temp_dir().join(format!("freetype-symbol-window-{}", std::process::id()));
    let mut host = Host::new(Store::new(dir));
    let lexicon = wowtype_core::MemoryLexicon::from_tsv_str("ni hao\t你好\t1000\n").unwrap();
    let engine = wowtype_core::Engine::new(
        std::sync::Arc::new(lexicon),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    );
    engine.load_english_str("GPT\ngpt\nfoo\nmygo\n");
    host.install_engine(Ok(engine));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "symbol-window-test.exe".into(),
        },
    );
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let captured = clicks.clone();
    set_click_handler(Some(Box::new(move |click| {
        captured.borrow_mut().push(click)
    })));
    for (horizontal, preedit, size, double) in [
        (true, true, 18, false),
        (true, false, 18, false),
        (false, true, 27, false),
        (false, false, 27, false),
        (true, true, 18, true),
        (true, false, 18, true),
        (false, true, 27, true),
        (false, false, 27, true),
    ] {
        let mut config = host.handle(1, Request::GetConfig).config.unwrap();
        config.horizontal = horizontal;
        config.candidate_preedit = preedit;
        config.font_size = size;
        config.autospace = false;
        config.symbol_input = true;
        config.symbol_input_double_press = double;
        for (sample, text) in [
            "GPT-4",
            "gpt-4",
            "foo_bar",
            "nihao-4",
            "GPT-4.1",
            "mygo-type",
        ]
        .into_iter()
        .enumerate()
        {
            host.handle(1, Request::Reset { commit: false });
            config.email_completion = !text.contains('.');
            host.handle(
                1,
                Request::SetConfig {
                    config: config.clone(),
                },
            );
            window.hide();
            let mut first_item = None;
            let mut first_origin = None;
            let mut pinyin_frame: Option<Frame> = None;
            let mut pinyin_bounds = RECT::default();
            let mut pinyin_items = Vec::new();
            let mut word_baseline = None;
            let mut typed = String::new();
            for ch in text.chars() {
                typed.push(ch);
                let key = Key {
                    keysym: ch as u32,
                    modifiers: u32::from(ch.is_ascii_uppercase() || ch == '_'),
                    test: false,
                };
                if double && ch == '-' {
                    let waiting = host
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
                        waiting.candidates,
                        pinyin_frame.as_ref().unwrap().candidates
                    );
                    assert!(waiting.commit.is_none());
                    window.update(&waiting, Some(rect(200, 200, 2, 20)));
                    let mut bounds = RECT::default();
                    unsafe {
                        GetWindowRect(window.hwnd, &mut bounds).unwrap();
                    }
                    assert_eq!(bounds, pinyin_bounds, "第一下连接符不改变候选窗矩形");
                    assert_eq!(data_of(window.hwnd).unwrap().layout.items, pinyin_items);
                }
                let frame = host
                    .handle(
                        1,
                        Request::Key {
                            key: key.clone(),
                            before: None,
                        },
                    )
                    .frame
                    .unwrap();
                window.update(&frame, Some(rect(200, 200, 2, 20)));
                let data = data_of(window.hwnd).unwrap();
                let item = data.layout.items[0];
                let mut bounds = RECT::default();
                unsafe {
                    GetWindowRect(window.hwnd, &mut bounds).unwrap();
                }
                let (layout, pixels) = rendered(data.view.clone(), data.scale);
                save_render(
                    &format!("symbol-{sample}-{horizontal}-{preedit}-{size}-{double}-{typed}"),
                    &layout,
                    &pixels,
                );
                if !typed.contains(['-', '_']) {
                    first_item = Some(item);
                    first_origin = Some((bounds.left, bounds.top));
                    pinyin_frame = Some(frame);
                    pinyin_bounds = bounds;
                    pinyin_items = data.layout.items.clone();
                    continue;
                }
                assert_eq!(frame.candidates, [typed.as_str()]);
                let body = data
                    .layout
                    .parts
                    .iter()
                    .find(|p| p.part == Part::Candidate(0))
                    .unwrap();
                let baseline = body.at.1 + body.text.baseline();
                assert_eq!(
                    *word_baseline.get_or_insert(baseline),
                    baseline,
                    "{typed} 改变了英文基线"
                );
                let before = first_item.unwrap();
                assert_eq!(
                    (bounds.left, bounds.top),
                    first_origin.unwrap(),
                    "{typed}: 符号不能移动候选窗"
                );
                assert_eq!(
                    item.top, before.top,
                    "{typed}: 符号不能增加说明行或改变候选行位置"
                );
                assert_eq!(
                    item.bottom - item.top,
                    before.bottom - before.top,
                    "{typed}: 候选行高必须沿用普通规则"
                );
                assert!(frame.title.is_none() && frame.hint.is_none());
                assert_eq!(frame.panel, Panel::Normal);
                assert!(frame.annotations.is_empty());
                assert_eq!(frame.vertical, !horizontal);
                // 窗口宽度只能按当前输入和候选测量，不能被额外说明撑大。
                let ordinary = View {
                    title: None,
                    ..data.view.clone()
                };
                let (expected, _) = rendered(ordinary, data.scale);
                assert_eq!(
                    (data.layout.width, data.layout.height),
                    (expected.width, expected.height)
                );
                window.update(&frame, Some(rect(200, 200, 2, 20)));
                let mut repeated = RECT::default();
                unsafe {
                    GetWindowRect(window.hwnd, &mut repeated).unwrap();
                }
                assert_eq!(bounds, repeated, "重复绘制不能抖动");
                assert_eq!(data_of(window.hwnd).unwrap().layout.items[0], item);
                if matches!(ch, '-' | '_') {
                    let restored = host
                        .handle(
                            1,
                            Request::Key {
                                key: Key {
                                    keysym: freetype_protocol::keysym::BACKSPACE,
                                    modifiers: 0,
                                    test: false,
                                },
                                before: None,
                            },
                        )
                        .frame
                        .unwrap();
                    assert_eq!(
                        restored.candidates,
                        pinyin_frame.as_ref().unwrap().candidates
                    );
                    assert_eq!(restored.labels, pinyin_frame.as_ref().unwrap().labels);
                    window.update(&restored, Some(rect(200, 200, 2, 20)));
                    let mut restored_bounds = RECT::default();
                    unsafe {
                        GetWindowRect(window.hwnd, &mut restored_bounds).unwrap();
                    }
                    assert_eq!(
                        restored_bounds, pinyin_bounds,
                        "删除连接符后恢复原候选窗矩形"
                    );
                    assert_eq!(
                        data_of(window.hwnd).unwrap().layout.items,
                        pinyin_items,
                        "恢复每个候选点击区域"
                    );
                    let restored_data = data_of(window.hwnd).unwrap();
                    let (layout, pixels) =
                        rendered(restored_data.view.clone(), restored_data.scale);
                    save_render(
                        &format!("symbol-restored-{sample}-{horizontal}-{preedit}-{size}-{double}"),
                        &layout,
                        &pixels,
                    );
                    // 恢复后重新进入连接串，后续字母、数字及真实鼠标点击继续走原有断言。
                    for _ in 0..if double && ch == '-' { 2 } else { 1 } {
                        let frame = host
                            .handle(
                                1,
                                Request::Key {
                                    key: key.clone(),
                                    before: None,
                                },
                            )
                            .frame
                            .unwrap();
                        window.update(&frame, Some(rect(200, 200, 2, 20)));
                    }
                }
                if typed == text {
                    clicks.borrow_mut().clear();
                    let point = LPARAM(
                        (((item.top + item.bottom) / 2) << 16 | ((item.left + item.right) / 2))
                            as isize,
                    );
                    unsafe {
                        SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(point));
                        SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(point));
                    }
                    assert_eq!(
                        *clicks.borrow(),
                        vec![Click::Candidate {
                            action: CandidateAction::Select { index: 0 },
                            revision: frame.page_revision
                        }]
                    );
                    let commit = host
                        .handle(
                            1,
                            Request::CandidateAction {
                                revision: frame.page_revision,
                                action: CandidateAction::Select { index: 0 },
                            },
                        )
                        .frame
                        .unwrap();
                    assert_eq!(commit.commit.as_deref(), Some(text));
                }
            }
        }
    }
    window.hide();
    set_click_handler(None);
}

#[test]
fn emoji_paging_keeps_window_and_click_target_on_private_desktop() {
    use freetype_protocol::{Command, Request};
    use freetype_server::{host::Host, store::Store};
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let _desktop = PrivateDesktop::new();
    let mut host = Host::new(Store::new(
        std::env::temp_dir().join(format!("freetype-emoji-grid-{}", std::process::id())),
    ));
    let lex = wowtype_core::MemoryLexicon::from_tsv_str("ni hao\t你好\t1000\n").unwrap();
    host.install_engine(Ok(wowtype_core::Engine::new(
        std::sync::Arc::new(lex),
        std::sync::Arc::new(wowtype_core::BigramLm::default()),
    )));
    host.handle(
        1,
        Request::Hello {
            session: true,
            app: "grid-test.exe".into(),
        },
    );
    let mut frame = host
        .handle(
            1,
            Request::Command {
                command: Command::EmojiPanel,
            },
        )
        .frame
        .unwrap();
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let captured = clicks.clone();
    set_click_handler(Some(Box::new(move |click| {
        captured.borrow_mut().push(click)
    })));
    let mut first = None;
    let mut pages = 0;
    loop {
        window.update(&frame, Some(rect(200, 200, 2, 20)));
        let data = data_of(window.hwnd).unwrap();
        let mut bounds = RECT::default();
        unsafe { GetWindowRect(window.hwnd, &mut bounds).unwrap() };
        let next = data
            .layout
            .arrows
            .iter()
            .find(|(_, next, _)| *next)
            .unwrap()
            .0;
        assert_eq!(*first.get_or_insert((bounds, next)), (bounds, next));
        pages += 1;
        if !frame.has_next {
            break;
        }
        let point = LPARAM(
            (((next.top + next.bottom) / 2) << 16 | ((next.left + next.right) / 2)) as isize,
        );
        unsafe {
            SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(point));
            SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(point));
        }
        let Some(Click::Candidate {
            action: CandidateAction::Page { next: true },
            revision,
        }) = clicks.borrow_mut().pop()
        else {
            panic!("翻页点击未命中");
        };
        frame = host
            .handle(
                1,
                Request::CandidateAction {
                    revision,
                    action: CandidateAction::Page { next: true },
                },
            )
            .frame
            .unwrap();
        assert!(pages < 200);
    }
    assert!(pages > 2);
    set_click_handler(None);
}

#[test]
fn sentence_editor_does_not_change_candidate_geometry_or_content() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    for (vertical, editor_above) in [(false, false), (false, true), (true, false), (true, true)] {
        window.hide();
        let mut frame = Frame {
            preedit: "wo'xi'huan'ni".into(),
            candidates: vec!["我喜欢你".into(), "我".into()],
            vertical,
            sentence_editor_above: editor_above,
            font_size: 20,
            font_family: "Microsoft YaHei".into(),
            page_revision: 1,
            ..Default::default()
        };
        let caret = rect(300, 400, 2, 24);
        window.update(&frame, Some(caret));
        let mut original = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut original).unwrap();
        }
        let items = data_of(window.hwnd).unwrap().layout.items.clone();
        for text in ["我喜欢你", "这是一个比普通候选窗更长的整句编辑区域"] {
            frame.sentence = Some(freetype_protocol::SentenceView {
                text: text.into(),
                raw: "woxihuanni".into(),
                blocks: vec![freetype_protocol::SentenceBlock {
                    text: text.into(),
                    to: 10,
                    ..Default::default()
                }],
                cursor: Some(10),
                alternatives: vec!["局部备选".into()],
                ..Default::default()
            });
            frame.page_revision += 1;
            window.update(&frame, Some(caret));
            let mut current = RECT::default();
            unsafe {
                GetWindowRect(window.hwnd, &mut current).unwrap();
            }
            assert_eq!(current, original, "编辑区不能改变普通候选窗的位置或尺寸");
            let data = data_of(window.hwnd).unwrap();
            assert_eq!(data.layout.items, items);
            assert!(data.layout.parts.iter().any(|p| p.part == Part::Preedit));
            assert_eq!(data.view.candidates, frame.candidates);
            let editor = window.editor.borrow().as_ref().unwrap().hwnd;
            let mut above = RECT::default();
            unsafe {
                assert!(IsWindowVisible(editor).as_bool());
                GetWindowRect(editor, &mut above).unwrap();
                assert_eq!(
                    GetWindowLongPtrW(editor, GWLP_HWNDPARENT),
                    GetWindowLongPtrW(window.hwnd, GWLP_HWNDPARENT)
                );
                use windows::Win32::UI::WindowsAndMessaging::{
                    GetClassLongW, GetWindow, GCL_STYLE, GW_HWNDPREV,
                };
                assert_eq!(
                    GetWindow(editor, GW_HWNDPREV).unwrap(),
                    window.hwnd,
                    "候选窗始终在辅助区之上"
                );
                assert_eq!(
                    GetClassLongW(editor, GCL_STYLE) & CS_DROPSHADOW.0,
                    0,
                    "辅助区不得投影"
                );
            }
            if editor_above {
                assert!(above.bottom < original.top);
            } else {
                assert!(above.top > original.bottom);
            }
            if !vertical {
                let (layout, pixels) = rendered(data.view.clone(), data.scale);
                save_render("ordinary-with-editor", &layout, &pixels);
                let editor = data_of(editor).unwrap();
                let (layout, pixels) = rendered(editor.view.clone(), editor.scale);
                save_render(
                    if editor_above {
                        "independent-editor-above"
                    } else {
                        "independent-editor-below"
                    },
                    &layout,
                    &pixels,
                );
            }
        }
        frame.sentence = None;
        window.update(&frame, None);
        let editor = window.editor.borrow().as_ref().unwrap().hwnd;
        assert!(!unsafe { IsWindowVisible(editor).as_bool() });
        window.reposition(rect(320, 420, 2, 24));
        assert!(
            !unsafe { IsWindowVisible(editor).as_bool() },
            "关闭后挪动光标不能复活编辑区"
        );
    }
}

#[test]
fn sentence_editor_lifecycle_and_pointer_routes_are_independent() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::{IsWindow, SendMessageW};
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let owner = popup(instance, CLASS_NAME, None).unwrap();
    let mut window = CandidateWindow::new(instance).unwrap();
    window.set_owner(owner).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let capture = clicks.clone();
    set_click_handler(Some(Box::new(move |c| capture.borrow_mut().push(c))));
    let mut frame = Frame {
        preedit: "ni'hao".into(),
        candidates: vec!["你好".into(), "你".into()],
        has_next: true,
        candidate_wheel: true,
        sentence_editor_above: true,
        font_size: 20,
        font_family: "Microsoft YaHei".into(),
        page_revision: 31,
        sentence: Some(freetype_protocol::SentenceView {
            raw: "nihao".into(),
            text: "你好".into(),
            cursor: Some(2),
            blocks: vec![freetype_protocol::SentenceBlock {
                text: "你".into(),
                to: 2,
                ..Default::default()
            }],
            alternatives: vec!["泥".into()],
            has_next: true,
            ..Default::default()
        }),
        ..Default::default()
    };
    window.update(&frame, Some(rect(300, 400, 2, 24)));
    let editor = window.editor.borrow().as_ref().unwrap().hwnd;
    let point =
        |r: RECT| LPARAM((((r.top + r.bottom) / 2) << 16 | ((r.left + r.right) / 2)) as isize);
    let click = |hwnd: HWND, p: LPARAM| unsafe {
        SendMessageW(hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(p));
        SendMessageW(hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(p));
    };
    for (hwnd, expected) in [
        (window.hwnd, CandidateAction::Select { index: 0 }),
        (editor, CandidateAction::SentenceChoose { index: 0 }),
    ] {
        clicks.borrow_mut().clear();
        click(hwnd, point(data_of(hwnd).unwrap().layout.items[0]));
        assert_eq!(
            *clicks.borrow(),
            vec![Click::Candidate {
                action: expected,
                revision: 31
            }]
        );
    }
    for (hwnd, expected) in [
        (window.hwnd, CandidateAction::Page { next: true }),
        (editor, CandidateAction::SentencePage { next: true }),
    ] {
        clicks.borrow_mut().clear();
        unsafe {
            SendMessageW(
                hwnd,
                WM_MOUSEWHEEL,
                Some(WPARAM(((-120i16 as u16 as u32) << 16) as usize)),
                Some(LPARAM(0)),
            );
        }
        assert_eq!(
            *clicks.borrow(),
            vec![Click::Candidate {
                action: expected,
                revision: 31
            }]
        );
    }
    // 更新后的页面不能接收上一页按下、这一页松开的词块点击。
    clicks.borrow_mut().clear();
    let block = point(data_of(editor).unwrap().layout.sentence_hits[0].0);
    unsafe {
        SendMessageW(editor, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(block));
    }
    frame.page_revision += 1;
    window.update(&frame, Some(rect(300, 400, 2, 24)));
    unsafe {
        SendMessageW(editor, WM_LBUTTONUP, Some(WPARAM(0)), Some(block));
    }
    assert!(clicks.borrow().is_empty());
    // 顶部空间不足时辅助窗换到下方；主窗仍按原来的光标规则定位。
    let work = work_area(300, 400);
    let rects = || unsafe {
        let (mut candidate, mut assist) = (RECT::default(), RECT::default());
        GetWindowRect(window.hwnd, &mut candidate).unwrap();
        GetWindowRect(editor, &mut assist).unwrap();
        (candidate, assist)
    };
    window.reposition(rect(work.left + 20, work.top, 2, 24));
    assert!(unsafe { IsWindowVisible(editor).as_bool() });
    let (r, e) = rects();
    assert_eq!(r.top, work.top + 28);
    assert!(e.top >= r.bottom, "换到候选窗下方：{e:?} {r:?}");
    window.reposition(rect(300, 400, 2, 24));
    assert!(unsafe { IsWindowVisible(editor).as_bool() });
    assert!(
        rects().1.bottom <= 400,
        "空间够时仍在上方，且不遮住光标所在的行"
    );
    // 下方不足时换到上方；候选窗保持普通翻转后的矩形。
    frame.sentence_editor_above = false;
    frame.page_revision += 1;
    let bottom = rect(work.left + 20, work.bottom - 24, 2, 24);
    window.update(&frame, Some(bottom));
    assert!(unsafe { IsWindowVisible(editor).as_bool() });
    let (r, e) = rects();
    assert!(r.bottom <= bottom.top, "候选窗照常翻到光标上方：{r:?}");
    assert!(e.bottom <= r.top, "换到候选窗上方：{e:?} {r:?}");
    // 两侧都放不下才收起辅助窗。
    window.reposition(rect(work.left + 20, work.top, 2, work.bottom - work.top));
    assert!(!unsafe { IsWindowVisible(editor).as_bool() });
    frame.sentence_editor_above = true;
    window.update(&frame, Some(rect(300, 400, 2, 24)));
    window.hide();
    assert!(!window.visible());
    assert!(!unsafe { IsWindowVisible(editor).as_bool() });
    assert_eq!(data_of(editor).unwrap().painted_revision, 0);
    window.set_owner(owner).unwrap();
    window.update(&frame, Some(rect(300, 400, 2, 24)));
    unsafe {
        DestroyWindow(owner).unwrap();
    }
    assert!(!unsafe { IsWindow(Some(editor)).as_bool() });
    window.set_owner(HWND::default()).unwrap();
    window.update(&frame, Some(rect(300, 400, 2, 24)));
    assert!(window.visible());
    assert!(window.editor.borrow().as_ref().unwrap().alive.get());
    set_click_handler(None);
}

#[test]
fn recreated_popup_takes_the_owner_at_creation_and_keeps_it_across_keystrokes() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::Input::KeyboardAndMouse::{SetActiveWindow, SetFocus};
    use windows::Win32::UI::WindowsAndMessaging::{IsWindow, WS_CHILD, WS_VISIBLE};
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let create = |style, parent: Option<HWND>| unsafe {
        CreateWindowExW(
            Default::default(),
            w!("STATIC"),
            None,
            style,
            0,
            0,
            100,
            100,
            parent,
            None,
            Some(instance),
            None,
        )
        .unwrap()
    };
    // 商店应用的视图窗口是框架窗口的子窗口；这里用同进程的子窗口代替。
    let frame = create(WS_POPUP | WS_VISIBLE, None);
    let view = create(WS_CHILD | WS_VISIBLE, Some(frame));
    let mut window = CandidateWindow::new(instance).unwrap();
    let first = window.hwnd;
    unsafe { DestroyWindow(first).unwrap() };
    window.set_owner(view).unwrap();
    let owner_of = |hwnd: HWND| unsafe { GetWindowLongPtrW(hwnd, GWLP_HWNDPARENT) } as isize;
    assert_ne!(window.hwnd, first);
    assert_eq!(
        owner_of(window.hwnd),
        frame.0 as isize,
        "重建时把 owner 交给 CreateWindowEx，系统记下它的顶层窗口"
    );
    let frame_with_sentence = Frame {
        preedit: "ni'hao".into(),
        candidates: vec!["你好".into()],
        font_size: 20,
        font_family: "Microsoft YaHei".into(),
        page_revision: 1,
        sentence: Some(freetype_protocol::SentenceView {
            raw: "nihao".into(),
            text: "你好".into(),
            blocks: vec![freetype_protocol::SentenceBlock {
                text: "你好".into(),
                to: 5,
                ..Default::default()
            }],
            ..Default::default()
        }),
        ..Default::default()
    };
    let recreated = window.hwnd;
    for _ in 0..3 {
        window.set_owner(view).unwrap();
        window.update(&frame_with_sentence, Some(rect(300, 400, 2, 24)));
    }
    assert_eq!(window.hwnd, recreated, "逐键显示不重建候选窗");
    assert!(window.visible());
    let editor = window.editor.borrow().as_ref().unwrap().hwnd;
    assert_eq!(
        owner_of(editor),
        frame.0 as isize,
        "整句编辑区用同一个 owner 创建"
    );

    // 应用给的窗口不能作 owner 时改用本线程的焦点窗口。
    let gone = create(WS_POPUP, None);
    unsafe { DestroyWindow(gone).unwrap() };
    let other = create(WS_POPUP | WS_VISIBLE, None);
    window.set_owner(other).unwrap();
    unsafe {
        let _ = SetActiveWindow(frame);
        let _ = SetFocus(Some(view));
    }
    assert_eq!(unsafe { GetFocus() }, view);
    window.set_owner(gone).unwrap();
    assert_eq!(owner_of(window.hwnd), frame.0 as isize);
    let kept = window.hwnd;
    unsafe {
        let _ = SetFocus(None);
    }
    let error = window.set_owner(gone).unwrap_err();
    assert!(
        error.message().contains("焦点 无"),
        "两者都不可用时如实报错：{error}"
    );
    assert_eq!(window.hwnd, kept, "保留原候选窗");
    assert!(unsafe { IsWindow(Some(kept)).as_bool() });
    unsafe { DestroyWindow(other).unwrap() };
    unsafe { DestroyWindow(frame).unwrap() };
}

#[test]
fn prediction_highlight_preserves_window_and_item_rectangles() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    for vertical in [false, true] {
        window.hide();
        let mut frame = Frame {
            candidates: vec!["好".into(), "一起去".into(), "星期六下午".into()],
            labels: vec![String::new(); 3],
            cursor: Some(0),
            predict: true,
            vertical,
            page_revision: 1,
            font_size: 20,
            font_family: "Microsoft YaHei".into(),
            ..Frame::default()
        };
        window.update(&frame, Some(rect(140, 150, 2, 24)));
        let mut original = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut original).unwrap();
        }
        let items = data_of(window.hwnd).unwrap().layout.items.clone();
        for cursor in [1, 2, 1, 0] {
            frame.cursor = Some(cursor);
            frame.page_revision += 1;
            // A rich editor may report a different text extent during an unchanged
            // prediction page. Moving the highlight must not use it to place the popup.
            window.update(&frame, Some(rect(180 + cursor as i32 * 20, 175, 2, 31)));
            window.reposition(rect(310, 280, 2, 20));
            let mut current = RECT::default();
            unsafe {
                GetWindowRect(window.hwnd, &mut current).unwrap();
            }
            assert_eq!(
                current, original,
                "同一批联想只移动高亮，窗口位置和尺寸保持不变"
            );
            let data = data_of(window.hwnd).unwrap();
            assert_eq!(data.layout.items, items, "每个词的点击区域也保持不变");
            assert_eq!(data.view.cursor, Some(cursor));
            assert_eq!(data.painted_revision, frame.page_revision);
        }
        frame.commit = Some("一起去".into());
        frame.candidates = vec!["公园".into(), "吃饭".into()];
        frame.cursor = Some(0);
        window.update(&frame, Some(rect(400, 200, 2, 24)));
        let mut next = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut next).unwrap();
        }
        assert_ne!(next, original, "上屏后新的联想页应使用新的内容和位置");
    }
}

#[test]
fn sentence_blocks_and_raw_keys_have_real_layout_and_pointer_targets() {
    let _desktop = PrivateDesktop::new();
    let sentence = freetype_protocol::SentenceView {
        text: "我喜欢你".into(),
        raw: "woxihuanni".into(),
        cursor: Some(8),
        blocks: vec![
            freetype_protocol::SentenceBlock {
                from: 0,
                to: 2,
                text: "我".into(),
                confirmed: true,
                ..Default::default()
            },
            freetype_protocol::SentenceBlock {
                from: 2,
                to: 8,
                text: "喜欢".into(),
                focused: true,
                ..Default::default()
            },
            freetype_protocol::SentenceBlock {
                from: 8,
                to: 10,
                text: "你".into(),
                ..Default::default()
            },
        ],
        alternatives: vec!["西环".into()],
        ..Default::default()
    };
    for scale in [1.0, 1.5, 2.0] {
        let view = View {
            sentence: Some(sentence.clone()),
            candidates: vec!["西环".into(), "西幻".into()],
            font_size: 20,
            font_family: "Microsoft YaHei".into(),
            available_width: 600,
            revision: 4,
            ..Default::default()
        };
        let (layout, pixels) = rendered(view, scale);
        assert_eq!(layout.sentence_hits.len(), 3);
        assert_eq!(layout.letter_hits.len(), 10);
        assert!(layout
            .sentence_hits
            .iter()
            .all(|(r, _)| r.left >= 0 && r.right <= layout.width && r.bottom <= layout.height));
        assert_eq!(layout.sentence_hits[1].1, 8);
        let tops: Vec<f32> = layout
            .parts
            .iter()
            .filter(|p| matches!(p.part, Part::Letter(_)))
            .map(|p| p.at.1)
            .collect();
        assert!(
            tops.windows(2).all(|t| t[0] == t[1]),
            "原始字母共用一条基线，h 不比 o 低：{tops:?}"
        );
        save_render(&format!("sentence-{scale}"), &layout, &pixels);
    }
}

#[test]
fn sentence_pointer_selects_a_block_without_committing_the_sentence() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let capture = clicks.clone();
    set_click_handler(Some(Box::new(move |c| capture.borrow_mut().push(c))));
    let frame = Frame {
        sentence: Some(freetype_protocol::SentenceView {
            text: "你好".into(),
            raw: "nihao".into(),
            blocks: vec![freetype_protocol::SentenceBlock {
                from: 0,
                to: 5,
                text: "你好".into(),
                ..Default::default()
            }],
            ..Default::default()
        }),
        candidates: vec!["你好".into()],
        font_size: 20,
        font_family: "Microsoft YaHei".into(),
        page_revision: 17,
        ..Default::default()
    };
    window.update(&frame, Some(rect(100, 400, 2, 24)));
    let editor = window.editor.borrow().as_ref().unwrap().hwnd;
    let area = data_of(editor).unwrap().layout.sentence_hits[0].0;
    let point =
        LPARAM((((area.top + area.bottom) / 2) << 16 | ((area.left + area.right) / 2)) as isize);
    unsafe {
        SendMessageW(editor, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(point));
        SendMessageW(editor, WM_LBUTTONUP, Some(WPARAM(0)), Some(point));
    }
    assert!(matches!(
        clicks.borrow().as_slice(),
        [Click::Candidate {
            action: CandidateAction::SentenceFocus { at: 5 },
            ..
        }]
    ));
    window.hide();
    set_click_handler(None);
}

#[test]
fn dictionary_annotations_fit_screen_width_without_changing_commit_candidates() {
    let _desktop = PrivateDesktop::new();
    for scale in [1.0, 1.5, 2.0] {
        let view = View {
            candidates: vec!["connectivity".into(), "in spite of".into(), "晶".into()],
            annotations: vec![
                "kənekˈtɪvəti  连通性；连接性能".into(),
                "尽管；不顾；虽然".repeat(30),
                "jīng".into(),
            ],
            vertical: true,
            cursor: Some(1),
            font_size: 20,
            font_family: "Microsoft YaHei".into(),
            available_width: 600,
            ..View::default()
        };
        let (layout, pixels) = rendered(view.clone(), scale);
        assert!(
            layout.width <= 600,
            "长释义不可撑出显示范围：{}",
            layout.width
        );
        assert_eq!(layout.items.len(), 3);
        assert!(!pixels.is_empty());
        assert_eq!(view.candidates, ["connectivity", "in spite of", "晶"]);
    }
}

#[test]
fn candidate_text_palette_matches_styles_in_both_appearances() {
    for light in [true, false] {
        for style in ["pink", "blue", "green", "sogou"] {
            let palette = theme_for_appearance(style, None, light);
            if style == "pink" {
                assert_eq!(palette.accent, Some(rgb(0xff, 0xb3, 0xfa)));
                assert_eq!(palette.accent_text, rgb(0x18, 0x18, 0x1b));
            }
            if style == "green" {
                assert_eq!(palette.accent, Some(rgb(0x03, 0xd4, 0x68)));
                assert_eq!(palette.accent_text, rgb(0xff, 0xff, 0xff));
            }
            for (name, text, background) in [
                (
                    "selected",
                    palette.accent_text,
                    palette.accent.unwrap_or(palette.background),
                ),
                ("muted", palette.muted, palette.background),
                ("text", palette.text, palette.background),
                ("emphasis", palette.emphasis, palette.background),
            ] {
                let ratio = contrast_ratio(text, background);
                // 保留鲜亮绿底白字，同时防止对比度退回原先较浅的绿色。
                let minimum = if style == "green" && name == "selected" {
                    1.95
                } else {
                    4.5
                };
                assert!(
                    ratio >= minimum,
                    "{style} light={light} {name}: {ratio:.2}:1"
                );
            }
        }
    }
    let custom_skin = CandidateSkin {
        background: "#fbf8f1".into(),
        border: "#e2d9c8".into(),
        text: "#2c261f".into(),
        muted: "#7a7062".into(),
        accent: "#b45309".into(),
        accent_text: "#ffffff".into(),
        accent_fill: true,
    };
    let custom = theme_for_appearance("custom", Some(&custom_skin), true);
    assert_eq!(custom.background, rgb(0xfb, 0xf8, 0xf1));
    assert_eq!(custom.border, rgb(0xe2, 0xd9, 0xc8));
    assert_eq!(custom.text, rgb(0x2c, 0x26, 0x1f));
    assert_eq!(custom.muted, rgb(0x7a, 0x70, 0x62));
    assert_eq!(custom.accent, Some(rgb(0xb4, 0x53, 0x09)));
    assert_eq!(custom.accent_text, rgb(0xff, 0xff, 0xff));
    assert_eq!(
        custom.hover,
        blend_rgb(custom.background, custom.text, 0.08)
    );
    assert_eq!(custom.emphasis, rgb(0xb4, 0x53, 0x09));

    let no_fill = CandidateSkin {
        accent_fill: false,
        ..custom_skin.clone()
    };
    let no_fill_theme = theme_for_appearance("custom", Some(&no_fill), true);
    assert_eq!(no_fill_theme.accent, None);
    assert_eq!(
        no_fill_theme.emphasis, no_fill_theme.text,
        "浅色高亮字对比度不足时提示字应回退到正文色"
    );
}

pub(crate) struct PrivateDesktop {
    previous: HDESK,
}

/// Capture the production layout reached through TSF, including click targets.
pub(crate) fn candidate_geometry(window: &CandidateWindow) -> (RECT, Vec<RECT>) {
    let mut bounds = RECT::default();
    unsafe {
        GetWindowRect(window.hwnd, &mut bounds).unwrap();
    }
    (bounds, data_of(window.hwnd).unwrap().layout.items.clone())
}

impl PrivateDesktop {
    pub(crate) fn new() -> Self {
        unsafe {
            let tid = GetCurrentThreadId();
            let previous = GetThreadDesktop(tid).unwrap();
            // 候选窗口类按进程共享，首次注册的桌面必须与窗口类保持相同生命期。
            // 所有测试线程借用同一个私有桌面；测试进程退出时 Windows 一并释放桌面和类。
            // 每个用例仍销毁自己的窗口，下面的 SetThreadDesktop 会拒绝遗留窗口或钩子。
            static DESKTOP: std::sync::OnceLock<usize> = std::sync::OnceLock::new();
            let desktop = HDESK(*DESKTOP.get_or_init(|| {
                let name = HSTRING::from(format!("FreeType-render-{}", std::process::id()));
                CreateDesktopW(
                    &name,
                    PCWSTR::null(),
                    None,
                    DESKTOP_CONTROL_FLAGS(0),
                    // 联想点击监视要在桌面上装本线程鼠标钩子
                    DESKTOP_CREATEMENU.0
                        | DESKTOP_CREATEWINDOW.0
                        | DESKTOP_HOOKCONTROL.0
                        | DESKTOP_READOBJECTS.0
                        | DESKTOP_WRITEOBJECTS.0,
                    None,
                )
                .expect("必须能建立独立桌面，不能退回用户桌面测试")
                .0 as usize
            }) as *mut _);
            SetThreadDesktop(desktop).unwrap();
            Self { previous }
        }
    }
}

impl Drop for PrivateDesktop {
    fn drop(&mut self) {
        use windows::Win32::UI::WindowsAndMessaging::{
            DispatchMessageW, PeekMessageW, MSG, PM_REMOVE,
        };
        // TSF 和 COM 停用后可能还排着销毁自己隐藏窗口的消息；处理完再切回。
        // 真正遗留的窗口或钩子处理消息后仍在，照样报错。
        for _ in 0..50 {
            if unsafe { SetThreadDesktop(self.previous) }.is_ok() {
                return;
            }
            let mut message = MSG::default();
            while unsafe { PeekMessageW(&mut message, None, 0, 0, PM_REMOVE) }.as_bool() {
                unsafe { DispatchMessageW(&message) };
            }
            destroy_tsf_marshal_windows();
            std::thread::sleep(std::time::Duration::from_millis(10));
        }
        unsafe {
            SetThreadDesktop(self.previous).unwrap();
        }
    }
}

/// 系统 TSF / IMM32 会在用到它的线程上按需建封送或默认 IME 隐藏窗口
/// （`CicMarshalWndClass`、`MSCTFIME UI`、`IME`），停用和 `CoUninitialize` 后也不一定销毁。
/// 它们不属于用例，却会让切回原桌面返回 ERROR_BUSY（0x800700AA），使测试随机失败。
/// 只销毁本线程的这几类系统窗口；
/// 用例自己遗留的窗口和钩子仍会让上面的切换报错。
fn destroy_tsf_marshal_windows() {
    use windows::Win32::UI::WindowsAndMessaging::{FindWindowExW, HWND_MESSAGE};
    unsafe {
        let thread = GetCurrentThreadId();
        let mut found = Vec::new();
        for parent in [Some(HWND_MESSAGE), None] {
            for class in [
                windows::core::w!("CicMarshalWndClass"),
                windows::core::w!("MSCTFIME UI"),
                windows::core::w!("IME"),
            ] {
                let mut after = None;
                while let Ok(hwnd) = FindWindowExW(parent, after, class, PCWSTR::null()) {
                    if hwnd.is_invalid() {
                        break;
                    }
                    if GetWindowThreadProcessId(hwnd, None) == thread {
                        found.push(hwnd);
                    }
                    after = Some(hwnd);
                }
            }
        }
        for hwnd in found {
            let _ = DestroyWindow(hwnd);
        }
    }
}

fn rendered(view: View, scale: f32) -> (Layout, Vec<u8>) {
    rendered_with_hover(view, scale, None)
}

fn rendered_with_hover(view: View, scale: f32, hovered: Option<Hover>) -> (Layout, Vec<u8>) {
    unsafe {
        let dc = CreateCompatibleDC(None);
        let fonts = Fonts::styled(
            view.font_size.max(12) as f32 * scale,
            &view.font_family,
            &view.font_face,
            view.preedit_size as f32 * scale,
            &view.font_fallbacks,
            (view.font_size as f32 * 0.72).clamp(11.0, 14.0) * scale,
        )
        .unwrap();
        let layout = layout(&view, &fonts, scale).unwrap();
        let info = BITMAPINFO {
            bmiHeader: BITMAPINFOHEADER {
                biSize: std::mem::size_of::<BITMAPINFOHEADER>() as u32,
                biWidth: layout.width,
                biHeight: -layout.height,
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB.0,
                ..Default::default()
            },
            ..Default::default()
        };
        let mut bits = std::ptr::null_mut();
        let bitmap = CreateDIBSection(Some(dc), &info, DIB_RGB_COLORS, &mut bits, None, 0).unwrap();
        let original = SelectObject(dc, bitmap.into());
        let data = Data {
            alive: Rc::new(Cell::new(true)),
            view,
            layout,
            scale,
            hovered,
            pressed: None,
            long_fired: false,
            wheel_delta: 0,
            painted_revision: 0,
            anchor: None,
            overflow_start: None,
        };
        draw(dc, &data).unwrap();
        assert!(GdiFlush().as_bool());
        let pixels = std::slice::from_raw_parts(
            bits as *const u8,
            (data.layout.width * data.layout.height * 4) as usize,
        )
        .to_vec();
        SelectObject(dc, original);
        assert!(DeleteObject(bitmap.into()).as_bool());
        assert!(DeleteDC(dc).as_bool());
        (data.layout, pixels)
    }
}

fn save_render(name: &str, layout: &Layout, pixels: &[u8]) {
    if let Some(dir) = std::env::var_os("FREETYPE_RENDER_DIR") {
        let dir = std::path::PathBuf::from(dir);
        std::fs::create_dir_all(&dir).unwrap();
        let mut ppm = format!("P6\n{} {}\n255\n", layout.width, layout.height).into_bytes();
        for pixel in pixels.chunks_exact(4) {
            ppm.extend_from_slice(&[pixel[2], pixel[1], pixel[0]]);
        }
        std::fs::write(dir.join(format!("{name}.ppm")), ppm).unwrap();
    }
}

#[test]
fn keycap_candidate_is_one_colored_glyph_with_clear_neighbors() {
    let _desktop = PrivateDesktop::new();
    let view = View {
        preedit: "ba".into(),
        candidates: ["巴", "把", "八", "8️⃣", "白", "班", "爸"]
            .map(str::to_string)
            .to_vec(),
        cursor: Some(0),
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        has_next: true,
        ..View::default()
    };
    let (layout, pixels) = rendered(view, 2.0);
    save_render("keycap", &layout, &pixels);
    let body = layout
        .parts
        .iter()
        .find(|piece| piece.part == Part::Candidate(3))
        .unwrap()
        .ink;
    let mut blue = 0;
    for y in body.top..body.bottom {
        for x in body.left..body.right {
            let offset = ((y * layout.width + x) * 4) as usize;
            let (b, g, r) = (
                pixels[offset] as i32,
                pixels[offset + 1] as i32,
                pixels[offset + 2] as i32,
            );
            if b > r + 60 && b > g + 35 {
                blue += 1;
            }
        }
    }
    let area = (body.right - body.left) * (body.bottom - body.top);
    assert!(
        blue * 10 > area,
        "8️⃣ 应画成蓝底白字的完整按键表情，不能拆成 8 和方框；蓝色像素 {blue}/{area}"
    );
    let label = layout
        .parts
        .iter()
        .find(|piece| piece.part == Part::Label(3))
        .unwrap()
        .ink;
    assert!(label.right < body.left);
    assert!(body.right < layout.items[4].left);
}

#[test]
fn emoji_and_text_fit_in_all_candidate_layouts_fonts_and_scales() {
    let _desktop = PrivateDesktop::new();
    for family in ["Microsoft YaHei", "SimSun", "Arial"] {
        for scale in [1.0, 1.25, 1.5, 2.0] {
            let fonts = Fonts::new(18.0 * scale, family).unwrap();
            for emoji in ["1️⃣", "8️⃣", "🔟", "👍🏽", "❤️", "👨‍👩‍👧‍👦", "🧑🏽‍💻"]
            {
                let text = fonts.main.text(emoji).unwrap();
                let length = emoji.encode_utf16().count();
                // Shaping must keep the emoji together; glyph width varies between system fonts.
                assert_eq!(
                    text.cluster_lengths(length).unwrap(),
                    vec![length as u16],
                    "完整表情必须保持单一排版簇：{family} {scale} {emoji} {:?}",
                    text.size,
                );
            }
            let separate = "1️⃣8️⃣";
            assert_eq!(
                fonts
                    .main
                    .text(separate)
                    .unwrap()
                    .cluster_lengths(separate.encode_utf16().count())
                    .unwrap(),
                vec![3, 3],
                "两个独立表情不能被合并成同一排版簇：{family} {scale}",
            );
            for (name, vertical, panel) in [
                ("row", false, Panel::Normal),
                ("column", true, Panel::Normal),
                ("grid", false, Panel::Grid),
            ] {
                let view = View {
                    preedit: "emoji".into(),
                    candidates: [
                        "你",
                        "1️⃣",
                        "8️⃣",
                        "🔟",
                        "👍🏽",
                        "❤️",
                        "👨‍👩‍👧‍👦",
                        "🧑🏽‍💻",
                        "e\u{301}",
                        "𠮷",
                    ]
                    .map(str::to_string)
                    .to_vec(),
                    labels: (0..10)
                        .map(|i| {
                            if panel == Panel::Grid && i >= 5 {
                                String::new()
                            } else {
                                ((i + 1) % 10).to_string()
                            }
                        })
                        .collect(),
                    font_family: family.into(),
                    font_size: 18,
                    vertical,
                    panel,
                    columns: 5,
                    cursor: Some(0),
                    has_prev: true,
                    has_next: true,
                    ..View::default()
                };
                let (layout, pixels) = rendered(view, scale);
                for Piece { ink: r, part, .. } in &layout.parts {
                    assert!(
                        r.left >= 0
                            && r.top >= 0
                            && r.right <= layout.width
                            && r.bottom <= layout.height,
                        "文字不能超出窗口"
                    );
                    if let Part::Candidate(i) = part {
                        let item = layout.items[*i];
                        assert!(
                            r.left >= item.left
                                && r.right <= item.right
                                && r.top >= item.top
                                && r.bottom <= item.bottom,
                            "候选正文必须完整落在自己的点击区域内"
                        );
                    }
                }
                for pair in layout.items.windows(2) {
                    assert!(
                        pair[0].right <= pair[1].left || pair[0].bottom <= pair[1].top,
                        "候选点击区域不能重叠"
                    );
                }
                save_render(&format!("{name}-{family}-{scale}"), &layout, &pixels);
            }
        }
    }
}

/// 一块区域里和底色 `ground` 明显不同的像素（文字的墨迹）的外框；没有墨迹返回 None。
///
/// 直接数画出来的像素，不用排版时算的墨迹范围：排版算错了这里才看得出来。
fn ink_bounds(layout: &Layout, pixels: &[u8], area: RECT, ground: [i32; 3]) -> Option<RECT> {
    let mut ink: Option<RECT> = None;
    for y in area.top..area.bottom {
        for x in area.left..area.right {
            let pixel = pixel_at(layout, pixels, x, y);
            if (0..3).map(|c| (pixel[c] - ground[c]).abs()).max().unwrap() < 96 {
                continue;
            }
            let b = ink.get_or_insert(rect(x, y, 1, 1));
            b.left = b.left.min(x);
            b.top = b.top.min(y);
            b.right = b.right.max(x + 1);
            b.bottom = b.bottom.max(y + 1);
        }
    }
    ink
}

fn pixel_at(layout: &Layout, pixels: &[u8], x: i32, y: i32) -> [i32; 3] {
    let offset = ((y * layout.width + x) * 4) as usize;
    [
        pixels[offset] as i32,
        pixels[offset + 1] as i32,
        pixels[offset + 2] as i32,
    ]
}

#[test]
fn english_candidates_keep_the_same_letters_level() {
    let _desktop = PrivateDesktop::new();
    for family in [
        "MiSans",
        "Microsoft YaHei",
        "Segoe UI",
        "SimSun",
        "Consolas",
    ] {
        for scale in [1.0, 1.25, 1.5, 2.0] {
            for vertical in [false, true] {
                let mut view = View {
                    candidates: [
                        "的",
                        "m",
                        "my",
                        "mygo",
                        "model",
                        "mType",
                        "m_2",
                        "me\u{301}tro",
                        "或",
                    ]
                    .map(str::to_string)
                    .to_vec(),
                    cursor: Some(0),
                    font_size: 20,
                    font_family: family.into(),
                    font_face: "Normal".into(),
                    theme_mode: if vertical { "dark" } else { "light" }.into(),
                    vertical,
                    ..View::default()
                };
                if vertical {
                    view.candidate_spacing.item_y = 0;
                    view.labels = vec![String::new(); view.candidates.len()];
                }
                let (layout, pixels) = rendered(view, scale);
                save_render(
                    &format!("english-{family}-{scale}-{vertical}"),
                    &layout,
                    &pixels,
                );
                // 只比较首字母 m 的左半边，避免后面的升部、降部影响测量。
                let mut positions = Vec::new();
                let body = |i| {
                    layout
                        .parts
                        .iter()
                        .find(|p| p.part == Part::Candidate(i))
                        .unwrap()
                        .ink
                };
                let width = (body(1).right - body(1).left) / 2;
                for i in 1..layout.items.len() - 1 {
                    let item = layout.items[i];
                    let ground = pixel_at(&layout, &pixels, item.left + 1, item.top + 1);
                    let strip = rect(body(i).left, item.top, width, item.bottom - item.top);
                    let ink = ink_bounds(&layout, &pixels, strip, ground).unwrap();
                    positions.push((ink.top - item.top, ink.bottom - item.top));
                }
                assert!(
                    positions.windows(2).all(|p| p[0] == p[1]),
                    "{family} x{scale} vertical={vertical}: {positions:?}"
                );
            }
        }
    }
}

#[test]
fn selected_candidate_text_is_aligned_in_its_block_for_any_font() {
    let _desktop = PrivateDesktop::new();
    // 行框、基线位置各不相同的字体：中文黑体、宋体、楷体、仿宋，西文无衬线、等宽、衬线，日文、韩文。
    // 没装的字体系统会换成别的，同样要居中。
    let families = [
        "Microsoft YaHei",
        "SimSun",
        "KaiTi",
        "FangSong",
        "SimHei",
        "DengXian",
        "Microsoft JhengHei",
        "Segoe UI",
        "Arial",
        "Consolas",
        "Times New Roman",
        "Yu Gothic",
        "Malgun Gothic",
        "Cascadia Mono",
        "Georgia",
        "Impact",
        "MingLiU",
        "Courier New",
        "Open Sans",
    ];
    // 第一组复现 Open Sans 下「1 字体」偏上的截图；其余覆盖不同高度、回退和混排。
    let samples = [
        "字体",
        "你好",
        "小",
        "gyp",
        "FreeType",
        "，",
        "8️⃣",
        "混排🧑🏽‍💻hj",
    ];
    let mut failures = Vec::new();
    for family in families {
        for scale in [1.0f32, 1.25, 1.5, 2.0] {
            for (sample, word) in samples.into_iter().enumerate() {
                let view = View {
                    preedit: "zi't".into(),
                    candidates: [word, "姿态", "字帖", "H", "x"]
                        .map(str::to_string)
                        .to_vec(),
                    labels: vec![
                        (sample + 1).to_string(),
                        "2".into(),
                        "3".into(),
                        "4".into(),
                        "5".into(),
                    ],
                    cursor: Some(0),
                    font_size: 18,
                    font_family: family.into(),
                    candidate_style: if sample == 0 { "green" } else { "pink" }.into(),
                    ..View::default()
                };
                let (layout, pixels) = rendered(view, scale);
                save_render(
                    &format!("center-{family}-{scale}-{sample}"),
                    &layout,
                    &pixels,
                );
                let item = layout.items[0];
                let part = |wanted: Part| {
                    layout
                        .parts
                        .iter()
                        .find(|piece| piece.part == wanted)
                        .unwrap()
                };
                let (label, body) = (part(Part::Label(0)).ink, part(Part::Candidate(0)).ink);
                // 避开色块四个圆角：深色主题下，圆角外的底色也可能被识别为墨迹。
                let inset = (4.0 * scale).ceil() as i32;
                let ground = pixel_at(
                    &layout,
                    &pixels,
                    item.left + 2,
                    (item.top + item.bottom) / 2,
                );
                let split = (label.right + body.left) / 2;
                let strip = |left: i32, right: i32| {
                    rect(left, item.top, right - left, item.bottom - item.top)
                };
                let label_ink =
                    ink_bounds(&layout, &pixels, strip(item.left + inset, split), ground);
                let body_ink =
                    ink_bounds(&layout, &pixels, strip(split, item.right - inset), ground);
                let (Some(label_ink), Some(body_ink)) = (label_ink, body_ink) else {
                    panic!("{family} x{scale}「{word}」：色块里没有画出标号或正文");
                };
                let top_diff = |ink: RECT| ink.top + ink.bottom - item.top - item.bottom;
                let side_diff = label_ink.left + body_ink.right - item.left - item.right;
                // 英文按字母主体对齐。用同一行实绘的大写和小写字母测量主体中心，
                // 不能再要求带降部的整个单词墨迹居中，否则会把单词向上推。
                let body_diff = if word.chars().all(|c| c.is_ascii_alphabetic()) {
                    assert!(body_ink.top > item.top && body_ink.bottom < item.bottom);
                    let reference = |i| {
                        let area = layout.items[i];
                        let body = part(Part::Candidate(i)).ink;
                        let strip = strip(body.left, area.right - inset);
                        let ground = pixel_at(&layout, &pixels, area.left + 1, area.top + 1);
                        let ink = ink_bounds(&layout, &pixels, strip, ground).unwrap();
                        top_diff(ink)
                    };
                    let baseline = |i| {
                        let piece = part(Part::Candidate(i));
                        piece.at.1 + piece.text.baseline()
                    };
                    assert_eq!(baseline(0), baseline(3));
                    assert_eq!(baseline(0), baseline(4));
                    ((reference(3) + reference(4)) as f32 / 2.0).round() as i32
                } else {
                    top_diff(body_ink)
                };
                let label_diff = top_diff(label_ink);
                // 以半个像素为单位，允许字体栅格化和抗锯齿的边缘造成轻微误差。
                if body_diff.abs() > 3 || label_diff.abs() > 3 || side_diff.abs() > 2 {
                    failures.push(format!(
                        "{family} x{scale}「{word}」：正文偏 {body_diff}，序号偏 {label_diff}，水平偏 {side_diff} 个半像素"
                    ));
                }
            }
        }
    }
    assert!(
        failures.is_empty(),
        "选中的候选没有在色块里居中（{} 例，以下是前 24 例）：\n{}",
        failures.len(),
        failures
            .iter()
            .take(24)
            .map(String::as_str)
            .collect::<Vec<_>>()
            .join("\n"),
    );
}

#[test]
fn centered_grid_cells_and_arrows_keep_ink_in_the_middle() {
    let _desktop = PrivateDesktop::new();
    for family in ["Microsoft YaHei", "KaiTi", "Yu Gothic", "Consolas"] {
        let view = View {
            preedit: "a".into(),
            candidates: ["国", "，", "果然"].map(str::to_string).to_vec(),
            labels: vec![String::new(); 3],
            cursor: Some(0),
            font_size: 18,
            font_family: family.into(),
            panel: Panel::Grid,
            columns: 3,
            has_prev: true,
            has_next: true,
            ..View::default()
        };
        let (layout, pixels) = rendered(view, 2.0);
        save_render(&format!("grid-{family}"), &layout, &pixels);
        // 格子比「国」宽（按「果然」定的）：选中的「国」左右留的空要一样
        let item = layout.items[0];
        let ground = pixel_at(
            &layout,
            &pixels,
            item.left + 2,
            (item.top + item.bottom) / 2,
        );
        let ink = ink_bounds(&layout, &pixels, item, ground).unwrap();
        let (left, right) = (ink.left - item.left, item.right - ink.right);
        let (top, bottom) = (ink.top - item.top, item.bottom - ink.bottom);
        assert!(
            (left - right).abs() <= 2 && (top - bottom).abs() <= 2,
            "{family}: 左 {left} 右 {right} 上 {top} 下 {bottom}"
        );
        // 翻页箭头在自己的格子里上下左右居中
        for (area, _, _) in &layout.arrows {
            let ground = pixel_at(&layout, &pixels, area.left + 1, area.top + 1);
            let ink = ink_bounds(&layout, &pixels, *area, ground).unwrap();
            let (left, right) = (ink.left - area.left, area.right - ink.right);
            let (top, bottom) = (ink.top - area.top, area.bottom - ink.bottom);
            assert!(
                (left - right).abs() <= 2 && (top - bottom).abs() <= 2,
                "{family} 箭头: 左 {left} 右 {right} 上 {top} 下 {bottom}"
            );
        }
    }
}

#[test]
fn candidate_window_updates_clicks_and_hides_on_a_private_desktop() {
    use std::rc::Rc;
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).expect("创建真实候选窗");
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let captured = clicks.clone();
    set_click_handler(Some(Box::new(move |click| {
        captured.borrow_mut().push(click)
    })));
    let frame = Frame {
        preedit: "ba".into(),
        candidates: vec!["八".into(), "8️⃣".into()],
        cursor: Some(0),
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        has_next: true,
        ..Frame::default()
    };
    window.update(&frame, Some(rect(100, 100, 2, 20)));
    assert!(window.visible());
    let mut first = RECT::default();
    unsafe {
        GetWindowRect(window.hwnd, &mut first).unwrap();
    }
    window.update(&frame, Some(rect(100, 100, 2, 20)));
    let mut again = RECT::default();
    unsafe {
        GetWindowRect(window.hwnd, &mut again).unwrap();
    }
    assert_eq!(first, again, "同一候选和位置不能先缩小或漂移");
    let item = data_of(window.hwnd).unwrap().layout.items[1];
    let point =
        LPARAM((((item.top + item.bottom) / 2) << 16 | ((item.left + item.right) / 2)) as isize);
    unsafe {
        SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(point));
        SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(point));
    }
    assert!(matches!(
        clicks.borrow().as_slice(),
        [Click::Candidate {
            action: CandidateAction::Select { index: 1 },
            ..
        }]
    ));
    window.update(&Frame::default(), None);
    assert!(!window.visible());
    set_click_handler(None);
}

#[test]
fn custom_candidate_skin_renders_configured_colors_and_block_toggle() {
    let _desktop = PrivateDesktop::new();
    let assert_close = |actual: [i32; 3], expected: [i32; 3], what: &str| {
        for (a, e) in actual.iter().zip(expected.iter()) {
            assert!(
                (a - e).abs() <= 2,
                "{what}: actual={actual:?} expected={expected:?}"
            );
        }
    };
    let skin = CandidateSkin {
        background: "#fbf8f1".into(),
        border: "#e2d9c8".into(),
        text: "#2c261f".into(),
        muted: "#7a7062".into(),
        accent: "#b45309".into(),
        accent_text: "#ffffff".into(),
        accent_fill: true,
    };
    let view = View {
        preedit: "ni".into(),
        candidates: vec!["你".into(), "拟".into()],
        cursor: Some(0),
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        candidate_style: "custom".into(),
        candidate_skin: Some(skin.clone()),
        ..View::default()
    };
    let (layout, pixels) = rendered(view.clone(), 1.0);
    // DIB pixels are BGR; check window background, border, and selected block fill.
    assert_close(
        pixel_at(&layout, &pixels, 2, 2),
        [0xf1, 0xf8, 0xfb],
        "窗口背景",
    );
    assert_close(
        pixel_at(&layout, &pixels, layout.width / 2, 0),
        [0xc8, 0xd9, 0xe2],
        "窗口边框",
    );
    let item = layout.items[0];
    assert_close(
        pixel_at(&layout, &pixels, item.left + 2, item.top + 2),
        [0x09, 0x53, 0xb4],
        "选中底色块",
    );

    let no_fill = View {
        candidate_skin: Some(CandidateSkin {
            accent_fill: false,
            ..skin
        }),
        ..view
    };
    let (layout_no_fill, pixels_no_fill) = rendered(no_fill, 1.0);
    let item_no_fill = layout_no_fill.items[0];
    assert_close(
        pixel_at(
            &layout_no_fill,
            &pixels_no_fill,
            item_no_fill.left + 2,
            item_no_fill.top + 2,
        ),
        [0xf1, 0xf8, 0xfb],
        "关闭底色块后选中项周围保持窗口背景",
    );
}

#[test]
fn prediction_dismisses_on_clicks_outside_the_candidate_window() {
    use std::rc::Rc;
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::{
        DispatchMessageW, PeekMessageW, SendMessageW, MSG, PM_REMOVE, WM_ACTIVATEAPP,
    };
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    let other = popup(instance, CLASS_NAME, None).unwrap();
    let clicks = Rc::new(RefCell::new(Vec::new()));
    let captured = clicks.clone();
    set_click_handler(Some(Box::new(move |click| {
        captured.borrow_mut().push(click)
    })));
    // 私有桌面收不到真实鼠标输入：按系统调用钩子的方式把按下交给它，再处理投递的消息
    let press = |target: HWND, msg: u32| unsafe {
        let info = MOUSEHOOKSTRUCT {
            hwnd: target,
            ..Default::default()
        };
        outside_click_proc(
            HC_ACTION as i32,
            WPARAM(msg as usize),
            LPARAM(&info as *const _ as isize),
        );
        let mut msg = MSG::default();
        while PeekMessageW(&mut msg, None, 0, 0, PM_REMOVE).as_bool() {
            DispatchMessageW(&msg);
        }
    };
    let watching = || OUTSIDE.with(Cell::get).is_some();
    let mut frame = Frame {
        candidates: vec!["好".into(), "一起".into()],
        cursor: Some(0),
        predict: true,
        page_revision: 1,
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        ..Frame::default()
    };
    window.update(&frame, Some(rect(100, 100, 2, 20)));
    assert!(watching(), "联想显示时装上点击监视");
    press(window.hwnd, WM_LBUTTONDOWN);
    press(other, WM_MOUSEMOVE);
    assert!(
        clicks.borrow().is_empty(),
        "点在联想窗里面或只移动鼠标都不收起"
    );

    press(other, WM_LBUTTONDOWN);
    assert_eq!(
        clicks.borrow().as_slice(),
        [Click::Dismiss],
        "点在联想窗外面就收起"
    );
    assert!(!watching());
    clicks.borrow_mut().clear();

    frame.page_revision += 1;
    frame.commit = Some("好".into());
    window.update(&frame, Some(rect(100, 100, 2, 20)));
    press(other, WM_NCRBUTTONDOWN);
    assert_eq!(
        clicks.borrow().as_slice(),
        [Click::Dismiss],
        "右键标题栏等非客户区也收起"
    );
    clicks.borrow_mut().clear();

    window.update(&frame, Some(rect(100, 100, 2, 20)));
    unsafe {
        SendMessageW(
            window.hwnd,
            WM_ACTIVATEAPP,
            Some(WPARAM(0)),
            Some(LPARAM(0)),
        );
    }
    assert_eq!(
        clicks.borrow().as_slice(),
        [Click::Dismiss],
        "切到别的程序也收起"
    );
    clicks.borrow_mut().clear();

    window.update(
        &Frame {
            predict: false,
            ..frame.clone()
        },
        Some(rect(100, 100, 2, 20)),
    );
    assert!(!watching(), "普通候选不装点击监视");
    unsafe {
        SendMessageW(
            window.hwnd,
            WM_ACTIVATEAPP,
            Some(WPARAM(0)),
            Some(LPARAM(0)),
        );
    }
    assert!(clicks.borrow().is_empty(), "普通候选不受影响");
    window.update(&frame, Some(rect(100, 100, 2, 20)));
    window.hide();
    assert!(!watching(), "收起窗口时卸下点击监视");
    set_click_handler(None);
    unsafe {
        let _ = DestroyWindow(other);
    }
}

#[test]
fn sentence_block_styles_keep_readable_contrast_in_both_appearances() {
    use freetype_protocol::SentenceBlock;
    for light in [true, false] {
        for style in ["pink", "blue", "green", "sogou"] {
            let t = theme_for_appearance(style, None, light);
            let cases = [
                (
                    "normal",
                    SentenceBlock {
                        text: "普通".into(),
                        ..Default::default()
                    },
                ),
                (
                    "confirmed",
                    SentenceBlock {
                        text: "已确认".into(),
                        confirmed: true,
                        ..Default::default()
                    },
                ),
                (
                    "corrected",
                    SentenceBlock {
                        text: "纠错".into(),
                        corrected: true,
                        ..Default::default()
                    },
                ),
                (
                    "uncertain",
                    SentenceBlock {
                        text: "简拼".into(),
                        uncertain: true,
                        ..Default::default()
                    },
                ),
                (
                    "focused",
                    SentenceBlock {
                        text: "焦点".into(),
                        focused: true,
                        ..Default::default()
                    },
                ),
            ];
            for (name, block) in cases {
                for hovered in [false, true] {
                    let (fill, _, text) = sentence_block_style(&t, Some(&block), hovered);
                    let bg = fill.unwrap_or(t.background);
                    let ratio = contrast_ratio(text, bg);
                    let minimum = if style == "green" && name == "focused" {
                        1.95
                    } else {
                        4.5
                    };
                    assert!(
                        ratio >= minimum,
                        "{style} light={light} {name} hovered={hovered}: {ratio:.2}:1"
                    );
                }
            }
        }
    }
}

#[test]
fn sentence_editor_polished_renders() {
    use freetype_protocol::{SentenceBlock, SentenceView};
    let _desktop = PrivateDesktop::new();
    let light_skin = CandidateSkin {
        background: "#ffffff".into(),
        border: "#d6d6d6".into(),
        text: "#1f1f1f".into(),
        muted: "#616161".into(),
        accent: "#ffb3fa".into(),
        accent_text: "#18181b".into(),
        accent_fill: true,
    };
    let dark_skin = CandidateSkin {
        background: "#2b2b2b".into(),
        border: "#484848".into(),
        text: "#eeeeee".into(),
        muted: "#9a9a9a".into(),
        accent: "#ffb3fa".into(),
        accent_text: "#18181b".into(),
        accent_fill: true,
    };
    let sogou_light_skin = CandidateSkin {
        accent: "#1d66df".into(),
        accent_text: "#1d66df".into(),
        accent_fill: false,
        ..light_skin.clone()
    };

    let unfocused = SentenceView {
        text: "我喜欢你".into(),
        raw: "woxihuanni".into(),
        blocks: vec![
            SentenceBlock {
                from: 0,
                to: 2,
                text: "我".into(),
                confirmed: true,
                ..Default::default()
            },
            SentenceBlock {
                from: 2,
                to: 8,
                text: "喜欢".into(),
                ..Default::default()
            },
            SentenceBlock {
                from: 8,
                to: 10,
                text: "你".into(),
                uncertain: true,
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    let focused = SentenceView {
        text: "我喜欢你吗".into(),
        raw: "woxihuannima".into(),
        cursor: Some(8),
        blocks: vec![
            SentenceBlock {
                from: 0,
                to: 2,
                text: "我".into(),
                confirmed: true,
                ..Default::default()
            },
            SentenceBlock {
                from: 2,
                to: 8,
                text: "喜欢".into(),
                focused: true,
                ..Default::default()
            },
            SentenceBlock {
                from: 8,
                to: 10,
                text: "你".into(),
                corrected: true,
                ..Default::default()
            },
            SentenceBlock {
                from: 10,
                to: 12,
                text: "吗".into(),
                uncertain: true,
                ..Default::default()
            },
        ],
        alternatives: vec!["喜欢".into(), "西环".into(), "稀罕".into()],
        has_prev: false,
        has_next: true,
        ..Default::default()
    };

    let make_view = |sentence: SentenceView,
                     candidates: Vec<String>,
                     title: &str,
                     skin: CandidateSkin,
                     has_next: bool| View {
        sentence: Some(sentence),
        title: Some(title.into()),
        candidates,
        has_next,
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        candidate_style: "custom".into(),
        candidate_skin: Some(skin),
        available_width: 640,
        wrap_width: 640,
        wrap: true,
        revision: 9,
        ..Default::default()
    };

    for (name, view, scale) in [
        (
            "sentence-unfocused-light",
            make_view(
                unfocused.clone(),
                vec![],
                "点词块修改",
                light_skin.clone(),
                false,
            ),
            1.0,
        ),
        (
            "sentence-unfocused-dark",
            make_view(
                unfocused.clone(),
                vec![],
                "点词块修改",
                dark_skin.clone(),
                false,
            ),
            1.0,
        ),
        (
            "sentence-focused-light",
            make_view(
                focused.clone(),
                focused.alternatives.clone(),
                "数字选局部备选；[ ] 调整切分；End 返回整句",
                light_skin.clone(),
                true,
            ),
            1.0,
        ),
        (
            "sentence-focused-dark",
            make_view(
                focused.clone(),
                focused.alternatives.clone(),
                "数字选局部备选；[ ] 调整切分；End 返回整句",
                dark_skin.clone(),
                true,
            ),
            1.0,
        ),
        (
            "sentence-focused-sogou-light",
            make_view(
                focused.clone(),
                focused.alternatives.clone(),
                "数字选局部备选；[ ] 调整切分；End 返回整句",
                sogou_light_skin,
                true,
            ),
            1.0,
        ),
        (
            "sentence-focused-1.5",
            make_view(
                focused.clone(),
                focused.alternatives.clone(),
                "数字选局部备选；[ ] 调整切分；End 返回整句",
                light_skin.clone(),
                true,
            ),
            1.5,
        ),
    ] {
        let (layout, pixels) = rendered(view, scale);
        assert!(
            layout
                .sentence_hits
                .iter()
                .all(|(r, _)| r.left >= 0 && r.right <= layout.width && r.bottom <= layout.height),
            "{name} 词块不能越界"
        );
        save_render(name, &layout, &pixels);
    }

    // 单独核对由词块宽度撑开时的左右边距对称性（用足够长但未换行的词块让词块行决定窗口宽度）。
    let wide_blocks = SentenceView {
        text: "一二三四五六七八九十".into(),
        raw: "nihao".into(),
        blocks: vec![
            SentenceBlock {
                from: 0,
                to: 2,
                text: "这是第一段".into(),
                ..Default::default()
            },
            SentenceBlock {
                from: 2,
                to: 5,
                text: "这是第二段词块内容".into(),
                focused: true,
                ..Default::default()
            },
        ],
        ..Default::default()
    };
    let wide_view = make_view(wide_blocks, vec![], "", light_skin.clone(), false);
    let (wide_layout, _) = rendered(wide_view, 1.0);
    let left_margin = wide_layout.sentence_hits.first().unwrap().0.left;
    let right_margin = wide_layout.width - wide_layout.sentence_hits.last().unwrap().0.right;
    assert!(
        (left_margin - right_margin).abs() <= 1,
        "词块行决定宽度时左右边距应对称：left={left_margin} right={right_margin}"
    );

    // 悬停在词块和字母上时必须绘制悬停底色。
    let hover_base_view = make_view(unfocused, vec![], "点词块修改", light_skin, false);
    let (base_layout, base_pixels) = rendered_with_hover(hover_base_view.clone(), 1.0, None);
    let chip_area = base_layout.sentence_hits[1].0;
    let (_, chip_hovered_pixels) = rendered_with_hover(
        hover_base_view.clone(),
        1.0,
        Some(Hover::Sentence(base_layout.sentence_hits[1].1)),
    );
    let area_changed = |a: &[u8], b: &[u8], area: RECT| {
        for y in area.top..area.bottom {
            for x in area.left..area.right {
                let idx = ((y * base_layout.width + x) * 4) as usize;
                if a[idx..idx + 3] != b[idx..idx + 3] {
                    return true;
                }
            }
        }
        false
    };
    assert!(
        area_changed(&base_pixels, &chip_hovered_pixels, chip_area),
        "悬停词块时必须有视觉反馈"
    );
    let letter_area = base_layout.letter_hits[2].0;
    let (_, letter_hovered_pixels) = rendered_with_hover(
        hover_base_view,
        1.0,
        Some(Hover::Letter(base_layout.letter_hits[2].1)),
    );
    assert!(
        area_changed(&base_pixels, &letter_hovered_pixels, letter_area),
        "悬停字母时必须有视觉反馈"
    );
}

#[test]
fn solar_pin_and_paperclip_badges_render_crisply_across_skins_and_scales() {
    let _desktop = PrivateDesktop::new();
    let green_skin = CandidateSkin {
        background: "#ffffff".into(),
        border: "#d6d6d6".into(),
        text: "#1f1f1f".into(),
        muted: "#616161".into(),
        accent: "#03d468".into(),
        accent_text: "#ffffff".into(),
        accent_fill: true,
    };
    let blue_skin = CandidateSkin {
        accent: "#2b6ce6".into(),
        ..green_skin.clone()
    };
    let sogou_skin = CandidateSkin {
        accent: "#1d66df".into(),
        accent_text: "#1d66df".into(),
        accent_fill: false,
        ..green_skin.clone()
    };
    let dark_pink_skin = CandidateSkin {
        background: "#2b2b2b".into(),
        border: "#484848".into(),
        text: "#eeeeee".into(),
        muted: "#9a9a9a".into(),
        accent: "#ffb3fa".into(),
        accent_text: "#18181b".into(),
        accent_fill: true,
    };
    let custom_red_skin = CandidateSkin {
        accent: "#ef4444".into(),
        accent_text: "#ffffff".into(),
        ..green_skin.clone()
    };
    let custom_yellow_skin = CandidateSkin {
        accent: "#facc15".into(),
        accent_text: "#18181b".into(),
        ..green_skin.clone()
    };

    let make_view = |badges: Vec<String>, style: &str, skin: Option<CandidateSkin>| View {
        preedit: "ni hao".into(),
        candidates: vec!["你好".into(), "拟好".into(), "你".into()],
        badges,
        cursor: Some(0),
        font_size: 18,
        font_family: "Microsoft YaHei".into(),
        candidate_style: style.into(),
        candidate_skin: skin,
        revision: 12,
        ..Default::default()
    };

    // 不带图标的普通行高应与带图标时保持一致。
    let (plain_layout, _) = rendered(make_view(vec![], "pink", None), 1.0);
    let plain_h = plain_layout.items[0].bottom - plain_layout.items[0].top;

    for (name, badges, style, skin, scale) in [
        (
            "pin-badge-pink-light",
            vec!["📌".into(), "📎".into(), "".into()],
            "pink",
            None,
            1.0,
        ),
        (
            "pin-badge-pink-1.5",
            vec!["📌".into(), "📎".into(), "".into()],
            "pink",
            None,
            1.5,
        ),
        (
            "pin-badge-green-light",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(green_skin.clone()),
            1.0,
        ),
        (
            "pin-badge-paperclip-green",
            vec!["📎".into(), "📌".into(), "".into()],
            "custom",
            Some(green_skin),
            1.0,
        ),
        (
            "pin-badge-blue-light",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(blue_skin),
            1.0,
        ),
        (
            "pin-badge-sogou-light",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(sogou_skin),
            1.0,
        ),
        (
            "pin-badge-pink-dark",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(dark_pink_skin),
            1.0,
        ),
        (
            "pin-badge-custom-red",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(custom_red_skin),
            1.0,
        ),
        (
            "pin-badge-custom-yellow",
            vec!["📌".into(), "📎".into(), "".into()],
            "custom",
            Some(custom_yellow_skin),
            1.0,
        ),
    ] {
        let view = make_view(badges, style, skin.clone());
        let (layout, pixels) = rendered(view, scale);
        assert_eq!(layout.badge_icons.len(), 2, "{name} 应排版出 2 个矢量角标");
        if (scale - 1.0).abs() < f32::EPSILON {
            let h = layout.items[0].bottom - layout.items[0].top;
            assert_eq!(h, plain_h, "{name} 角标不能撑大候选行高");
        }
        let palette = theme(style, skin.as_ref(), "system");
        let expected_selected = channels(palette.accent_text);
        let expected_unselected = channels(palette.text);
        for &(item_idx, _, ref area) in &layout.badge_icons {
            let item = layout.items[item_idx];
            assert!(
                area.left >= item.left
                    && area.right <= item.right
                    && area.top >= item.top
                    && area.bottom <= item.bottom,
                "{name} 图标越出候选区域：{area:?} vs {item:?}"
            );
            // DIB 像素顺序为 BGR，对比时按 (B, G, R) 排列。
            let bg = pixel_at(&layout, &pixels, area.left, area.top);
            let want = if item_idx == 0 {
                [
                    i32::from(expected_selected.2),
                    i32::from(expected_selected.1),
                    i32::from(expected_selected.0),
                ]
            } else {
                [
                    i32::from(expected_unselected.2),
                    i32::from(expected_unselected.1),
                    i32::from(expected_unselected.0),
                ]
            };
            let mut ink = 0;
            let mut matched = false;
            for y in area.top..area.bottom {
                for x in area.left..area.right {
                    let px = pixel_at(&layout, &pixels, x, y);
                    if px != bg {
                        ink += 1;
                    }
                    let dr = f64::from(want[0] - bg[0]);
                    let dg = f64::from(want[1] - bg[1]);
                    let db = f64::from(want[2] - bg[2]);
                    let norm2 = dr * dr + dg * dg + db * db;
                    if norm2 > 0.0 {
                        let pr = f64::from(px[0] - bg[0]);
                        let pg = f64::from(px[1] - bg[1]);
                        let pb = f64::from(px[2] - bg[2]);
                        let t = (pr * dr + pg * dg + pb * db) / norm2;
                        if t >= 0.45 && t <= 1.05 {
                            let err2 = (pr - t * dr).powi(2)
                                + (pg - t * dg).powi(2)
                                + (pb - t * db).powi(2);
                            if err2 <= 3.0 * 16.0 * 16.0 {
                                matched = true;
                            }
                        }
                    }
                }
            }
            assert!(ink >= 12, "{name} 图标 {item_idx} 像素过少：{ink}");
            assert!(
                matched,
                "{name} 图标 {item_idx} 应与对应候选文字颜色一致（期望 {want:?}）"
            );
        }
        save_render(name, &layout, &pixels);
    }
}

#[test]
fn stroke_filter_keeps_ordinary_candidate_window_layout_and_clicks_on_private_desktop() {
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    let _desktop = PrivateDesktop::new();
    let instance = HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0);
    let window = CandidateWindow::new(instance).unwrap();
    for vertical in [false, true] {
        window.hide();
        let caret = rect(300, 400, 2, 24);
        let base = Frame {
            preedit: "shi".into(),
            candidates: vec!["是".into(), "时".into(), "十".into(), "石".into()],
            vertical,
            font_size: 20,
            font_family: "Microsoft YaHei".into(),
            page_revision: 1,
            ..Default::default()
        };
        window.update(&base, Some(caret));
        let mut before_rect = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut before_rect).unwrap();
        }
        let before_items = data_of(window.hwnd).unwrap().layout.items.clone();
        let row_top = before_items[0].top;
        let row_height = before_items[0].bottom - before_items[0].top;

        let filtered = Frame {
            preedit: "shi`一丿".into(),
            candidates: vec!["石".into()],
            page_revision: 2,
            ..base.clone()
        };
        window.update(&filtered, Some(caret));
        let mut filtered_rect = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut filtered_rect).unwrap();
        }
        assert_eq!(
            (filtered_rect.left, filtered_rect.top),
            (before_rect.left, before_rect.top),
            "笔画筛选不得移动普通候选窗位置"
        );
        let filtered_data = data_of(window.hwnd).unwrap();
        assert_eq!(filtered_data.layout.items.len(), 1);
        assert_eq!(
            filtered_data.layout.items[0].top, row_top,
            "笔画筛选不得改变候选行起始高度"
        );
        assert_eq!(
            filtered_data.layout.items[0].bottom - filtered_data.layout.items[0].top,
            row_height,
            "笔画筛选不得改变候选行高"
        );
        let hit_item = filtered_data.layout.items[0];
        let cx = (hit_item.left + hit_item.right) / 2;
        let cy = (hit_item.top + hit_item.bottom) / 2;
        assert!(
            filtered_data
                .layout
                .items
                .iter()
                .position(|r| cx >= r.left && cx < r.right && cy >= r.top && cy < r.bottom)
                == Some(0),
            "笔画筛选后的候选点击区域必须有效"
        );

        let restored = Frame {
            page_revision: 3,
            ..base
        };
        window.update(&restored, Some(caret));
        let mut after_rect = RECT::default();
        unsafe {
            GetWindowRect(window.hwnd, &mut after_rect).unwrap();
        }
        assert_eq!(after_rect, before_rect, "退出笔画筛选后候选窗应完全复原");
        assert_eq!(data_of(window.hwnd).unwrap().layout.items, before_items);
    }
}

#[test]
fn voice_meter_hint_keeps_its_width_while_the_level_moves() {
    let _desktop = PrivateDesktop::new();
    // Every bar the service may send (see voice::meter) at every position.
    let mut sizes = Vec::new();
    for (name, bars) in [
        ("voice-quiet", "▁▁▁▁▁"),
        ("voice-mid", "▂▃▃▃▂"),
        ("voice-loud", "▃▅▇▅▃"),
        ("voice-peak", "▆▆▆▆▆"),
    ] {
        let view = View {
            hint: Some(format!("正在聆听 {bars}")),
            font_size: 18,
            font_family: "Microsoft YaHei".into(),
            ..View::default()
        };
        let (layout, pixels) = rendered(view, 1.5);
        save_render(name, &layout, &pixels);
        // Hint text uses the accent colour; count its saturated pixels (BGRA).
        let ink = pixels
            .chunks_exact(4)
            .filter(|p| p[2] as i32 - p[1] as i32 > 60)
            .count();
        sizes.push((layout.width, layout.height, ink));
    }
    assert!(
        sizes.iter().all(|s| (s.0, s.1) == (sizes[0].0, sizes[0].1)),
        "the hint must not resize at every level update: {sizes:?}"
    );
    assert!(
        sizes[2].2 > sizes[0].2,
        "louder bars must be taller: {sizes:?}"
    );
}

#[test]
fn vertical_overflow_caps_height_and_first_candidate_colors_override() {
    let _desktop = PrivateDesktop::new();
    let view = View {
        preedit: "ni hao".into(),
        candidates: (1..=8).map(|i| format!("词{i}")).collect(),
        cursor: Some(0),
        vertical: true,
        font_size: 72,
        font_family: "Microsoft YaHei".into(),
        available_width: 1200,
        available_height: 480,
        first_candidate_bg: "#123456".into(),
        first_candidate_text: "#fefefe".into(),
        candidate_spacing: freetype_protocol::CandidateSpacing::default(),
        ..View::default()
    };
    let (layout, pixels) = rendered(view.clone(), 1.0);
    assert!(
        layout.height <= 480,
        "vertical overflow must stay inside available_height, got {}",
        layout.height
    );
    assert!(layout.items.len() < 8);
    assert!(layout.has_next_overflow);
    let item0 = layout.items[0];
    // DIB pixels are BGR: #123456 -> [0x56, 0x34, 0x12].
    let actual = pixel_at(&layout, &pixels, item0.left + 4, item0.top + 4);
    for (a, e) in actual.iter().zip([0x56, 0x34, 0x12].iter()) {
        assert!(
            (a - e).abs() <= 2,
            "first candidate custom bg override: actual={actual:?} expected=[86, 52, 18]"
        );
    }
    // Moving cursor onto a later candidate flips to its sub-page and hit-tests cleanly.
    let target = layout.items.len();
    let (paged, _) = rendered(
        View {
            cursor: Some(target),
            ..view
        },
        1.0,
    );
    assert_eq!(paged.item_offset, target);
    assert!(paged.has_prev_overflow);
    assert!(paged.item_rect(target).is_some());

    // Real private-desktop window: clicking › / ‹ flips local overflow sub-pages before
    // requesting server paging, and clicking a sub-page candidate reports its global index.
    use windows::Win32::System::LibraryLoader::GetModuleHandleW;
    use windows::Win32::UI::WindowsAndMessaging::SendMessageW;
    let instance = unsafe { GetModuleHandleW(None).unwrap().into() };
    let window = CandidateWindow::new(instance).expect("create candidate window");
    let clicks: Rc<RefCell<Vec<Click>>> = Rc::default();
    let sink = clicks.clone();
    set_click_handler(Some(Box::new(move |click| sink.borrow_mut().push(click))));
    let frame = Frame {
        preedit: "ni hao".into(),
        candidates: (1..=10).map(|i| format!("词{i}")).collect(),
        cursor: Some(0),
        vertical: true,
        font_size: 72,
        font_family: "Microsoft YaHei".into(),
        has_next: true,
        candidate_wheel: true,
        page_revision: 1,
        first_candidate_bg: "#123456".into(),
        first_candidate_text: "#fefefe".into(),
        ..Frame::default()
    };
    window.update(&frame, Some(rect(120, 120, 2, 24)));
    let data = data_of(window.hwnd).unwrap();
    // Force a tight available_height so overflow triggers even on tall monitors.
    data.view.available_height = 420;
    let fonts = Fonts::styled(72.0 * data.scale, "Microsoft YaHei", "", 0.0, "", 0.0).unwrap();
    data.layout = layout_with_overflow(&data.view, &fonts, data.scale, None).unwrap();
    data.painted_revision = 1;
    assert_eq!(data.layout.item_offset, 0);
    assert!(data.layout.has_next_overflow);
    let page_step = data.layout.overflow_page_size;
    assert!(page_step > 0 && page_step < 10);

    let click_rect = |r: RECT| {
        let pt = LPARAM((((r.top + r.bottom) / 2) << 16 | ((r.left + r.right) / 2)) as isize);
        unsafe {
            SendMessageW(window.hwnd, WM_LBUTTONDOWN, Some(WPARAM(0)), Some(pt));
            SendMessageW(window.hwnd, WM_LBUTTONUP, Some(WPARAM(0)), Some(pt));
        }
    };

    let next_arrow = data
        .layout
        .arrows
        .iter()
        .find(|(_, is_next, _)| *is_next)
        .unwrap()
        .0;
    click_rect(next_arrow);
    assert!(
        clicks.borrow().is_empty(),
        "clicking › during overflow must flip local sub-page without dispatching server Page"
    );
    let data = data_of(window.hwnd).unwrap();
    assert_eq!(data.layout.item_offset, page_step);
    assert!(data.layout.has_prev_overflow);

    // Clicking the first visible row on sub-page 2 must select global index `page_step`.
    click_rect(data.layout.items[0]);
    assert!(matches!(
        clicks.borrow_mut().pop(),
        Some(Click::Candidate {
            action: CandidateAction::Select { index },
            ..
        }) if index == page_step
    ));

    // Clicking ‹ returns to sub-page 0 locally without dispatching server Page.
    let prev_arrow = data_of(window.hwnd)
        .unwrap()
        .layout
        .arrows
        .iter()
        .find(|(_, is_next, _)| !*is_next)
        .unwrap()
        .0;
    click_rect(prev_arrow);
    assert!(clicks.borrow().is_empty());
    assert_eq!(data_of(window.hwnd).unwrap().layout.item_offset, 0);

    // Stepping past the last overflow sub-page finally dispatches server Page { next: true }.
    while data_of(window.hwnd).unwrap().layout.has_next_overflow {
        let arrow = data_of(window.hwnd)
            .unwrap()
            .layout
            .arrows
            .iter()
            .find(|(_, is_next, _)| *is_next)
            .unwrap()
            .0;
        click_rect(arrow);
    }
    assert!(clicks.borrow().is_empty());
    let final_next = data_of(window.hwnd)
        .unwrap()
        .layout
        .arrows
        .iter()
        .find(|(_, is_next, _)| *is_next)
        .unwrap()
        .0;
    click_rect(final_next);
    assert!(matches!(
        clicks.borrow_mut().pop(),
        Some(Click::Candidate {
            action: CandidateAction::Page { next: true },
            ..
        })
    ));

    set_click_handler(None);
}
