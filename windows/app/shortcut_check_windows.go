package main

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

var (
	shortcutUser32     = windows.NewLazySystemDLL("user32.dll")
	registerShortcut   = shortcutUser32.NewProc("RegisterHotKey")
	unregisterShortcut = shortcutUser32.NewProc("UnregisterHotKey")
)

// TSF handles the keys in the focused application. Only probe the Windows
// global reservation while editing, then release it on the same thread.
func checkWindowsShortcut(chord string) error {
	mods, key := shortcutVirtualKey(chord)
	if key == 0 {
		return errors.New("无法识别此快捷键")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const probeID = 0x4654
	if ok, _, err := registerShortcut.Call(0, probeID, mods, key); ok == 0 {
		if errors.Is(err, windows.ERROR_HOTKEY_ALREADY_REGISTERED) {
			return errors.New("已被系统或其他程序占用，请换一组按键")
		}
		return fmt.Errorf("Windows 无法注册此快捷键（%v）", err)
	}
	if ok, _, err := unregisterShortcut.Call(0, probeID); ok == 0 {
		return fmt.Errorf("Windows 无法释放测试快捷键（%v）", err)
	}
	return nil
}

var shortcutVK = map[string]uintptr{
	"space": 0x20, "tab": 0x09, "enter": 0x0d, "backspace": 0x08, "delete": 0x2e,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"period": 0xbe, "comma": 0xbc, "minus": 0xbd, "equal": 0xbb, "slash": 0xbf,
	"semicolon": 0xba, "quote": 0xde, "bracketleft": 0xdb, "bracketright": 0xdd,
	"backslash": 0xdc, "backquote": 0xc0,
}

func shortcutVirtualKey(chord string) (uintptr, uintptr) {
	parts := strings.Split(chord, "+")
	var mods uintptr
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "ctrl":
			mods |= 2
		case "alt":
			mods |= 1
		case "shift":
			mods |= 4
		default:
			return 0, 0
		}
	}
	key := parts[len(parts)-1]
	if len(key) == 1 && (key[0] >= 'a' && key[0] <= 'z' || key[0] >= '0' && key[0] <= '9') {
		return mods, uintptr(strings.ToUpper(key)[0])
	}
	if strings.HasPrefix(key, "f") {
		if n, err := strconv.Atoi(key[1:]); err == nil && n >= 1 && n <= 12 {
			return mods, uintptr(0x70 + n - 1)
		}
	}
	return mods, shortcutVK[key]
}
