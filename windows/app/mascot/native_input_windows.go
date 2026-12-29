package mascot

import (
	"syscall"
	"time"
	"unsafe"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// DisableFocus keeps the keyboard in the editor. Handle desktop gestures
// synchronously so capture, drag and right-button release still work even
// when a whole click falls between two animation frames. The preview uses
// mygo's regular input handling.
var nativeInputHosts = map[uintptr]*mascotHost{}
var nativeInputCallback uintptr

func init() { nativeInputCallback = syscall.NewCallback(nativeInputMessage) }

func nativeInputMessage(hwnd uintptr, message uint32, wp, lp, id, data uintptr) uintptr {
	h := nativeInputHosts[hwnd]
	if h != nil && h.native != nil && !h.native.IsDestroyed() {
		view := h.native
		switch message {
		case 0x0201, 0x0203: // primary press / double press
			scale := windowScaleFactor(h.hwnd.Load())
			x, y := float32(int16(lp&0xffff))/float32(scale), float32(int16((lp>>16)&0xffff))/float32(scale)
			if view.Scene.settings.Appearance == "7paws" && view.headHit(x, y) {
				side := -1.
				if x < view.content.X+view.content.W/2 {
					side = 1
				}
				user32.NewProc("SetCapture").Call(hwnd)
				view.Scene.Pet(true, side, time.Now())
				view.dirty = true
				ui.Invalidate(h.win)
			} else {
				h.StartDrag()
			}
			return 0
		case 0x0202, 0x0215: // release or capture loss
			if view.Scene.pet {
				view.Scene.Pet(false, 0, time.Now())
				view.dirty = true
				ui.Invalidate(h.win)
			}
			if message == 0x0202 {
				procReleaseCapture.Call()
			}
			return 0
		case 0x0204, 0x0206, 0x0207, 0x0208, 0x0209: // secondary/middle presses do not take focus
			return 0
		case 0x0205:
			h.HandleRightClick()
			return 0
		case 0x0245, 0x0246, 0x0247: // let Windows synthesize the same mouse actions for pen/touch
			result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wp, lp)
			return result
		}
	}
	if message == 0x0082 {
		delete(nativeInputHosts, hwnd)
		removeSubclass.Call(hwnd, nativeInputCallback, id)
	}
	result, _, _ := defSubclass.Call(hwnd, uintptr(message), wp, lp)
	return result
}

func (h *mascotHost) attachNativeInput() {
	name, _ := syscall.UTF16PtrFromString("MyGoSurface")
	child, _, _ := user32.NewProc("FindWindowExW").Call(h.hwnd.Load(), 0, uintptr(unsafe.Pointer(name)), 0)
	if child != 0 {
		nativeInputHosts[child] = h
		setSubclass.Call(child, nativeInputCallback, 2, 0)
	}
}
