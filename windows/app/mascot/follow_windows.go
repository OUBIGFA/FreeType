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
	// A candidate shown before the hooks were installed sends no new event.
	h.applyPlacement()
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
		h.stopFollowMotion()
		h.cancelFollowDelay()
		for _, hook := range hooks {
			user32.NewProc("UnhookWinEvent").Call(hook)
		}
		followHost = nil
	}
}

func (h *mascotHost) applyPlacement() {
	if h.win == nil || h.win.IsDestroyed() || h.dragging.Load() || !h.rendererReady.Load() {
		return
	}
	settings := h.GetSettings()
	candidateOnly := settings.DisplayMode == "candidate"
	candidate := h.candidate.Load()
	if !hasCandidateContent(candidate) {
		candidate = visibleCandidateWindow(true)
		h.candidate.Store(candidate)
	}
	// Shader compilation can stall the first paint. Keep the window hidden
	// until the worker is ready, then position it against the current candidate.
	if h.native.worker == nil && !h.isVisible.Load() && !h.screenLocked && settings.Visible && (!candidateOnly || candidate != 0) {
		h.native.ensureWorker()
		candidate = visibleCandidateWindow(true)
		h.candidate.Store(candidate)
		if candidateOnly && candidate == 0 {
			h.native.SetVisible(false, time.Now())
		}
	}
	near := settings.Visible && settings.DisplayMode != "resident" && candidate != 0
	if near {
		h.cancelFollowDelay()
		h.updateFollowAnchor(candidate)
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
	show := settings.Visible && (!candidateOnly || near)
	if near && candidate != 0 {
		_, _, width, height, _ := windowPhysicalRect(h.hwnd.Load())
		x, y := FollowPosition(h.followAnchor, h.followWork, width, height, settings, h.followDPI)
		if !h.isVisible.Load() || !h.following.Load() {
			h.stopFollowMotion()
			procSetWindowPos.Call(h.hwnd.Load(), 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate|0x0004)
		} else {
			h.setFollowTarget(x, y)
		}
	} else {
		h.stopFollowMotion()
		if !near && h.following.Load() {
			h.placeInitialWindow(settings)
		}
	}
	h.following.Store(near)
	if show != h.isVisible.Load() || show != h.win.IsVisible() {
		if show {
			h.win.ShowInactive()
		} else {
			h.win.Hide()
		}
		h.native.SetVisible(show && !h.screenLocked, time.Now())
	}
	h.isVisible.Store(show)
	if show {
		keepBelowCandidate(h.hwnd.Load())
	}
}

func (h *mascotHost) setFollowTarget(x, y int) {
	currentX, currentY, _, _, _ := windowPhysicalRect(h.hwnd.Load())
	if !h.followMoving {
		h.followMotion = followMotion{x: float64(currentX), y: float64(currentY), targetX: float64(currentX), targetY: float64(currentY)}
	}
	if math.Hypot(float64(x)-h.followMotion.targetX, float64(y)-h.followMotion.targetY) < 2*h.followDPI {
		return
	}
	h.followMotion.targetX, h.followMotion.targetY = float64(x), float64(y)
	if !h.followMoving {
		h.followLastFrame = time.Now()
		h.followMoving = true
		h.followGeneration++
		go h.paceFollowMotion(h.followGeneration, h.hwnd.Load())
	}
}

// paceFollowMotion steps the motion once per display refresh until it stops.
// Each step runs on the main thread, which the render worker keeps free.
func (h *mascotHost) paceFollowMotion(generation uint64, hwnd uintptr) {
	refresh := openDisplayRefresh(hwnd)
	defer refresh.close()
	for {
		refresh.wait()
		moving := false
		mygo.RunOnMain(func() {
			if h.followMoving && h.followGeneration == generation {
				h.advanceFollowMotion()
				moving = h.followMoving && h.followGeneration == generation
			}
		})
		if !moving {
			return
		}
	}
}

func (h *mascotHost) advanceFollowMotion() {
	if !h.followMoving {
		return
	}
	if h.dragging.Load() || !h.isVisible.Load() || !hasCandidateContent(h.candidate.Load()) {
		h.stopFollowMotion()
		return
	}
	now := time.Now()
	x, y, done := h.followMotion.advance(now.Sub(h.followLastFrame), h.followDPI)
	h.followLastFrame = now
	currentX, currentY, _, _, _ := windowPhysicalRect(h.hwnd.Load())
	if currentX != x || currentY != y {
		procSetWindowPos.Call(h.hwnd.Load(), 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate|0x0004)
	}
	if done {
		h.stopFollowMotion()
	}
}

func (h *mascotHost) stopFollowMotion() { h.followMoving = false }

func (h *mascotHost) cancelFollowDelay() {
	if h.followTimer != nil {
		h.followTimer.Stop()
		h.followTimer = nil
	}
	h.followHiddenAt = time.Time{}
	h.followDeadline = time.Time{}
}

func (h *mascotHost) saveDraggedPosition(x, y int) error {
	if candidate := h.candidate.Load(); h.following.Load() && hasCandidateContent(candidate) {
		h.updateFollowAnchor(candidate)
	}
	_, err := UpdateSettings(h.dataDir, func(next *Settings) {
		if !h.following.Load() {
			padding := int(math.Round(float64(OutlinePadding(next.OutlineWidth)) * windowScaleFactor(h.hwnd.Load())))
			contentX, contentY := x+padding, y+padding
			next.X, next.Y = &contentX, &contentY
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

func (h *mascotHost) updateFollowAnchor(candidate uintptr) {
	cx, cy, cw, ch, _ := windowPhysicalRect(candidate)
	sx, sy, sw, sh, _ := monitorWorkAreaForWindow(candidate)
	h.followAnchor = PlacementRect{cx, cy, cw, ch}
	h.followWork = PlacementRect{sx, sy, sw, sh}
	h.followDPI = windowScaleFactor(candidate)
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
