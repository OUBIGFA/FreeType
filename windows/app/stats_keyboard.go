// Adapted from WowType settings/wowtype-config at bb2a04fd573f1e5f2444ee68f8f71b7ea429b3c5.
// Apache-2.0; see third_party/licenses/WowType-KEYBOARD-NOTICE.txt.
// FreeType changes: native mygo rendering, Windows Set-1 scan codes, theme and text scaling.
package main

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

type physicalKey struct {
	scan  int
	label string
	units float32
}

// Port of upstream stats_rows: six ANSI rows, each 15 units wide; zero is a spacer.
// The extended scan bit distinguishes right modifiers and numpad/navigation keys.
var physicalKeyboard = [][]physicalKey{
	{{0x01, "Esc", 1}, {0, "", 1}, {0x3b, "F1", 1}, {0x3c, "F2", 1}, {0x3d, "F3", 1}, {0x3e, "F4", 1}, {0, "", .5},
		{0x3f, "F5", 1}, {0x40, "F6", 1}, {0x41, "F7", 1}, {0x42, "F8", 1}, {0, "", .5}, {0x43, "F9", 1}, {0x44, "F10", 1}, {0x57, "F11", 1}, {0x58, "F12", 1}},
	{{0x29, "`", 1}, {0x02, "1", 1}, {0x03, "2", 1}, {0x04, "3", 1}, {0x05, "4", 1}, {0x06, "5", 1}, {0x07, "6", 1},
		{0x08, "7", 1}, {0x09, "8", 1}, {0x0a, "9", 1}, {0x0b, "0", 1}, {0x0c, "-", 1}, {0x0d, "=", 1}, {0x0e, "Backspace", 2}},
	{{0x0f, "Tab", 1.5}, {0x10, "Q", 1}, {0x11, "W", 1}, {0x12, "E", 1}, {0x13, "R", 1}, {0x14, "T", 1}, {0x15, "Y", 1},
		{0x16, "U", 1}, {0x17, "I", 1}, {0x18, "O", 1}, {0x19, "P", 1}, {0x1a, "[", 1}, {0x1b, "]", 1}, {0x2b, "\\", 1.5}},
	{{0x3a, "Caps Lock", 1.75}, {0x1e, "A", 1}, {0x1f, "S", 1}, {0x20, "D", 1}, {0x21, "F", 1}, {0x22, "G", 1}, {0x23, "H", 1},
		{0x24, "J", 1}, {0x25, "K", 1}, {0x26, "L", 1}, {0x27, ";", 1}, {0x28, "'", 1}, {0x1c, "Enter", 2.25}},
	{{0x2a, "Shift", 2.25}, {0x2c, "Z", 1}, {0x2d, "X", 1}, {0x2e, "C", 1}, {0x2f, "V", 1}, {0x30, "B", 1}, {0x31, "N", 1},
		{0x32, "M", 1}, {0x33, ",", 1}, {0x34, ".", 1}, {0x35, "/", 1}, {0x36, "Shift", 2.75}},
	{{0x1d, "Ctrl", 1.25}, {0x15b, "Win", 1.25}, {0x38, "Alt", 1.25}, {0x39, "Space", 6.25}, {0x138, "Alt", 1.25},
		{0x15c, "Win", 1.25}, {0x15d, "Menu", 1.25}, {0x11d, "Ctrl", 1.25}},
}

func physicalKeyName(scan int) string {
	for _, row := range physicalKeyboard {
		for _, key := range row {
			if key.scan == scan && scan != 0 {
				return key.label
			}
		}
	}
	names := map[int]string{
		0x147: "Home", 0x148: "上箭头", 0x149: "Page Up", 0x14b: "左箭头", 0x14d: "右箭头", 0x14f: "End", 0x150: "下箭头",
		0x151: "Page Down", 0x152: "Insert", 0x153: "Delete", 0x137: "Print Screen", 0x45: "Num Lock", 0x46: "Scroll Lock",
		0x47: "小键盘 7", 0x48: "小键盘 8", 0x49: "小键盘 9", 0x4b: "小键盘 4", 0x4c: "小键盘 5", 0x4d: "小键盘 6",
		0x4f: "小键盘 1", 0x50: "小键盘 2", 0x51: "小键盘 3", 0x52: "小键盘 0", 0x53: "小键盘 .", 0x11c: "小键盘回车",
		0x37: "小键盘 *", 0x135: "小键盘 /", 0x4a: "小键盘 -", 0x4e: "小键盘 +", 0x56: "ISO \\",
	}
	if name := names[scan]; name != "" {
		return name
	}
	return fmt.Sprintf("键位 0x%03X", scan)
}

// Port of stats_heat_level, using division before multiplication to avoid uint64 overflow.
func keyboardHeatLevel(count, maximum uint64) int {
	if count == 0 || maximum == 0 {
		return 0
	}
	if count >= maximum {
		return 4
	}
	for level := uint64(1); level < 4; level++ {
		threshold := maximum/4*level + maximum%4*level/4
		if count <= threshold {
			return int(level)
		}
	}
	return 4
}

func keyboardHeatColors(c *ui.Context, level int) (ui.Color, ui.Color) {
	if c.Preferences().HighContrast {
		if level > 0 {
			return c.Theme().Accent, c.Theme().AccentText
		}
		return c.Theme().Background, c.Theme().Text
	}
	if c.Theme().Dark {
		background := [5]string{"#2b2b30", "#493044", "#704363", "#af71a0", "#e3a6d3"}
		foreground := [5]string{"#b4b4be", "#f6e5f1", "#ffffff", "#18181b", "#18181b"}
		return ui.Hex(background[level]), ui.Hex(foreground[level])
	}
	background := [5]string{"#eceef2", "#fae6f6", "#edbee4", "#c777b6", "#963b84"}
	foreground := [5]string{"#5a5a64", "#4b2544", "#4b2544", "#271324", "#ffffff"}
	return ui.Hex(background[level]), ui.Hex(foreground[level])
}

func statsKeyboard(c *ui.Context, keys map[int]uint64) {
	p := colors(c)
	var total, peak uint64
	var ranked []int
	for scan, count := range keys {
		total += count
		peak = max(peak, count)
		if count > 0 {
			ranked = append(ranked, scan)
		}
	}
	slices.SortFunc(ranked, func(a, b int) int {
		if order := cmp.Compare(keys[b], keys[a]); order != 0 {
			return order
		}
		return cmp.Compare(a, b)
	})
	ui.Column(c).FillWidth().Padding(16, 0).Gap(16).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			ui.Text(c, fmt.Sprintf("共 %d 次按键 · %d 个键位", total, len(ranked))).FontWeight(500).FontFeatures("tnum")
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "少").FontSize(textSize(c, fontCaption)).TextColor(p.muted)
				for level := 0; level < 5; level++ {
					bg, _ := keyboardHeatColors(c, level)
					ui.Box(c).Size(12, 12).Radius(3).Background(bg)
				}
				ui.Text(c, "多").FontSize(textSize(c, fontCaption)).TextColor(p.muted)
			})
		})
		if total == 0 {
			ui.Text(c, "暂无按键记录").FontSize(textSize(c, fontCaption)).TextColor(p.muted)
		}
		drawn := map[int]bool{}
		viewport := ui.ScrollHorizontal(c).Padding(0, 0, scrollGutter, 0).FillWidth()
		available := viewport.Bounds().W
		// 六行均为 15 个单位；按可用宽度同时放大键帽、字和间隔。
		// 窄窗口保留原尺寸及横向滚动，不压扁键帽或缩小文字。
		scale := max(float32(1), available/(15*textSize(c, 40)-4+16))
		viewport.Draw(func(_ *ui.Painter, bounds ui.Rect) {
			// Bounds 是上一帧的尺寸；首次布局或窗口缩放后补一帧取得新宽度。
			if bounds.W != available {
				c.Invalidate()
			}
		})
		viewport.Children(func() {
			ui.Column(c).Shrink(0).Gap(4 * scale).Padding(8 * scale).Radius(8 * scale).Background(p.subtle).Children(func() {
				for rowIndex, row := range physicalKeyboard {
					line := ui.Row(c).Gap(4 * scale).Shrink(0)
					if rowIndex == 0 {
						line.Margin(0, 0, 6*scale, 0)
					}
					line.Children(func() {
						for _, key := range row {
							width, height := (key.units*textSize(c, 40)-4)*scale, textSize(c, 38)*scale
							if key.scan == 0 {
								ui.Box(c).Size(width, height)
								continue
							}
							drawn[key.scan] = true
							count := keys[key.scan]
							bg, fg := keyboardHeatColors(c, keyboardHeatLevel(count, peak))
							ui.Column(c).Label("键位："+key.label).Size(width, height).Shrink(0).Center().
								Background(bg).Border(scale, p.border).Radius(5 * scale).
								Tooltip(fmt.Sprintf("%s：%d 次", physicalKeyName(key.scan), count)).Children(func() {
								ui.Text(c, key.label).FontSize(textSize(c, fontCaption) * scale).FontWeight(500).TextColor(fg)
							})
						}
					})
				}
			})
		})
		var others []int
		for _, scan := range ranked {
			if !drawn[scan] {
				others = append(others, scan)
			}
		}
		keyChip := func(scan int) {
			ui.Row(c).Gap(space1).Padding(1, pillInset).Radius(pillRadius).Background(p.subtle).AlignItems(ui.Center).Children(func() {
				bg, _ := keyboardHeatColors(c, keyboardHeatLevel(keys[scan], peak))
				ui.Box(c).Size(10, 10).Radius(3).Background(bg)
				ui.Text(c, physicalKeyName(scan)).FontSize(textSize(c, fontCaption)).FontWeight(500)
				ui.Text(c, fmt.Sprintf("%d 次", keys[scan])).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum")
			})
		}
		if len(others) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "其他键").FontSize(textSize(c, fontCaption)).FontWeight(500).TextColor(p.muted)
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, scan := range others {
						keyChip(scan)
					}
				})
			})
		}
		if len(ranked) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "使用最多的键").FontSize(textSize(c, fontCaption)).FontWeight(500).TextColor(p.muted)
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, scan := range ranked[:min(5, len(ranked))] {
						keyChip(scan)
					}
				})
			})
		}
		ui.Text(c, "仅统计 FreeType 处理的按键；未接管的按键不会计数；按当前范围最高次数分级；窄窗口可横向滚动").
			FontSize(textSize(c, fontCaption)).TextColor(p.muted).Wrap()
	})
}
