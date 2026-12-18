//! A real TSF UIElement manager with an application-owned candidate surface.
use super::*;
use windows::core::BOOL;

#[implement(ITfUIElementSink)]
struct CandidateHost {
    manager: ITfUIElementMgr,
    show: Cell<bool>,
    element: RefCell<Option<ITfUIElement>>,
    updates: Cell<u32>,
    ends: Cell<u32>,
    abort_on_update: Cell<bool>,
}

impl ITfUIElementSink_Impl for CandidateHost_Impl {
    fn BeginUIElement(&self, id: u32, show: *mut BOOL) -> Result<()> {
        unsafe {
            *show = self.show.get().into();
            *self.element.borrow_mut() = Some(self.manager.GetUIElement(id)?);
        }
        Ok(())
    }
    fn UpdateUIElement(&self, _: u32) -> Result<()> {
        self.updates.set(self.updates.get() + 1);
        if self.abort_on_update.replace(false) {
            let element = self.element.borrow().clone().unwrap();
            unsafe {
                element
                    .cast::<ITfCandidateListUIElementBehavior>()?
                    .Abort()?;
            }
        }
        Ok(())
    }
    fn EndUIElement(&self, _: u32) -> Result<()> {
        self.ends.set(self.ends.get() + 1);
        Ok(())
    }
}

/// `honor_host` turns off the default "always show our popup" setting, so the
/// host's pbShow answer decides who draws.
fn with_candidate_host(
    show: bool,
    honor_host: bool,
    test: impl FnOnce(&Editor, Rc<RefCell<State>>, ITfKeyEventSink, &ComObject<CandidateHost>),
) {
    in_editor(|editor, state, keys| unsafe {
        use_test_host(&state);
        // The test host's data directory is per thread and outlives a test,
        // so always write this test's choice instead of trusting the default.
        let mut config = state
            .borrow_mut()
            .client
            .call(&Request::GetConfig)
            .unwrap()
            .config
            .unwrap();
        config.force_candidate_window = !honor_host;
        assert!(
            state
                .borrow_mut()
                .client
                .call(&Request::SetConfig { config })
                .unwrap()
                .ok
        );
        state.borrow_mut().thread_mgr = Some(editor.manager.cast().unwrap());
        let host = CandidateHost {
            manager: editor.manager.cast().unwrap(),
            show: Cell::new(show),
            element: RefCell::new(None),
            updates: Cell::new(0),
            ends: Cell::new(0),
            abort_on_update: Cell::new(false),
        }
        .into_object();
        let source: ITfSource = editor.manager.cast().unwrap();
        let cookie = source
            .AdviseSink(
                &ITfUIElementSink::IID,
                &host.to_interface::<ITfUIElementSink>(),
            )
            .unwrap();
        let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            test(editor, state.clone(), keys, &host);
        }));
        apply(&state, Some(&editor.context), Frame::default(), true);
        source.UnadviseSink(cookie).unwrap();
        if let Err(error) = result {
            std::panic::resume_unwind(error);
        }
    });
}

fn type_keys(editor: &Editor, keys: &ITfKeyEventSink, text: &[u8]) {
    for &key in text {
        unsafe {
            let key = WPARAM(usize::from(key));
            assert!(keys
                .OnTestKeyDown(&editor.context, key, LPARAM(0))
                .unwrap()
                .as_bool());
            assert!(keys
                .OnKeyDown(&editor.context, key, LPARAM(0))
                .unwrap()
                .as_bool());
        }
    }
}

#[test]
fn uiless_host_requiring_async_edits_receives_composition_and_commit() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        editor.store.deny_sync_write.set(true);
        for key in b"CESHI" {
            type_keys(editor, &keys, &[*key]);
            super::super::richedit_tests::pump();
        }
        let candidates: ITfCandidateListUIElementBehavior =
            host.element.borrow().as_ref().unwrap().cast().unwrap();
        assert_eq!(candidates.GetString(0).unwrap().to_string(), "测试");
        assert!(!state.borrow().window.as_ref().unwrap().visible());
        type_keys(editor, &keys, b" ");
        super::super::richedit_tests::pump();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
        assert_eq!(host.ends.get(), 1);
    });
}

#[test]
fn uiless_host_receives_candidates_and_commits_without_a_popup() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        type_keys(editor, &keys, b"CESHI");
        let element = host
            .element
            .borrow()
            .clone()
            .expect("the host must receive BeginUIElement");
        let candidates: ITfCandidateListUIElementBehavior = element.cast().unwrap();
        assert!(candidates.GetCount().unwrap() > 0);
        assert_eq!(candidates.GetString(0).unwrap().to_string(), "测试");
        assert!(same_object(
            &candidates.GetDocumentMgr().unwrap(),
            &editor.document
        ));
        assert!(!element.IsShown().unwrap().as_bool());
        assert!(!state.borrow().window.as_ref().unwrap().visible());
        assert!(host.updates.get() > 0);
        type_keys(editor, &keys, b" ");
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
        assert_eq!(host.ends.get(), 1);
    });
}

#[test]
fn hosts_that_claim_but_never_draw_candidates_keep_the_popup_by_default() {
    // Issue #47: World of Warships answers pbShow=FALSE, sometimes after a
    // UIELEMENTENABLEDONLY activation, and then draws nothing. The default
    // setting keeps the ordinary popup and still publishes the candidate list.
    let mut ordinary = None;
    with_candidate_host(true, false, |editor, state, keys, _host| {
        type_keys(editor, &keys, b"CESHI");
        ordinary = Some(crate::ui::render_tests::candidate_geometry(
            state.borrow().window.as_ref().unwrap(),
        ));
    });
    for flags in [0, TF_TMF_UIELEMENTENABLEDONLY] {
        with_candidate_host(false, false, |editor, state, keys, host| unsafe {
            state.borrow_mut().activation_flags = flags;
            type_keys(editor, &keys, b"CESHI");
            let element = host
                .element
                .borrow()
                .clone()
                .expect("the host still receives the candidate list");
            let candidates: ITfCandidateListUIElementBehavior = element.cast().unwrap();
            assert_eq!(candidates.GetString(0).unwrap().to_string(), "测试");
            assert!(state.borrow().window.as_ref().unwrap().visible());
            assert!(element.IsShown().unwrap().as_bool());
            assert_eq!(
                Some(crate::ui::render_tests::candidate_geometry(
                    state.borrow().window.as_ref().unwrap()
                )),
                ordinary,
                "the kept popup must match the ordinary window and click geometry"
            );
            element.Show(false).unwrap();
            assert!(state.borrow().window.as_ref().unwrap().visible());
            type_keys(editor, &keys, b" ");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "测试"
            );
            assert_eq!(host.ends.get(), 1);
            assert!(!state.borrow().window.as_ref().unwrap().visible());
        });
    }
}

#[test]
fn ordinary_host_can_read_candidates_while_the_existing_popup_is_visible() {
    with_candidate_host(true, true, |editor, state, keys, host| unsafe {
        type_keys(editor, &keys, b"CESHI");
        let element = host
            .element
            .borrow()
            .clone()
            .expect("normal hosts also receive UI elements");
        assert!(element.IsShown().unwrap().as_bool());
        assert!(state.borrow().window.as_ref().unwrap().visible());
        let before =
            crate::ui::render_tests::candidate_geometry(state.borrow().window.as_ref().unwrap());
        element.Show(false).unwrap();
        assert!(!state.borrow().window.as_ref().unwrap().visible());
        element.Show(true).unwrap();
        assert!(state.borrow().window.as_ref().unwrap().visible());
        assert_eq!(
            crate::ui::render_tests::candidate_geometry(state.borrow().window.as_ref().unwrap()),
            before,
            "returning display ownership must preserve the actual window and click geometry"
        );
    });
}

#[test]
fn uiless_focus_loss_ends_the_page_and_rejects_stale_host_actions() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        type_keys(editor, &keys, b"CESHI");
        let old: ITfCandidateListUIElementBehavior =
            host.element.borrow().as_ref().unwrap().cast().unwrap();
        on_focus(&state, None);
        assert_eq!(
            host.ends.get(),
            1,
            "the old host must be notified before another field receives input"
        );
        assert!(old.Finalize().is_err());
        assert!(old.Abort().is_err());
        assert!(old.Show(true).is_err());
    });
}

#[test]
fn uiless_host_can_finalize_or_abort_and_switch_display_owner_next_time() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        type_keys(editor, &keys, b"CESHI");
        let old: ITfCandidateListUIElementBehavior =
            host.element.borrow().as_ref().unwrap().cast().unwrap();
        old.SetSelection(0).unwrap();
        assert!(old.SetSelection(old.GetCount().unwrap()).is_err());
        old.Finalize().unwrap();
        super::super::richedit_tests::pump();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
        assert_eq!(host.ends.get(), 1);
        host.show.set(true);
        type_keys(editor, &keys, b"CESHI");
        assert!(state.borrow().window.as_ref().unwrap().visible());
        assert!(
            old.Abort().is_err(),
            "retained old objects must not cancel new text"
        );
        let next: ITfCandidateListUIElementBehavior =
            host.element.borrow().as_ref().unwrap().cast().unwrap();
        next.Abort().unwrap();
        super::super::richedit_tests::pump();
        assert_eq!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
        assert_eq!(host.ends.get(), 2);
    });
}

#[test]
fn uiless_predictions_support_escape_and_background_page_updates() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        open_prediction_with(editor, &state, false, true);
        let element = host.element.borrow().clone().unwrap();
        let candidates: ITfCandidateListUIElement = element.cast().unwrap();
        assert_eq!(candidates.GetString(0).unwrap().to_string(), "下雨");
        assert_eq!(shown_revision(&state), 1);
        let frame = Frame {
            candidates: vec!["晴天".into(), "下雨".into()],
            predict: true,
            page_revision: 2,
            host_candidate_ui: true,
            ..Frame::default()
        };
        show_window(&state, &frame);
        assert_eq!(candidates.GetString(0).unwrap().to_string(), "晴天");
        assert_eq!(shown_revision(&state), 2);
        let mut count = 0;
        (candidates.vtable().GetPageIndex)(
            candidates.as_raw(),
            std::ptr::null_mut(),
            0,
            &mut count,
        )
        .ok()
        .unwrap();
        assert_eq!(count, 1);
        candidates.SetPageIndex(&[0, 1]).unwrap();
        let behavior: ITfCandidateListUIElementBehavior = candidates.cast().unwrap();
        behavior.SetSelection(1).unwrap();
        assert_eq!(candidates.GetCurrentPage().unwrap(), 1);
        assert!(candidates.GetString(2).is_err());
        assert!(candidates.SetPageIndex(&[1]).is_err());
        assert!(candidates
            .GetPageIndex(&mut [], std::ptr::null_mut())
            .is_err());
        assert!(keys
            .OnTestKeyDown(&editor.context, WPARAM(0x1b), LPARAM(0))
            .unwrap()
            .as_bool());
        assert!(keys
            .OnKeyDown(&editor.context, WPARAM(0x1b), LPARAM(0))
            .unwrap()
            .as_bool());
        assert_eq!(shown_revision(&state), 0);
        assert_eq!(host.ends.get(), 1);
    });
}

#[test]
fn uiless_imm32_bridge_commits_without_surrounding_document_support() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        let _bridge = Imm32Host::new(editor, false);
        type_keys(editor, &keys, b"CESHI ");
        assert_eq!(
            String::from_utf16_lossy(&editor.store.app_text.borrow()),
            "测试"
        );
        assert_eq!(host.ends.get(), 1);
        assert!(!state.borrow().window.as_ref().unwrap().visible());
    });
}

#[test]
fn uiless_delayed_finalize_cannot_commit_a_replaced_page() {
    with_candidate_host(false, true, |editor, state, keys, host| unsafe {
        type_keys(editor, &keys, b"CESHI");
        let element: ITfCandidateListUIElementBehavior =
            host.element.borrow().as_ref().unwrap().cast().unwrap();
        element.Finalize().unwrap();
        type_keys(editor, &keys, b"H");
        super::super::richedit_tests::pump();
        assert_ne!(
            String::from_utf16_lossy(&editor.store.text.borrow()),
            "测试"
        );
        assert!(state.borrow().composition.is_some());
    });
}

#[test]
fn uiless_mode_hint_ends_when_its_timer_expires() {
    with_candidate_host(false, true, |_editor, state, _keys, host| unsafe {
        show_window(
            &state,
            &Frame {
                hint: Some("中".into()),
                host_candidate_ui: true,
                ..Frame::default()
            },
        );
        assert!(host.element.borrow().is_some());
        let hwnd = state.borrow().window.as_ref().unwrap().hwnd();
        windows::Win32::UI::WindowsAndMessaging::SendMessageW(
            hwnd,
            windows::Win32::UI::WindowsAndMessaging::WM_TIMER,
            Some(WPARAM(1)),
            Some(LPARAM(0)),
        );
        assert_eq!(host.ends.get(), 1);
        assert!(state.borrow().candidate_ui.is_none());
    });
}

#[test]
fn input_mode_is_visible_to_system_hosts_and_preserves_other_conversion_bits() {
    in_editor(|editor, state, _keys| unsafe {
        let manager: ITfThreadMgr = editor.manager.cast().unwrap();
        state.borrow_mut().thread_mgr = Some(manager.clone());
        let compartments: ITfCompartmentMgr = manager.cast().unwrap();
        let conversion = compartments
            .GetCompartment(&GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION)
            .unwrap();
        conversion
            .SetValue(
                editor.client,
                &VARIANT::from(TF_CONVERSIONMODE_FULLSHAPE as i32),
            )
            .unwrap();
        for mode in [Mode::Chinese, Mode::English, Mode::Chinese] {
            note_preview(
                &state,
                &Frame {
                    mode,
                    ..Frame::default()
                },
            );
            assert_eq!(
                compartment_value(
                    &compartments,
                    &GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION
                ),
                Some(
                    (TF_CONVERSIONMODE_FULLSHAPE
                        | if mode == Mode::Chinese {
                            TF_CONVERSIONMODE_NATIVE
                        } else {
                            0
                        }) as i32
                )
            );
        }
    });
}

#[test]
fn uiless_reentrant_abort_does_not_restore_a_stale_page() {
    with_candidate_host(false, true, |editor, state, keys, host| {
        type_keys(editor, &keys, b"CESHI");
        host.abort_on_update.set(true);
        show_window(
            &state,
            &Frame {
                preedit: "ce shi".into(),
                candidates: vec!["测试".into()],
                page_revision: shown_revision(&state),
                host_candidate_ui: true,
                ..Frame::default()
            },
        );
        super::super::richedit_tests::pump();
        assert_eq!(shown_revision(&state), 0);
        assert_eq!(host.ends.get(), 1);
        assert!(!state.borrow().window.as_ref().unwrap().visible());
        assert!(editor.store.text.borrow().is_empty());
    });
}

#[test]
fn comless_uiless_host_activates_and_types_without_com_initialization() {
    // Legacy game loops can activate TSF without initializing COM at all.
    // Load the system's documented TF_CreateThreadMgr export, without touching
    // registered input profiles or the user's input desktop.
    std::thread::spawn(|| unsafe {
        use windows::Win32::System::LibraryLoader::{
            GetProcAddress, LoadLibraryExW, LOAD_LIBRARY_SEARCH_SYSTEM32,
        };
        let _desktop = ManuallyDrop::new(crate::ui::render_tests::PrivateDesktop::new());
        let module = LoadLibraryExW(
            windows::core::w!("msctf.dll"),
            None,
            LOAD_LIBRARY_SEARCH_SYSTEM32,
        )
        .unwrap();
        type Create =
            unsafe extern "system" fn(*mut *mut std::ffi::c_void) -> windows::core::HRESULT;
        let create: Create = std::mem::transmute(
            GetProcAddress(module, windows::core::s!("TF_CreateThreadMgr")).unwrap(),
        );
        let mut raw = std::ptr::null_mut();
        create(&mut raw).ok().unwrap();
        let manager = ITfThreadMgr::from_raw(raw);
        let editor = Editor::from_manager(
            manager.cast().unwrap(),
            TF_TMAE_COMLESS | TF_TMAE_UIELEMENTENABLEDONLY,
        );
        let instance = HINSTANCE(GetModuleHandleW(None).unwrap().0);
        let service = TextService::new(instance).into_object();
        let state = service.state.clone();
        use_test_host(&state);
        // The host's client ID is not a registered TIP's client ID. As in the
        // ordinary editor fixture, attach the service without registering an IME.
        {
            let mut s = state.borrow_mut();
            s.thread_mgr = Some(manager.clone());
            s.client_id = editor.client;
            s.context = Some(editor.context.clone());
            s.activation_flags = TF_TMF_COMLESS | TF_TMF_UIELEMENTENABLEDONLY;
            s.sink = Some(service.to_interface::<ITfCompositionSink>());
            s.window = CandidateWindow::new(instance);
        }
        let _keyboard = TestKeyboard::with_state([0; 256]);
        let keys = service.to_interface::<ITfKeyEventSink>();
        let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            type_keys(&editor, &keys, b"CESHI ");
            assert_eq!(
                String::from_utf16_lossy(&editor.store.text.borrow()),
                "测试"
            );
        }));
        apply(&state, Some(&editor.context), Frame::default(), true);
        state.borrow_mut().sink = None;
        drop((keys, service, state, editor, manager));
        if let Err(error) = result {
            std::panic::resume_unwind(error);
        }
    })
    .join()
    .unwrap();
}

#[test]
fn uiless_page_change_clears_pending_action() {
    with_candidate_host(false, true, |editor, state, keys, host| {
        type_keys(editor, &keys, b"CESHI");
        let element = host.element.borrow().clone().unwrap();
        let behavior: ITfCandidateListUIElementBehavior = element.cast().unwrap();
        let first_rev = shown_revision(&state);
        assert_ne!(first_rev, 0);
        // Queue a pending action on the first revision without pumping messages yet.
        unsafe {
            behavior.SetSelection(0).unwrap();
            behavior.Finalize().unwrap();
        }
        // Advancing the page revision must drop the stale pending action so a new
        // action on the updated page does not fail with E_FAIL.
        show_window(
            &state,
            &Frame {
                preedit: "ce shi".into(),
                candidates: vec!["测试".into(), "侧室".into()],
                page_revision: first_rev + 1,
                host_candidate_ui: true,
                ..Frame::default()
            },
        );
        let result = unsafe {
            behavior.SetSelection(0).unwrap();
            behavior.Finalize()
        };
        assert!(
            result.is_ok(),
            "new page action must not be blocked by stale pending: {result:?}"
        );
        super::super::richedit_tests::pump();
    });
}
