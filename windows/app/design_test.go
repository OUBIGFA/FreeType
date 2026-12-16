package main

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSettingsFontFallbackAndPrivateFamilies(t *testing.T) {
	render := func(text, family string, size float32, weight int) []byte {
		view := ui.NewTester(func(ctx *ui.Context) {
			ctx.SetTheme(settingsTheme(ctx))
			line := ui.Text(ctx, text).FontSize(size).FontWeight(weight)
			if family != "" {
				line.Font(family)
			}
		}, 360, 60)
		view.Frame()
		return view.Image().Pix
	}
	for _, spec := range []struct {
		text   string
		family string
		semi   string
	}{
		{"0123456789", uiDigits, "assets/fonts/GoogleSansCode-Digits-SemiBold.ttf"},
		{"FreeType", uiLatin, "assets/fonts/GoogleSans-Latin-SemiBold.ttf"},
		{"中文输入法", uiChinese, "assets/fonts/NotoSansSC-CJK-SemiBold.ttf"},
	} {
		byWeight := map[int][]byte{}
		for _, weight := range []int{400, 500, 600} {
			actual := render(spec.text, "", 17, weight)
			byWeight[weight] = actual
			if !bytes.Equal(actual, render(spec.text, spec.family, 17, weight)) {
				t.Errorf("%s 字重 %d 未使用 %s", spec.text, weight, spec.family)
			}
			if bytes.Equal(actual, render(spec.text, "Segoe UI", 17, weight)) {
				t.Errorf("%s 字重 %d 回退到了系统字体", spec.text, weight)
			}
		}
		if bytes.Equal(byWeight[400], byWeight[500]) || bytes.Equal(byWeight[500], byWeight[600]) || bytes.Equal(byWeight[400], byWeight[600]) {
			t.Errorf("%s 的 400/500/600 字重未分别命中对应款式", spec.text)
		}
		data, err := settingsFonts.ReadFile(spec.semi)
		if err != nil {
			t.Fatal(err)
		}
		solo := previewFacePrefix + "semi-" + spec.family
		if err := ui.RegisterFont(data, solo); err != nil {
			t.Fatal(err)
		}
		for _, size := range []float32{16, 17, 28} {
			if !bytes.Equal(render(spec.text, "", size, 600), render(spec.text, solo, size, 400)) {
				t.Errorf("%s 在 %.0fpx 字重 600 下触发了合成加粗或未命中半粗字面", spec.text, size)
			}
		}
	}
	names := fontNames()
	if slices.Contains(names, uiDigits) || slices.Contains(names, uiLatin) || slices.Contains(names, uiChinese) {
		t.Fatal("设置窗口的私有字体不应出现在候选字体列表中")
	}
}

func TestSettingsOpaqueRootAndStaticText(t *testing.T) {
	hasSubpixels := func(view *ui.Tester) bool {
		bounds, found := view.Find("FreeType")
		if !found {
			t.Fatal("找不到侧栏品牌文字")
		}
		frame := view.Image()
		for row := int(bounds.Y); row < int(bounds.Y+bounds.H); row++ {
			for col := int(bounds.X); col < int(bounds.X+bounds.W); col++ {
				pixel := frame.RGBAAt(col, row)
				if max(pixel.R, pixel.G, pixel.B)-min(pixel.R, pixel.G, pixel.B) > 12 {
					return true
				}
			}
		}
		return false
	}
	for _, dark := range []bool{false, true} {
		state, _ := newTestSettings()
		var page ui.Color
		view := ui.NewTester(func(ctx *ui.Context) {
			state.view(ctx)
			page = colors(ctx).page
			ctx.Root().Padding(8)
		}, 1000, 900)
		view.SetDark(dark)
		reference := ui.NewTester(func(ctx *ui.Context) {
			ctx.SetTheme(settingsTheme(ctx))
			ctx.Root().Background(colors(ctx).page)
			ui.Text(ctx, "FreeType").FontSize(16).FontWeight(600)
		}, 160, 50)
		reference.SetDark(dark)
		reference.Frame()
		for _, contrast := range []bool{false, true} {
			view.SetPreferences(ui.Preferences{HighContrast: contrast})
			view.Frame()
			pixel := view.Image().RGBAAt(500, 4)
			if pixel.A != 255 || ui.RGB(pixel.R, pixel.G, pixel.B) != page {
				t.Errorf("深色=%v 高对比度=%v 根层底色 %v，应为 %v", dark, contrast, pixel, page)
			}
			if !contrast && hasSubpixels(reference) && !hasSubpixels(view) {
				t.Errorf("深色=%v 实色参照有次像素，设置窗口静止文字却退化为灰度", dark)
			}
		}
	}
}

func TestCompactLabelsStayBelowActionHeight(t *testing.T) {
	view := ui.NewTester(func(ctx *ui.Context) {
		ctx.SetTheme(settingsTheme(ctx))
		ui.Column(ctx).Width(240).AlignItems(ui.Start).Gap(space2).Children(func() {
			statusPill(ctx, "134 MB", pillNeutral).Label("体积")
			statusPill(ctx, "已启用", pillActive).Label("状态")
			keyCap(ctx, "Ctrl").Label("按键")
			miniAction(ctx, "删除").Label("行内")
			statusPill(ctx, "FunASR Model License 1.1", pillNeutral).Label("许可")
		})
	}, 260, 420)
	for _, scale := range []float32{1, 1.5, 2} {
		view.SetPreferences(ui.Preferences{TextScale: scale})
		view.Frame()
		action, _ := view.Find("行内")
		for _, name := range []string{"体积", "状态", "按键", "许可"} {
			bounds, found := view.Find(name)
			if !found || bounds.W > 240 || bounds.H < 13*scale || (name != "许可" && bounds.H >= action.H) {
				t.Errorf("%s 缩放 %.1f 标签 %+v，按钮 %+v", name, scale, bounds, action)
			}
		}
		saveUIFrame(t, fmt.Sprintf("compact-labels-%.1f", scale), view)
	}
}

func TestControlHierarchyAndStableSelection(t *testing.T) {
	options := []string{"关", "仅在候选窗出现时显示"}
	selected := options[0]
	var query string
	var position int
	var number float64
	view := ui.NewTester(func(ctx *ui.Context) {
		ctx.SetTheme(settingsTheme(ctx))
		ui.Column(ctx).FillWidth().Gap(space3).AlignItems(ui.Start).Children(func() {
			miniAction(ctx, "删除").Label("行内")
			actionButton(ctx, "取消").Label("常规")
			primaryAction(ctx, "保存").Label("主要")
			standaloneAction(ctx, "添加").Label("独立主操作")
			settingInput(ctx, &query).Label("输入").Width(200)
			settingSearch(ctx, &query).Label("搜索").Width(200)
			settingSegments(ctx, &position, "浅色", "深色").Label("分段")
			settingNumber(ctx, &number, 0, 100, 1).Label("数字").Width(120)
			settingSelect(ctx, &selected, options).Label("选择").Width(200)
			actionButton(ctx, "下一步").Label("后续")
		})
	}, 460, 660)
	for _, scale := range []float32{1, 1.5, 2} {
		view.SetPreferences(ui.Preferences{TextScale: scale})
		selected = options[0]
		view.Frame()
		before := map[string]ui.Rect{}
		for _, name := range []string{"行内", "常规", "主要", "独立主操作", "输入", "搜索", "分段", "数字", "选择", "后续"} {
			bounds, found := view.Find(name)
			height := float32(28)
			if name == "行内" {
				height = 24
			} else if name == "独立主操作" {
				height = 30
			}
			if !found || (scale == 1 && bounds.H != height) || (scale > 1 && bounds.H < 13*scale*1.4+4) {
				t.Errorf("%s 文字缩放 %.1f，尺寸 %+v", name, scale, bounds)
			}
			before[name] = bounds
		}
		selected = options[1]
		view.Frame()
		for name, bounds := range before {
			if after, ok := view.Find(name); !ok || after != bounds {
				t.Errorf("选项切换造成 %s 移动：%+v → %+v", name, bounds, after)
			}
		}
		saveUIFrame(t, fmt.Sprintf("control-scale-%.1f", scale), view)
	}
}

func TestSettingsActionSizesInContext(t *testing.T) {
	for _, sample := range []struct {
		page, label string
		height      float32
	}{
		{"voice", "语音输入快捷键", 28}, {"voice", "录入语音输入快捷键", 28},
		{"dicts", "导入词库文件", 30}, {"learned", "添加词", 28},
		{"learned", "删除 输入法", 24}, {"learned", "删除选中学习词", 24},
	} {
		state, _ := newTestSettings()
		state.page, state.wordsLoaded = sample.page, true
		state.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}}
		state.selectedWords = map[string]bool{"输入法": true}
		view := ui.NewTester(state.view, 1000, 1400)
		view.Frame()
		if word, ok := view.Find("shu ru fa"); ok {
			view.Move(word.X+1, word.Y+1)
			view.Advance(2 * revealDuration)
			view.Frame()
			saveUIFrame(t, "learned-single-hover", view)
		}
		var bounds ui.Rect
		for _, control := range view.AccessAll() {
			if control.Name == sample.label && control.Focusable {
				bounds = control.Bounds
				break
			}
		}
		if bounds.H != sample.height {
			t.Errorf("%s / %s 应高 %.0f，实际 %+v", sample.page, sample.label, sample.height, bounds)
		}
	}
}

func TestModalWheelDoesNotScrollSettings(t *testing.T) {
	state, _ := newTestSettings()
	state.page = "general"
	state.scrollFor(state.page).Y = 80
	state.confirmRestart = true
	view := ui.NewTester(state.view, 780, 540)
	view.Frame()
	before := state.scrollFor(state.page).Y
	view.Wheel(640, 450, 0, -2)
	view.Frame()
	if !view.HasText("确认重启") || state.scrollFor(state.page).Y != before {
		t.Fatalf("弹窗滚动穿透背景：%.1f → %.1f", before, state.scrollFor(state.page).Y)
	}
}

func TestSearchKeepsKeyboardResultVisible(t *testing.T) {
	state, _ := newTestSettings()
	view := ui.NewTester(state.view, 780, 540)
	view.Frame()
	view.Key(ui.Cmd, ui.KeyK)
	view.Type("输入")
	view.Frame()
	view.Key(0, ui.KeyUp)
	view.Frame()
	if state.searchSelected < 6 || state.searchScroll.Y == 0 {
		t.Fatalf("向上循环到末项时列表未跟随，选中 %d，滚动 %.1f", state.searchSelected, state.searchScroll.Y)
	}
	view.Key(0, ui.KeyDown)
	view.Frame()
	if state.searchSelected != 0 || state.searchScroll.Y > 150 {
		t.Fatalf("向下循环到首项时列表未跟随：%.1f", state.searchScroll.Y)
	}
	saveUIFrame(t, "search-keyboard", view)
}

// 设计约定的回归测试，对应 docs/UI-DESIGN.md。只检查真实渲染出的位置和像素，不比对源码。

func TestDarkSettingsSwitchKnobStaysVisible(t *testing.T) {
	for _, active := range []bool{true, false} {
		t.Run(fmt.Sprintf("active-%v", active), func(t *testing.T) {
			on := true
			view := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(settingsTheme(c))
				switchRow(c, "可辨认的开关", "", &on)
			}, 400, 100)
			view.SetDark(true)
			view.SetWindowActive(active)
			view.Frame()
			var r ui.Rect
			for _, control := range view.AccessAll() {
				if control.Name == "可辨认的开关" && control.Focusable {
					r = control.Bounds
				}
			}
			if r.W == 0 || r.H == 0 {
				t.Fatal("缺少开关")
			}
			check := func() {
				t.Helper()
				knobX := r.X + r.W - r.H/2
				if !on {
					knobX = r.X + r.H/2
				}
				img := view.Image()
				knob := img.RGBAAt(int(knobX), int(r.Y+r.H/2))
				if knob.R != 255 || knob.G != 255 || knob.B != 255 {
					t.Fatalf("圆钮应保持白色：启用=%v 颜色=%v", on, knob)
				}
				// 细边只作轻淡的轮廓提示；顶部仍能辨认，内部保持白色。
				edge := img.RGBAAt(int(knobX), int(r.Y+2))
				if ratio := colorContrast(ui.RGB(knob.R, knob.G, knob.B), ui.RGB(edge.R, edge.G, edge.B)); ratio < 1.15 || ratio > 2.5 {
					t.Fatalf("圆钮边框需轻淡且可见：启用=%v 对比度=%.2f:1", on, ratio)
				}
				if inner := img.RGBAAt(int(knobX), int(r.Y+4)); inner != knob {
					t.Fatalf("边框不能侵入白色圆钮内部：启用=%v 内部颜色=%v", on, inner)
				}
			}
			check()
			saveUIFrame(t, fmt.Sprintf("switch-dark-on-active-%v", active), view)
			view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			view.Advance(300 * time.Millisecond)
			view.Frame()
			if on {
				t.Fatal("点击后开关应关闭")
			}
			check()
			view.Key(0, ui.KeySpace)
			view.Advance(300 * time.Millisecond)
			view.Frame()
			if !on {
				t.Fatal("按空格后开关应重新启用")
			}
			check()
		})
	}
}

// visiblePixels 统计区域内与面板底色不同的像素：次要操作隐藏时应为 0。
func visiblePixels(view *ui.Tester, r ui.Rect, background ui.Color) int {
	img := view.Image()
	scale := float32(img.Bounds().Dx()) / 1000
	area := image.Rect(int(r.X*scale), int(r.Y*scale), int((r.X+r.W)*scale), int((r.Y+r.H)*scale)).Intersect(img.Bounds())
	count := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R != background.R || c.G != background.G || c.B != background.B {
				count++
			}
		}
	}
	return count
}

func TestListRowSecondaryActionRevealsOnHoverAndStaysReachable(t *testing.T) {
	state, _ := newTestSettings()
	state.page = "learned"
	state.wordsLoaded = true
	state.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}}
	view := ui.NewTester(state.view, 1000, 1100)
	view.Frame()
	button, found := view.Find("删除 输入法")
	if !found {
		t.Fatal("单条删除按钮必须留在界面里，供键盘和辅助技术使用")
	}
	reachable := false
	for _, control := range view.AccessAll() {
		reachable = reachable || (control.Name == "删除 输入法" && control.Focusable)
	}
	if !reachable {
		t.Fatal("隐藏时单条删除按钮也必须能用 Tab 聚焦")
	}
	card := ui.Hex("#ffffff")
	if n := visiblePixels(view, button, card); n != 0 {
		t.Fatalf("指针不在行上时单条删除按钮应隐藏，看到 %d 个像素", n)
	}
	view.Move(button.X-200, button.Y+button.H/2)
	view.Advance(300 * time.Millisecond)
	view.Frame()
	if n := visiblePixels(view, button, card); n == 0 {
		t.Fatal("指针悬停在行上时单条删除按钮应显示")
	}
	view.Move(10, 10)
	view.Advance(revealDuration / 2)
	view.Move(button.X-200, button.Y+button.H/2)
	view.Advance(revealDuration)
	if current, ok := view.Find("删除 输入法"); !ok || current != button || visiblePixels(view, button, card) == 0 {
		t.Fatal("中途反向后删除按钮必须原位显示")
	}
	view.SetPreferences(ui.Preferences{ReduceMotion: true})
	view.Move(10, 10)
	view.Frame()
	if visiblePixels(view, button, card) != 0 {
		t.Fatal("减少动态效果时移出列表必须立即隐藏删除按钮")
	}
}

func TestPanelTextsShareOneLeftEdge(t *testing.T) {
	state, _ := newTestSettings()
	state.page = "learned"
	state.wordsLoaded = true
	state.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}}
	view := ui.NewTester(state.view, 1000, 1100)
	view.Frame()
	row, ok1 := view.Find("学习备份")
	title, ok2 := view.Find("添加词")
	header, ok3 := view.Find("学到的词 1 条")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("缺少待核对的文字：行=%v 分组标题=%v 列表标题=%v", ok1, ok2, ok3)
	}
	for name, x := range map[string]float32{"分组标题": title.X, "列表标题": header.X} {
		if math.Abs(float64(x-row.X)) > 1 {
			t.Errorf("%s应与面板内文字左对齐：%.1f / %.1f", name, x, row.X)
		}
	}
}

func TestListDividersKeepRightInset(t *testing.T) {
	state, _ := newTestSettings()
	state.page = "learned"
	state.wordsLoaded = true
	state.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}, {Word: "霜频阁", Pinyin: "shuang pin ge", Freq: 30000}}
	view := ui.NewTester(state.view, 1000, 1100)
	view.Frame()
	batch, ok1 := view.Find("删除选中学习词")
	last, ok2 := view.Find("shuang pin ge")
	if !ok1 || !ok2 {
		t.Fatal("缺少列表控件")
	}
	// 「删除选中」右缘即面板内文字右缘；其右侧 rowInset 内只应是面板底色，细线不能画到面板边。
	right := ui.Rect{X: batch.X + batch.W + 2, Y: batch.Y + batch.H, W: rowInset - 4, H: last.Y + last.H - batch.Y - batch.H}
	if n := visiblePixels(view, right, ui.Hex("#ffffff")); n != 0 {
		t.Fatalf("列表细线应左右各留 %.0f 像素，面板右侧留白里看到 %d 个像素", rowInset, n)
	}
}

func TestMascotPageTextsAlignAndSubItemsIndent(t *testing.T) {
	state, _ := newTestSettings()
	state.mascotDataDir = t.TempDir()
	state.loadMascot()
	state.page = "mascot"
	state.mascotSettings.DisplayMode = "candidate"
	state.mascotSettings.Enabled, state.mascotSettings.ReminderEnabled, state.mascotSettings.MCPEnabled = true, true, true
	view := ui.NewTester(state.view, 1000, 3400)
	view.Frame()
	saveUIFrame(t, "mascot-candidate-mode", view)
	find := func(text string) ui.Rect {
		t.Helper()
		r, ok := view.Find(text)
		if !ok {
			t.Fatalf("缺少 %s", text)
		}
		return r
	}
	row := find("白边粗细")
	for _, text := range []string{"外观与毛色", "毛色与我的猫", "启用宠物", "显示模式", "定时语音提醒"} {
		if x := find(text).X; math.Abs(float64(x-row.X)) > 1 {
			t.Errorf("%s应与面板内文字左对齐：%.1f / %.1f", text, x, row.X)
		}
	}
	// 显示模式展开的跟随设置是它的子项，按一级子项缩进。
	for _, text := range []string{"候选窗方位", "显示宠物", "提醒间隔（分钟）", "MCP 客户端配置"} {
		if x := find(text).X; math.Abs(float64(x-row.X-subIndent)) > 1 {
			t.Errorf("%s应缩进一级子项：%.1f / %.1f", text, x, row.X+subIndent)
		}
	}
}

func TestMascotPreviewShrinksInShortWindows(t *testing.T) {
	for _, tc := range []struct{ window, want float32 }{{0, 280}, {900, 280}, {720, 264}, {540, 174}, {300, 160}} {
		if got := mascotStageHeight(tc.window); got != tc.want {
			t.Errorf("窗口高 %.0f 时预览舞台应为 %.0f，实际 %.0f", tc.window, tc.want, got)
		}
	}
}

func TestDictionaryScrollbarClearsWeights(t *testing.T) {
	state, _ := newTestSettings()
	state.dictionaryName = "测试词库"
	page := DictionaryPage{Total: 50}
	for i := range 50 {
		page.Entries = append(page.Entries, DictionaryEntry{Word: "词语", Pinyin: "ci yu", Weight: uint32(i + 100)})
	}
	state.dictionaryPage = &page
	for _, scale := range []float32{1, 1.5} {
		view := ui.NewTester(state.dictionaryBrowser, 780, 900)
		view.SetPreferences(ui.Preferences{TextScale: scale})
		view.Frame()
		weight, ok := view.Find("权重 100")
		if !ok {
			t.Fatal("缺少权重")
		}
		edge, ok := view.Find("删除选中词库词条")
		if !ok || edge.X+edge.W-weight.X-weight.W < scrollGutter-1 {
			t.Fatalf("滚动条侵入权重列: %+v %+v", weight, edge)
		}
		view.Move(edge.X+edge.W-5, weight.Y+weight.H/2)
		view.Frame()
		saveUIFrame(t, fmt.Sprintf("dictionary-scroll-%.1f", scale), view)
	}
}

func TestBatchSelectionTriStateRowClickAndStaleCleanup(t *testing.T) {
	// 学到的词：点击行文字勾选、三态全选/反选、单条删除后清理选中集合、确认弹窗显示数量。
	state, b := newTestSettings()
	state.page = "learned"
	state.wordsLoaded = true
	state.words = []UserWord{
		{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000},
		{Word: "霜频阁", Pinyin: "shuang pin ge", Freq: 30000},
	}
	b.words = append([]UserWord(nil), state.words...)
	view := ui.NewTester(state.view, 1000, 1200)
	view.Frame()

	// 点击行内拼音区域即可切换勾选，不必精确点中 16px 复选框。
	if err := view.Click("shu ru fa"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !state.selectedWords["输入法"] || len(state.selectedWords) != 1 {
		t.Fatalf("点击学习词行应切换勾选：%+v", state.selectedWords)
	}
	if !view.HasText("已选 1 条") || !view.HasText("取消选择") {
		t.Fatalf("部分选中时应显示已选数量与取消选择：%q", view.Texts())
	}
	saveUIFrame(t, "learned-selected-mixed", view)

	// 确认删除弹窗应包含选中的条数。
	if err := view.Click("删除选中学习词"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("删除选中的 1 个词的学习记录和搭配；可用学习备份恢复") {
		t.Fatalf("学习词批量删除弹窗应显示选中数量：%q", view.Texts())
	}
	if err := view.Click("取消"); err != nil {
		t.Fatal(err)
	}
	view.Frame()

	// 从混选状态点一次「全选当前学习词」应全选全部可见词条；再点一次取消全选。
	if err := view.Click("全选当前学习词"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedWords) != 2 || !view.HasText("已选 2 条") {
		t.Fatalf("三态全选应选中全部 2 条：%v %q", state.selectedWords, view.Texts())
	}
	if err := view.Click("全选当前学习词"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedWords) != 0 || view.HasText("取消选择") {
		t.Fatalf("再次点击全选应清空当前结果勾选：%v %q", state.selectedWords, view.Texts())
	}

	// 单条删除已勾选词条后，selectedWords 不得残留陈旧勾选。
	if err := view.Click("shu ru fa"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("删除 输入法"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedWords) != 0 || view.HasText("已选") {
		t.Fatalf("单条删除后应清理失效选中项：%v %q", state.selectedWords, view.Texts())
	}

	// 快捷短语：行点击勾选、三态全选、取消选择与陈旧选中清理。
	state.phrases = []QuickPhrase{
		{Code: "dz", Text: "北京市", Weight: 10},
		{Code: "yx", Text: "test@example.com", Weight: 20},
	}
	b.phrases = append([]QuickPhrase(nil), state.phrases...)
	state.page = "phrases"
	view.Frame()
	if err := view.Click("北京市"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !state.selectedPhrases[phraseSelectionKey(state.phrases[0])] || !view.HasText("已选 1 条") {
		t.Fatalf("点击短语行应切换勾选：%v %q", state.selectedPhrases, view.Texts())
	}
	saveUIFrame(t, "phrases-selected-mixed", view)
	if err := view.Click("取消选择短语"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedPhrases) != 0 {
		t.Fatalf("点击取消选择应清空短语勾选：%v", state.selectedPhrases)
	}
	if err := view.Click("全选当前短语"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedPhrases) != 2 {
		t.Fatalf("全选短语失败：%v", state.selectedPhrases)
	}
	if err := view.Click("删除 dz 1"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.selectedPhrases) != 1 || state.selectedPhrases[phraseSelectionKey(state.phrases[0])] == false {
		t.Fatalf("删除单条短语后应仅保留仍存在的选中项：%v", state.selectedPhrases)
	}

	// 词库浏览：点击行文字切换勾选与取消选择。
	state.page = "dicts"
	state.dictionaryName = "专业词库"
	state.dictionaryPage = &DictionaryPage{
		Dictionary: Dictionary{Name: "专业词库", Entries: 2, Enabled: true},
		Total:      2,
		Entries: []DictionaryEntry{
			{Word: "研究", Pinyin: "yan jiu", Weight: 1000},
			{Word: "临床试验", Pinyin: "lin chuang shi yan", Weight: 800},
		},
	}
	state.dictionarySelected = map[string]bool{}
	view = ui.NewTester(state.dictionaryBrowser, 1000, 900)
	view.Frame()
	if err := view.Click("yan jiu"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !state.dictionarySelected[dictionaryEntryKey(state.dictionaryPage.Entries[0])] || !view.HasText("已选 1 条") {
		t.Fatalf("点击词库行应切换勾选：%v %q", state.dictionarySelected, view.Texts())
	}
	if err := view.Click("取消选择词库词条"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if len(state.dictionarySelected) != 0 {
		t.Fatalf("取消选择应清空词库勾选：%v", state.dictionarySelected)
	}
}

// 浅色主题的按钮强调色与整体浅色配色受项目工作约定锁定，后续视觉改动不得偏移。
func TestLightThemePaletteAndAccentStayLocked(t *testing.T) {
	var gotPalette palette
	var gotTheme *ui.Theme
	view := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(settingsTheme(c))
		gotPalette = colors(c)
		gotTheme = c.Theme()
	}, 200, 100)
	view.SetDark(false)
	view.Frame()
	wantPalette := palette{
		page:      ui.Hex("#f5f5f7"),
		pageHover: ui.Hex("#ececf0"),
		chosen:    ui.Hex("#e6e6ea"),
		card:      ui.Hex("#ffffff"),
		cardHover: ui.Hex("#f5f5f7"),
		border:    ui.Hex("#dedee2"),
		text:      ui.Hex("#181818"),
		muted:     ui.Hex("#6a6a6a"),
		subtle:    ui.Hex("#f2f2f4"),
	}
	if gotPalette != wantPalette {
		t.Fatalf("浅色配色发生偏移：\ngot = %+v\nwant= %+v", gotPalette, wantPalette)
	}
	for name, pair := range map[string][2]ui.Color{
		"Accent":         {gotTheme.Accent, ui.Hex("#27272a")},
		"AccentText":     {gotTheme.AccentText, ui.Hex("#ffffff")},
		"Focus":          {gotTheme.Focus, ui.Hex("#27272a")},
		"Surface":        {gotTheme.Surface, ui.Hex("#f2f2f4")},
		"SurfaceHover":   {gotTheme.SurfaceHover, ui.Hex("#e8e8eb")},
		"SurfacePressed": {gotTheme.SurfacePressed, ui.Hex("#dedee2")},
		"Border":         {gotTheme.Border, ui.Hex("#cfcfd4")},
		"brandPink":      {brandPink, ui.Hex("#ffb3fa")},
		"inkOnPink":      {inkOnPink, ui.Hex("#18181b")},
	} {
		if pair[0] != pair[1] {
			t.Errorf("浅色 %s 颜色偏移：got=%v want=%v", name, pair[0], pair[1])
		}
	}
}

// 验证所有状态胶囊和深浅错误文字满足 WCAG AA 4.5:1 文本对比度。
func TestStatusPillAndErrorContrastMeetAA(t *testing.T) {
	for _, dark := range []bool{false, true} {
		var p palette
		var th *ui.Theme
		view := ui.NewTester(func(c *ui.Context) {
			c.SetTheme(settingsTheme(c))
			p = colors(c)
			th = c.Theme()
		}, 200, 100)
		view.SetDark(dark)
		view.Frame()
		pairs := []struct {
			name   string
			fg, bg ui.Color
		}{
			{"pillNeutral", p.muted, p.subtle},
			{"pillActive", p.text, p.chosen},
			{"pillWarning", p.text, p.card},
			{"pillDanger", th.Danger, p.card},
			{"errorText", th.Danger, p.card},
		}
		for _, tc := range pairs {
			if ratio := colorContrast(tc.fg, tc.bg); ratio < 4.5 {
				t.Errorf("dark=%v %s 对比度不足：%.2f:1 (需 >= 4.5:1)", dark, tc.name, ratio)
			}
		}
	}
}

// 验证 (i) 信息提示按钮可被键盘聚焦，且分组标题与面板内文字仍保持左对齐。
func TestSectionInfoHintStaysAlignedAndKeyboardFocusable(t *testing.T) {
	state, _ := newTestSettings()
	state.page = "learned"
	state.wordsLoaded = true
	view := ui.NewTester(state.view, 1000, 1100)
	view.Frame()
	rowBounds, ok1 := view.Find("学习备份")
	titleBounds, ok2 := view.Find("添加词")
	if !ok1 || !ok2 {
		t.Fatalf("缺少对齐参考文字：row=%v title=%v", ok1, ok2)
	}
	if math.Abs(float64(titleBounds.X-rowBounds.X)) > 1 {
		t.Fatalf("带 (i) 图标的分组标题应与面板内文字左对齐：%.1f / %.1f", titleBounds.X, rowBounds.X)
	}
	focusable := false
	for _, ctrl := range view.AccessAll() {
		if ctrl.Name == "添加词格式说明" && ctrl.Focusable {
			focusable = true
			break
		}
	}
	if !focusable {
		t.Fatal("添加词旁的 (i) 信息提示按钮必须支持键盘聚焦")
	}
}

// 验证同步配额提示不再在分组面板内套底色框。
func TestSyncCorruptBackupRecoveryPreservesOtherFiles(t *testing.T) {
	state, _ := newTestSettings()
	view := ui.NewTester(func(ctx *ui.Context) {
		ctx.SetTheme(settingsTheme(ctx))
		state.syncRecoveryActions(ctx, "plan", "sync-backup.json：云端备份缺少同步信息", false)
	}, 460, 200)
	view.Frame()
	if !view.HasText("重试同步") || !view.HasText("刷新设备列表") || view.HasText("以本机数据重置云端") {
		t.Fatal(view.Texts())
	}
	saveUIFrame(t, "sync-corrupt-backup", view)
}

func TestSyncQuotaNoticeAvoidsNestedBox(t *testing.T) {
	for _, dark := range []bool{false, true} {
		state, _ := newTestSettings()
		state.syncDir = t.TempDir()
		state.loadSync()
		state.sync.Enabled, state.sync.Automatic, state.sync.DailyLimit = true, true, 5
		state.autoSyncStatus = autoSyncState{
			Message: "今日自动同步次数已用完",
			Day:     time.Now().Format("2006-01-02"),
			Count:   5,
		}
		state.page = "sync"
		view := ui.NewTester(state.view, 1000, 1400)
		view.SetDark(dark)
		view.Frame()
		notice, ok := view.Find("今日自动同步次数已用完")
		if !ok {
			t.Fatalf("dark=%v 缺少配额提示", dark)
		}
		// 取标题右侧空白区域，确认背景保持面板底色而非嵌套 subtle 底色块。
		wantCard := ui.Hex("#ffffff")
		if dark {
			wantCard = ui.Hex("#222225")
		}
		px := view.Image().RGBAAt(int(notice.X+notice.W+24), int(notice.Y+notice.H/2))
		if px.R != wantCard.R || px.G != wantCard.G || px.B != wantCard.B {
			t.Fatalf("dark=%v 配额提示不应嵌套底色框：got=%v want=%v", dark, px, wantCard)
		}
	}
}
