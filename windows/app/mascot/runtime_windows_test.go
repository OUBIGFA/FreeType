package mascot

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		os.Exit(m.Run())
	}
	configureWebView2Environment()
	initEvents()
	mygo.SetFrontend(WebFS())
	testHost = newMascotHost(os.Getenv("APPDATA"))
	mygo.BindAs("Mascot", testHost)
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() {
		testHost.createMainWindow()
		testHost.win.Page().OnDOMReady(func() {
			go func() {
				code = m.Run()
				mygo.RunOnMain(func() { testHost.win.Destroy() })
				mygo.App.Quit()
			}()
		})
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

var testHost *mascotHost

func TestMascotRealRendererOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
		defer cancel()
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMascotRealRendererOnPrivateDesktop$", "-test.v")
		data := t.TempDir()
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_CHILD=1", "APPDATA="+data, "LOCALAPPDATA="+data, "WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(data, "webview"))
		name := syscall.StringToUTF16Ptr(fmt.Sprintf("FreeType-mascot-test-%d", os.Getpid()))
		desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
		if desktop == 0 {
			t.Fatal(err)
		}
		defer user32.NewProc("CloseDesktop").Call(desktop)
		logFile, err := os.Create(filepath.Join(data, "child.log"))
		if err != nil {
			t.Fatal(err)
		}
		defer logFile.Close()
		if err := windows.SetHandleInformation(windows.Handle(logFile.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			t.Fatal(err)
		}
		startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: name, Flags: windows.STARTF_USESTDHANDLES, StdOutput: windows.Handle(logFile.Fd()), StdErr: windows.Handle(logFile.Fd())}
		var process windows.ProcessInformation
		environment, err := windows.UTF16FromString(strings.Join(child.Env, "\x00") + "\x00")
		if err != nil {
			environment = utf16.Encode([]rune(strings.Join(child.Env, "\x00") + "\x00\x00"))
		}
		command := syscall.StringToUTF16Ptr(syscall.EscapeArg(os.Args[0]) + " -test.run=^TestMascotRealRendererOnPrivateDesktop$ -test.v")
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(job)
		limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
			t.Fatal(err)
		}
		if err := windows.CreateProcess(nil, command, nil, nil, true, windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED, &environment[0], nil, &startup, &process); err != nil {
			t.Fatal(err)
		}
		if err := windows.AssignProcessToJobObject(job, process.Process); err != nil {
			windows.TerminateProcess(process.Process, 1)
			t.Fatal(err)
		}
		windows.ResumeThread(process.Thread)
		defer windows.CloseHandle(process.Process)
		defer windows.CloseHandle(process.Thread)
		result, err := windows.WaitForSingleObject(process.Process, 75000)
		if result != windows.WAIT_OBJECT_0 {
			windows.TerminateProcess(process.Process, 1)
			t.Fatalf("private mascot timed out: %v", err)
		}
		var exit uint32
		windows.GetExitCodeProcess(process.Process, &exit)
		out, _ := os.ReadFile(logFile.Name())
		if exit != 0 {
			t.Fatalf("private mascot exit %d\n%s", exit, out)
		}
		windows.TerminateJobObject(job, 0)
		time.Sleep(500 * time.Millisecond)
		t.Logf("%s", out)
		return
	}
	page := testHost.win.Page()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	result, err := page.EvalContext(ctx, `new Promise((resolve, reject) => { const started = Date.now(); const wait = () => { if (window.mascotPreview) resolve(true); else if (Date.now() - started > 15000) reject(new Error(document.querySelector('#error')?.textContent || 'renderer did not start')); else setTimeout(wait, 50); }; wait(); })`)
	if err != nil || result != true {
		t.Fatalf("renderer readiness: %v %v", result, err)
	}
	if err := evCatInput.Emit(testHost.win, CatInput{Kind: "keyDown", Code: "KeyA"}); err != nil {
		t.Fatal(err)
	}
	defer evCatInput.Emit(testHost.win, CatInput{Kind: "keyUp", Code: "KeyA"})
	result, err = page.EvalContext(ctx, `new Promise(resolve => { const start = performance.now(); const inspect = () => { const chip = document.querySelector('.chip'); if (!chip) { if (performance.now()-start > 500) resolve('missing chip'); else setTimeout(inspect, 16); return; } const style = getComputedStyle(chip), rect = chip.getBoundingClientRect(); resolve(chip.textContent === 'A' && style.position === 'fixed' && style.animationName === 'chipRise' && rect.top >= 0 && rect.bottom <= innerHeight ? 'ok' : JSON.stringify({text:chip.textContent,position:style.position,animation:style.animationName,top:rect.top,bottom:rect.bottom,height:innerHeight})); }; inspect(); })`)
	if err != nil || result != "ok" {
		t.Fatalf("visible floating key: %v %v", result, err)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		png, err := testHost.win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "typing.png"), png, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	checks := []struct{ name, script string }{
		{"labels off", `window.mascotPreview.update({showKeyLabels:false}, []); document.querySelectorAll('.chip').length === 0`},
		{"outline off", `window.mascotPreview.update({outlineWidth:0}, []); getComputedStyle(document.querySelector('canvas')).filter === 'none'`},
		{"outline thick", `window.mascotPreview.update({outlineWidth:4}, []); getComputedStyle(document.querySelector('canvas')).filter.includes('4px')`},
		{"sleep Z", `window.mascotPreview.action('sleep'); new Promise(resolve => setTimeout(() => resolve(getComputedStyle(document.querySelector('.zzz')).display === 'block' && getComputedStyle(document.querySelector('.zzz span')).animationName === 'zzzFloat'), 200))`},
		{"privacy", `window.mascotPreview.update({privacyMode:true,showKeyLabels:true}, []); window.mascotPreview.action('typing'); new Promise(resolve => setTimeout(() => resolve(document.querySelectorAll('.chip').length === 0), 200))`},
		{"green screen", `window.mascotPreview.update({streamGreenScreen:true,captureBackground:'blue',opacity:0.3}, []); getComputedStyle(document.body).backgroundColor === 'rgb(0, 0, 255)' && document.querySelector('#stage').style.opacity === '1'`},
		{"hidden pauses renderer", `window.mascotPreview.update({visible:false}, []); !!document.querySelector('canvas')`},
		{"show recreates renderer", `window.mascotPreview.update({visible:true}, []); !!document.querySelector('canvas')`},
	}
	for _, check := range checks {
		split := strings.LastIndex(check.script, "; ")
		result, err := page.EvalContext(ctx, "(() => {"+check.script[:split+2]+"return "+check.script[split+2:]+";})()")
		if err != nil || result != true {
			t.Errorf("%s: %v %v", check.name, result, err)
		}
	}
	for _, layout := range []string{"65", "98", "104"} {
		for _, coat := range BuiltinCoats {
			result, err := page.EvalContext(ctx, fmt.Sprintf(`(() => { window.mascotPreview.update({keyboardLayout:%q,coat:%q,streamGreenScreen:false}, []); return document.querySelector('canvas').width > 0; })()`, layout, coat.ID))
			if err != nil || result != true {
				t.Fatalf("%s/%s: %v %v", layout, coat.ID, result, err)
			}
		}
	}
	resultNative, _, _ := procSendMessageW.Call(testHost.hwnd.Load(), 0x0021, 0, 1)
	if resultNative != 3 {
		t.Errorf("mouse activation = %d, want MA_NOACTIVATE", resultNative)
	}
	_, err = page.EvalContext(ctx, `window.mascotPreview.update({privacyMode:false,showKeyLabels:true,visible:true}, [])`)
	if err != nil {
		t.Fatal(err)
	}
	_ = evCatVisibility.Emit(testHost.win, false)
	_ = evCatInput.Emit(testHost.win, CatInput{Kind: "keyDown", Code: "KeyB"})
	_ = evCatVisibility.Emit(testHost.win, true)
	result, err = page.EvalContext(ctx, `new Promise(resolve=>setTimeout(()=>resolve([...document.querySelectorAll('.chip')].some(chip=>chip.textContent==='B')),250))`)
	if err != nil || result != true {
		t.Fatalf("first key on candidate reveal lost: %v %v", result, err)
	}
	testFollowingWindow(t)
}

func testFollowingWindow(t *testing.T) {
	t.Helper()
	var candidate uintptr
	stop := make(chan struct{})
	var cleanup func()
	mygo.RunOnMain(func() {
		class := syscall.StringToUTF16Ptr("FreeTypeCandidateWindow")
		instance, _, _ := procGetModuleHandleW.Call(0)
		definition := wndClassExW{Size: uint32(unsafe.Sizeof(wndClassExW{})), WndProc: sinkWndProc, Instance: instance, ClassName: class}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&definition)))
		candidate, _, _ = procCreateWindowExW.Call(0x08000008, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 600, 500, 300, 120, 0, 0, instance, 0)
		cleanup = testHost.startFollowing(stop)
	})
	if candidate == 0 {
		t.Fatal("candidate fixture failed")
	}
	defer mygo.RunOnMain(func() { close(stop); cleanup(); procDestroyWindow.Call(candidate) })
	for _, mode := range []string{"resident", "candidate", "both"} {
		testHost.mu.Lock()
		testHost.settings.DisplayMode = mode
		testHost.settings.Visible = true
		testHost.mu.Unlock()
		mygo.RunOnMain(testHost.applyPlacement)
		if testHost.win.IsVisible() != (mode != "candidate") {
			t.Fatalf("%s hidden candidate visibility", mode)
		}
		mygo.RunOnMain(func() { procShowWindow.Call(candidate, swShowNoAct) })
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (testHost.following.Load() != (mode != "resident") || !testHost.win.IsVisible()) {
			time.Sleep(20 * time.Millisecond)
		}
		if testHost.following.Load() != (mode != "resident") || !testHost.win.IsVisible() {
			t.Fatalf("%s did not react to candidate show", mode)
		}
		cx, cy, cw, ch, _ := windowPhysicalRect(candidate)
		if cx != 600 || cy != 500 || cw != 300 || ch != 120 {
			t.Fatalf("mascot moved candidate: %d,%d,%d,%d", cx, cy, cw, ch)
		}
		if mode != "resident" {
			x, y, width, height, _ := windowPhysicalRect(testHost.hwnd.Load())
			if x < cx+cw && x+width > cx && y < cy+ch && y+height > cy {
				t.Fatal("mascot overlaps candidate")
			}
			if err := testHost.saveDraggedPosition(x+20, y-10); err != nil {
				t.Fatal(err)
			}
			loaded := LoadSettings(testHost.dataDir)
			if loaded.FollowOffsetX == 0 && loaded.FollowOffsetY == 0 {
				t.Fatal("follow offset was not persisted")
			}
		}
		mygo.RunOnMain(func() { procShowWindow.Call(candidate, 0) })
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (testHost.following.Load() || testHost.win.IsVisible() != (mode != "candidate")) {
			time.Sleep(20 * time.Millisecond)
		}
		if testHost.following.Load() || testHost.win.IsVisible() != (mode != "candidate") {
			t.Fatalf("%s did not react to candidate hide", mode)
		}
	}
}
