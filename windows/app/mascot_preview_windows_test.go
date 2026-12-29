package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

func runMascotSettingsTestMain(tests *testing.M) {
	if os.Getenv("APPDATA") == "" {
		panic("native mascot settings tests require isolated data")
	}
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() { go func() { code = tests.Run(); mygo.App.Quit() }() })
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

func previewTestWindow(t *testing.T, dark *bool) (*settings, *mygo.Window) {
	t.Helper()
	var state *settings
	var win *mygo.Window
	mygo.RunOnMain(func() {
		state, _ = newTestSettings()
		state.mascotDataDir = filepath.Join(os.Getenv("APPDATA"), "mascot")
		state.page = "candidates"
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Native mascot preview", Width: 1000, Height: 780, Content: ui.View(func(c *ui.Context) {
			if *dark {
				c.SetTheme(ui.DarkTheme())
			} else {
				c.SetTheme(ui.LightTheme())
			}
			state.view(c)
		})})
		state.apply = func(fn func()) { ui.Update(win, fn) }
	})
	t.Cleanup(win.Destroy)
	return state, win
}

func capturePreview(t *testing.T, win *mygo.Window, name string) image.Image {
	t.Helper()
	data, err := win.CapturePage()
	if err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name+".png"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	frame, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestMascotPreviewBackgroundOnFirstNativeFrame(t *testing.T) {
	theme := os.Getenv("FREETYPE_TEST_PREVIEW_THEME")
	if theme == "" {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				child := exec.Command(os.Args[0], "-test.run=^TestMascotPreviewBackgroundOnFirstNativeFrame$", "-test.v")
				child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1", "FREETYPE_TEST_PREVIEW_THEME="+theme)
				desktoptest.Run(t, child)
			})
		}
		return
	}
	dark := theme == "dark"
	state, win := previewTestWindow(t, &dark)
	capturePreview(t, win, "before-"+theme)
	want := ui.Hex("#f2f2f4")
	if dark {
		want = ui.Hex("#2c2c30")
	}
	for cycle := 0; cycle < 3; cycle++ {
		mygo.RunOnMain(func() { ui.Update(win, func() { state.page = "mascot" }) })
		frame := capturePreview(t, win, "first-native-"+theme+"-"+strconv.Itoa(cycle))
		for _, point := range []image.Point{{40, 20}, {80, 30}, {90, 44}} {
			x, y := frame.Bounds().Dx()*point.X/100, frame.Bounds().Dy()*point.Y/100
			r, g, b, a := frame.At(x, y).RGBA()
			if r != uint32(want.R)*257 || g != uint32(want.G)*257 || b != uint32(want.B)*257 || a != 65535 {
				t.Fatalf("%s cycle %d: first native frame at %d,%d = %d,%d,%d,%d", theme, cycle, x, y, r, g, b, a)
			}
		}
		var view *mascot.NativeView
		mygo.RunOnMain(func() {
			view = state.mascotPreview
			if view == nil || view.Frames == 0 {
				t.Error("first frame did not draw its native model")
			}
			ui.Update(win, func() { state.page = "candidates" })
		})
		capturePreview(t, win, "left-native-"+theme)
		mygo.RunOnMain(func() {
			if !view.IsDestroyed() {
				t.Error("leaving the page retained its renderer")
			}
		})
	}
}

func TestThemeSelectionOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestThemeSelectionOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	systemDark := mygo.Theme.IsDark()
	var state *settings
	var win *mygo.Window
	mygo.RunOnMain(func() {
		state, _ = newTestSettings()
		state.page = "candidates"
		owner := &app{}
		state.onTheme = owner.applyThemeMode
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Theme selection test", Width: 1000, Height: 780, Content: ui.View(state.view)})
	})
	t.Cleanup(win.Destroy)
	for _, mode := range []string{"dark", "light", "system"} {
		ui.Update(win, func() { state.config.ThemeMode = mode })
		// Capture once to apply the native theme, then verify its next displayed
		// frame as well as the host's window/menu appearance source.
		if _, err := win.CapturePage(); err != nil {
			t.Fatal(err)
		}
		frame := capturePreview(t, win, "theme-"+mode)
		r, g, b, _ := frame.At(300, 4).RGBA()
		want := ui.Hex("#f5f5f7")
		if mode == "dark" || (mode == "system" && systemDark) {
			want = ui.Hex("#161618")
		}
		if r/257 != uint32(want.R) || g/257 != uint32(want.G) || b/257 != uint32(want.B) {
			t.Errorf("%s native background = %d,%d,%d; want %v", mode, r/257, g/257, b/257, want)
		}
		if mygo.Theme.Source() != mygo.ThemeSource(mode) {
			t.Errorf("native theme source = %s; want %s", mygo.Theme.Source(), mode)
		}
	}
}

func TestMascotLivePreviewOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestMascotLivePreviewOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	dark := false
	state, win := previewTestWindow(t, &dark)
	mygo.RunOnMain(func() { ui.Update(win, func() { state.page = "mascot" }) })
	capturePreview(t, win, "preview-light")
	var view *mascot.NativeView
	mygo.RunOnMain(func() {
		view = state.mascotPreview
		if view == nil || view.Frames == 0 {
			t.Error("preview was not drawn")
		}
		ui.Update(win, func() { dark = true })
	})
	frame := capturePreview(t, win, "preview-dark")
	r, g, b, a := frame.At(frame.Bounds().Dx()*40/100, frame.Bounds().Dy()*20/100).RGBA()
	if r != 44*257 || g != 44*257 || b != 48*257 || a != 65535 {
		t.Fatalf("native preview did not follow dark theme: %d,%d,%d,%d", r, g, b, a)
	}
	for _, width := range []float64{0, 4, 6} {
		mygo.RunOnMain(func() {
			ui.Update(win, func() {
				next := state.mascotSettings
				next.Scale = 1.5
				next.OutlineWidth = width
				state.saveMascotSettings(next)
			})
		})
		capturePreview(t, win, "preview-outline-"+strconv.Itoa(int(width)))
		mygo.RunOnMain(func() {
			if state.mascotPreview != view {
				t.Error("changing outline recreated the scene")
			}
		})
	}
	// Real window pacing: waking from a settled 2 FPS sleep and an idle action
	// must both draw at the smooth rate through mygo's own repaint timer.
	for _, step := range []struct{ before, action string }{{"sleep", "wake"}, {"", "groom"}} {
		if step.before != "" {
			mygo.RunOnMain(func() { ui.Update(win, func() { view.Action(step.before, time.Now()) }) })
			time.Sleep(3 * time.Second)
		}
		var frames []time.Time
		mygo.RunOnMain(func() {
			view.OnFrame = func() { frames = append(frames, time.Now()) }
			ui.Update(win, func() { view.Action(step.action, time.Now()) })
		})
		time.Sleep(600 * time.Millisecond)
		mygo.RunOnMain(func() {
			view.OnFrame = nil
			desktoptest.CheckSmoothFrames(t, step.action+" real preview", frames, 500*time.Millisecond, 12, 80*time.Millisecond)
		})
	}
	mygo.RunOnMain(func() {
		ui.Update(win, func() { state.locateSetting(setting("mascot/显示按键字母")); view.Action("typing", time.Now()) })
	})
	capturePreview(t, win, "settings-preview")
	mygo.RunOnMain(func() { ui.Update(win, func() { state.page = "general" }) })
	capturePreview(t, win, "preview-released")
	mygo.RunOnMain(func() {
		if !view.IsDestroyed() {
			t.Error("leaving settings retained native resources")
		}
	})
	resources := desktoptest.ProcessResources(t, uint32(os.Getpid()))
	if resources.Processes != 1 {
		t.Errorf("native preview launched child processes: %d", resources.Processes)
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
	mygo.RunOnMain(func() {
		view := mascot.NewNativeView(mascot.DefaultSettings(), nil, "", time.Now())
		view.Preview = true
		view.Action("typing", time.Now())
		lastDemo := time.Now()
		view.OnFrame = func() {
			if time.Since(lastDemo) > 1500*time.Millisecond {
				lastDemo = time.Now()
				view.Action("typing", lastDemo)
			}
		}
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Mascot load test", Width: 660, Height: 480, Content: ui.View(func(c *ui.Context) { view.View(c) })})
		win.OnClosed(view.Destroy)
	})
	defer win.Destroy()
	if _, err := win.CapturePage(); err != nil {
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
		command.Env = os.Environ()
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
