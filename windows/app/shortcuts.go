package main

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

type shortcutSetting struct {
	id, name string
	value    *string
	choices  []choice
}

func (s *settings) shortcutSettings() []shortcutSetting {
	return []shortcutSetting{
		{"voice", "语音输入", &s.config.HotkeyVoice, []choice{{"off", "关闭"}, {"ctrl+shift+space", "Ctrl + Shift + 空格"}, {"f8", "F8"}}},
		{"ai_edit", "选区 AI 改写", &s.config.HotkeyAiEdit, []choice{{"off", "关闭"}, {"ctrl+alt+r", "Ctrl + Alt + R"}, {"ctrl+shift+r", "Ctrl + Shift + R"}}},
		{"toolbar", "打开工具栏", &s.config.HotkeyToolbar, []choice{{"off", "关闭"}, {"ctrl+shift+v", "Ctrl + Shift + V"}, {"ctrl+alt+v", "Ctrl + Alt + V"}}},
		{"emoji", "表情面板", &s.config.HotkeyEmoji, hotkeysEmoji},
		{"english", "英文候选", &s.config.HotkeyEnglish, []choice{{"off", "关闭"}, {"ctrl+shift+y", "Ctrl + Shift + Y"}, {"ctrl+alt+y", "Ctrl + Alt + Y"}}},
		{"radical", "拆字查字", &s.config.HotkeyRadical, []choice{{"off", "关闭"}, {"ctrl+shift+u", "Ctrl + Shift + U"}, {"ctrl+alt+u", "Ctrl + Alt + U"}}},
		{"punct", "中文 / 英文标点", &s.config.HotkeyPunct, hotkeysPunct},
		{"traditional", "简体 / 繁体", &s.config.HotkeyTraditional, hotkeysTraditional},
		{"mode", "切换中文 / 英文", &s.config.HotkeyMode, hotkeysMode},
	}
}

// shortcutOptions 是一行的下拉选项；录入的自定义组合不在预设里时追加在末尾。
func shortcutOptions(item shortcutSetting) []choice {
	if slices.ContainsFunc(item.choices, func(v choice) bool { return v.ID == *item.value }) {
		return item.choices
	}
	return append(slices.Clone(item.choices), choice{*item.value, shortcutLabel(*item.value)})
}

// shortcutSelectWidth 让所有快捷键下拉框同宽，宽度取全部选项里最长的文字：
// 文字宽度加 mygo 下拉按钮的左右内边距、文字与箭头的间距、箭头和两侧边框（mygo styleButton、coreSelect），
// 再留 Space(1) 抵消测量与绘制的取整差。按当前字号（含系统文字缩放）测量；不设上限，
// 窗口放不下时由设置行把控件换到下一行。比 mygo 下拉框的最小宽度窄时按最小宽度显示。
func shortcutSelectWidth(c *ui.Context, items []shortcutSetting) float32 {
	var widest float32
	for _, item := range items {
		for _, option := range shortcutOptions(item) {
			if w, _ := c.MeasureText(0, ui.Span{Text: option.Name}); w > widest {
				widest = w
			}
		}
	}
	t := c.Theme()
	return float32(math.Ceil(float64(widest))) + 2*t.Space(3.5) + t.Space(1.5) + t.Space(2.5) + t.Space(1) + 2
}

// voiceShortcut 与 aiEditShortcut 在「语音输入」页设置，其余快捷键在「快捷键」页；冲突检查仍看全部按键。
const voiceShortcut = "voice"
const aiEditShortcut = "ai_edit"

func (s *settings) shortcutRows(c *ui.Context) {
	section(c, "可以设置的快捷键", func() {
		items := s.shortcutSettings()
		width := shortcutSelectWidth(c, items)
		for _, item := range items {
			if item.id == voiceShortcut || item.id == aiEditShortcut {
				continue
			}
			s.settingRow(c, "shortcuts/"+item.name, func() { s.shortcutControl(c, item, width) })
		}
	})
}

// shortcutControl 是一行快捷键的下拉框和「录入」按钮；冲突或保存失败时恢复原值。
func (s *settings) shortcutControl(c *ui.Context, item shortcutSetting, width float32) {
	options := shortcutOptions(item)
	ui.Row(c).Gap(space2).Wrap().MaxWidthPercent(100).Shrink(1).AlignItems(ui.Center).Children(func() {
		previous := *item.value
		if choose(c, item.name+"快捷键", options, item.value, width) {
			if conflict := s.shortcutConflict(item.id, *item.value); conflict != "" {
				*item.value, s.notice = previous, conflict
			} else {
				selected := *item.value
				s.saveConfigResult(func(err error) {
					if err != nil && *item.value == selected {
						*item.value = previous
					}
				})
			}
		}
		if actionButton(c, "录入").Label("录入" + item.name + "快捷键").Clicked() {
			s.openShortcut(item.id)
		}
	})
}

func (s *settings) openShortcut(id string) {
	s.shortcutTarget, s.shortcutDraft, s.shortcutError = id, "", ""
	s.shortcutOpen = true
}

func (s *settings) shortcutConflict(id, value string) string {
	if value == "" || value == "off" {
		return ""
	}
	for _, item := range s.shortcutSettings() {
		if item.id != id && *item.value == value {
			return "该快捷键已用于「" + item.name + "」"
		}
	}
	if s.checkShortcut != nil {
		if err := s.checkShortcut(value); err != nil {
			return shortcutLabel(value) + "：" + err.Error()
		}
	}
	return ""
}

func (s *settings) shortcutDialog(c *ui.Context) {
	ui.Modal(c, &s.shortcutOpen, func() {
		var target shortcutSetting
		for _, item := range s.shortcutSettings() {
			if item.id == s.shortcutTarget {
				target = item
				break
			}
		}
		ui.Column(c).Width(shortcutDialogWidth).MaxWidthPercent(100).Gap(space4).Children(func() {
			ui.Column(c).Gap(space1).Children(func() {
				ui.Text(c, "录入快捷键").FontSize(textSize(c, fontHeading)).FontWeight(600).LineHeight(1.4).Wrap()
				caption(c, target.name)
			})
			text := "按下要使用的组合键"
			if s.shortcutDraft != "" {
				text = shortcutLabel(s.shortcutDraft)
			}
			p := colors(c)
			// A focusable non-text widget keeps the IME disabled while recording:
			// the chord reaches HandleInput instead of composing text or firing itself.
			pad := ui.Box(c).Label("快捷键录入区").Focusable().AutoFocus().FillWidth().MinHeight(shortcutRecorderHeight).
				Padding(space3).Radius(controlRadius).Background(p.subtle).Border(1, p.border).Center().Disabled(s.shortcutBusy)
			pad.HandleInput(func(event ui.InputEvent) bool {
				if event.Kind != ui.InputKeyDown || event.Repeat || s.shortcutBusy {
					return false
				}
				if event.Key == ui.KeyTab && event.Mods & ^ui.Shift == 0 {
					return false
				}
				if event.Key == ui.KeyEscape && event.Mods == 0 {
					s.shortcutOpen = false
					return true
				}
				if event.Key == ui.KeyUnknown {
					return false
				} // A modifier alone is not a chord.
				value, err := recordedShortcut(event)
				s.shortcutDraft, s.shortcutError = value, ""
				if err != nil {
					s.shortcutError = err.Error()
				} else {
					s.shortcutError = s.shortcutConflict(s.shortcutTarget, value)
				}
				return true
			}).Children(func() {
				label := ui.Text(c, text).FontSize(textSize(c, fontHeading)).TextAlign(ui.Center).Wrap()
				if s.shortcutDraft == "" {
					label.TextColor(p.muted)
				} else {
					label.FontWeight(600)
				}
			})
			if pad.Clicked() {
				pad.Focus()
			}
			caption(c, "使用 Ctrl 或 Alt 加其他按键，可加 Shift；F1–F12 可单独使用；Esc 取消录入；若按键未显示，快捷键可能已被其他程序占用")
			if s.shortcutError != "" {
				errorText(c, s.shortcutError)
			}
			ui.Row(c).FillWidth().Gap(space2).Wrap().Justify(ui.End).Margin(space1, 0, 0, 0).Children(func() {
				if actionButton(c, "取消").Label("取消录入").Disabled(s.shortcutBusy).Clicked() {
					s.shortcutOpen = false
				}
				if primaryAction(c, "保存").Label("保存快捷键").Disabled(s.shortcutBusy || s.shortcutDraft == "").Clicked() {
					if conflict := s.shortcutConflict(s.shortcutTarget, s.shortcutDraft); conflict != "" {
						s.shortcutError = conflict
						return
					}
					previous, draft := *target.value, s.shortcutDraft
					*target.value, s.shortcutBusy = draft, true
					s.saveConfigResult(func(err error) {
						s.shortcutBusy = false
						if err != nil {
							if *target.value == draft {
								*target.value = previous
							}
							s.shortcutError = "保存失败：" + err.Error()
							return
						}
						s.shortcutOpen = false
					})
				}
			})
		})
	})
}

var shortcutKeyNames = map[ui.Key]string{
	ui.KeySpace: "space", ui.KeyTab: "tab", ui.KeyEnter: "enter", ui.KeyBackspace: "backspace", ui.KeyDelete: "delete",
	ui.KeyHome: "home", ui.KeyEnd: "end", ui.KeyPageUp: "pageup", ui.KeyPageDown: "pagedown",
	ui.KeyLeft: "left", ui.KeyRight: "right", ui.KeyUp: "up", ui.KeyDown: "down",
	ui.KeyPeriod: "period", ui.KeyComma: "comma", ui.KeyMinus: "minus", ui.KeyEqual: "equal", ui.KeySlash: "slash",
	ui.KeySemicolon: "semicolon", ui.KeyQuote: "quote", ui.KeyBracketLeft: "bracketleft", ui.KeyBracketRight: "bracketright",
	ui.KeyBackslash: "backslash", ui.KeyBackquote: "backquote",
}

// Keep the capture grammar in sync with freetype_protocol::Hotkey. The service
// validates again at its configuration boundary, including imported settings.
func recordedShortcut(e ui.InputEvent) (string, error) {
	key := shortcutKeyNames[e.Key]
	function := e.Key >= ui.KeyF1 && e.Key <= ui.KeyF12
	switch {
	case e.Key >= ui.KeyA && e.Key <= ui.KeyZ:
		key = string(rune('a' + e.Key - ui.KeyA))
	case e.Key >= ui.Key0 && e.Key <= ui.Key9:
		key = string(rune('0' + e.Key - ui.Key0))
	case function:
		key = fmt.Sprintf("f%d", e.Key-ui.KeyF1+1)
	}
	if e.Code >= ui.CodeNumpadDivide && e.Code <= ui.CodeNumpadDecimal {
		return "", fmt.Errorf("请使用主键盘上的按键")
	}
	if key == "" || e.Mods&ui.Super != 0 {
		return "", fmt.Errorf("不支持该按键或 Windows 组合键")
	}
	if !function && e.Mods&(ui.Ctrl|ui.Alt) == 0 {
		return "", fmt.Errorf("请同时按住 Ctrl 或 Alt")
	}
	if (e.Mods&ui.Alt != 0 && (e.Key == ui.KeyTab || e.Key == ui.KeyF4 || e.Key == ui.KeySpace)) ||
		(e.Mods == ui.Ctrl && (e.Key == ui.KeyDelete || e.Key == ui.KeyBackspace)) || (e.Mods&(ui.Ctrl|ui.Alt) == ui.Ctrl|ui.Alt && e.Key == ui.KeyDelete) ||
		(e.Mods == ui.Shift && e.Key == ui.KeyF10) {
		return "", fmt.Errorf("该组合已由系统或固定操作保留")
	}
	var parts []string
	for _, mod := range []struct {
		bit  ui.Modifiers
		name string
	}{{ui.Ctrl, "ctrl"}, {ui.Alt, "alt"}, {ui.Shift, "shift"}} {
		if e.Mods&mod.bit != 0 {
			parts = append(parts, mod.name)
		}
	}
	return strings.Join(append(parts, key), "+"), nil
}

func shortcutLabel(value string) string {
	if value == "off" || value == "" {
		return "关闭"
	}
	names := map[string]string{"ctrl": "Ctrl", "alt": "Alt", "shift": "Shift", "space": "空格", "tab": "Tab", "enter": "Enter",
		"backspace": "Backspace", "delete": "Delete", "home": "Home", "end": "End", "pageup": "PgUp", "pagedown": "PgDn",
		"left": "←", "right": "→", "up": "↑", "down": "↓", "period": ".", "comma": ",", "minus": "-", "equal": "=",
		"slash": "/", "semicolon": ";", "quote": "'", "bracketleft": "[", "bracketright": "]", "backslash": "\\", "backquote": "`"}
	parts := strings.Split(value, "+")
	for i, part := range parts {
		if name, ok := names[part]; ok {
			parts[i] = name
		} else {
			parts[i] = strings.ToUpper(part)
		}
	}
	return strings.Join(parts, " + ")
}
