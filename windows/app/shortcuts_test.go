package main

import (
	"fmt"
	"testing"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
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

func TestShortcutSelectsShareTheWidthOfTheLongestOption(t *testing.T) {
	for _, custom := range []string{"", "ctrl+alt+shift+backspace"} {
		s, _ := newTestSettings()
		s.page = "shortcuts"
		if custom != "" {
			s.config.HotkeyEmoji = custom
		}
		view := ui.NewTester(s.view, 1000, 2400)
		view.Frame()
		var widths []float32
		for _, item := range s.shortcutSettings() {
			if item.id == voiceShortcut || item.id == aiEditShortcut {
				// 语音与选区 AI 快捷键在「语音输入」页，不在「快捷键」页重复展示。
				if _, ok := view.Find(item.name + "快捷键"); ok {
					t.Fatalf("%s shortcut is duplicated on the shortcut page", item.id)
				}
				continue
			}
			r, ok := view.Find(item.name + "快捷键")
			if !ok {
				t.Fatalf("missing %s快捷键", item.name)
			}
			widths = append(widths, r.W)
		}
		// Every row takes the same width, and it follows the content: a longer
		// recorded chord widens all of them; presets alone stay compact.
		for _, w := range widths {
			if w != widths[0] {
				t.Fatalf("custom=%q: widths differ %v", custom, widths)
			}
		}
		if custom == "" && (widths[0] < 120 || widths[0] > 190) {
			t.Errorf("preset width = %g, want 120–190", widths[0])
		}
		if custom != "" {
			saveUIFrame(t, "shortcuts-custom-width", view)
		}
		t.Logf("custom=%q width=%g", custom, widths[0])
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
			if item.id == voiceShortcut || item.id == aiEditShortcut {
				continue
			}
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
