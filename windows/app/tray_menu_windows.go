package main

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

// Only the tray's flat command list is adapted. Windows owns its font, spacing,
// DPI scaling, keyboard navigation and accessibility, just as for the language bar.
type trayMenuItem struct {
	label string // Empty labels are separators.
	click func()
}

func (a *app) trayMenuItems() []trayMenuItem {
	return []trayMenuItem{
		{label: "打开设置", click: a.openSettings},
		{label: "切换中文 / 英文", click: func() { go a.client.Call(op("toggle_mode")) }},
		{label: "中文 / 英文标点", click: func() { go a.client.Call(command("toggle_punct")) }},
		{label: "简体 / 繁体", click: func() { go a.client.Call(command("toggle_traditional")) }},
		{label: "显示 / 隐藏悬浮状态栏", click: func() { go a.client.Call(command("toggle_status_bar")) }},
		{},
		{label: "重新载入设置和词库", click: func() { go a.client.Call(op("reload")) }},
		{},
		{label: "关闭设置和托盘", click: mygo.App.Quit},
	}
}

var (
	trayUser32           = windows.NewLazySystemDLL("user32.dll")
	trayCreatePopupMenu  = trayUser32.NewProc("CreatePopupMenu")
	trayAppendMenu       = trayUser32.NewProc("AppendMenuW")
	trayDestroyMenu      = trayUser32.NewProc("DestroyMenu")
	trayGetCursorPos     = trayUser32.NewProc("GetCursorPos")
	trayCreateWindow     = trayUser32.NewProc("CreateWindowExW")
	trayDestroyWindow    = trayUser32.NewProc("DestroyWindow")
	traySetForeground    = trayUser32.NewProc("SetForegroundWindow")
	trayTrackPopupMenu   = trayUser32.NewProc("TrackPopupMenuEx")
	trayPostMessage      = trayUser32.NewProc("PostMessageW")
	trayGetSystemMetrics = trayUser32.NewProc("GetSystemMetrics")
	traySetLastError     = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetLastError")
)

type trayMenuPoint struct{ x, y int32 }

func createTrayMenu(items []trayMenuItem) (uintptr, error) {
	menu, _, err := trayCreatePopupMenu.Call()
	if menu == 0 {
		return 0, fmt.Errorf("CreatePopupMenu: %w", err)
	}
	for i, item := range items {
		label, err := syscall.UTF16PtrFromString(item.label)
		if err != nil {
			trayDestroyMenu.Call(menu)
			return 0, err
		}
		flags := uintptr(0) // MF_STRING: never MFT_OWNERDRAW.
		if item.label == "" {
			flags = 0x800 // MF_SEPARATOR
		}
		if ok, _, err := trayAppendMenu.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(label))); ok == 0 {
			trayDestroyMenu.Call(menu)
			return 0, fmt.Errorf("AppendMenuW: %w", err)
		}
	}
	return menu, nil
}

// Called on mygo's main thread. Release menu/window handles before an action can
// open settings, remove the tray, or stop the application's message loop.
func showTrayMenu(items []trayMenuItem) error {
	var pt trayMenuPoint
	if ok, _, err := trayGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return fmt.Errorf("GetCursorPos: %w", err)
	}
	selected, err := trackTrayMenu(items, pt)
	if err == nil {
		runTrayMenuCommand(items, selected)
	}
	return err
}

func trackTrayMenu(items []trayMenuItem, pt trayMenuPoint) (uintptr, error) {
	menu, err := createTrayMenu(items)
	if err != nil {
		return 0, err
	}
	defer trayDestroyMenu.Call(menu)
	// A temporary top-level owner works even when settings has never been opened.
	// Creating it at the click position also gives it that monitor's DPI. Using a
	// system class keeps mygo's owner-draw menu hooks out of this menu loop.
	class := syscall.StringToUTF16Ptr("STATIC")
	owner, _, err := trayCreateWindow.Call(0x80, uintptr(unsafe.Pointer(class)), 0,
		0x80000000, uintptr(pt.x), uintptr(pt.y), 1, 1, 0, 0, 0, 0) // WS_EX_TOOLWINDOW, WS_POPUP
	if owner == 0 {
		return 0, fmt.Errorf("CreateWindowExW: %w", err)
	}
	defer trayDestroyWindow.Call(owner)
	flags := uintptr(0x100 | 0x80 | 0x2)                          // TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON
	if right, _, _ := trayGetSystemMetrics.Call(40); right != 0 { // SM_MENUDROPALIGNMENT
		flags |= 0x8 // TPM_RIGHTALIGN
	}
	// Microsoft's notification-menu contract: foreground before tracking and a
	// benign posted message afterwards so outside clicks and reopening work.
	traySetForeground.Call(owner)
	traySetLastError.Call(0)
	selected, _, callErr := trayTrackPopupMenu.Call(menu, flags, uintptr(pt.x), uintptr(pt.y), owner, 0)
	trayPostMessage.Call(owner, 0, 0, 0) // WM_NULL
	if selected == 0 && callErr != syscall.Errno(0) {
		return 0, fmt.Errorf("TrackPopupMenuEx: %w", callErr)
	}
	return selected, nil // Zero is the normal Escape/outside-click cancellation.
}

func runTrayMenuCommand(items []trayMenuItem, selected uintptr) {
	if selected > 0 && selected <= uintptr(len(items)) {
		if click := items[selected-1].click; click != nil {
			click()
		}
	}
}
