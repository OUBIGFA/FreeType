package mascot

import (
	"math"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

var followHost *mascotHost
var candidateEvent = syscall.NewCallback(func(_ uintptr, event uint32, hwnd uintptr, object, child int32, thread, timestamp uint32) uintptr {
	if followHost == nil || object != 0 || child != 0 {
		return 0
	}
	var class [64]uint16
	procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if syscall.UTF16ToString(class[:]) != "FreeTypeCandidateWindow" && hwnd != followHost.candidate.Load() {
		return 0
	}
	if event == 0x8001 || event == 0x8003 {
		if followHost.candidate.Load() == hwnd {
			followHost.candidate.Store(0)
		}
	} else {
		followHost.candidate.Store(hwnd)
	}
	select {
	case followHost.placementChanged <- struct{}{}:
	default:
	}
	return 0
})

func (h *mascotHost) startFollowing(stop <-chan struct{}) func() {
	followHost = h
	h.placementChanged = make(chan struct{}, 1)
	var hooks []uintptr
	for _, event := range []uint32{0x8001, 0x8002, 0x8003, 0x800B} {
		hook, _, _ := user32.NewProc("SetWinEventHook").Call(uintptr(event), uintptr(event), 0, candidateEvent, 0, 0, 0)
		if hook != 0 {
			hooks = append(hooks, hook)
		}
	}
	name := syscall.StringToUTF16Ptr("FreeTypeCandidateWindow")
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(name)), 0)
	h.candidate.Store(hwnd)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-h.placementChanged:
				mygo.RunOnMain(h.applyPlacement)
			}
		}
	}()
	return func() {
		for _, hook := range hooks {
			user32.NewProc("UnhookWinEvent").Call(hook)
		}
		followHost = nil
	}
}

func (h *mascotHost) applyPlacement() {
	if h.win == nil || h.dragging.Load() || !h.rendererReady.Load() {
		return
	}
	settings := h.GetSettings()
	candidate := h.candidate.Load()
	visible, _, _ := procIsWindowVisible.Call(candidate)
	near := settings.DisplayMode != "resident" && visible != 0
	show := settings.Visible && (settings.DisplayMode != "candidate" || near)
	if near {
		cx, cy, cw, ch, ok := windowPhysicalRect(candidate)
		if ok {
			sx, sy, sw, sh, _ := monitorWorkAreaForWindow(candidate)
			oldX, oldY, width, height, _ := windowPhysicalRect(h.hwnd.Load())
			x, y := FollowPosition(PlacementRect{cx, cy, cw, ch}, PlacementRect{sx, sy, sw, sh}, width, height, settings, windowScaleFactor(candidate))
			if x < cx+cw && x+width > cx && y < cy+ch && y+height > cy {
				show = false
			}
			if x != oldX || y != oldY || !h.following.Load() {
				procSetWindowPos.Call(h.hwnd.Load(), candidate, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate)
			}
		}
	} else if h.following.Load() {
		h.placeInitialWindow(settings)
	}
	h.following.Store(near)
	if show != h.isVisible.Load() || show != h.win.IsVisible() {
		if show {
			h.win.ShowInactive()
			if near {
				procSetWindowPos.Call(h.hwnd.Load(), candidate, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate)
			}
		} else {
			h.win.Hide()
		}
		_ = evCatVisibility.Emit(h.win, show)
	}
	h.isVisible.Store(show)
}

func (h *mascotHost) saveDraggedPosition(x, y int) error {
	_, err := UpdateSettings(h.dataDir, func(next *Settings) {
		if !h.following.Load() {
			next.X, next.Y = &x, &y
			return
		}
		candidate := h.candidate.Load()
		cx, cy, cw, ch, ok := windowPhysicalRect(candidate)
		if !ok {
			return
		}
		sx, sy, sw, sh, _ := monitorWorkAreaForWindow(candidate)
		_, _, width, height, _ := windowPhysicalRect(h.hwnd.Load())
		base := *next
		base.FollowOffsetX, base.FollowOffsetY = 0, 0
		dpi := windowScaleFactor(candidate)
		bx, by := FollowPosition(PlacementRect{cx, cy, cw, ch}, PlacementRect{sx, sy, sw, sh}, width, height, base, dpi)
		next.FollowOffsetX, next.FollowOffsetY = int(math.Round(float64(x-bx)/dpi)), int(math.Round(float64(y-by)/dpi))
	})
	return err
}
