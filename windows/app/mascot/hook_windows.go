//go:build windows

package mascot

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmInput      = 0x00FF
	wmQuit       = 0x0012
	rimTypeMouse = 0
	rimTypeKbd   = 1

	ridevInputSink = 0x00000100
	ridInput       = 0x10000003

	riKeyBreak = 0x0001
	riKeyE0    = 0x0002

	riMouseLeftDown   = 0x0001
	riMouseLeftUp     = 0x0002
	riMouseRightDown  = 0x0004
	riMouseRightUp    = 0x0008
	riMouseMiddleDown = 0x0010
	riMouseMiddleUp   = 0x0020
	riMouseWheel      = 0x0400

	vkMenu = 0x12
)

var (
	user32                      = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW        = user32.NewProc("RegisterClassExW")
	procCreateWindowExW         = user32.NewProc("CreateWindowExW")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procDefWindowProcW          = user32.NewProc("DefWindowProcW")
	procGetMessageW             = user32.NewProc("GetMessageW")
	procTranslateMessage        = user32.NewProc("TranslateMessage")
	procDispatchMessageW        = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW      = user32.NewProc("PostThreadMessageW")
	procRegisterRawInputDevices = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = user32.NewProc("GetRawInputData")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procGetAsyncKeyState        = user32.NewProc("GetAsyncKeyState")
	procGetWindowRect           = user32.NewProc("GetWindowRect")
	procSetWindowPos            = user32.NewProc("SetWindowPos")
	procShowWindow              = user32.NewProc("ShowWindow")
	procIsWindowVisible         = user32.NewProc("IsWindowVisible")
	procIsIconic                = user32.NewProc("IsIconic")
	procGetForegroundWindow     = user32.NewProc("GetForegroundWindow")
	procGetWindowLongPtrW       = user32.NewProc("GetWindowLongPtrW")
	procGetClassNameW           = user32.NewProc("GetClassNameW")
	procEnumWindows             = user32.NewProc("EnumWindows")
	procReleaseCapture          = user32.NewProc("ReleaseCapture")
	procSendMessageW            = user32.NewProc("SendMessageW")
	procMonitorFromWindow       = user32.NewProc("MonitorFromWindow")
	procMonitorFromPoint        = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW         = user32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow         = user32.NewProc("GetDpiForWindow")
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW        = kernel32.NewProc("GetModuleHandleW")
	procCreateEventW            = kernel32.NewProc("CreateEventW")
	procOpenEventW              = kernel32.NewProc("OpenEventW")
	procSetEvent                = kernel32.NewProc("SetEvent")
	procResetEvent              = kernel32.NewProc("ResetEvent")
	procCreateMutexW            = kernel32.NewProc("CreateMutexW")
	shell32                     = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW           = shell32.NewProc("ShellExecuteW")
)

// CatInput is a bounded decorative input event consumed by the native scene.
type CatInput struct {
	Kind   string  `json:"kind"`
	Code   string  `json:"code,omitempty"`
	Repeat bool    `json:"repeat,omitempty"`
	Button string  `json:"button,omitempty"`
	NX     float64 `json:"nx"`
	NY     float64 `json:"ny"`
	Delta  int     `json:"delta,omitempty"`
	Side   string  `json:"side,omitempty"`
}

type rawInputDevice struct {
	UsagePage uint16
	Usage     uint16
	Flags     uint32
	Target    uintptr
}

type rawInputHeader struct {
	Type   uint32
	Size   uint32
	Device uintptr
	WParam uintptr
}

type rawMouse struct {
	Flags            uint16
	_                uint16
	ButtonFlags      uint16
	ButtonData       uint16
	RawButtons       uint32
	LastX            int32
	LastY            int32
	ExtraInformation uint32
}

type rawKeyboard struct {
	MakeCode         uint16
	Flags            uint16
	Reserved         uint16
	VKey             uint16
	Message          uint32
	ExtraInformation uint32
}

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

// IsAltPressed reports whether either Alt key is currently held down.
func IsAltPressed() bool {
	r, _, _ := procGetAsyncKeyState.Call(vkMenu)
	return (uint16(r) & 0x8000) != 0
}

// RawInputListener observes global keyboard and mouse events passively via Windows Raw Input
// (RIDEV_INPUTSINK). Because it never enters the synchronous WH_KEYBOARD_LL/WH_MOUSE_LL hook chain,
// it cannot delay typing or mouse input even if the mascot process is busy.
type RawInputListener struct {
	emit       func(CatInput)
	isPrivacy  func() bool
	isActive   func() bool
	windowRect func() (x, y, w, h int, ok bool)

	mu            sync.Mutex
	threadID      uint32
	stopped       atomic.Bool
	done          chan struct{}
	ready         chan error
	pressed       map[string]bool
	lastMouseEmit time.Time
	lastWheelEmit time.Time
	hasLastMouse  bool
	lastMouseX    int32
	lastMouseY    int32
	rawBuf        []byte
}

var (
	activeSinkMu sync.Mutex
	activeSink   *RawInputListener
	sinkClassReg sync.Once
	sinkWndProc  = syscall.NewCallback(rawInputWndProc)
)

const rawInputClassName = "FreeTypeMascotRawInputSink"

func StartRawInputListener(
	emit func(CatInput),
	isPrivacy func() bool,
	isActive func() bool,
	windowRect func() (x, y, w, h int, ok bool),
) *RawInputListener {
	l := &RawInputListener{
		emit:       emit,
		isPrivacy:  isPrivacy,
		isActive:   isActive,
		windowRect: windowRect,
		done:       make(chan struct{}),
		ready:      make(chan error, 1),
		rawBuf:     make([]byte, 128),
		pressed:    make(map[string]bool),
	}
	go l.run()
	return l
}

func (l *RawInputListener) Stop() {
	if !l.stopped.CompareAndSwap(false, true) {
		return
	}
	l.mu.Lock()
	tid := l.threadID
	l.mu.Unlock()
	if tid != 0 {
		procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	}
	select {
	case <-l.done:
	case <-time.After(2 * time.Second):
	}
}

func (l *RawInputListener) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(l.done)

	tid := windows.GetCurrentThreadId()
	l.mu.Lock()
	l.threadID = tid
	l.mu.Unlock()
	if l.stopped.Load() {
		return
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(rawInputClassName)
	sinkClassReg.Do(func() {
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:   sinkWndProc,
			Instance:  hInstance,
			ClassName: className,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	activeSinkMu.Lock()
	activeSink = l
	activeSinkMu.Unlock()
	defer func() {
		activeSinkMu.Lock()
		if activeSink == l {
			activeSink = nil
		}
		activeSinkMu.Unlock()
	}()

	const hwndMessage = ^uintptr(2) // (HWND)-3
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		0,
		0, 0, 0, 0,
		hwndMessage,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		l.ready <- fmt.Errorf("无法创建宠物输入监听窗口")
		return
	}
	defer procDestroyWindow.Call(hwnd)

	devices := [2]rawInputDevice{
		{UsagePage: 0x01, Usage: 0x06, Flags: ridevInputSink, Target: hwnd}, // Keyboard
		{UsagePage: 0x01, Usage: 0x02, Flags: ridevInputSink, Target: hwnd}, // Mouse
	}
	registered, _, registrationError := procRegisterRawInputDevices.Call(
		uintptr(unsafe.Pointer(&devices[0])),
		uintptr(len(devices)),
		unsafe.Sizeof(devices[0]),
	)
	if registered == 0 {
		l.ready <- fmt.Errorf("注册宠物输入监听失败：%v", registrationError)
		return
	}
	l.ready <- nil

	var msg winMsg
	for !l.stopped.Load() {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func rawInputWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmInput {
		activeSinkMu.Lock()
		sink := activeSink
		activeSinkMu.Unlock()
		if sink != nil {
			sink.handleRawInput(lParam)
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (l *RawInputListener) handleRawInput(hRawInput uintptr) {
	if l.isActive != nil && !l.isActive() {
		clear(l.pressed)
		return
	}
	var size uint32
	headerSize := uint32(unsafe.Sizeof(rawInputHeader{}))
	procGetRawInputData.Call(hRawInput, ridInput, 0, uintptr(unsafe.Pointer(&size)), uintptr(headerSize))
	if size == 0 || size > 4096 {
		return
	}
	if uint32(len(l.rawBuf)) < size {
		l.rawBuf = make([]byte, size)
	}
	copied, _, _ := procGetRawInputData.Call(
		hRawInput,
		ridInput,
		uintptr(unsafe.Pointer(&l.rawBuf[0])),
		uintptr(unsafe.Pointer(&size)),
		uintptr(headerSize),
	)
	if uint32(copied) == ^uint32(0) || copied < uintptr(headerSize) {
		return
	}

	header := (*rawInputHeader)(unsafe.Pointer(&l.rawBuf[0]))
	switch header.Type {
	case rimTypeKbd:
		if copied < uintptr(headerSize)+unsafe.Sizeof(rawKeyboard{}) {
			return
		}
		kb := (*rawKeyboard)(unsafe.Pointer(&l.rawBuf[headerSize]))
		l.handleKeyboard(kb)
	case rimTypeMouse:
		if copied < uintptr(headerSize)+unsafe.Sizeof(rawMouse{}) {
			return
		}
		mouse := (*rawMouse)(unsafe.Pointer(&l.rawBuf[headerSize]))
		l.handleMouse(mouse)
	}
}

func (l *RawInputListener) handleKeyboard(kb *rawKeyboard) {
	if kb.VKey == 0xFF {
		return
	}
	vk := uint32(kb.VKey)
	scan := uint32(kb.MakeCode)
	extended := (kb.Flags & riKeyE0) != 0
	isUp := (kb.Flags & riKeyBreak) != 0
	privacy := l.isPrivacy != nil && l.isPrivacy()
	code := CodeForWindows(vk, scan, extended)

	if isUp {
		delete(l.pressed, code)
		if !privacy {
			l.emit(CatInput{Kind: "keyUp", Code: code})
		}
		return
	}

	repeat := l.pressed[code]
	l.pressed[code] = true
	if privacy {
		if !repeat && code != "Unidentified" {
			side := "Right"
			if IsLeftHand(code) {
				side = "Left"
			}
			l.emit(CatInput{Kind: "privacyTap", Side: side})
		}
		return
	}
	l.emit(CatInput{Kind: "keyDown", Code: code, Repeat: repeat})
}

func (l *RawInputListener) handleMouse(mouse *rawMouse) {
	flags := mouse.ButtonFlags
	if flags&riMouseLeftDown != 0 {
		l.emit(CatInput{Kind: "mouseDown", Button: "left"})
	}
	if flags&riMouseLeftUp != 0 {
		l.emit(CatInput{Kind: "mouseUp", Button: "left"})
	}
	if flags&riMouseRightDown != 0 {
		l.emit(CatInput{Kind: "mouseDown", Button: "right"})
	}
	if flags&riMouseRightUp != 0 {
		l.emit(CatInput{Kind: "mouseUp", Button: "right"})
	}
	if flags&riMouseMiddleDown != 0 {
		l.emit(CatInput{Kind: "mouseDown", Button: "middle"})
	}
	if flags&riMouseMiddleUp != 0 {
		l.emit(CatInput{Kind: "mouseUp", Button: "middle"})
	}
	if flags&riMouseWheel != 0 {
		delta := int(int16(mouse.ButtonData))
		if delta != 0 {
			now := time.Now()
			if now.Sub(l.lastWheelEmit) >= 24*time.Millisecond {
				l.lastWheelEmit = now
				l.emit(CatInput{Kind: "mouseWheel", Delta: delta})
			}
		}
	}
	if mouse.LastX != 0 || mouse.LastY != 0 {
		var pt winPoint
		if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
			return
		}
		if l.hasLastMouse && abs32(pt.X-l.lastMouseX) <= 1 && abs32(pt.Y-l.lastMouseY) <= 1 {
			return
		}
		now := time.Now()
		if now.Sub(l.lastMouseEmit) < 33*time.Millisecond {
			return
		}
		l.lastMouseEmit = now
		l.hasLastMouse = true
		l.lastMouseX, l.lastMouseY = pt.X, pt.Y
		nx, ny := 0.5, 0.5
		if l.windowRect != nil {
			if px, py, pw, ph, ok := l.windowRect(); ok && pw > 0 && ph > 0 {
				nx = float64(int(pt.X)-px) / float64(pw)
				ny = float64(int(pt.Y)-py) / float64(ph)
			}
		}
		l.emit(CatInput{Kind: "mouseMoved", NX: nx, NY: ny})
	}
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}
