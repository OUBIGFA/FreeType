package main

import (
	"os"
	"os/exec"
	"testing"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/desktoptest"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestCandidateOptionsOnPrivateDesktop(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_MASCOT_SETTINGS_CHILD") != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestCandidateOptionsOnPrivateDesktop$", "-test.v")
		child.Env = append(os.Environ(), "FREETYPE_TEST_MASCOT_SETTINGS_CHILD=1")
		desktoptest.Run(t, child)
		return
	}
	var state *settings
	var win *mygo.Window
	var backend Backend
	if os.Getenv("FREETYPE_TEST_SERVER") != "" {
		client, _ := isolatedService(t)
		backend = client
	}
	mygo.RunOnMain(func() {
		var fake *fakeBackend
		state, fake = newTestSettings()
		state.backend = candidateOptionsBackend{fake}
		if backend != nil {
			state.backend = backend
			state.refresh()
		}
		state.page = "features"
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Candidate choices", Width: 1000, Height: 780, Content: ui.View(state.view)})
	})
	t.Cleanup(win.Destroy)
	for _, item := range []struct{ id, name string }{
		{"features/日期时间", "datetime"},
		{"features/符号候选", "symbols"},
	} {
		mygo.RunOnMain(func() { ui.Update(win, func() { state.locatedSetting = item.id; state.revealSetting = true }) })
		frame := capturePreview(t, win, "candidate-options-inline-"+item.name)
		if frame.Bounds().Empty() {
			t.Fatal("展开候选没有绘制")
		}
	}
}
