package mascot

import (
	"math"
	"syscall"
	"time"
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
	for _, event := range []uint32{0x8001, 0x8002, 0x8003, 0x800A, 0x800B} {
		hook, _, _ := user32.NewProc("SetWinEventHook").Call(uintptr(event), uintptr(event), 0, candidateEvent, 0, 0, 0)
		if hook != 0 {
			hooks = append(hooks, hook)
		}
	}
	h.candidate.Store(visibleCandidateWindow(true))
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
		h.cancelFollowDelay()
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
	if !hasCandidateContent(candidate) {
		candidate = visibleCandidateWindow(true)
		h.candidate.Store(candidate)
	}
	near := settings.Visible && settings.DisplayMode != "resident" && candidate != 0
	if near {
		h.cancelFollowDelay()
		if !h.following.Load() {
			cx, cy, cw, ch, _ := windowPhysicalRect(candidate)
			sx, sy, sw, sh, _ := monitorWorkAreaForWindow(candidate)
			h.followAnchor = PlacementRect{cx, cy, cw, ch}
			h.followWork = PlacementRect{sx, sy, sw, sh}
			h.followDPI = windowScaleFactor(candidate)
		}
	} else if h.following.Load() && settings.Visible && settings.DisplayMode != "resident" {
		if h.followHiddenAt.IsZero() {
			h.followHiddenAt = time.Now()
		}
		deadline := h.followHiddenAt.Add(time.Duration(settings.FollowDelayMS) * time.Millisecond)
		if time.Until(deadline) > 0 {
			near = true
			if deadline != h.followDeadline {
				if h.followTimer != nil {
					h.followTimer.Stop()
				}
				h.followDeadline = deadline
				h.followTimer = time.AfterFunc(time.Until(deadline), func() { mygo.RunOnMain(h.applyPlacement) })
			}
		}
	}
	if !near {
		h.cancelFollowDelay()
	}
	show := settings.Visible && (settings.DisplayMode != "candidate" || near)
	if near {
		oldX, oldY, width, height, _ := windowPhysicalRect(h.hwnd.Load())
		x, y := FollowPosition(h.followAnchor, h.followWork, width, height, settings, h.followDPI)
		if x != oldX || y != oldY {
			procSetWindowPos.Call(h.hwnd.Load(), 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate|0x0004)
		}
	} else if h.following.Load() {
		h.placeInitialWindow(settings)
	}
	h.following.Store(near)
	if show != h.isVisible.Load() || show != h.win.IsVisible() {
		if show {
			h.win.ShowInactive()
		} else {
			h.win.Hide()
		}
		_ = evCatVisibility.Emit(h.win, show)
	}
	h.isVisible.Store(show)
	if show {
		keepBelowCandidate(h.hwnd.Load())
	}
}

func (h *mascotHost) cancelFollowDelay() {
	if h.followTimer != nil {
		h.followTimer.Stop()
		h.followTimer = nil
	}
	h.followHiddenAt = time.Time{}
	h.followDeadline = time.Time{}
}

func (h *mascotHost) saveDraggedPosition(x, y int) error {
	_, err := UpdateSettings(h.dataDir, func(next *Settings) {
		if !h.following.Load() {
			next.X, next.Y = &x, &y
			return
		}
		_, _, width, height, _ := windowPhysicalRect(h.hwnd.Load())
		base := *next
		base.FollowOffsetX, base.FollowOffsetY = 0, 0
		bx, by := FollowPosition(h.followAnchor, h.followWork, width, height, base, h.followDPI)
		next.FollowOffsetX, next.FollowOffsetY = int(math.Round(float64(x-bx)/h.followDPI)), int(math.Round(float64(y-by)/h.followDPI))
	})
	return err
}

var candidateContentProperty = syscall.StringToUTF16Ptr("FreeTypeCandidateContent")

func hasCandidateContent(hwnd uintptr) bool {
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if visible == 0 {
		return false
	}
	content, _, _ := user32.NewProc("GetPropW").Call(hwnd, uintptr(unsafe.Pointer(candidateContentProperty)))
	_, _, width, height, ok := windowPhysicalRect(hwnd)
	return content != 0 && ok && width > 1 && height > 1
}

func visibleCandidateWindow(contentOnly bool) uintptr {
	class := syscall.StringToUTF16Ptr("FreeTypeCandidateWindow")
	var hwnd uintptr
	for {
		hwnd, _, _ = user32.NewProc("FindWindowExW").Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0
		}
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		if visible != 0 && (!contentOnly || hasCandidateContent(hwnd)) {
			return hwnd
		}
	}
}

func keepBelowCandidate(hwnd uintptr) {
	if !isTopmost(hwnd) {
		return
	}
	if candidate := visibleCandidateWindow(false); candidate != 0 && windowPrecedes(hwnd, candidate) {
		procSetWindowPos.Call(hwnd, candidate, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate)
	}
}
