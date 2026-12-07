package main

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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
	if name := imeHotkeyConflict(readIMEHotkeys(), mods, key); name != "" {
		return errors.New("已被 Windows 输入法热键「" + name + "」占用，请换一组按键")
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

// imeHotkey 是「输入语言热键」里的一项（HKCU\Control Panel\Input Method\Hot Keys）。
// Windows 在文本服务之前处理这些按键，按下根本到不了 FreeType。
type imeHotkey struct {
	id       uint32
	mods, vk uintptr
}

func readIMEHotkeys() []imeHotkey {
	root, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Input Method\Hot Keys`, registry.READ)
	if err != nil {
		return nil
	}
	defer root.Close()
	names, _ := root.ReadSubKeyNames(-1)
	var keys []imeHotkey
	for _, name := range names {
		id, err := strconv.ParseUint(name, 16, 32)
		if err != nil {
			continue
		}
		key, err := registry.OpenKey(root, name, registry.READ)
		if err != nil {
			continue
		}
		mods, _, modsErr := key.GetBinaryValue("Key Modifiers")
		vk, _, vkErr := key.GetBinaryValue("Virtual Key")
		key.Close()
		if modsErr == nil && vkErr == nil && len(mods) >= 1 && len(vk) >= 1 {
			keys = append(keys, imeHotkey{uint32(id), uintptr(mods[0]), uintptr(vk[0])})
		}
	}
	return keys
}

// imeHotkeyConflict 返回与 chord 相同的系统输入法热键名称。「输入法/非输入法切换」不算冲突：
// 系统吃掉按下后只关闭键盘，FreeType 的文本服务会接住这次按键并恢复键盘（见 TSF 的
// system_toggle_closed）。中文的全半角、标点切换和直接切换输入法则无法接住。
func imeHotkeyConflict(keys []imeHotkey, mods, vk uintptr) string {
	names := map[uint32]string{0x11: "全角/半角切换", 0x12: "中英文标点切换", 0x71: "全角/半角切换", 0x72: "中英文标点切换"}
	for _, key := range keys {
		name, known := names[key.id]
		if !known && key.id >= 0x100 && key.id <= 0x11f {
			name, known = "切换到指定输入法", true
		}
		// Key Modifiers 低 3 位是 Alt(1)、Ctrl(2)、Shift(4)；虚拟键为 0 表示未设置。
		if known && key.vk != 0 && key.vk == vk && key.mods&7 == mods {
			return name
		}
	}
	return ""
}
