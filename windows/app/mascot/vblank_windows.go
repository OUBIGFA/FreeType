//go:build windows

package mascot

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdi32                               = windows.NewLazySystemDLL("gdi32.dll")
	procCreateDCW                       = gdi32.NewProc("CreateDCW")
	procDeleteDC                        = gdi32.NewProc("DeleteDC")
	procD3DKMTOpenAdapterFromHdc        = gdi32.NewProc("D3DKMTOpenAdapterFromHdc")
	procD3DKMTWaitForVerticalBlankEvent = gdi32.NewProc("D3DKMTWaitForVerticalBlankEvent")
	procD3DKMTCloseAdapter              = gdi32.NewProc("D3DKMTCloseAdapter")
)

// displayRefresh waits for the vertical blanks of the display showing a
// window. A move made right after one is composed in the next frame, so the
// following window moves once per refresh. A 16 ms window timer fired every
// other 15.6 ms system tick, 31 ms apart and out of step with the display.
// DwmFlush is no clock either: it returns at once while nothing else on the
// screen changes.
type displayRefresh struct {
	adapter, source uint32
}

func openDisplayRefresh(hwnd uintptr) *displayRefresh {
	monitor, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	var info struct {
		monitorInfo
		device [32]uint16
	}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return nil
	}
	dc, _, _ := procCreateDCW.Call(uintptr(unsafe.Pointer(&info.device[0])), uintptr(unsafe.Pointer(&info.device[0])), 0, 0)
	if dc == 0 {
		return nil
	}
	defer procDeleteDC.Call(dc)
	// D3DKMT_OPENADAPTERFROMHDC
	open := struct {
		dc                uintptr
		adapter           uint32
		luidLow, luidHigh uint32
		source            uint32
	}{dc: dc}
	if status, _, _ := procD3DKMTOpenAdapterFromHdc.Call(uintptr(unsafe.Pointer(&open))); status != 0 {
		return nil
	}
	return &displayRefresh{adapter: open.adapter, source: open.source}
}

// wait returns after the next vertical blank. Without a display adapter, as
// in some remote sessions, it sleeps for one 60 Hz refresh; Go's timers on
// Windows keep about a millisecond.
func (d *displayRefresh) wait() {
	if d != nil {
		// D3DKMT_WAITFORVERTICALBLANKEVENT: adapter, device (none), source.
		event := [3]uint32{d.adapter, 0, d.source}
		if status, _, _ := procD3DKMTWaitForVerticalBlankEvent.Call(uintptr(unsafe.Pointer(&event))); status == 0 {
			return
		}
	}
	time.Sleep(time.Second / 60)
}

func (d *displayRefresh) close() {
	if d != nil {
		adapter := d.adapter
		procD3DKMTCloseAdapter.Call(uintptr(unsafe.Pointer(&adapter)))
	}
}
