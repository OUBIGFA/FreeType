use super::*;
use freetype_protocol::{Key, Request};
use std::path::PathBuf;
use std::time::{Duration, Instant};
use windows::core::PWSTR;
use windows::Win32::Foundation::{CloseHandle, HANDLE};
use windows::Win32::System::LibraryLoader::GetModuleHandleW;
use windows::Win32::System::Threading::{
    CreateProcessW, TerminateProcess, WaitForSingleObject, PROCESS_CREATION_FLAGS,
    PROCESS_INFORMATION, STARTUPINFOW,
};
use windows::Win32::UI::WindowsAndMessaging::{
    DispatchMessageW, FindWindowW, GetPropW, GetWindow, IsWindowVisible, PeekMessageW,
    TranslateMessage, GW_HWNDPREV, MSG, PM_REMOVE,
};

struct Child(HANDLE);
impl Drop for Child {
    fn drop(&mut self) {
        unsafe {
            let _ = TerminateProcess(self.0, 0);
            WaitForSingleObject(self.0, 5000);
            let _ = CloseHandle(self.0);
        }
    }
}

fn pump_for(duration: Duration) {
    let deadline = Instant::now() + duration;
    while Instant::now() < deadline {
        unsafe {
            let mut message = MSG::default();
            while PeekMessageW(&mut message, None, 0, 0, PM_REMOVE).as_bool() {
                let _ = TranslateMessage(&message);
                DispatchMessageW(&message);
            }
        }
        std::thread::sleep(Duration::from_millis(5));
    }
}

#[test]
fn mascot_presence_distinguishes_candidates_from_caret_and_hints() {
    let _desktop = PrivateDesktop::new();
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let caret = Some(rect(400, 300, 2, 20));
    let mut frame = Frame::default();
    window.update(&frame, caret);
    assert!(!window.visible(), "a caret alone is not a candidate window");
    frame.hint = Some("中".into());
    window.update(&frame, caret);
    assert!(window.visible());
    assert!(unsafe { GetPropW(window.hwnd(), CANDIDATE_CONTENT_PROPERTY) }.is_invalid());
    frame.hint = None;
    frame.candidates = vec!["你".into()];
    window.update(&frame, caret);
    assert!(window.visible());
    assert!(!unsafe { GetPropW(window.hwnd(), CANDIDATE_CONTENT_PROPERTY) }.is_invalid());
    frame.hint = Some("英".into());
    window.update(&frame, caret);
    assert!(unsafe { GetPropW(window.hwnd(), CANDIDATE_CONTENT_PROPERTY) }.is_invalid());
}

#[test]
fn mascot_follows_real_service_candidates_without_moving_layout() {
    let Some(executable) = std::env::var_os("FREETYPE_TEST_MASCOT_EXE") else {
        return;
    };
    let server_exe = std::env::var_os("FREETYPE_TEST_SERVER").expect("real service is required");
    let _desktop = PrivateDesktop::new();
    let root = PathBuf::from(
        std::env::var_os("FREETYPE_TEST_MASCOT_DATA").expect("isolated test data required"),
    );
    let data = root.join("server");
    let resources = root.join("resources");
    let pet_data = root.join("pet");
    for directory in [&data, &resources, &pet_data] {
        std::fs::create_dir_all(directory).unwrap();
    }
    std::fs::write(
        resources.join("lexicon.tsv"),
        "ni\t你\t1000\nhao\t好\t1000\nni hao\t你好\t1000\n",
    )
    .unwrap();
    std::fs::write(pet_data.join("settings.json"), r#"{"enabled":true,"visible":true,"displayMode":"both","followDelayMs":500,"scale":0.6,"purrPet":false,"purrSleep":false}"#).unwrap();
    let instance = format!("mascot-geometry-{}", std::process::id());
    let mut server = std::process::Command::new(server_exe)
        .env("FREETYPE_INSTANCE", &instance)
        .env("FREETYPE_DATA_DIR", &data)
        .env("FREETYPE_RESOURCE_DIR", &resources)
        .spawn()
        .unwrap();
    struct ServerGuard(*mut std::process::Child);
    impl Drop for ServerGuard {
        fn drop(&mut self) {
            unsafe {
                let _ = (*self.0).kill();
                let _ = (*self.0).wait();
            }
        }
    }
    let _server_guard = ServerGuard(&mut server);
    let mut client = crate::client::Client::isolated_test_server(&instance);
    let started = Instant::now();
    loop {
        if client
            .call(&Request::Hello {
                session: true,
                app: "mascot-geometry.exe".into(),
            })
            .is_some_and(|reply| reply.status.is_some_and(|status| status.ready))
        {
            break;
        }
        assert!(
            started.elapsed() < Duration::from_secs(20),
            "service did not start"
        );
        std::thread::sleep(Duration::from_millis(30));
    }
    let window =
        CandidateWindow::new(HINSTANCE(unsafe { GetModuleHandleW(None).unwrap() }.0)).unwrap();
    let mut baseline = Vec::new();
    for letter in "nihao".chars() {
        let frame = client
            .call(&Request::Key {
                key: Key {
                    keysym: letter as u32,
                    modifiers: 0,
                    test: false,
                },
                before: None,
            })
            .unwrap()
            .frame
            .unwrap();
        window.update(&frame, Some(rect(600, 400, 2, 20)));
        baseline.push(candidate_geometry(&window));
    }
    client.call(&Request::Reset { commit: false }).unwrap();
    window.hide();
    let measure_typing = |client: &mut crate::client::Client| {
        let mut samples = Vec::new();
        for index in 0..80 {
            for letter in "nihao ".chars() {
                let start = Instant::now();
                let frame = client
                    .call(&Request::Key {
                        key: Key {
                            keysym: letter as u32,
                            modifiers: 0,
                            test: false,
                        },
                        before: None,
                    })
                    .unwrap()
                    .frame
                    .unwrap();
                samples.push(start.elapsed());
                window.update(&frame, Some(rect(600 + (index % 8) * 15, 400, 2, 20)));
                pump_for(Duration::from_millis(4));
            }
        }
        client.call(&Request::Reset { commit: false }).unwrap();
        window.hide();
        samples.sort();
        samples[(samples.len() - 1) * 95 / 100]
    };
    let baseline_p95 = measure_typing(&mut client);
    let mut command: Vec<u16> = format!(
        "\"{}\" --mascot --data-dir \"{}\" --parent-pid {}",
        PathBuf::from(executable).display(),
        pet_data.display(),
        std::process::id()
    )
    .encode_utf16()
    .chain(Some(0))
    .collect();
    let mut desktop: Vec<u16> = format!("FreeType-render-{}", std::process::id())
        .encode_utf16()
        .chain(Some(0))
        .collect();
    let startup = STARTUPINFOW {
        cb: std::mem::size_of::<STARTUPINFOW>() as u32,
        lpDesktop: PWSTR(desktop.as_mut_ptr()),
        ..Default::default()
    };
    let mut process = PROCESS_INFORMATION::default();
    unsafe {
        CreateProcessW(
            PCWSTR::null(),
            Some(PWSTR(command.as_mut_ptr())),
            None,
            None,
            false,
            PROCESS_CREATION_FLAGS(0),
            None,
            PCWSTR::null(),
            &startup,
            &mut process,
        )
        .unwrap();
        CloseHandle(process.hThread).unwrap();
    }
    let _pet = Child(process.hProcess);
    let mut pet = HWND::default();
    let started = Instant::now();
    while pet.is_invalid() || !unsafe { IsWindowVisible(pet) }.as_bool() {
        pump_for(Duration::from_millis(30));
        pet = unsafe { FindWindowW(PCWSTR::null(), w!("FreeType 吉祥物")) }.unwrap_or_default();
        assert!(
            started.elapsed() < Duration::from_secs(20),
            "pet did not show"
        );
    }
    let mut resident = RECT::default();
    unsafe {
        GetWindowRect(pet, &mut resident).unwrap();
    }
    window.update(&Frame::default(), Some(rect(200, 200, 2, 20)));
    pump_for(Duration::from_millis(100));
    let mut actual = RECT::default();
    unsafe { GetWindowRect(pet, &mut actual).unwrap() };
    assert_eq!(actual, resident, "caret alone moved the mascot");
    window.update(
        &Frame {
            hint: Some("中".into()),
            ..Default::default()
        },
        Some(rect(200, 200, 2, 20)),
    );
    pump_for(Duration::from_millis(100));
    unsafe { GetWindowRect(pet, &mut actual).unwrap() };
    assert_eq!(actual, resident, "status hint moved the mascot");
    window.hide();
    let mut durations = Vec::new();
    let mut last_frame = Frame::default();
    for (index, letter) in "nihao".chars().enumerate() {
        let before = Instant::now();
        let frame = client
            .call(&Request::Key {
                key: Key {
                    keysym: letter as u32,
                    modifiers: 0,
                    test: false,
                },
                before: None,
            })
            .unwrap()
            .frame
            .unwrap();
        durations.push(before.elapsed());
        window.update(&frame, Some(rect(600, 400, 2, 20)));
        let shown = Instant::now();
        loop {
            pump_for(Duration::from_millis(20));
            unsafe { GetWindowRect(pet, &mut actual).unwrap() };
            if actual != resident || shown.elapsed() > Duration::from_secs(2) {
                break;
            }
        }
        assert_eq!(
            candidate_geometry(&window),
            baseline[index],
            "mascot changed candidate bounds or click regions"
        );
        assert_ne!(actual, resident, "mascot did not follow real candidate");
        if index == 0 {
            let padding = (3.0 * unsafe { GetDpiForWindow(window.hwnd()) }.max(96) as f64 / 96.0)
                .round() as i32;
            let candidate = baseline[index].0;
            assert_eq!(
                actual.left,
                candidate.right
                    - ((actual.right - actual.left - 2 * padding) as f64 * 0.625).round() as i32
                    - padding,
                "resident-to-candidate transition must place immediately"
            );
            assert_eq!(
                actual.top,
                candidate.top
                    - ((actual.bottom - actual.top - 2 * padding) as f64 * 0.8).round() as i32
                    - padding,
                "resident-to-candidate transition must not glide vertically"
            );
        }
        last_frame = frame;
        let mut above = pet;
        loop {
            above = unsafe { GetWindow(above, GW_HWNDPREV) }.unwrap_or_default();
            assert!(!above.is_invalid(), "candidate must stay above the mascot");
            if above == window.hwnd() {
                break;
            }
        }
    }
    let expected = baseline.last().unwrap().0;
    let scale = unsafe { GetDpiForWindow(window.hwnd()) }.max(96) as f64 / 96.0;
    let padding = (3.0 * scale).round() as i32;
    let target_x = expected.right
        - ((actual.right - actual.left - 2 * padding) as f64 * 0.625).round() as i32
        - padding;
    let target_y = expected.top
        - ((actual.bottom - actual.top - 2 * padding) as f64 * 0.8).round() as i32
        - padding;
    let started = Instant::now();
    loop {
        pump_for(Duration::from_millis(20));
        unsafe { GetWindowRect(pet, &mut actual).unwrap() };
        if actual.left == target_x && actual.top == target_y {
            break;
        }
        assert!(
            started.elapsed() < Duration::from_secs(8),
            "mascot did not reach the latest candidate position: {:?}",
            actual
        );
    }
    assert!(
        actual.left < expected.right
            && actual.right > expected.left
            && actual.top < expected.bottom
            && actual.bottom > expected.top,
        "fixture must exercise candidate and mascot overlap"
    );
    let anchor = actual;
    last_frame.lock_candidate_position = false;
    window.update(&last_frame, Some(rect(720, 400, 2, 20)));
    assert_eq!(candidate_geometry(&window).0.left, expected.left + 120);
    pump_for(Duration::from_millis(100));
    unsafe { GetWindowRect(pet, &mut actual).unwrap() };
    assert!(
        actual.left > anchor.left && actual.left < anchor.left + 120,
        "mascot must approach without jumping: {:?} -> {:?}",
        anchor,
        actual
    );
    let started = Instant::now();
    loop {
        pump_for(Duration::from_millis(20));
        unsafe { GetWindowRect(pet, &mut actual).unwrap() };
        if actual.left == anchor.left + 120 {
            break;
        }
        assert!(
            started.elapsed() < Duration::from_secs(3),
            "mascot stopped following a moving candidate"
        );
    }
    let anchor = actual;
    window.hide();
    pump_for(Duration::from_millis(120));
    unsafe { GetWindowRect(pet, &mut actual).unwrap() };
    assert_eq!(actual, anchor, "mascot returned before the wait elapsed");
    pump_for(Duration::from_millis(500));
    unsafe {
        GetWindowRect(pet, &mut actual).unwrap();
    }
    assert_eq!(
        actual, resident,
        "mascot failed to return to resident position"
    );
    let following_p95 = measure_typing(&mut client);
    println!("480 real-service keys, native candidates moving: off P95={baseline_p95:?}; smooth follow P95={following_p95:?}");
    assert!(
        following_p95 < (baseline_p95 * 3).max(Duration::from_millis(10)),
        "smooth following delayed typing"
    );
    println!("real service + native candidate + mascot: per-key {:?}; candidate bounds and click regions unchanged",durations);
    client.call(&Request::Shutdown);
}
