package mascot

import (
	"bytes"
	"context"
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
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
)

func TestMain(m *testing.M) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		os.Exit(m.Run())
	}
	if os.Getenv("APPDATA") != filepath.Dir(os.Getenv("WEBVIEW2_USER_DATA_FOLDER")) {
		panic("mascot test requires isolated settings and browser data")
	}
	configureWebView2Environment()
	initEvents()
	mygo.SetFrontend(WebFS())
	testHost = newMascotHost(os.Getenv("APPDATA"))
	mygo.BindAs("Mascot", testHost)
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() {
		testHost.createMainWindow()
		testHost.win.Page().OnDOMReady(func() {
			go func() {
				code = m.Run()
				mygo.RunOnMain(func() { testHost.win.Destroy() })
				mygo.App.Quit()
			}()
		})
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

var testHost *mascotHost

func TestMascotRealRendererOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestMascotRealRendererOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	page := testHost.win.Page()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	result, err := page.EvalContext(ctx, `new Promise((resolve, reject) => { const started = Date.now(); const wait = () => { if (window.mascotPreview) resolve(true); else if (Date.now() - started > 15000) reject(new Error(document.querySelector('#error')?.textContent || 'renderer did not start')); else setTimeout(wait, 50); }; wait(); })`)
	if err != nil || result != true {
		t.Fatalf("renderer readiness: %v %v", result, err)
	}
	if err := evCatInput.Emit(testHost.win, CatInput{Kind: "keyDown", Code: "KeyA"}); err != nil {
		t.Fatal(err)
	}
	defer evCatInput.Emit(testHost.win, CatInput{Kind: "keyUp", Code: "KeyA"})
	result, err = page.EvalContext(ctx, `new Promise(resolve => { const start = performance.now(); const inspect = () => { const chip = document.querySelector('.chip'); if (!chip) { if (performance.now()-start > 500) resolve('missing chip'); else setTimeout(inspect, 16); return; } const style = getComputedStyle(chip), rect = chip.getBoundingClientRect(); resolve(chip.textContent === 'A' && style.position === 'fixed' && style.animationName === 'chipRise' && rect.top >= 0 && rect.bottom <= innerHeight ? 'ok' : JSON.stringify({text:chip.textContent,position:style.position,animation:style.animationName,top:rect.top,bottom:rect.bottom,height:innerHeight})); }; inspect(); })`)
	if err != nil || result != "ok" {
		t.Fatalf("visible floating key: %v %v", result, err)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		png, err := testHost.win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "typing.png"), png, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	checks := []struct{ name, script string }{
		{"labels off", `window.mascotPreview.update({showKeyLabels:false}, []); document.querySelectorAll('.chip').length === 0`},
		{"outline off", `window.mascotPreview.update({outlineWidth:0}, []); getComputedStyle(document.querySelector('canvas')).filter === 'none'`},
		{"outline thick", `window.mascotPreview.update({outlineWidth:4}, []); getComputedStyle(document.querySelector('canvas')).filter.includes('4px')`},
		{"sleep Z", `window.mascotPreview.action('sleep'); new Promise(resolve => setTimeout(() => resolve(getComputedStyle(document.querySelector('.zzz')).display === 'block' && getComputedStyle(document.querySelector('.zzz span')).animationName === 'zzzFloat'), 200))`},
		{"privacy", `window.mascotPreview.update({privacyMode:true,showKeyLabels:true}, []); window.mascotPreview.action('typing'); new Promise(resolve => setTimeout(() => resolve(document.querySelectorAll('.chip').length === 0), 200))`},
		{"green screen", `window.mascotPreview.update({streamGreenScreen:true,captureBackground:'blue',opacity:0.3}, []); getComputedStyle(document.body).backgroundColor === 'rgb(0, 0, 255)' && document.querySelector('#stage').style.opacity === '1'`},
		{"hidden pauses renderer", `window.mascotPreview.update({visible:false}, []); !!document.querySelector('canvas')`},
		{"show recreates renderer", `window.mascotPreview.update({visible:true}, []); !!document.querySelector('canvas')`},
	}
	for _, check := range checks {
		split := strings.LastIndex(check.script, "; ")
		result, err := page.EvalContext(ctx, "(() => {"+check.script[:split+2]+"return "+check.script[split+2:]+";})()")
		if err != nil || result != true {
			t.Errorf("%s: %v %v", check.name, result, err)
		}
	}
	for _, layout := range []string{"65", "98", "104"} {
		for _, coat := range BuiltinCoats {
			result, err := page.EvalContext(ctx, fmt.Sprintf(`(() => { window.mascotPreview.update({keyboardLayout:%q,coat:%q,streamGreenScreen:false}, []); return document.querySelector('canvas').width > 0; })()`, layout, coat.ID))
			if err != nil || result != true {
				t.Fatalf("%s/%s: %v %v", layout, coat.ID, result, err)
			}
		}
	}
	resultNative, _, _ := procSendMessageW.Call(testHost.hwnd.Load(), 0x0021, 0, 1)
	if resultNative != 3 {
		t.Errorf("mouse activation = %d, want MA_NOACTIVATE", resultNative)
	}
	_, err = page.EvalContext(ctx, `window.mascotPreview.update({privacyMode:false,showKeyLabels:true,visible:true}, [])`)
	if err != nil {
		t.Fatal(err)
	}
	_ = evCatVisibility.Emit(testHost.win, false)
	_ = evCatInput.Emit(testHost.win, CatInput{Kind: "keyDown", Code: "KeyB"})
	_ = evCatVisibility.Emit(testHost.win, true)
	result, err = page.EvalContext(ctx, `new Promise(resolve=>setTimeout(()=>resolve([...document.querySelectorAll('.chip')].some(chip=>chip.textContent==='B')),250))`)
	if err != nil || result != true {
		t.Fatalf("first key on candidate reveal lost: %v %v", result, err)
	}
	if _, err := page.EvalContext(ctx, `window.originalMascotCanvas = document.querySelector('canvas')`); err != nil {
		t.Fatal(err)
	}
	testFollowingWindow(t)
	result, err = page.EvalContext(ctx, `document.querySelector('canvas') === window.originalMascotCanvas`)
	if err != nil || result != true {
		t.Fatalf("following must keep the renderer instead of refreshing it: %v %v", result, err)
	}
	testOutlineDisplayArea(t)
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
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := testHost.win.Page().EvalContext(ctx, `new Promise(resolve => { const check = () => document.querySelector('#stage img')?.naturalWidth ? resolve(true) : setTimeout(check,20); check(); })`)
	if err != nil || result != true {
		t.Fatalf("opaque appearance did not load: %v %v", result, err)
	}
	x, y, width, height, _ := windowPhysicalRect(testHost.hwnd.Load())
	settings.OutlineWidth = 6
	if err := SaveSettings(testHost.dataDir, settings); err != nil {
		t.Fatal(err)
	}
	testHost.checkSettingsReload()
	result, err = testHost.win.Page().EvalContext(ctx, `new Promise(resolve => { const check = () => getComputedStyle(document.querySelector('#stage img')).filter.includes('6px') ? resolve(true) : setTimeout(check,20); check(); })`)
	if err != nil || result != true {
		t.Fatalf("outline did not apply: %v %v", result, err)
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
		cleanup = testHost.startFollowing(stop)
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
		t.Fatal(label)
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
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		result, err := testHost.win.Page().EvalContext(ctx, fmt.Sprintf(`new Promise(resolve => { const check=()=>{ const canvas=document.querySelector('canvas'); if(canvas?.width===%d && canvas?.height===%d) setTimeout(()=>resolve(true),180); else setTimeout(check,20); }; check(); })`, width, height))
		cancel()
		if err != nil || result != true {
			t.Fatalf("layout %s failed to render: %v %v", layout, result, err)
		}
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
