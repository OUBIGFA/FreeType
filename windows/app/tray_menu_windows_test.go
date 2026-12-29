package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
	"golang.org/x/sys/windows"
)

var trayUser32 = windows.NewLazySystemDLL("user32.dll")

func TestTrayMenuPreservesCommands(t *testing.T) {
	items := (&app{}).trayMenu().Items()
	want := []string{"打开设置", "切换中文 / 英文", "中文 / 英文标点", "简体 / 繁体", "显示 / 隐藏悬浮状态栏", "", "重新载入设置和词库", "", "关闭设置和托盘"}
	if len(items) != len(want) {
		t.Fatalf("menu has %d entries, want %d", len(items), len(want))
	}
	for i, item := range items {
		if item.Label != want[i] || (item.Type == mygo.MenuItemSeparator) != (want[i] == "") || (item.Click == nil) != (want[i] == "") {
			t.Errorf("unexpected menu item %d: %q (%s)", i, item.Label, item.Type)
		}
	}
}

func TestTrayMenuSendsExistingInputCommands(t *testing.T) {
	backend := trayTestBackend(make(chan Request, 1))
	items := (&app{client: backend}).trayMenu().Items()
	for _, sample := range []struct {
		id   uintptr
		want Request
	}{
		{2, op("toggle_mode")},
		{3, command("toggle_punct")},
		{4, command("toggle_traditional")},
		{5, command("toggle_status_bar")},
		{7, op("reload")},
	} {
		item := items[sample.id-1]
		item.Click(item, nil)
		select {
		case got := <-backend:
			if !reflect.DeepEqual(got, sample.want) {
				t.Errorf("command %d = %v, want %v", sample.id, got, sample.want)
			}
		case <-time.After(time.Second):
			t.Fatalf("command %d did not reach the backend", sample.id)
		}
	}
}

type trayTestBackend chan Request

func (b trayTestBackend) Call(r Request) (Response, error) {
	b <- r
	return Response{}, nil
}

func onPrivateTestDesktop(t *testing.T, run func()) {
	t.Helper()
	// A locked test thread and a private desktop keep every window, focus change
	// and posted key away from the user's desktop. No installed process is used.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tid := windows.GetCurrentThreadId()
	previous, _, _ := trayUser32.NewProc("GetThreadDesktop").Call(uintptr(tid))
	name := syscall.StringToUTF16Ptr(fmt.Sprintf("FreeType-tray-test-%d-%d", os.Getpid(), tid))
	desktop, _, err := trayUser32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	defer trayUser32.NewProc("CloseDesktop").Call(desktop)
	setDesktop := trayUser32.NewProc("SetThreadDesktop")
	if ok, _, err := setDesktop.Call(desktop); ok == 0 {
		t.Fatal(err)
	}
	defer func() {
		if ok, _, err := setDesktop.Call(previous); ok == 0 {
			t.Errorf("restore test desktop: %v", err)
		}
	}()
	run()
}

func TestWindowsGlobalShortcutProbe(t *testing.T) {
	onPrivateTestDesktop(t, func() {
		const id = 3131
		const chord = "ctrl+alt+e"
		if ok, _, err := registerShortcut.Call(0, id, 3, 'E'); ok == 0 {
			t.Fatal(err)
		}
		err := checkWindowsShortcut(chord)
		if ok, _, releaseErr := unregisterShortcut.Call(0, id); ok == 0 {
			t.Fatal(releaseErr)
		}
		if err == nil {
			t.Fatal("未发现 Windows 已注册的快捷键")
		}
		for i := 0; i < 2; i++ {
			if err := checkWindowsShortcut(chord); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The mygo event loop must run on the process's initial thread. A child owns a
// private desktop, so the test can send the tray notification without Explorer.
func TestMain(m *testing.M) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") == "1" {
		runMascotSettingsTestMain(m)
		return
	}
	if os.Getenv("FREETYPE_TEST_TRAY_CHILD") != "1" {
		os.Exit(m.Run())
	}
	name := syscall.StringToUTF16Ptr(fmt.Sprintf("FreeType-mygo-tray-%d", os.Getpid()))
	desktop, _, err := trayUser32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	if desktop == 0 {
		panic(err)
	}
	if ok, _, err := trayUser32.NewProc("SetThreadDesktop").Call(desktop); ok == 0 {
		panic(err)
	}
	code := 1
	mygo.App.WhenReady(func() {
		go func() {
			code = m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

func TestTrayMenuPopupOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_TRAY_CHILD") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTrayMenuPopupOnPrivateDesktop$", "-test.v")
		data := t.TempDir()
		child.Env = append(os.Environ(), "FREETYPE_TEST_TRAY_CHILD=1", "APPDATA="+data, "LOCALAPPDATA="+data)
		out, err := child.CombinedOutput()
		if err != nil {
			t.Fatalf("private tray popup: %v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	done := make(chan error, 1)
	mygo.App.WhenReady(func() { done <- inspectTrayPopup() })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func trayTestTarget() (uintptr, uintptr, error) {
	owner, _, _ := trayUser32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("MyGoApp"))), 0)
	var pid uint32
	trayUser32.NewProc("GetWindowThreadProcessId").Call(owner, uintptr(unsafe.Pointer(&pid)))
	if int(pid) != os.Getpid() {
		return 0, 0, fmt.Errorf("private mygo menu owner missing")
	}
	hash := fnv.New32a()
	hash.Write([]byte("freetype"))
	return owner, uintptr(hash.Sum32() | 1<<31), nil
}

func TestTraySettingsBeforeListsOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestTraySettingsBeforeListsOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	_, fake := newTestSettings()
	var backend Backend = fake
	if os.Getenv("FREETYPE_TEST_SERVER") != "" {
		backend, _ = isolatedService(t)
	}
	icon, err := os.ReadFile("../assets/freetype-logo.png")
	if err != nil {
		t.Fatal(err)
	}
	wait := make(chan struct{})
	// The test tray already has its icon. Never update system branding from a test.
	config := defaultConfig()
	a := &app{client: delayedSettingsBackend{backend, "list_dictionaries", wait}, iconLogo: icon, iconTray: icon, iconConfig: config,
		systemBrandConfig: config, systemBrandTail: make(chan struct{}), resources: os.Getenv("FREETYPE_UI_RESOURCES")}
	close(a.systemBrandTail)
	mygo.RunOnMain(a.makeTray)
	defer mygo.RunOnMain(func() { a.showTray(false) })
	owner, id, err := trayTestTarget()
	if err != nil {
		t.Fatal(err)
	}
	open := func() *mygo.Window {
		trayUser32.NewProc("SendMessageW").Call(owner, 0x8003, id, 0x0202) // WM_LBUTTONUP
		var win *mygo.Window
		mygo.RunOnMain(func() { win = a.win })
		if win == nil {
			t.Fatal("点击托盘没有打开设置")
		}
		t.Cleanup(win.Destroy)
		return win
	}
	start := time.Now()
	win := open()
	frame := capturePreview(t, win, "tray-before-lists")
	t.Logf("点击托盘到首次截图完成（含编码和解码）%s", time.Since(start))
	mygo.RunOnMain(func() {
		if !a.settings.loaded || !a.settings.status.Ready || a.settings.phrasesRevision != 0 {
			t.Error("列表返回前没有显示实际设置")
		}
	})
	close(wait)
	waitForLists := func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var ready bool
			mygo.RunOnMain(func() { ready = a.settings.loaded && a.settings.commonRevision != 0 })
			if ready {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("服务返回后设置窗口没有刷新列表")
	}
	waitForLists()
	win.Destroy()

	// Reopen with the service itself stalled. The first frame must not block
	// the main thread, and the reply must update this window after it opens.
	slow := make(chan struct{})
	mygo.RunOnMain(func() { a.client = delayedSettingsBackend{backend, "status", slow} })
	win = open()
	waiting := capturePreview(t, win, "tray-waiting-for-service")
	mygo.RunOnMain(func() {
		if a.settings.loaded || a.settings.status.Ready {
			t.Error("服务未返回时不应显示已就绪")
		}
	})
	close(slow)
	waitForLists()
	ready := capturePreview(t, win, "tray-after-service")
	// Compare the lower content area against the waiting and fully loaded
	// windows. The service header can change independently of the settings.
	w, h := frame.Bounds().Dx(), frame.Bounds().Dy()
	var content, matched int
	for y := h / 2; y < h; y += 4 {
		for x := w / 2; x < w; x += 4 {
			if ready.At(x, y) != waiting.At(x, y) {
				content++
				if frame.At(x, y) == ready.At(x, y) {
					matched++
				}
			}
		}
	}
	if content == 0 || matched*100 < content*95 {
		t.Fatalf("列表返回前没有显示完整的常规设置，匹配采样点 %d/%d", matched, content)
	}
}

func inspectTrayPopup() error {
	tid := windows.GetCurrentThreadId()
	backend := trayTestBackend(make(chan Request, 1))
	// Cache the test icon identity to avoid reading installed resources on this desktop.
	a := &app{client: backend, iconLogo: []byte{1}}
	a.makeTray()
	if a.tray == nil {
		return fmt.Errorf("tray was not created")
	}
	defer a.showTray(false)
	items := a.trayMenu().Items()
	// This is the callback used by the notification area in the pinned mygo backend.
	owner, iconID, err := trayTestTarget()
	if err != nil {
		return err
	}
	var menuWindow uintptr
	findMenu := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var class [64]uint16
		trayUser32.NewProc("GetClassNameW").Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		if syscall.UTF16ToString(class[:]) == "#32768" {
			menuWindow = hwnd
		}
		return 1
	})
	var seen, selecting bool
	var inspected error
	var rowHeights []int32
	var deadline time.Time
	var timer uintptr
	var menuDPI uintptr
	callback := syscall.NewCallback(func(_, _ uintptr, _ uintptr, _ uintptr) uintptr {
		trayUser32.NewProc("EnumThreadWindows").Call(uintptr(tid), findMenu, 0)
		if menuWindow == 0 || seen {
			if time.Now().After(deadline) {
				inspected = fmt.Errorf("menu loop did not finish")
				trayUser32.NewProc("EndMenu").Call()
			}
			return 0
		}
		seen = true
		menuDPI, _, _ = trayUser32.NewProc("GetDpiForWindow").Call(menuWindow)
		menu, _, _ := trayUser32.NewProc("SendMessageW").Call(menuWindow, 0x1e1, 0, 0) // MN_GETHMENU
		for i, item := range items {
			var r trayTestRect
			if ok, _, err := trayUser32.NewProc("GetMenuItemRect").Call(0, menu, uintptr(i), uintptr(unsafe.Pointer(&r))); ok == 0 {
				inspected = fmt.Errorf("item %d rectangle: %v", i, err)
				break
			}
			if r.right <= r.left || r.bottom <= r.top {
				inspected = fmt.Errorf("empty item %d rectangle: %+v", i, r)
				break
			}
			if item.Label != "" {
				var info trayTestMenuItemInfo
				info.Size, info.Mask = uint32(unsafe.Sizeof(info)), 0x100
				ok, _, _ := trayUser32.NewProc("GetMenuItemInfoW").Call(menu, uintptr(i), 1, uintptr(unsafe.Pointer(&info)))
				if ok == 0 || (windows.RtlGetVersion().BuildNumber >= 22000 && info.Type&0x100 == 0) {
					inspected = fmt.Errorf("item %d did not use mygo drawing", i)
					break
				}
				rowHeights = append(rowHeights, r.bottom-r.top)
				// Use the pinned upstream Windows 11 menu metrics, including the
				// first/last row inset, so a local compact-menu override is caught.
				if windows.RtlGetVersion().BuildNumber >= 22000 {
					wantHeight := int32((32*menuDPI + 48) / 96)
					if i == 0 || i == len(items)-1 {
						wantHeight += int32((2*menuDPI + 48) / 96)
					}
					if r.bottom-r.top != wantHeight {
						inspected = fmt.Errorf("item %d height=%d, want upstream height=%d", i, r.bottom-r.top, wantHeight)
						break
					}
				}
				// MenuItemFromPoint verifies that each visible row's center
				// selects that row, using Windows' own hit testing.
				point := uint64(uint32((r.left+r.right)/2)) | uint64(uint32((r.top+r.bottom)/2))<<32
				hit, _, _ := trayUser32.NewProc("MenuItemFromPoint").Call(0, menu, uintptr(point))
				if int32(hit) != int32(i) {
					inspected = fmt.Errorf("item %d hit test returned %d", i, int32(hit))
				}
			}
		}
		if directory := os.Getenv("FREETYPE_SNAPSHOT_DIR"); directory != "" && inspected == nil {
			inspected = saveTrayTestWindow(menuWindow, filepath.Join(directory, fmt.Sprintf("tray-mygo-%t.png", selecting)))
		}
		if selecting && inspected == nil {
			// The menu loop consumes ordinary posted keyboard events on this
			// private thread. Two Down keys select the mode switch, then Enter invokes it.
			trayUser32.NewProc("PostThreadMessageW").Call(uintptr(tid), 0x100, 0x28, 1)
			trayUser32.NewProc("PostThreadMessageW").Call(uintptr(tid), 0x100, 0x28, 1)
			trayUser32.NewProc("PostThreadMessageW").Call(uintptr(tid), 0x100, 0x0d, 1)
		} else if inspected != nil {
			trayUser32.NewProc("EndMenu").Call()
		} else {
			trayUser32.NewProc("PostThreadMessageW").Call(uintptr(tid), 0x100, 0x1b, 1) // Escape
		}
		return 0
	})
	for _, choose := range []bool{true, false, true} {
		selecting, seen, menuWindow, inspected = choose, false, 0, nil
		rowHeights = nil
		deadline = time.Now().Add(3 * time.Second)
		timer, _, _ = trayUser32.NewProc("SetTimer").Call(0, 0, 60, callback)
		if timer == 0 {
			return fmt.Errorf("cannot schedule private menu inspection")
		}
		trayUser32.NewProc("SendMessageW").Call(owner, 0x8003, iconID, 0x0205) // WM_RBUTTONUP
		trayUser32.NewProc("KillTimer").Call(0, timer)
		if inspected != nil || !seen || len(rowHeights) != 7 {
			return fmt.Errorf("popup inspection=%v seen=%t heights=%v", inspected, seen, rowHeights)
		}
		if choose {
			select {
			case got := <-backend:
				if !reflect.DeepEqual(got, op("toggle_mode")) {
					return fmt.Errorf("wrong selection: %v", got)
				}
			case <-time.After(time.Second):
				return fmt.Errorf("selected command was not delivered")
			}
		} else if len(backend) != 0 {
			return fmt.Errorf("Escape dispatched a command")
		}
		fmt.Printf("select=%t dpi=%d row heights=%v\n", choose, menuDPI, rowHeights)
	}
	return nil
}

type trayTestRect struct{ left, top, right, bottom int32 }

// Print the actual menu into a memory bitmap; do not capture the user's screen.
func saveTrayTestWindow(hwnd uintptr, path string) error {
	var r trayTestRect
	trayUser32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	if w <= 0 || h <= 0 || w > 4096 || h > 4096 {
		return fmt.Errorf("invalid menu bounds: %+v", r)
	}
	gdi := windows.NewLazySystemDLL("gdi32.dll")
	dc, _, _ := trayUser32.NewProc("GetDC").Call(hwnd)
	defer trayUser32.NewProc("ReleaseDC").Call(hwnd, dc)
	memory, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
	defer gdi.NewProc("DeleteDC").Call(memory)
	bitmap, _, _ := gdi.NewProc("CreateCompatibleBitmap").Call(dc, uintptr(w), uintptr(h))
	defer gdi.NewProc("DeleteObject").Call(bitmap)
	old, _, _ := gdi.NewProc("SelectObject").Call(memory, bitmap)
	trayUser32.NewProc("SendMessageW").Call(hwnd, 0x317, memory, 0x16) // WM_PRINT, client/nonclient/erase
	gdi.NewProc("SelectObject").Call(memory, old)
	type bitmapInfo struct {
		size                   uint32
		width, height          int32
		planes, bits           uint16
		compression, imageSize uint32
		x, y                   int32
		used, important        uint32
	}
	info := bitmapInfo{size: 40, width: int32(w), height: -int32(h), planes: 1, bits: 32}
	pixels := make([]byte, w*h*4)
	if lines, _, err := gdi.NewProc("GetDIBits").Call(dc, bitmap, 0, uintptr(h), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0); lines != uintptr(h) {
		return fmt.Errorf("GetDIBits: %v", err)
	}
	for i := 0; i < len(pixels); i += 4 {
		pixels[i], pixels[i+2], pixels[i+3] = pixels[i+2], pixels[i], 255
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return png.Encode(file, &image.RGBA{Pix: pixels, Stride: w * 4, Rect: image.Rect(0, 0, w, h)})
}

type trayTestMenuItemInfo struct {
	Size, Mask, Type, State, ID uint32
	Submenu, Checked, Unchecked uintptr
	Data                        uintptr
	Text                        *uint16
	TextLength                  uint32
	Bitmap                      uintptr
}
