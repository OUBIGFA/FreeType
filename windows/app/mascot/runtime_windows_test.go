package mascot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"golang.org/x/sys/windows"
)

func TestMain(m *testing.M) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		os.Exit(m.Run())
	}
	testHost = newMascotHost(os.Getenv("APPDATA"))
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() {
		testHost.createMainWindow()
		onFrame := testHost.native.OnFrame
		testHost.native.OnFrame = func() {
			hiddenAtFirstFrame = !testHost.win.IsVisible()
			testHost.native.OnFrame = onFrame
			onFrame()
		}
		go func() {
			code = m.Run()
			mygo.RunOnMain(func() { testHost.native.Destroy(); testHost.win.Destroy() })
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

var testHost *mascotHost
var hiddenAtFirstFrame bool

func waitNative(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		ok := false
		mygo.RunOnMain(func() { ok = ready() })
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("native mascot did not reach the expected state")
}

func TestMascotRealRendererOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestMascotRealRendererOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	waitNative(t, func() bool { return testHost.native.Frames > 0 && testHost.win.IsVisible() })
	if !hiddenAtFirstFrame {
		t.Fatal("the mascot must draw its first frame while hidden")
	}
	testNativePetKeepsKeyboardFocus(t)
	testHost.deliverInput(CatInput{Kind: "keyDown", Code: "KeyA"})
	waitNative(t, func() bool {
		return len(testHost.native.Scene.labels) > 0 && testHost.native.Scene.labels[0].text == "A" && testHost.native.Scene.now-testHost.native.Scene.labels[0].born > 100
	})
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		data, err := testHost.win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "typing.png"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	testHost.deliverInput(CatInput{Kind: "keyUp", Code: "KeyA"})
	mygo.RunOnMain(func() {
		settings := testHost.GetSettings()
		settings.PrivacyMode = true
		testHost.native.Apply(settings, nil)
		testHost.native.Action("typing", time.Now())
		ui.Invalidate(testHost.win)
	})
	if _, err := testHost.win.CapturePage(); err != nil {
		t.Fatal(err)
	}
	mygo.RunOnMain(func() {
		if len(testHost.native.Scene.labels) != 0 {
			t.Error("privacy mode exposed a key label")
		}
		testHost.native.Action("sleep", time.Now())
		ui.Invalidate(testHost.win)
	})
	waitNative(t, func() bool { return testHost.native.Scene.State() == "sleeping" })
	time.Sleep(time.Second)
	// The resident window shares the preview's pacing but also updates its
	// mouse region on every frame. Measure its real cadence while waking from
	// a settled sleep and during an idle action.
	for _, action := range []string{"wake", "groom"} {
		var frames []time.Time
		mygo.RunOnMain(func() {
			hitRegions := testHost.native.OnFrame
			testHost.native.OnFrame = func() { hitRegions(); frames = append(frames, time.Now()) }
			testHost.native.Action(action, time.Now())
			ui.Invalidate(testHost.win)
		})
		time.Sleep(600 * time.Millisecond)
		mygo.RunOnMain(func() {
			testHost.native.OnFrame = func() { testHost.SetHitRegions(testHost.native.Scene.regions[:]) }
			desktoptest.CheckSmoothFrames(t, action+" resident window", frames, 500*time.Millisecond, 12, 80*time.Millisecond)
		})
	}
	// Repeated frame regions are skipped; lock changes must still reach the window.
	mygo.RunOnMain(func() {
		setLocked := func(locked bool) {
			testHost.mu.Lock()
			testHost.settings.ClickThroughLocked = locked
			testHost.mu.Unlock()
			testHost.applyInputRegionsLocked()
			testHost.applyInputRegionsLocked()
		}
		setLocked(true)
		locked := testHost.win.IgnoresMouseEvents()
		setLocked(false)
		if !locked || testHost.win.IgnoresMouseEvents() {
			t.Errorf("click-through lock did not follow settings: locked %v, unlocked ignores %v", locked, testHost.win.IgnoresMouseEvents())
		}
	})
	var previous []byte
	for _, layout := range []string{"65", "98", "104"} {
		for _, coat := range BuiltinCoats {
			mygo.RunOnMain(func() {
				settings := DefaultSettings()
				settings.KeyboardLayout = layout
				settings.Coat = coat.ID
				testHost.native.Apply(settings, nil)
				ui.Invalidate(testHost.win)
			})
			frame, err := testHost.win.CapturePage()
			if err != nil {
				t.Fatal(err)
			}
			if len(frame) < 500 || bytes.Equal(frame, previous) {
				t.Fatalf("%s/%s did not change the displayed coat", layout, coat.ID)
			}
			previous = frame
		}
	}
	result, _, _ := procSendMessageW.Call(testHost.hwnd.Load(), 0x0021, 0, 1)
	if result != 3 {
		t.Errorf("mouse activation = %d, want MA_NOACTIVATE", result)
	}
	mygo.RunOnMain(func() {
		testHost.native.Apply(DefaultSettings(), nil)
		testHost.native.SetVisible(false, time.Now())
		testHost.native.Input(CatInput{Kind: "keyDown", Code: "KeyB"}, time.Now())
		testHost.native.SetVisible(true, time.Now())
		ui.Invalidate(testHost.win)
	})
	waitNative(t, func() bool {
		for _, label := range testHost.native.Scene.labels {
			if label.text == "B" {
				return true
			}
		}
		return false
	})
	testScreenLockPausesDrawing(t)
	original := testHost.native
	testFollowingWindow(t)
	if original != testHost.native {
		t.Fatal("candidate following rebuilt the renderer")
	}
	testResidentRightClickOnPrivateDesktop(t)
	testOutlineDisplayArea(t)
	resources := desktoptest.ProcessResources(t, uint32(os.Getpid()))
	if resources.Processes != 1 {
		t.Errorf("native mascot must not launch browser subprocesses; got %d processes", resources.Processes)
	}
}

// A locked session draws no frames and keeps no drawing worker, even while
// the pose is busy; unlocking draws again with the same renderer.
func testScreenLockPausesDrawing(t *testing.T) {
	t.Helper()
	var view *NativeView
	var frames uint64
	mygo.RunOnMain(func() {
		view = testHost.native
		if !testHost.isVisible.Load() {
			t.Fatal("the lock fixture needs a shown pet")
		}
		view.Action("typing", time.Now())
		testHost.setScreenLocked(true)
		frames = view.Frames
	})
	time.Sleep(400 * time.Millisecond)
	mygo.RunOnMain(func() {
		if view.Frames != frames || view.worker != nil {
			t.Errorf("a locked session kept drawing: %d frames, worker %v", view.Frames-frames, view.worker != nil)
		}
		testHost.setScreenLocked(false)
	})
	waitNative(t, func() bool { return testHost.native == view && view.Frames > frames })
}

func testNativePetKeepsKeyboardFocus(t *testing.T) {
	t.Helper()
	var edit, child, position, before, after uintptr
	mygo.RunOnMain(func() {
		class, _ := syscall.UTF16PtrFromString("EDIT")
		edit, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0x90000000, 20, 20, 180, 80, 0, 0, 0, 0)
		if edit == 0 {
			t.Error("could not create private focus fixture")
			return
		}
		user32.NewProc("SetFocus").Call(edit)
		before, _, _ = user32.NewProc("GetFocus").Call()
		surfaceClass, _ := syscall.UTF16PtrFromString("MyGoSurface")
		child, _, _ = user32.NewProc("FindWindowExW").Call(testHost.hwnd.Load(), 0, uintptr(unsafe.Pointer(surfaceClass)), 0)
		var className [128]uint16
		procGetClassNameW.Call(child, uintptr(unsafe.Pointer(&className[0])), 128)
		t.Logf("native input child: %s", syscall.UTF16ToString(className[:]))
		view := testHost.native
		r := view.Scene.regions[0]
		x := int(float64(view.content.X) + float64(view.content.W)*(r[0]+r[2]/2))
		y := int(float64(view.content.Y) + float64(view.content.H)*(r[1]+r[3]/2))
		position = uintptr(uint16(x)) | uintptr(uint16(y))<<16
		testHost.win.SetInputRegion(nil)
		procSendMessageW.Call(child, 0x0201, 1, position)
		after, _, _ = user32.NewProc("GetFocus").Call()
	})
	defer mygo.RunOnMain(func() {
		procSendMessageW.Call(child, 0x0202, 0, position)
		procDestroyWindow.Call(edit)
		testHost.inputApplied = false
		testHost.applyInputRegionsLocked()
	})
	if _, err := testHost.win.CapturePage(); err != nil {
		t.Fatal(err)
	}
	mygo.RunOnMain(func() {
		if !testHost.native.Scene.pet {
			t.Error("native head press did not start petting")
		}
	})
	if before != edit || after != edit {
		t.Errorf("petting stole keyboard focus: %x -> %x (editor %x)", before, after, edit)
	}
}

func testOutlineDisplayArea(t *testing.T) {
	t.Helper()
	fixture := image.NewNRGBA(image.Rect(0, 0, 132, 96))
	draw.Draw(fixture, fixture.Bounds(), &image.Uniform{C: color.Black}, image.Point{}, draw.Src)
	file, err := os.Create(filepath.Join(t.TempDir(), "opaque.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, fixture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	name, err := ImportImage(testHost.dataDir, file.Name())
	if err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.Enabled, settings.PurrPet = true, false
	settings.Appearance, settings.ImageFile = "image", name
	settings.Scale, settings.OutlineWidth = 0.2, 0
	if err := SaveSettings(testHost.dataDir, settings); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	waitNative(t, func() bool { return testHost.native.imageSource != nil && testHost.native.Frames > 0 })
	x, y, width, height, _ := windowPhysicalRect(testHost.hwnd.Load())
	settings.OutlineWidth = 6
	if err := SaveSettings(testHost.dataDir, settings); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	if _, err := testHost.win.CapturePage(); err != nil {
		t.Fatal(err)
	}
	nextX, nextY, nextWidth, nextHeight, _ := windowPhysicalRect(testHost.hwnd.Load())
	if nextWidth <= width || nextHeight <= height {
		t.Fatalf("outline must enlarge the display area: %dx%d -> %dx%d", width, height, nextWidth, nextHeight)
	}
	if nextX+(nextWidth-width)/2 != x || nextY+(nextHeight-height)/2 != y {
		t.Errorf("outline padding moved the character: %d,%d -> %d,%d", x, y, nextX, nextY)
	}
	imageBytes, err := testHost.win.CapturePage()
	if err != nil {
		t.Fatal(err)
	}
	resultImage, err := png.Decode(bytes.NewReader(imageBytes))
	if err != nil {
		t.Fatal(err)
	}
	bounds := resultImage.Bounds()
	var painted image.Rectangle
	blackPixels := 0
	for row := 0; row < bounds.Dy(); row++ {
		for column := 0; column < bounds.Dx(); column++ {
			red, green, blue, alpha := resultImage.At(column, row).RGBA()
			if alpha > 0 {
				painted = painted.Union(image.Rect(column, row, column+1, row+1))
			}
			if alpha == 65535 && red == 0 && green == 0 && blue == 0 {
				blackPixels++
			}
		}
	}
	if painted.Dx() != 144 || painted.Dy() != 108 || blackPixels != 132*96 {
		t.Errorf("outline was cropped or character scaled: bounds=%v black pixels=%d", painted, blackPixels)
	}
	for _, point := range []image.Point{{0, bounds.Dy() / 2}, {bounds.Dx() - 1, bounds.Dy() / 2}, {bounds.Dx() / 2, 0}, {bounds.Dx() / 2, bounds.Dy() - 1}} {
		_, _, _, alpha := resultImage.At(point.X, point.Y).RGBA()
		if alpha != 0 {
			t.Errorf("outline touches the clipping boundary at %v", point)
		}
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "outline-padding.png"), imageBytes, 0644); err != nil {
			t.Fatal(err)
		}
	}
	var saveError error
	mygo.RunOnMain(func() { saveError = testHost.saveDraggedPosition(nextX, nextY) })
	if saveError != nil {
		t.Fatal(saveError)
	}
	settings = LoadSettings(testHost.dataDir)
	if settings.X == nil || *settings.X != x || settings.Y == nil || *settings.Y != y {
		t.Fatal("saved resident position must refer to the character, not outline padding")
	}
	mygo.RunOnMain(func() {
		testHost.placeInitialWindow(settings)
		restoredX, restoredY, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
		if restoredX != nextX || restoredY != nextY {
			t.Error("restoring a saved resident position moved the outlined character")
		}
	})
	settings.OutlineWidth = 0
	if err := SaveSettings(testHost.dataDir, settings); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	mygo.RunOnMain(func() {
		restoredX, restoredY, restoredWidth, restoredHeight, _ := windowPhysicalRect(testHost.hwnd.Load())
		if restoredX != x || restoredY != y || restoredWidth != width || restoredHeight != height {
			t.Error("removing the outline must release its padding without moving the character")
		}
	})
}

func testFollowingWindow(t *testing.T) {
	t.Helper()
	var candidate uintptr
	stop := make(chan struct{})
	var cleanup func()
	mygo.RunOnMain(func() {
		class := syscall.StringToUTF16Ptr("FreeTypeCandidateWindow")
		instance, _, _ := procGetModuleHandleW.Call(0)
		definition := wndClassExW{Size: uint32(unsafe.Sizeof(wndClassExW{})), WndProc: sinkWndProc, Instance: instance, ClassName: class}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&definition)))
		candidate, _, _ = procCreateWindowExW.Call(0x08000008, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 600, 500, 300, 120, 0, 0, instance, 0)
		testHost.mu.Lock()
		testHost.settings.DisplayMode = "both"
		testHost.settings.FollowCorner = "top-right"
		testHost.settings.FollowDelayMS = 0
		testHost.mu.Unlock()
		user32.NewProc("SetPropW").Call(candidate, uintptr(unsafe.Pointer(candidateContentProperty)), 1)
		procShowWindow.Call(candidate, swShowNoAct)
		cleanup = testHost.startFollowing(stop)
		left, top, _, height, _ := windowPhysicalRect(testHost.hwnd.Load())
		if !testHost.following.Load() || left != 900 || top != 500-height {
			t.Errorf("candidate already shown when following starts must position the pet immediately: %d,%d", left, top)
		}
		procShowWindow.Call(candidate, 0)
		user32.NewProc("RemovePropW").Call(candidate, uintptr(unsafe.Pointer(candidateContentProperty)))
	})
	if candidate == 0 {
		t.Fatal("candidate fixture failed")
	}
	defer mygo.RunOnMain(func() { close(stop); cleanup(); procDestroyWindow.Call(candidate) })
	await := func(label string, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			matched := false
			mygo.RunOnMain(func() { matched = condition() })
			if matched {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		var info string
		mygo.RunOnMain(func() {
			px, py, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
			info = fmt.Sprintf("following=%v moving=%v pos=(%d,%d) motion=(%.1f,%.1f)->(%.1f,%.1f)",
				testHost.following.Load(), testHost.followMoving, px, py,
				testHost.followMotion.x, testHost.followMotion.y, testHost.followMotion.targetX, testHost.followMotion.targetY)
		})
		t.Fatalf("%s (%s)", label, info)
	}
	settled := func() bool { return testHost.following.Load() && !testHost.followMoving }
	testHost.mu.Lock()
	testHost.settings.DisplayMode = "candidate"
	testHost.mu.Unlock()
	mygo.RunOnMain(func() {
		testHost.applyPlacement()
		procShowWindow.Call(candidate, swShowNoAct)
	})
	time.Sleep(150 * time.Millisecond)
	if testHost.win.IsVisible() || testHost.following.Load() {
		t.Error("a caret/status hint without candidate content must not trigger following")
	}
	mygo.RunOnMain(func() {
		procShowWindow.Call(candidate, 0)
		user32.NewProc("SetPropW").Call(candidate, uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("FreeTypeCandidateContent"))), 1)
		testHost.applyPlacement()
	})
	for _, mode := range []string{"resident", "candidate", "both"} {
		preferences := DefaultSettings()
		preferences.Enabled = true
		preferences.DisplayMode = mode
		preferences.FollowCorner = "top-right"
		preferences.FollowDistance = 12
		preferences.FollowDelayMS = 400
		residentX, residentY := 200, 280
		preferences.X, preferences.Y = &residentX, &residentY
		if err := SaveSettings(testHost.dataDir, preferences); err != nil {
			t.Fatal(err)
		}
		testHost.checkSettingsReload()
		mygo.RunOnMain(func() {
			testHost.placeInitialWindow(preferences)
			testHost.applyPlacement()
		})
		if testHost.win.IsVisible() != (mode != "candidate") {
			t.Fatalf("%s hidden candidate visibility", mode)
		}
		mygo.RunOnMain(func() {
			procShowWindow.Call(candidate, swShowNoAct)
			testHost.applyPlacement()
			if mode == "candidate" && (testHost.native.worker == nil || !testHost.win.IsVisible()) {
				t.Error("the first show must have a ready renderer before the first paint")
			}
			if mode != "resident" {
				actualX, actualY, _, height, _ := windowPhysicalRect(testHost.hwnd.Load())
				if testHost.followMoving || actualX != 912 || actualY != 500-height-12 {
					t.Errorf("%s: first candidate appearance must place immediately: %d,%d moving=%v", mode, actualX, actualY, testHost.followMoving)
				}
			}
		})
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (testHost.following.Load() != (mode != "resident") || !testHost.win.IsVisible()) {
			time.Sleep(20 * time.Millisecond)
		}
		if testHost.following.Load() != (mode != "resident") || !testHost.win.IsVisible() {
			t.Fatalf("%s did not react to candidate show", mode)
		}
		cx, cy, cw, ch, _ := windowPhysicalRect(candidate)
		if cx != 600 || cy != 500 || cw != 300 || ch != 120 {
			t.Fatalf("mascot moved candidate: %d,%d,%d,%d", cx, cy, cw, ch)
		}
		if mode != "resident" {
			await("mascot did not approach its first target", settled)
			x, y, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
			mygo.RunOnMain(func() {
				procSetWindowPos.Call(candidate, hwndTopmost, 620, 500, 360, 120, swpNoActivate)
				testHost.applyPlacement()
				immediateX, immediateY, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
				if immediateX != x || immediateY != y {
					t.Error("a candidate event must only retarget, never jump the mascot")
				}
			})
			time.Sleep(100 * time.Millisecond)
			movedX, movedY, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
			if movedX <= x || movedX >= x+80 || movedY != y {
				t.Errorf("mascot must follow gradually: %d,%d -> %d,%d (target x=%d)", x, y, movedX, movedY, x+80)
			}
			mygo.RunOnMain(func() { procSetWindowPos.Call(candidate, hwndTopmost, 640, 500, 360, 120, swpNoActivate) })
			// Moves come once per display refresh while the mascot is still
			// more than a pixel per refresh from its target, not every other
			// 15.6 ms timer tick.
			var moves []time.Time
			lastX, _, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
			for begin := time.Now(); time.Since(begin) < 250*time.Millisecond; time.Sleep(time.Millisecond) {
				if nowX, _, _, _, _ := windowPhysicalRect(testHost.hwnd.Load()); nowX != lastX {
					lastX, moves = nowX, append(moves, time.Now())
				}
			}
			desktoptest.CheckSmoothFrames(t, mode+" following moves", moves, 200*time.Millisecond, 10, 40*time.Millisecond)
			await("mascot did not reach the latest target", func() bool {
				actualX, actualY, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
				return settled() && actualX == x+100 && actualY == y
			})
			x += 100
			mygo.RunOnMain(func() {
				procSetWindowPos.Call(candidate, hwndTopmost, 641, 500, 360, 120, swpNoActivate)
				testHost.applyPlacement()
				if testHost.followMoving {
					t.Error("one-pixel candidate jitter must not restart movement")
				}
				procSetWindowPos.Call(candidate, hwndTopmost, 640, 500, 360, 120, swpNoActivate)
				testHost.applyPlacement()
			})
			var dragError error
			mygo.RunOnMain(func() {
				procSetWindowPos.Call(testHost.hwnd.Load(), 0, uintptr(x+20), uintptr(y-10), 0, 0, swpNoSize|swpNoActivate|0x0004)
				dragError = testHost.saveDraggedPosition(x+20, y-10)
			})
			if dragError != nil {
				t.Fatal(dragError)
			}
			loaded := LoadSettings(testHost.dataDir)
			if loaded.FollowOffsetX != int(math.Round(20/testHost.followDPI)) || loaded.FollowOffsetY != int(math.Round(-10/testHost.followDPI)) {
				t.Fatalf("drag offset must use the latest anchor: %d,%d", loaded.FollowOffsetX, loaded.FollowOffsetY)
			}
			testHost.checkSettingsReload()
			await("dragged position did not settle", settled)
			mygo.RunOnMain(func() {
				_, _, width, height, _ := windowPhysicalRect(testHost.hwnd.Load())
				testHost.mu.Lock()
				testHost.settings.FollowOffsetX = -width / 2
				testHost.settings.FollowOffsetY = height / 2
				testHost.mu.Unlock()
				testHost.applyPlacement()
			})
			await("overlapping target did not settle", settled)
		} else {
			px, py, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
			mygo.RunOnMain(func() {
				procSetWindowPos.Call(candidate, hwndTopmost, uintptr(px+10), uintptr(py+10), 300, 120, swpNoActivate)
			})
		}
		px, py, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
		if !testHost.win.IsVisible() || !rectsOverlap(candidate, testHost.hwnd.Load()) {
			t.Fatalf("%s: overlapping candidate must not hide the mascot", mode)
		}
		mygo.RunOnMain(func() {
			testHost.win.SetAlwaysOnTop(false)
			testHost.win.SetAlwaysOnTop(true)
			testHost.win.ShowInactive()
			reassertTopmost(testHost.hwnd.Load())
			if !windowPrecedes(candidate, testHost.hwnd.Load()) {
				t.Error("candidate must remain above mascot during show and topmost changes")
			}
		})
		mygo.RunOnMain(func() { procShowWindow.Call(candidate, 0) })
		if mode != "resident" {
			time.Sleep(100 * time.Millisecond)
			if !testHost.following.Load() || !testHost.win.IsVisible() {
				t.Error("mascot must wait after the candidate disappears")
			}
			mygo.RunOnMain(func() {
				if testHost.followMoving {
					t.Error("candidate disappearance must stop the movement timer during the wait")
				}
			})
			mygo.RunOnMain(func() {
				procSetWindowPos.Call(candidate, hwndTopmost, 600, 500, 300, 120, swpNoActivate)
				procShowWindow.Call(candidate, swShowNoAct)
				testHost.applyPlacement()
				resumedX, resumedY, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
				if resumedX != px || resumedY != py {
					t.Error("resuming within the wait must begin from the current position")
				}
			})
			time.Sleep(500 * time.Millisecond)
			if !testHost.following.Load() || !testHost.win.IsVisible() {
				t.Error("resuming within the wait must cancel return")
			}
			mygo.RunOnMain(func() { procShowWindow.Call(candidate, 0) })
		}
		deadline = time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (testHost.following.Load() || testHost.win.IsVisible() != (mode != "candidate")) {
			time.Sleep(20 * time.Millisecond)
		}
		if testHost.following.Load() || testHost.win.IsVisible() != (mode != "candidate") {
			t.Fatalf("%s did not react to candidate hide", mode)
		}
		mygo.RunOnMain(func() {
			if testHost.followMoving {
				t.Error("hidden/resident mascot retained the movement timer")
			}
			if mode == "candidate" && testHost.native.worker != nil {
				t.Error("hidden candidate-only mascot retained its renderer worker")
			}
		})
		mygo.RunOnMain(func() { procSetWindowPos.Call(candidate, hwndTopmost, 600, 500, 300, 120, swpNoActivate) })
	}
	mygo.RunOnMain(func() { procShowWindow.Call(candidate, swShowNoAct) })
	deadline := time.Now().Add(2 * time.Second)
	for !testHost.following.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !testHost.following.Load() {
		t.Fatal("next input did not start a new follow session")
	}
	mygo.RunOnMain(func() {
		procShowWindow.Call(candidate, 0)
		testHost.applyPlacement()
		testHost.mu.Lock()
		testHost.settings.FollowDelayMS = 0
		testHost.mu.Unlock()
		testHost.applyPlacement()
	})
	if testHost.following.Load() {
		t.Fatal("changing the wait to zero must apply to the current wait")
	}
	preferences := testHost.GetSettings()
	preferences.Enabled = true
	preferences.DisplayMode = "candidate"
	preferences.FollowCorner = "bottom-right"
	preferences.FollowOffsetX, preferences.FollowOffsetY = 0, 0
	if err := SaveSettings(testHost.dataDir, preferences); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	mygo.RunOnMain(func() {
		x, y, width, height, _ := monitorWorkAreaForWindow(candidate)
		procSetWindowPos.Call(candidate, hwndTopmost, uintptr(x+width-140), uintptr(y+height-100), 120, 80, swpNoActivate)
		procShowWindow.Call(candidate, swShowNoAct)
	})
	deadline = time.Now().Add(2 * time.Second)
	for !testHost.following.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !testHost.following.Load() {
		t.Fatal("screen-edge candidate did not start following")
	}
	await("screen-edge target did not settle", settled)
	var draggedX, draggedY int
	var dragError error
	mygo.RunOnMain(func() {
		x, y, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
		draggedX, draggedY = x-80, y-40
		testHost.dragging.Store(true)
		testHost.stopFollowMotion()
		cx, cy, cw, ch, _ := windowPhysicalRect(candidate)
		procSetWindowPos.Call(candidate, hwndTopmost, uintptr(cx-200), uintptr(cy-100), uintptr(cw), uintptr(ch), swpNoActivate)
		procSetWindowPos.Call(testHost.hwnd.Load(), 0, uintptr(draggedX), uintptr(draggedY), 0, 0, swpNoSize|swpNoActivate|0x0004)
		dragError = testHost.saveDraggedPosition(draggedX, draggedY)
	})
	if dragError != nil {
		t.Fatal(dragError)
	}
	testHost.checkSettingsReload()
	var restoredX, restoredY int
	mygo.RunOnMain(func() {
		testHost.dragging.Store(false)
		testHost.applyPlacement()
		restoredX, restoredY, _, _, _ = windowPhysicalRect(testHost.hwnd.Load())
		if testHost.followMoving {
			t.Error("dragging while candidates move must not leave a stale target")
		}
	})
	if restoredX != draggedX || restoredY != draggedY {
		t.Fatalf("screen-edge drag did not survive reload: %d,%d -> %d,%d", draggedX, draggedY, restoredX, restoredY)
	}
	for _, layout := range []string{"65", "98", "104"} {
		mygo.RunOnMain(func() {
			procShowWindow.Call(candidate, 0)
			testHost.applyPlacement()
		})
		preferences := DefaultSettings()
		preferences.Enabled, preferences.PurrPet = true, false
		preferences.DisplayMode, preferences.KeyboardLayout = "both", layout
		preferences.FollowDelayMS = 0
		if err := SaveSettings(testHost.dataDir, preferences); err != nil {
			t.Fatal(err)
		}
		testHost.checkSettingsReload()
		mygo.RunOnMain(func() {
			procSetWindowPos.Call(candidate, hwndTopmost, 600, 500, 380, 74, swpNoActivate)
			procShowWindow.Call(candidate, swShowNoAct)
			testHost.applyPlacement()
			if testHost.followMoving {
				t.Error("new tail placement must be immediate")
			}
		})
		width, height := WindowDimensions(layout, preferences.Scale)
		waitNative(t, func() bool {
			return int(testHost.native.content.W) == width && int(testHost.native.content.H) == height
		})
		pixels, err := testHost.win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		picture, err := png.Decode(bytes.NewReader(pixels))
		if err != nil {
			t.Fatal(err)
		}
		var visible image.Rectangle
		for row := 0; row < picture.Bounds().Dy(); row++ {
			for column := 0; column < picture.Bounds().Dx(); column++ {
				_, _, _, alpha := picture.At(column, row).RGBA()
				if alpha > 32*257 {
					visible = visible.Union(image.Rect(column, row, column+1, row+1))
				}
			}
		}
		x, y, _, _, _ := windowPhysicalRect(testHost.hwnd.Load())
		protrusion, overlap := x+visible.Max.X-980, y+visible.Max.Y-500
		t.Logf("tail layout %s: visible bounds %v; right protrusion %d px; vertical overlap %d px", layout, visible, protrusion, overlap)
		if protrusion < 20 || protrusion > 75 || overlap < 0 || overlap > 28 {
			t.Errorf("layout %s does not sit just above the candidate tail", layout)
		}
		if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "tail-"+layout+".png"), pixels, 0644); err != nil {
				t.Fatal(err)
			}
			geometry, _ := json.Marshal(map[string]any{"pet": []int{x, y, picture.Bounds().Dx(), picture.Bounds().Dy()}, "candidate": []int{600, 500, 380, 74}})
			if err := os.WriteFile(filepath.Join(dir, "tail-"+layout+".json"), geometry, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func testResidentRightClickOnPrivateDesktop(t *testing.T) {
	t.Helper()
	prevOpen, prevShutdown, prevPopup := testHost.onOpenSettings, testHost.onShutdown, testHost.onPopupMenu
	defer func() {
		testHost.onOpenSettings, testHost.onShutdown, testHost.onPopupMenu = prevOpen, prevShutdown, prevPopup
		restored := DefaultSettings()
		restored.Enabled = true
		restored.DisplayMode = "resident"
		_ = SaveSettings(testHost.dataDir, restored)
		testHost.checkSettingsReload()
	}()

	prefs := DefaultSettings()
	prefs.Enabled = true
	prefs.DisplayMode = "resident"
	prefs.RightClickAction = RightClickSettings
	prefs.Language = "zh-CN"
	if err := SaveSettings(testHost.dataDir, prefs); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	mygo.RunOnMain(func() { testHost.applyPlacement() })

	var child uintptr
	mygo.RunOnMain(func() {
		surfaceClass, _ := syscall.UTF16PtrFromString("MyGoSurface")
		child, _, _ = user32.NewProc("FindWindowExW").Call(testHost.hwnd.Load(), 0, uintptr(unsafe.Pointer(surfaceClass)), 0)
	})
	if child == 0 {
		t.Fatal("missing MyGoSurface child for right-click test")
	}

	openedCh := make(chan struct{}, 4)
	shutDownCh := make(chan struct{}, 4)
	testHost.onOpenSettings = func() { openedCh <- struct{}{} }
	testHost.onShutdown = func() { shutDownCh <- struct{}{} }

	// 1. 默认「打开设置」：向真实 MyGoSurface 发送 WM_RBUTTONUP 直接触发打开设置。
	mygo.RunOnMain(func() { procSendMessageW.Call(child, 0x0205, 0, 0) })
	select {
	case <-openedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("default WM_RBUTTONUP did not trigger OpenSettings")
	}

	// 2. 「弹出菜单」：在真实私有桌面上弹出原生 Win32 菜单 (#32768) 并正常收起。
	prefs.RightClickAction = RightClickMenu
	if err := SaveSettings(testHost.dataDir, prefs); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()

	var mainTID uint32
	mygo.RunOnMain(func() { mainTID = windows.GetCurrentThreadId() })
	menuSeen := make(chan bool, 1)
	go func() {
		// 菜单模态循环启动后检测 #32768 弹出窗并向应用宿主发 WM_CANCELMODE 收起。
		var found uintptr
		findPopup := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
			var class [64]uint16
			procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
			if syscall.UTF16ToString(class[:]) == "#32768" {
				found = hwnd
			}
			return 1
		})
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			user32.NewProc("EnumThreadWindows").Call(uintptr(mainTID), findPopup, 0)
			if found != 0 {
				owner, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("MyGoApp"))), 0)
				if owner != 0 {
					user32.NewProc("PostMessageW").Call(owner, 0x001F, 0, 0) // WM_CANCELMODE
				}
				user32.NewProc("PostMessageW").Call(found, 0x0100, 0x1B, 0) // VK_ESCAPE
				menuSeen <- true
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		menuSeen <- false
	}()
	mygo.RunOnMain(func() { procSendMessageW.Call(child, 0x0205, 0, 0) })
	if ok := <-menuSeen; !ok {
		t.Fatal("resident right-click menu (#32768) did not appear on private desktop")
	}
	deadline := time.Now().Add(2 * time.Second)
	for testHost.menuOpen.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if testHost.menuOpen.Load() {
		t.Fatal("menuOpen remained true after dismissing popup menu")
	}

	// 3. 「直接隐藏」：WM_RBUTTONUP 直接写回 Enabled=false 并触发退出。
	prefs.RightClickAction = RightClickHide
	if err := SaveSettings(testHost.dataDir, prefs); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	mygo.RunOnMain(func() { procSendMessageW.Call(child, 0x0205, 0, 0) })
	select {
	case <-shutDownCh:
	case <-time.After(2 * time.Second):
		t.Fatal("hide WM_RBUTTONUP did not shut down mascot")
	}
	if LoadSettings(testHost.dataDir).Enabled {
		t.Fatal("hide WM_RBUTTONUP must persist Enabled=false")
	}
}
