package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

var previewLoadingGate = make(chan struct{})
var previewLoadingStarted = make(chan struct{})

type delayedPreviewAssets struct {
	fs.FS
	once sync.Once
}

func (assets *delayedPreviewAssets) Open(name string) (fs.File, error) {
	if name == "vendor/7paws.js" {
		assets.once.Do(func() { close(previewLoadingStarted) })
		<-previewLoadingGate
	}
	return assets.FS.Open(name)
}

func runMascotSettingsTestMain(tests *testing.M) {
	if os.Getenv("APPDATA") != filepath.Dir(os.Getenv("WEBVIEW2_USER_DATA_FOLDER")) {
		panic("mascot settings test requires isolated settings and browser data")
	}
	assets := mascot.WebFS()
	if os.Getenv("FREETYPE_TEST_PREVIEW_LOADING") != "" {
		assets = &delayedPreviewAssets{FS: assets}
	}
	mygo.SetFrontend(assets)
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() { go func() { code = tests.Run(); mygo.App.Quit() }() })
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

func TestMascotPreviewBackgroundBeforeRendererLoads(t *testing.T) {
	appearance := os.Getenv("FREETYPE_TEST_PREVIEW_LOADING")
	if appearance == "" {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				child := exec.Command(os.Args[0], "-test.run=^TestMascotPreviewBackgroundBeforeRendererLoads$", "-test.v")
				child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1", "FREETYPE_TEST_PREVIEW_LOADING="+theme)
				desktoptest.Run(t, child)
			})
		}
		return
	}
	var state *settings
	var win *mygo.Window
	mygo.RunOnMain(func() {
		state, _ = newTestSettings()
		state.mascotDataDir = filepath.Join(os.Getenv("APPDATA"), "mascot")
		state.page = "candidates"
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Preview first frame", Width: 1000, Height: 780, Content: ui.View(func(c *ui.Context) {
			if appearance == "dark" {
				c.SetTheme(ui.DarkTheme())
			} else {
				c.SetTheme(ui.LightTheme())
			}
			state.view(c)
		})})
		state.apply = func(fn func()) { win.Update(fn) }
		state.mascotPreviewWindow = win
		win.Invalidate()
	})
	defer win.Destroy()
	defer close(previewLoadingGate)
	if _, err := win.CapturePage(); err != nil {
		t.Fatal(err)
	}
	want := ui.Hex("#f2f2f4")
	if appearance == "dark" {
		want = ui.Hex("#2c2c30")
	}
	checkNativeBackground := func(phase string) {
		t.Helper()
		imageBytes, err := win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		frame, err := png.Decode(bytes.NewReader(imageBytes))
		if err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "native-"+appearance+"-"+phase+".png"), imageBytes, 0644); err != nil {
				t.Fatal(err)
			}
		}
		for _, point := range []image.Point{{40, 20}, {60, 30}, {90, 44}} {
			x, y := frame.Bounds().Dx()*point.X/100, frame.Bounds().Dy()*point.Y/100
			red, green, blue, alpha := frame.At(x, y).RGBA()
			if red != uint32(want.R)*257 || green != uint32(want.G)*257 || blue != uint32(want.B)*257 || alpha != 65535 {
				t.Fatalf("%s %s: native preview background at %d,%d = %d,%d,%d,%d; must remain opaque before the browser paints", appearance, phase, x, y, red, green, blue, alpha)
			}
		}
	}
	mygo.RunOnMain(func() { win.Update(func() { state.page = "mascot" }) })
	checkNativeBackground("switch")
	select {
	case <-previewLoadingStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("preview did not request the renderer")
	}
	var view *mygo.WebView
	mygo.RunOnMain(func() { view = state.mascotPreview })
	if view == nil {
		t.Fatal("preview view missing")
	}
	for frame := 0; frame < 3; frame++ {
		checkNativeBackground("blocked-" + strconv.Itoa(frame))
		imageBytes, err := view.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		image, err := png.Decode(bytes.NewReader(imageBytes))
		if err != nil {
			t.Fatal(err)
		}
		red, green, blue, alpha := image.At(1, 1).RGBA()
		if red != uint32(want.R)*257 || green != uint32(want.G)*257 || blue != uint32(want.B)*257 || alpha != 65535 {
			t.Fatalf("%s loading frame %d has wrong background: %d,%d,%d,%d", appearance, frame, red, green, blue, alpha)
		}
		if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" && frame == 0 {
			if err := os.WriteFile(filepath.Join(dir, "loading-"+appearance+".png"), imageBytes, 0644); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	for cycle := 0; cycle < 2; cycle++ {
		mygo.RunOnMain(func() { win.Update(func() { state.page = "candidates" }) })
		if _, err := win.CapturePage(); err != nil {
			t.Fatal(err)
		}
		if !view.IsDestroyed() {
			t.Fatal("leaving the page while loading must destroy the previous preview")
		}
		mygo.RunOnMain(func() { win.Update(func() { state.page = "mascot" }) })
		checkNativeBackground("return-" + strconv.Itoa(cycle))
		mygo.RunOnMain(func() { view = state.mascotPreview })
	}
	mygo.RunOnMain(func() {
		if state.mascotPreviewReady || state.mascotPreviewPresented {
			t.Error("fixture failed to keep the renderer blocked")
		}
	})
}

func TestMascotLivePreviewOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestMascotLivePreviewOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	var state *settings
	var win *mygo.Window
	dark := false
	mygo.RunOnMain(func() {
		state, _ = newTestSettings()
		state.mascotDataDir = filepath.Join(os.Getenv("APPDATA"), "mascot")
		state.page = "mascot"
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Mascot preview test", Width: 1000, Height: 780, Content: ui.View(func(c *ui.Context) {
			if dark {
				c.SetTheme(ui.DarkTheme())
			} else {
				c.SetTheme(ui.LightTheme())
			}
			state.view(c)
		})})
		state.apply = func(fn func()) { win.Update(fn) }
		state.mascotPreviewWindow = win
		win.Invalidate()
	})
	defer win.Destroy()
	var view *mygo.WebView
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		mygo.RunOnMain(func() {
			if state.mascotPreviewReady && state.mascotPreviewPresented {
				view = state.mascotPreview
			}
		})
		if view != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if view == nil {
		t.Fatal("preview did not finish its first frame")
	}
	nativeBytes, err := win.CapturePage()
	if err != nil {
		t.Fatal(err)
	}
	nativeFrame, err := png.Decode(bytes.NewReader(nativeBytes))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, nativeAlpha := nativeFrame.At(nativeFrame.Bounds().Dx()*60/100, nativeFrame.Bounds().Dy()*30/100).RGBA()
	if nativeAlpha != 0 {
		t.Fatal("the native loading background still covers the completed preview")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	result, err := view.Page().EvalContext(ctx, `new Promise((resolve,reject) => { const start = Date.now(); const check = () => { if (window.mascotPreviewVersion) resolve(true); else if (Date.now()-start>10000) reject(new Error('preview settings missing')); else setTimeout(check,30); }; check(); })`)
	if err != nil || result != true {
		t.Fatalf("preview: %v %v", result, err)
	}
	result, err = view.Page().EvalContext(ctx, `getComputedStyle(document.body).backgroundColor`)
	if err != nil || result != "rgb(242, 242, 244)" {
		t.Fatalf("preview must have an opaque background: %v %v", result, err)
	}
	imageBytes, err := view.CapturePage()
	if err != nil {
		t.Fatal(err)
	}
	previewImage, err := png.Decode(bytes.NewReader(imageBytes))
	if err != nil {
		t.Fatal(err)
	}
	red, green, blue, alpha := previewImage.At(1, 1).RGBA()
	if red != 242*257 || green != 242*257 || blue != 244*257 || alpha != 65535 {
		t.Fatalf("preview capture background = %d,%d,%d,%d", red, green, blue, alpha)
	}
	mygo.RunOnMain(func() { win.Update(func() { dark = true }) })
	result, err = view.Page().EvalContext(ctx, `new Promise(resolve => { const check = () => getComputedStyle(document.body).backgroundColor === 'rgb(44, 44, 48)' ? resolve(true) : setTimeout(check,30); check(); })`)
	if err != nil || result != true {
		t.Fatalf("preview background did not follow the dark theme: %v %v", result, err)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		imageBytes, err := view.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "preview-dark.png"), imageBytes, 0644); err != nil {
			t.Fatal(err)
		}
	}
	mygo.RunOnMain(func() { win.Update(func() { dark = false }) })
	mygo.RunOnMain(func() {
		win.Update(func() { next := state.mascotSettings; next.OutlineWidth = 4; state.saveMascotSettings(next) })
	})
	result, err = view.Page().EvalContext(ctx, `new Promise(resolve => { const check = () => getComputedStyle(document.querySelector('canvas')).filter.includes('4px') ? resolve(true) : setTimeout(check,30); check(); })`)
	if err != nil || result != true {
		t.Fatalf("live outline: %v %v", result, err)
	}
	mygo.RunOnMain(func() {
		win.Update(func() {
			next := state.mascotSettings
			next.Scale = 1.5
			next.OutlineWidth = 6
			state.saveMascotSettings(next)
		})
	})
	result, err = view.Page().EvalContext(ctx, `new Promise(resolve=>{ const check=()=>{ const stage=document.querySelector('#stage').getBoundingClientRect(); if(getComputedStyle(document.querySelector('canvas')).filter.includes('6px') && innerHeight===296) resolve(stage.left>=8 && stage.top>=8 && innerWidth-stage.right>=8 && innerHeight-stage.bottom>=8 && Math.abs(stage.height-280)<0.01); else setTimeout(check,20); }; check(); })`)
	if err != nil || result != true {
		t.Fatalf("preview must expand for outline padding without cropping: %v %v", result, err)
	}
	mygo.RunOnMain(func() {
		win.Update(func() {
			next := state.mascotSettings
			next.Scale = 0.6
			next.OutlineWidth = 4
			state.saveMascotSettings(next)
		})
	})
	mygo.RunOnMain(func() { win.Update(func() { state.locateSetting(setting("mascot/显示按键字母")) }) })
	result, err = view.Page().EvalContext(ctx, `new Promise(resolve=>setTimeout(()=>resolve(!document.hidden && document.querySelector('canvas').getBoundingClientRect().height>0),100))`)
	if err != nil || result != true {
		t.Fatalf("preview disappeared while scrolling to settings: %v %v", result, err)
	}
	_, err = view.Page().EvalContext(ctx, `window.mascotPreview.action('typing')`)
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		png, err := win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings-preview.png"), png, 0644); err != nil {
			t.Fatal(err)
		}
		png, err = view.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "preview-content.png"), png, 0644); err != nil {
			t.Fatal(err)
		}
	}
	mygo.RunOnMain(func() { win.Update(func() { state.page = "general" }) })
	deadline = time.Now().Add(2 * time.Second)
	for !view.IsDestroyed() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !view.IsDestroyed() {
		t.Fatal("leaving mascot settings retained preview")
	}
}

func TestMascotLoadKeepsRealServiceResponsive(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		if os.Getenv("FREETYPE_TEST_SERVER") == "" {
			t.Skip("requires built service")
		}
		child := exec.Command(os.Args[0], "-test.run=^TestMascotLoadKeepsRealServiceResponsive$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	client, _ := isolatedService(t)
	if _, err := client.Call(op("hello", "session", true, "app", "mascot-latency.exe")); err != nil {
		t.Fatal(err)
	}
	measure := func() []time.Duration {
		var samples []time.Duration
		for count := 0; count < 80; count++ {
			for _, letter := range "nihao " {
				start := time.Now()
				_, err := client.Call(op("key", "key", map[string]any{"keysym": int(letter), "modifiers": 0, "test": false}))
				if err != nil {
					t.Fatal(err)
				}
				samples = append(samples, time.Since(start))
			}
		}
		return samples
	}
	measure()
	baseline := measure()
	var win *mygo.Window
	ready := make(chan struct{})
	mygo.RunOnMain(func() {
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Mascot load test", URL: "about:blank", BackgroundColor: "#f2f2f4", Width: 660, Height: 480})
		win.Page().OnDOMReady(func() {
			if win.Page().URL() == "mygo://localhost/preview.html" {
				close(ready)
			}
		})
		win.Page().LoadHTML(mascot.PreviewHTML("#f2f2f4"), "mygo://localhost/preview.html")
	})
	defer win.Destroy()
	select {
	case <-ready:
	case <-time.After(20 * time.Second):
		t.Fatal("load test page did not load")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, err := win.Page().EvalContext(ctx, `new Promise(resolve => { const check=()=> { if(window.mascotPreview) { window.mascotPreview.action('typing'); window.mascotLoadTimer=setInterval(()=>window.mascotPreview.action('typing'),1600); resolve(true); } else setTimeout(check,30); }; check(); })`)
	if err != nil {
		t.Fatal(err)
	}
	busy := measure()
	activeBefore := desktoptest.Resources(t)
	started := time.Now()
	time.Sleep(2 * time.Second)
	activeAfter := desktoptest.Resources(t)
	t.Logf("animation resource sample: %d processes; working set %.1f MiB; private %.1f MiB; CPU %.2f%% of one core", activeAfter.Processes, float64(activeAfter.WorkingSet)/(1<<20), float64(activeAfter.PrivateBytes)/(1<<20), float64(activeAfter.CPU-activeBefore.CPU)/float64(time.Since(started))*100)
	p95 := func(values []time.Duration) time.Duration { slices.Sort(values); return values[(len(values)-1)*95/100] }
	before, after := p95(baseline), p95(busy)
	t.Logf("real service, %d keys per sample: mascot off P95=%v; animation active P95=%v", len(baseline), before, after)
	if after > max(10*time.Millisecond, 3*before) {
		t.Fatalf("typing latency increased: %v -> %v", before, after)
	}
	if executable := os.Getenv("FREETYPE_TEST_MASCOT_EXE"); executable != "" {
		win.Destroy()
		data := filepath.Join(os.Getenv("APPDATA"), "production-mascot")
		preferences := mascot.DefaultSettings()
		preferences.Enabled = true
		preferences.PurrPet = false
		if err := mascot.SaveSettings(data, preferences); err != nil {
			t.Fatal(err)
		}
		command := exec.Command(executable, "--mascot", "--data-dir", data, "--parent-pid", strconv.Itoa(os.Getpid()))
		command.Env = append(os.Environ(), "WEBVIEW2_USER_DATA_FOLDER="+filepath.Join(data, "webview2"))
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { mascot.SignalStop(data); command.Wait() }()
		time.Sleep(3 * time.Second)
		for _, state := range []string{"idle", "hidden"} {
			if state == "hidden" {
				preferences.Visible = false
				if err := mascot.SaveSettings(data, preferences); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
			}
			before := desktoptest.ProcessResources(t, uint32(command.Process.Pid))
			start := time.Now()
			time.Sleep(3 * time.Second)
			after := desktoptest.ProcessResources(t, uint32(command.Process.Pid))
			t.Logf("packaged mascot %s: %d processes; working set %.1f MiB; private %.1f MiB; CPU %.2f%% of one core", state, after.Processes, float64(after.WorkingSet)/(1<<20), float64(after.PrivateBytes)/(1<<20), float64(after.CPU-before.CPU)/float64(time.Since(start))*100)
		}
	}
}
