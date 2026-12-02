package main

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestShortcutRecordingSavesCancelsAndRejectsConflicts(t *testing.T) {
	s, backend := newTestSettings()
	view := open(t, s, "快捷键")
	if err := view.Click("录入表情面板快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Key(ui.Ctrl|ui.Alt, ui.KeyK)
	view.Frame()
	if !view.HasText("Ctrl + Alt + K") {
		t.Fatalf("recorded chord not shown: %v", view.Texts())
	}
	if backend.config.HotkeyEmoji != "off" {
		t.Fatal("recording saved before confirmation")
	}
	if err := view.Click("保存快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if backend.config.HotkeyEmoji != "ctrl+alt+k" || s.shortcutOpen {
		t.Fatal("custom chord not saved")
	}
	if err := view.Click("录入英文候选快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Key(ui.Ctrl|ui.Alt, ui.KeyK)
	view.Frame()
	if s.shortcutError == "" || backend.config.HotkeyEnglish != "off" {
		t.Fatal("duplicate chord accepted")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if s.shortcutOpen || backend.config.HotkeyEnglish != "off" {
		t.Fatal("cancel changed settings")
	}
	if err := view.Click("录入表情面板快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Key(0, ui.KeyF8)
	backend.failRequest = "set_config"
	if err := view.Click("保存快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !s.shortcutOpen || s.shortcutError == "" || s.config.HotkeyEmoji != "ctrl+alt+k" {
		t.Fatal("save failure lost the draft or previous value")
	}
	backend.failRequest = ""
	if err := view.Click("保存快捷键"); err != nil {
		t.Fatal(err)
	}
	if backend.config.HotkeyEmoji != "f8" {
		t.Fatal("retry did not save function key")
	}
	view.Frame()
	if err := view.Click("表情面板快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Key(0, ui.KeyHome)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if backend.config.HotkeyEmoji != "off" {
		t.Fatal("custom shortcut could not be disabled")
	}
}

func TestOccupiedShortcutKeepsPreviousSetting(t *testing.T) {
	s, b := newTestSettings()
	s.checkShortcut = func(value string) error {
		if value == "ctrl+alt+e" {
			return fmt.Errorf("已被其他程序占用")
		}
		return nil
	}
	view := open(t, s, "快捷键")
	if err := view.Click("表情面板快捷键"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Ctrl + Alt + E"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if b.config.HotkeyEmoji != "off" || s.config.HotkeyEmoji != "off" {
		t.Fatal("保存了冲突键")
	}
	if err := view.Click("录入表情面板快捷键"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Key(ui.Ctrl|ui.Alt, ui.KeyE)
	view.Frame()
	if err := view.Click("保存快捷键"); err != nil {
		t.Fatal(err)
	}
	if !s.shortcutOpen || s.shortcutError == "" || b.config.HotkeyEmoji != "off" {
		t.Fatal("录入冲突时应保留旧设置并显示原因")
	}
}

func TestShortcutRecorderRejectsPlainAndReservedKeys(t *testing.T) {
	for _, sample := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{
		{0, ui.KeyA}, {ui.Shift, ui.KeyA}, {ui.Super, ui.KeyE}, {ui.Ctrl, ui.KeyBackspace}, {ui.Alt, ui.KeyF4}, {ui.Ctrl | ui.Alt, ui.KeyDelete},
	} {
		if _, err := recordedShortcut(ui.InputEvent{Kind: ui.InputKeyDown, Mods: sample.mods, Key: sample.key}); err == nil {
			t.Errorf("accepted reserved/plain key: %+v", sample)
		}
	}
	if got, err := recordedShortcut(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Ctrl | ui.Shift, Key: ui.KeyPeriod}); err != nil || got != "ctrl+shift+period" {
		t.Fatalf("shifted punctuation = %q, %v", got, err)
	}
}

func TestShortcutRecorderLayout(t *testing.T) {
	for _, scale := range []float32{1, 1.5} {
		for _, dark := range []bool{false, true} {
			s, _ := newTestSettings()
			s.page = "shortcuts"
			s.openShortcut("mode")
			view := ui.NewTester(s.view, 780, 540)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			view.SetDark(dark)
			view.Frame()
			for _, label := range []string{"快捷键录入区", "保存快捷键", "取消录入"} {
				r, ok := view.Find(label)
				if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 780 || r.Y+r.H > 540 {
					t.Errorf("%s outside window: %+v", label, r)
				}
			}
			saveUIFrame(t, fmt.Sprintf("shortcut-record-%.1f-%t", scale, dark), view)
		}
	}
}

func TestShortcutPageKeepsPresetAndRecordingControlsVisible(t *testing.T) {
	for _, width := range []float32{780, 1000} {
		s, _ := newTestSettings()
		s.page = "shortcuts"
		s.config.HotkeyEmoji = "ctrl+alt+shift+period"
		view := ui.NewTester(s.view, int(width), 2400)
		view.SetPreferences(ui.Preferences{TextScale: 1.5})
		view.Frame()
		for _, item := range s.shortcutSettings() {
			for _, label := range []string{item.name + "快捷键", "录入" + item.name + "快捷键"} {
				r, ok := view.Find(label)
				if !ok || r.X < 0 || r.X+r.W > width {
					t.Errorf("%s outside width %g: %+v", label, width, r)
				}
			}
		}
		saveUIFrame(t, fmt.Sprintf("shortcuts-page-%g", width), view)
	}
}
