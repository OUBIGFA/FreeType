package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestTrayMenuUsesSystemDrawingAndPreservesCommands(t *testing.T) {
	// Menu handles are real Win32 objects; no application, tray or input service is started.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := &app{}
	items := a.trayMenuItems()
	want := []string{"打开设置", "切换中文 / 英文", "中文 / 英文标点", "简体 / 繁体", "显示 / 隐藏悬浮状态栏", "", "重新载入设置和词库", "", "关闭设置和托盘"}
	if len(items) != len(want) {
		t.Fatalf("menu has %d entries, want %d", len(items), len(want))
	}
	menu, err := createTrayMenu(items)
	if err != nil {
		t.Fatal(err)
	}
	defer trayDestroyMenu.Call(menu)
	getInfo := windows.NewLazySystemDLL("user32.dll").NewProc("GetMenuItemInfoW")
	for pos, label := range want {
		var text [128]uint16
		info := trayTestMenuItemInfo{Mask: 0x100 | 0x40 | 2, Text: &text[0], TextLength: uint32(len(text))}
		info.Size = uint32(unsafe.Sizeof(info))
		ok, _, callErr := getInfo.Call(menu, uintptr(pos), 1, uintptr(unsafe.Pointer(&info)))
		if ok == 0 {
			t.Fatal(callErr)
		}
		if info.Type&0x100 != 0 {
			t.Errorf("item %d is owner-drawn; Windows must choose its font and dimensions", pos)
		}
		if got := syscall.UTF16ToString(text[:]); got != label {
			t.Errorf("item %d = %q, want %q", pos, got, label)
		}
		if (info.Type&0x800 != 0) != (label == "") {
			t.Errorf("item %d separator state is wrong", pos)
		}
		if label != "" && info.ID != uint32(pos+1) {
			t.Errorf("item %d command = %d, want %d", pos, info.ID, pos+1)
		}
	}
	// Selection and cancellation use the same dispatcher as the real popup.
	var selected []int
	for i := range items {
		if items[i].label != "" {
			items[i].click = func() { selected = append(selected, i) }
		}
	}
	for _, id := range []uintptr{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 99} {
		runTrayMenuCommand(items, id)
	}
	if !reflect.DeepEqual(selected, []int{0, 1, 2, 3, 4, 6, 8}) {
		t.Fatalf("selected actions = %v", selected)
	}
}

func TestTrayMenuSendsExistingInputCommands(t *testing.T) {
	backend := trayTestBackend(make(chan Request, 1))
	items := (&app{client: backend}).trayMenuItems()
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
		runTrayMenuCommand(items, sample.id)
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

func TestTrayMenuPopupOnPrivateDesktop(t *testing.T) {
	onPrivateTestDesktop(t, func() {
		tid := windows.GetCurrentThreadId()
		setDPI := trayUser32.NewProc("SetThreadDpiAwarenessContext")
		oldDPI, _, _ := setDPI.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
		defer setDPI.Call(oldDPI)
		items := (&app{}).trayMenuItems()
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
				if item.label != "" {
					rowHeights = append(rowHeights, r.bottom-r.top)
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
				inspected = saveTrayTestWindow(menuWindow, filepath.Join(directory, fmt.Sprintf("tray-system-%t.png", selecting)))
			}
			if selecting && inspected == nil {
				// The menu loop consumes ordinary posted keyboard events on this
				// private thread. Down selects the first item; Return invokes it.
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
				t.Fatal("cannot schedule private menu inspection")
			}
			selected, err := trackTrayMenu(items, trayMenuPoint{120, 120})
			trayUser32.NewProc("KillTimer").Call(0, timer)
			if err != nil || inspected != nil || !seen {
				t.Fatalf("popup: err=%v inspection=%v seen=%v", err, inspected, seen)
			}
			want := uintptr(0)
			if choose {
				want = 1
			}
			if selected != want {
				t.Fatalf("selection=%d, want %d", selected, want)
			}
			if len(rowHeights) != 7 {
				t.Fatalf("visible command rows = %v", rowHeights)
			}
			t.Logf("select=%t, system row heights=%v", choose, rowHeights)
		}
	})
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
