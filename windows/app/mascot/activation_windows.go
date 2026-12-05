package mascot

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var subclassDLL = windows.NewLazySystemDLL("comctl32.dll")
var setSubclass = subclassDLL.NewProc("SetWindowSubclass")
var defSubclass = subclassDLL.NewProc("DefSubclassProc")
var removeSubclass = subclassDLL.NewProc("RemoveWindowSubclass")
var noActivateCallback uintptr

type windowPosition struct {
	hwnd, after         uintptr
	x, y, width, height int32
	flags               uint32
}

func init() { noActivateCallback = syscall.NewCallback(noActivateMessage) }

func noActivateMessage(hwnd uintptr, message uint32, wp, lp, id, data uintptr) uintptr {
	if message == 0x0021 {
		return 3
	}
	if message == 0x0046 && data != 0 && lp != 0 {
		position := *(**windowPosition)(unsafe.Pointer(&lp))
		if position.flags&0x0004 == 0 && position.after != ^uintptr(1) && (position.after == hwndTopmost || isTopmost(hwnd)) {
			if candidate := visibleCandidateWindow(false); candidate != 0 {
				position.after = candidate
			}
		}
	}
	if message == 0x0082 {
		removeSubclass.Call(hwnd, noActivateCallback, id)
	}
	result, _, _ := defSubclass.Call(hwnd, uintptr(message), wp, lp)
	return result
}

var noActivateChildren = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	setSubclass.Call(hwnd, noActivateCallback, 1, 0)
	return 1
})

func preventActivation(hwnd uintptr) {
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	user32.NewProc("SetWindowLongPtrW").Call(hwnd, gwlExStyle, style|0x08000000)
	setSubclass.Call(hwnd, noActivateCallback, 1, 1)
	user32.NewProc("EnumChildWindows").Call(hwnd, noActivateChildren, 0)
}

func inputWindowVisible() bool {
	for _, class := range []string{"FreeTypeCandidateWindow", "FreeTypeSentenceEditor", "FreeTypeCandidateMenu"} {
		name := syscall.StringToUTF16Ptr(class)
		hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(name)), 0)
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		if visible != 0 {
			return true
		}
	}
	return false
}

func settingsWindowForeground() bool {
	foreground, _, _ := procGetForegroundWindow.Call()
	var title [128]uint16
	user32.NewProc("GetWindowTextW").Call(foreground, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	return syscall.UTF16ToString(title[:]) == "FreeType 设置"
}
