//go:build windows

package mascot

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	gwlExStyle    = ^uintptr(19) // -20
	wsExTopmost   = 0x00000008
	hwndTopmost   = ^uintptr(0) // (HWND)-1
	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	swShowNoAct   = 4

	wmNCLButtonDown = 0x00A1
	htCaption       = 2

	monitorDefaultToNearest = 2
	monitorDefaultToPrimary = 1
)

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

// IsElevated reports whether the current process token is elevated (Administrator).
func IsElevated() bool {
	var token windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token)
	if err != nil {
		return false
	}
	defer token.Close()
	var elevation uint32
	var outLen uint32
	err = windows.GetTokenInformation(token, windows.TokenElevation, (*byte)(unsafe.Pointer(&elevation)), uint32(unsafe.Sizeof(elevation)), &outLen)
	return err == nil && elevation != 0
}

// WaitForProcessExit waits up to timeout for process pid to terminate.
func WaitForProcessExit(pid uint32, timeout time.Duration) {
	if pid == 0 {
		return
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil || handle == 0 {
		return
	}
	defer windows.CloseHandle(handle)
	ms := uint32(timeout.Milliseconds())
	if ms == 0 {
		ms = 5000
	}
	_, _ = windows.WaitForSingleObject(handle, ms)
}

// LaunchElevated invokes ShellExecuteW("runas", exe, args) to start an elevated mascot process.
func LaunchElevated(exePath string, args []string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exePath)
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = syscall.EscapeArg(arg)
	}
	params, _ := syscall.UTF16PtrFromString(strings.Join(quoted, " "))
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("管理员授权已取消或启动失败（错误码 %d）", ret)
	}
	return nil
}

func isTopmost(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	return style&wsExTopmost != 0
}

func isIconic(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsIconic.Call(hwnd)
	return r != 0
}

func restoreIfMinimized(hwnd uintptr) bool {
	if hwnd == 0 || !isIconic(hwnd) {
		return false
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return false
	}
	procShowWindow.Call(hwnd, swShowNoAct)
	return !isIconic(hwnd)
}

func reassertTopmost(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func isIgnoredShellWindow(hwnd uintptr) bool {
	var buf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return false
	}
	switch syscall.UTF16ToString(buf[:n]) {
	case "Shell_TrayWnd",
		"Shell_SecondaryTrayWnd",
		"Progman",
		"WorkerW",
		"Windows.UI.Core.CoreWindow",
		"XamlExplorerHostIslandWindow",
		"MultitaskingViewFrame",
		"TaskListThumbnailWnd":
		return true
	default:
		return false
	}
}

func rectsOverlap(a, b uintptr) bool {
	var ra, rb winRect
	okA, _, _ := procGetWindowRect.Call(a, uintptr(unsafe.Pointer(&ra)))
	okB, _, _ := procGetWindowRect.Call(b, uintptr(unsafe.Pointer(&rb)))
	if okA == 0 || okB == 0 {
		return true
	}
	return ra.Left < rb.Right && ra.Right > rb.Left && ra.Top < rb.Bottom && ra.Bottom > rb.Top
}

type orderCheck struct {
	candidate      uintptr
	target         uintptr
	candidateAbove bool
}

var (
	enumOrderMu    sync.Mutex
	enumOrderState orderCheck
	enumOrderProc  = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if hwnd == enumOrderState.candidate {
			enumOrderState.candidateAbove = true
			return 0
		}
		if hwnd == enumOrderState.target {
			return 0
		}
		return 1
	})
)

func windowIsAbove(candidate, target uintptr) bool {
	if candidate == 0 || target == 0 || candidate == target {
		return false
	}
	if isIgnoredShellWindow(candidate) || !rectsOverlap(candidate, target) {
		return false
	}
	return windowPrecedes(candidate, target)
}

func windowPrecedes(candidate, target uintptr) bool {
	enumOrderMu.Lock()
	defer enumOrderMu.Unlock()
	enumOrderState = orderCheck{candidate: candidate, target: target}
	procEnumWindows.Call(enumOrderProc, 0)
	return enumOrderState.candidateAbove
}

func windowPhysicalRect(hwnd uintptr) (x, y, w, h int, ok bool) {
	if hwnd == 0 {
		return 0, 0, 0, 0, false
	}
	var r winRect
	ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ret == 0 {
		return 0, 0, 0, 0, false
	}
	return int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top), true
}

func windowScaleFactor(hwnd uintptr) float64 {
	if hwnd == 0 {
		return 1.0
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 1.0
	}
	return float64(dpi) / 96.0
}

func monitorWorkAreaForWindow(hwnd uintptr) (x, y, w, h int, ok bool) {
	var mon uintptr
	if hwnd != 0 {
		mon, _, _ = procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	}
	if mon == 0 {
		var zero winPoint
		mon, _, _ = procMonitorFromPoint.Call(*(*uintptr)(unsafe.Pointer(&zero)), monitorDefaultToPrimary)
	}
	if mon == 0 {
		return 0, 0, 1920, 1080, false
	}
	info := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	ret, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	if ret == 0 {
		return 0, 0, 1920, 1080, false
	}
	return int(info.Work.Left), int(info.Work.Top), int(info.Work.Right - info.Work.Left), int(info.Work.Bottom - info.Work.Top), true
}

func primaryMonitorArea() (x, y, w, h int) {
	var zero winPoint
	mon, _, _ := procMonitorFromPoint.Call(*(*uintptr)(unsafe.Pointer(&zero)), monitorDefaultToPrimary)
	if mon == 0 {
		return 0, 0, 1920, 1080
	}
	info := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	ret, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	if ret == 0 {
		return 0, 0, 1920, 1080
	}
	return int(info.Monitor.Left), int(info.Monitor.Top), int(info.Monitor.Right - info.Monitor.Left), int(info.Monitor.Bottom - info.Monitor.Top)
}
