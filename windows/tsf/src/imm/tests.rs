//! Real IMM contexts and messages on a private desktop; no installed IME is
//! registered, selected or changed by these tests.
use super::*;
use windows::Win32::System::LibraryLoader::GetModuleHandleW;

thread_local! {
    static RECEIVED: RefCell<Vec<(u32, String)>> = const { RefCell::new(Vec::new()) };
    static CANCEL_ON_START: Cell<bool> = const { Cell::new(false) };
}

unsafe extern "system" fn host(hwnd: HWND, message: u32, wp: WPARAM, lp: LPARAM) -> LRESULT {
    if message == WM_IME_STARTCOMPOSITION && CANCEL_ON_START.replace(false) {
        unsafe {
            let imc = ImmGetContext(hwnd);
            let _ = NotifyIME(imc, NI_COMPOSITIONSTR.0, CPS_CANCEL.0, 0);
            let _ = ImmReleaseContext(hwnd, imc);
        }
    }
    if matches!(
        message,
        WM_IME_STARTCOMPOSITION | WM_IME_ENDCOMPOSITION | WM_IME_COMPOSITION
    ) {
        let mut text = String::new();
        if message == WM_IME_COMPOSITION && lp.0 & GCS_RESULTSTR.0 as isize != 0 {
            let imc = unsafe { ImmGetContext(hwnd) };
            let mut data = [0u16; 512];
            let size = unsafe {
                ImmGetCompositionStringW(
                    imc,
                    GCS_RESULTSTR,
                    Some(data.as_mut_ptr().cast()),
                    std::mem::size_of_val(&data) as u32,
                )
            };
            assert!(size >= 0);
            text = String::from_utf16_lossy(&data[..size as usize / 2]);
            unsafe {
                let _ = ImmReleaseContext(hwnd, imc);
            }
        }
        RECEIVED.with(|received| received.borrow_mut().push((message, text)));
        return LRESULT(0);
    }
    unsafe { DefWindowProcW(hwnd, message, wp, lp) }
}

fn pump() {
    unsafe {
        let mut msg = MSG::default();
        while PeekMessageW(&mut msg, None, 0, 0, PM_REMOVE).as_bool() {
            DispatchMessageW(&msg);
        }
    }
}

fn in_context(test: impl FnOnce(HIMC, &Rc<Session>)) {
    // IMM retains its default window until this disposable test thread exits.
    let _desktop = std::mem::ManuallyDrop::new(crate::ui::render_tests::PrivateDesktop::new());
    unsafe {
        let instance = windows::Win32::Foundation::HINSTANCE(GetModuleHandleW(None).unwrap().0);
        RegisterClassW(&WNDCLASSW {
            lpfnWndProc: Some(host),
            hInstance: instance,
            lpszClassName: w!("FreeTypeLegacyTest"),
            ..Default::default()
        });
        let hwnd = CreateWindowExW(
            WINDOW_EX_STYLE(0),
            w!("FreeTypeLegacyTest"),
            w!(""),
            WS_POPUP,
            40,
            40,
            500,
            200,
            None,
            None,
            Some(instance),
            None,
        )
        .unwrap();
        let imc = ImmCreateContext();
        assert!(!imc.is_invalid());
        let previous = ImmAssociateContext(hwnd, imc);
        {
            let context = buffer::Context::lock(imc).unwrap();
            (*context.0).hWnd = hwnd;
            (*context.0).fOpen = true.into();
            (*context.0).cfCompForm = COMPOSITIONFORM {
                dwStyle: CFS_FORCE_POSITION,
                ptCurrentPos: POINT { x: 30, y: 30 },
                ..Default::default()
            };
        }
        // ImeSelect creates the actual input session; replace only its transport
        // with the real engine/host to keep the installed service untouched.
        assert!(ImeSelect(imc, true.into()).as_bool());
        let state = session(imc).unwrap();
        let directory = std::path::PathBuf::from(
            std::env::var_os("FREETYPE_TEST_TEMP")
                .unwrap_or_else(|| std::env::temp_dir().into_os_string()),
        )
        .join(format!(
            "imm-{}-{}",
            std::process::id(),
            windows::Win32::System::Threading::GetCurrentThreadId()
        ));
        let mut engine =
            freetype_server::host::Host::new(freetype_server::store::Store::new(directory));
        let lexicon =
            wowtype_core::MemoryLexicon::from_tsv_str("ce shi\t测试\t1000\nni\t你\t1000\n")
                .unwrap();
        engine.install_engine(Ok(wowtype_core::Engine::new(
            std::sync::Arc::new(lexicon),
            std::sync::Arc::new(wowtype_core::BigramLm::default()),
        )));
        engine.connect(1, "legacy-test.exe".into());
        assert!(engine.handle(1, Request::LegacyInput).ok);
        *state.client.borrow_mut() = Client::with_test_host(engine);
        assert!(ImeSetActiveContext(imc, true.into()).as_bool());
        RECEIVED.with(|r| r.borrow_mut().clear());
        let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| test(imc, &state)));
        let _ = ImeSelect(imc, false.into());
        drop(state);
        ui::set_click_handler(None);
        ImmAssociateContext(hwnd, previous);
        ImmDestroyContext(imc).ok().unwrap();
        DestroyWindow(hwnd).unwrap();
        if let Err(error) = result {
            std::panic::resume_unwind(error);
        }
    }
}

fn type_keys(imc: HIMC, text: &[u8]) {
    for &key in text {
        assert!(
            unsafe { ImeProcessKey(imc, key as u32, LPARAM(0), [0u8; 256].as_ptr()) }.as_bool(),
            "key {key}"
        );
        pump();
    }
}

#[test]
fn legacy_messages_commit_chinese_once_and_cancel_without_text() {
    in_context(|imc, state| {
        type_keys(imc, b"CESHI");
        assert!(state.window.borrow().as_ref().unwrap().visible());
        assert!(state.composing.get());
        type_keys(imc, b" ");
        assert!(!state.composing.get());
        let commits = || {
            RECEIVED.with(|r| {
                r.borrow()
                    .iter()
                    .filter(|(_, text)| !text.is_empty())
                    .cloned()
                    .collect::<Vec<_>>()
            })
        };
        assert_eq!(commits(), vec![(WM_IME_COMPOSITION, "测试".into())]);
        assert_eq!(
            unsafe { ImeToAsciiEx(32, 0, [0u8; 256].as_ptr(), std::ptr::null_mut(), 0, imc) },
            0
        );
        pump();
        assert_eq!(commits().len(), 1);
        type_keys(imc, b"NI");
        assert!(unsafe { NotifyIME(imc, NI_COMPOSITIONSTR.0, CPS_CANCEL.0, 0) }.as_bool());
        pump();
        assert!(!state.window.borrow().as_ref().unwrap().visible());
        assert_eq!(commits().len(), 1);
        type_keys(imc, b"NI");
        assert!(unsafe { ImeSetActiveContext(imc, false.into()) }.as_bool());
        pump();
        assert!(state.window.borrow().is_none());
        assert_eq!(commits().len(), 1);
        assert!(unsafe { ImeSetActiveContext(imc, true.into()) }.as_bool());
        type_keys(imc, b"NI");
        // Windows may notify deactivation without a current HIMC.
        assert!(unsafe { ImeSetActiveContext(HIMC::default(), false.into()) }.as_bool());
        assert!(state.window.borrow().is_none());
        assert!(!state.composing.get());
        assert_eq!(commits().len(), 1);
    });
}

#[test]
fn legacy_candidate_keeps_the_existing_layout_and_click_target() {
    in_context(|imc, state| {
        type_keys(imc, b"NI");
        let bounds = || unsafe {
            let mut rect = RECT::default();
            GetWindowRect(state.window.borrow().as_ref().unwrap().hwnd(), &mut rect).unwrap();
            rect
        };
        let before = bounds();
        let geometry =
            crate::ui::render_tests::candidate_geometry(state.window.borrow().as_ref().unwrap());
        let frame = state.frame.borrow().clone();
        let point = caret(&buffer::context(imc).unwrap()).unwrap();
        state
            .window
            .borrow()
            .as_ref()
            .unwrap()
            .update(&frame, Some(point));
        assert_eq!(before, bounds());
        assert_eq!(
            geometry,
            crate::ui::render_tests::candidate_geometry(state.window.borrow().as_ref().unwrap())
        );
        assert!(!geometry.1.is_empty());
        assert!(geometry
            .1
            .iter()
            .all(|item| item.bottom > item.top && item.right > item.left));
        assert_eq!(frame.candidates[0], "你");
        assert!(state.window.borrow().as_ref().unwrap().painted_revision() > 0);
        unsafe {
            let size = ImmGetCandidateListW(imc, 0, None, 0);
            assert!(size > 0);
            let mut data = vec![0u32; (size as usize + 3) / 4];
            assert_eq!(
                ImmGetCandidateListW(imc, 0, Some(data.as_mut_ptr().cast()), size),
                size
            );
            let list = &*data.as_ptr().cast::<CANDIDATELIST>();
            assert_eq!(list.dwCount as usize, frame.candidates.len());
            let text = data
                .as_ptr()
                .cast::<u8>()
                .add(list.dwOffset[0] as usize)
                .cast::<u16>();
            assert_eq!(*text, '你' as u16);
            assert_eq!(*text.add(1), 0);
        }
        // The same candidate action/revision as a click, through the real host.
        let revision = state.window.borrow().as_ref().unwrap().painted_revision();
        assert!(state
            .request(Request::CandidateAction {
                revision,
                action: freetype_protocol::CandidateAction::Select { index: 0 }
            })
            .unwrap());
        pump();
        assert!(RECEIVED.with(|r| r.borrow().iter().any(|(_, text)| text == "你")));
    });
}

#[test]
fn legacy_fast_input_and_mode_switch_preserve_commits() {
    in_context(|imc, state| {
        for &key in b"CESHI NI " {
            assert!(
                unsafe { ImeProcessKey(imc, key as u32, LPARAM(0), [0u8; 256].as_ptr()) }.as_bool()
            );
        }
        pump();
        let commits = RECEIVED.with(|r| {
            r.borrow()
                .iter()
                .filter(|(_, text)| !text.is_empty())
                .map(|(_, text)| text.clone())
                .collect::<Vec<_>>()
        });
        assert_eq!(commits, ["测试", "你"]);
        unsafe {
            let mut keyboard = [0u8; 256];
            keyboard[0x10] = 0x80;
            assert!(!ImeProcessKey(imc, 0x10, LPARAM(0), keyboard.as_ptr()).as_bool());
            keyboard[0x10] = 0;
            assert!(!ImeProcessKey(
                imc,
                0x10,
                LPARAM(0x80000000u32 as i32 as isize),
                keyboard.as_ptr()
            )
            .as_bool());
            assert_eq!(state.frame.borrow().mode, Mode::English);
            let handled = ImeProcessKey(imc, b'A' as u32, LPARAM(0), keyboard.as_ptr()).as_bool();
            assert_eq!(state.frame.borrow().mode, Mode::English);
            // The default Chinese/English spacing rule inserts a separator after 你.
            assert!(handled);
            assert_eq!(state.frame.borrow().commit.as_deref(), Some(" a"));
            assert!(ImmSetOpenStatus(imc, false).as_bool());
            assert!(!ImeProcessKey(imc, b'N' as u32, LPARAM(0), keyboard.as_ptr()).as_bool());
        }
    });
}

#[test]
fn legacy_game_without_system_caret_still_shows_candidates_and_releases_closed_context() {
    in_context(|imc, state| {
        {
            let context = buffer::Context::lock(imc).unwrap();
            unsafe {
                (*context.0).cfCompForm.dwStyle = CFS_DEFAULT;
            }
        }
        type_keys(imc, b"NI");
        assert!(state.with_window(|w| w.visible()).unwrap());
        let (bounds, items) = state
            .with_window(|w| crate::ui::render_tests::candidate_geometry(w))
            .unwrap();
        assert!(!items.is_empty());
        assert!(bounds.left >= 40 && bounds.top >= 40);
        unsafe {
            assert!(ImmSetOpenStatus(imc, false).as_bool());
            assert!(NotifyIME(imc, NI_CONTEXTUPDATED, IMC_SETOPENSTATUS, 0).as_bool());
        }
        pump();
        assert!(!state.composing.get());
        assert!(!state.with_window(|w| w.visible()).unwrap());
        assert!(state.frame.borrow().preedit.is_empty());
    });
}

#[test]
fn legacy_contexts_do_not_share_composition_or_leave_stale_candidates() {
    in_context(|first, old| {
        type_keys(first, b"CE");
        unsafe {
            let second = ImmCreateContext();
            let original = buffer::context(first).unwrap();
            {
                let context = buffer::Context::lock(second).unwrap();
                (*context.0).hWnd = original.hWnd;
                (*context.0).cfCompForm = original.cfCompForm;
            }
            assert!(ImeSelect(second, true.into()).as_bool());
            let next = session(second).unwrap();
            let directory = std::path::PathBuf::from(
                std::env::var_os("FREETYPE_TEST_TEMP")
                    .unwrap_or_else(|| std::env::temp_dir().into_os_string()),
            )
            .join(format!("imm-second-{}", std::process::id()));
            let mut engine =
                freetype_server::host::Host::new(freetype_server::store::Store::new(directory));
            engine.connect(1, "legacy-test.exe".into());
            assert!(engine.handle(1, Request::LegacyInput).ok);
            *next.client.borrow_mut() = Client::with_test_host(engine);
            // Focusing the new context clears the old real session before
            // routing candidate actions to the new one.
            assert!(ImeSetActiveContext(second, true.into()).as_bool());
            assert!(!old.active.get());
            assert!(old.frame.borrow().preedit.is_empty());
            assert!(old.window.borrow().is_none());
            assert!(!ImeProcessKey(first, b'N' as u32, LPARAM(0), [0u8; 256].as_ptr()).as_bool());
            assert!(ImeSelect(second, false.into()).as_bool());
            drop(next);
            assert!(ImmDestroyContext(second).as_bool());
            assert!(ImeSetActiveContext(first, true.into()).as_bool());
        }
        type_keys(first, b"NI ");
        assert!(RECEIVED.with(|r| r.borrow().iter().any(|(_, text)| text == "你")));
    });
}

#[test]
fn legacy_host_can_cancel_during_composition_notification() {
    in_context(|imc, state| {
        CANCEL_ON_START.set(true);
        type_keys(imc, b"N");
        assert!(!state.composing.get());
        assert!(state.frame.borrow().preedit.is_empty());
        assert!(!state.with_window(|w| w.visible()).unwrap());
        assert!(RECEIVED.with(|r| r.borrow().iter().all(|(_, text)| text.is_empty())));
    });
}

#[test]
fn legacy_service_failure_clears_old_composition_before_passing_the_key() {
    in_context(|imc, state| {
        type_keys(imc, b"NI");
        *state.client.borrow_mut() = Client::without_server();
        assert!(
            !unsafe { ImeProcessKey(imc, b'A' as u32, LPARAM(0), [0u8; 256].as_ptr()) }.as_bool()
        );
        assert!(!state.composing.get());
        assert!(!state.with_window(|w| w.visible()).unwrap());
    });
}
