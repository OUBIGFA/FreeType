package main

import (
	"testing"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestCandidateThemeButtonsPersistAndFollowSystem(t *testing.T) {
	for _, systemDark := range []bool{false, true} {
		state, backend := newTestSettings()
		view := open(t, state, "候选窗与外观")
		view.SetDark(systemDark)
		if value := configFields(t, state.config)["theme_mode"]; value != "system" {
			t.Fatalf("new settings theme = %v; want system", value)
		}
		for _, choice := range []struct {
			label, mode string
			dark        bool
		}{{"深色", "dark", true}, {"浅色", "light", false}, {"跟随系统", "system", systemDark}} {
			if err := view.Click(choice.label); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if value := configFields(t, backend.config)["theme_mode"]; value != choice.mode {
				t.Errorf("%s did not persist: %v", choice.label, value)
			}
			want := ui.Hex("#f5f5f7")
			if choice.dark {
				want = ui.Hex("#161618")
			}
			if got := view.Image().RGBAAt(300, 4); got.R != want.R || got.G != want.G || got.B != want.B {
				t.Errorf("%s with systemDark=%v: background %v; want %v", choice.label, systemDark, got, want)
			}
		}
	}
}
