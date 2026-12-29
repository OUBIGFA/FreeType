package main

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// 离屏截图来自生产视图，不启动设置窗口或接触用户当前桌面。
func saveUIFrame(test *testing.T, name string, view *ui.Tester) {
	test.Helper()
	directory := os.Getenv("FREETYPE_SNAPSHOT_DIR")
	if directory == "" {
		return
	}
	file, err := os.Create(filepath.Join(directory, name+".png"))
	if err != nil {
		test.Fatal(err)
	}
	encodeErr := png.Encode(file, view.Image())
	closeErr := file.Close()
	if encodeErr != nil || closeErr != nil {
		test.Fatalf("截图失败：%v，关闭文件：%v", encodeErr, closeErr)
	}
}

func TestInputFeatureManagementViewsRenderRealControls(test *testing.T) {
	for _, dark := range []bool{false, true} {
		s, b := newTestSettings()
		b.dicts = []Dictionary{{Name: "专业词库", Entries: 120, Enabled: true, Source: "Rime · 医学.dict.yaml", Description: "日常医学用词"}}
		s.refresh()
		s.page, s.dictionaryName, s.dictionaryRename, s.dictionaryDescription = "dicts", "专业词库", "专业词库", "日常医学用词"
		s.dictionaryPage = &DictionaryPage{Dictionary: b.dicts[0], Total: 120, Entries: []DictionaryEntry{{Word: "研究", Pinyin: "yan jiu", Weight: 1000}, {Word: "临床试验", Pinyin: "lin chuang shi yan", Weight: 800}}}
		s.dictionarySelected = map[string]bool{}
		view := ui.NewTester(s.view, 1100, 1100)
		view.SetDark(dark)
		view.Frame()
		for _, label := range []string{"保存名称与说明", "搜索词库词条", "词库下一页", "删除选中词库词条"} {
			if _, found := view.Find(label); !found {
				test.Fatalf("管理控件缺失：%s", label)
			}
		}
		saveUIFrame(test, fmt.Sprintf("input-feature-dictionary-%t", dark), view)
		s.page = "features"
		s.locateSetting(setting("features/英文拼写建议"))
		view.Frame()
		view.Frame()
		if _, found := view.Find("英文拼写建议"); !found {
			test.Fatal("英文候选开关不可见")
		}
		saveUIFrame(test, fmt.Sprintf("input-feature-options-%t", dark), view)
		s.page = "sync"
		s.locatedSetting, s.settingQuery, s.revealSetting = "", "", false
		*s.scrollFor(s.page) = ui.ScrollState{}
		s.syncLoaded = true
		s.syncPreview = &SyncMergePreview{Added: 2, Updated: 1, Deleted: 1, Conflicts: 1, Details: []string{"删除 常用语：旧条目", "新增 学习：新用词"}}
		view = ui.NewTester(s.view, 1100, 2600)
		view.SetDark(dark)
		view.Frame()
		if !view.HasText("确认合并") || !view.HasText("整份替换本机数据") {
			test.Fatalf("同步预览缺少明确的恢复方式：%q", view.Texts())
		}
		saveUIFrame(test, fmt.Sprintf("input-feature-sync-%t", dark), view)
	}
}

func TestSettingsRowsShareInsetsAndTitleAlignment(test *testing.T) {
	checked := false
	view := ui.NewTester(func(context *ui.Context) {
		context.SetTheme(settingsTheme(context))
		ui.Column(context).FillWidth().Children(func() {
			ui.Column(context).Label("普通行").Children(func() { row(context, "普通标题", "", nil) })
			ui.Column(context).Label("开关行").Children(func() { switchLine(context, "开关标题", "", &checked, false) })
			ui.Column(context).Label("子级行").Children(func() { subRow(context, "子级标题", "", nil) })
			ui.Column(context).Label("子级开关行").Children(func() { switchLine(context, "子级开关标题", "", &checked, true) })
		})
	}, 640, 480)
	for _, pair := range [][4]string{
		{"普通行", "普通标题", "开关行", "开关标题"},
		{"子级行", "子级标题", "子级开关行", "子级开关标题"},
	} {
		first, _ := view.Find(pair[0])
		firstTitle, _ := view.Find(pair[1])
		second, _ := view.Find(pair[2])
		secondTitle, _ := view.Find(pair[3])
		if math.Abs(float64(first.H-second.H)) > 1 || math.Abs(float64(firstTitle.X-secondTitle.X)) > 1 || math.Abs(float64(firstTitle.Y-first.Y-secondTitle.Y+second.Y)) > 1 {
			test.Errorf("同级设置行必须共用高度、左边缘和标题基线：%+v / %+v，标题 %+v / %+v", first, second, firstTitle, secondTitle)
		}
	}
}

func TestSettingsSubLevelsIndentProgressively(test *testing.T) {
	state, _ := newTestSettings()
	state.page = "features"
	state.config.PredictNext, state.config.PredictSpace, state.config.PredictDigits = true, true, true
	view := ui.NewTester(state.view, 1000, 1400)
	view.Frame()
	parent, ok1 := view.Find("上屏联想")
	for _, labels := range [][2]string{{"空格选联想词", "双击空格键选词"}, {"数字键选联想词", "仅主键盘数字键选词"}} {
		child, ok2 := view.Find(labels[0])
		grandchild, ok3 := view.Find(labels[1])
		if !ok1 || !ok2 || !ok3 {
			test.Fatalf("联想层级设置项缺失：parent=%v child=%v grandchild=%v", ok1, ok2, ok3)
		}
		if !(parent.X < child.X && child.X < grandchild.X) {
			test.Fatalf("一、二、三级设置标题应逐级缩进：parent=%.1f child=%.1f grandchild=%.1f", parent.X, child.X, grandchild.X)
		}
	}
	state.locateSetting(setting("features/上屏联想"))
	view = ui.NewTester(state.view, 1000, 900)
	view.Frame()
	view.Frame()
	saveUIFrame(test, "prediction-main-digits", view)
	view.SetDark(true)
	view.Frame()
	saveUIFrame(test, "prediction-main-digits-dark", view)
}

func TestCandidateSelectionPaletteMatchesStylesInEveryAppearance(test *testing.T) {
	for _, dark := range []bool{false, true} {
		theme := ui.LightTheme()
		if dark {
			theme = ui.DarkTheme()
		}
		for _, id := range []string{"pink", "blue", "green", "sogou"} {
			style := candidateStyle(id, dark)
			if id == "pink" {
				if !style.block || style.fill != brandPink || style.text != ui.Hex("#18181b") {
					test.Errorf("dark=%v：默认粉色预览必须使用 #FFB3FA 底深色字，得到 %+v", dark, style)
				}
			}
			if id == "green" {
				if !style.block || style.fill != ui.Hex("#03d468") || style.text != ui.Hex("#ffffff") {
					test.Errorf("dark=%v：微信绿预览必须使用 #03D468 绿底白字，得到 %+v", dark, style)
				}
			}
			background := theme.Background
			if style.block {
				background = style.fill
			}
			minimum := 4.5
			if id == "green" {
				// 保留鲜亮绿底白字，同时防止对比度退回原先较浅的绿色。
				minimum = 1.95
			}
			if contrast := colorContrast(style.text, background); contrast < minimum {
				test.Errorf("%s dark=%v：候选文字对比度 %.2f:1，需至少 %.1f:1", id, dark, contrast, minimum)
			}
		}
	}

	cfg := defaultConfig()
	cfg.CandidateStyle = "custom"
	cfg.CandidateSkin = CandidateSkin{
		Background: "#fbf8f1",
		Border:     "#e2d9c8",
		Text:       "#2c261f",
		Muted:      "#7a7062",
		Accent:     "#b45309",
		AccentText: "#ffffff",
		AccentFill: true,
	}
	ct := resolveCandidateTheme(cfg, false)
	if !ct.block || ct.background != ui.Hex("#fbf8f1") || ct.border != ui.Hex("#e2d9c8") || ct.accent != ui.Hex("#b45309") {
		test.Fatalf("自定义皮肤解析不正确：%+v", ct)
	}
	cfg.CandidateSkin.AccentFill = false
	ctNoFill := resolveCandidateTheme(cfg, true)
	if ctNoFill.block || ctNoFill.text != ui.Hex("#2c261f") {
		test.Fatalf("关闭底色块后应保留正文颜色并取消底色块：%+v", ctNoFill)
	}
}

func TestSettingsSearchResultsCanBeSelectedWithKeyboard(test *testing.T) {
	state, backend := newTestSettings()
	view := ui.NewTester(state.view, 780, 540)
	if err := view.Click("搜索全部设置"); err != nil {
		test.Fatal(err)
	}
	view.Type("自动加空格")
	view.Key(0, ui.KeyTab)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if state.page != "typing" || state.settingQuery != "" {
		test.Fatalf("Tab 和 Enter 应打开第一个搜索结果：page=%s query=%q", state.page, state.settingQuery)
	}
	if backend.last("set_config") != nil {
		test.Fatal("键盘定位设置不能替用户修改配置")
	}
}

func TestSettingsNavigationCanBeSelectedWithKeyboard(test *testing.T) {
	state, _ := newTestSettings()
	view := ui.NewTester(state.view, 1000, 900)
	view.Key(0, ui.KeyTab)
	view.Key(0, ui.KeyTab)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if state.page != "candidates" {
		test.Fatalf("侧边栏必须支持 Tab 和 Enter：page=%s", state.page)
	}
}

func TestCandidatePreviewCentersWhenItFits(test *testing.T) {
	state, _ := newTestSettings()
	state.page = "candidates"
	for _, horizontal := range []bool{true, false} {
		state.config.Horizontal = horizontal
		view := ui.NewTester(state.view, 1024, 900)
		stage, stageOK := view.Find("候选预览区域")
		popup, popupOK := view.Find("候选预览窗口")
		if !stageOK || !popupOK || popup.W >= stage.W || math.Abs(float64(2*(popup.X-stage.X)+popup.W-stage.W)) > 2 {
			test.Errorf("横排=%v：预览应在区域内居中：区域=%+v，预览=%+v", horizontal, stage, popup)
		}
	}
}

func TestCandidatePreviewCoversTopEdgeWhileSettingsScroll(test *testing.T) {
	state, _ := newTestSettings()
	state.page = "candidates"
	state.config.SentenceEditor = true
	view := ui.NewTester(state.view, 1100, 900)
	for _, offset := range []float32{160, 300, 480} {
		state.scrollFor(state.page).Y = offset
		view.Frame()
		view.Frame()
		saveUIFrame(test, fmt.Sprintf("preview-top-%d", int(offset)), view)
		image := view.Image()
		background := image.At(250, 33)
		var exposed int
		for y := 32; y < 36; y++ {
			for x := 280; x < 1050; x++ {
				if image.At(x, y) != background {
					exposed++
				}
			}
		}
		if exposed != 0 {
			test.Errorf("滚动 %.0f 后顶部空隙露出 %d 个下层像素", offset, exposed)
		}
	}
}

func TestCandidatePreviewTracksEditorPositionAndVisibleOptions(test *testing.T) {
	state, _ := newTestSettings()
	state.page = "candidates"
	view := ui.NewTester(state.view, 1100, 1000)
	if _, ok := view.Find("整句编辑区预览"); ok {
		test.Fatal("关闭时不应显示编辑区")
	}
	state.config.SentenceEditor = true
	for _, position := range []string{"below", "above"} {
		state.config.SentenceEditorPosition = position
		view.Frame()
		editor, ok := view.Find("整句编辑区预览")
		popup, _ := view.Find("候选预览窗口")
		if !ok || (position == "below" && editor.Y < popup.Y+popup.H) || (position == "above" && editor.Y+editor.H > popup.Y) {
			test.Fatalf("编辑区位置未同步：%s %+v %+v", position, editor, popup)
		}
		saveUIFrame(test, "candidate-editor-"+position, view)
	}
	state.config.PinBadge = "pushpin"
	state.config.InlinePreedit = "raw"
	state.config.CandidatePreedit = false
	view.Frame()
	if _, ok := view.Find("固定排位图钉"); !ok || !view.HasText("nihao│") || view.HasText("ni hao") {
		test.Fatalf("角标或预编辑未同步：%q", view.Texts())
	}
	state.config.PinBadge = "off"
	state.config.InlinePreedit = "off"
	view.Frame()
	if _, ok := view.Find("固定排位图钉"); ok || view.HasText("nihao│") {
		test.Fatal("关闭后仍显示预览")
	}
	state.config.CandidateFollow = false
	before, _ := view.Find("候选预览窗口")
	if err := view.Click("移动示例光标"); err != nil {
		test.Fatal(err)
	}
	view.Frame()
	after, _ := view.Find("候选预览窗口")
	if before.X != after.X {
		test.Fatal("不跟随光标时不应移动候选预览")
	}
	state.config.CandidateFollow = true
	view.Frame()
	after, _ = view.Find("候选预览窗口")
	if before.X == after.X {
		test.Fatal("开启跟随后应跟随示例光标")
	}
	state.config.FontSize, state.config.PageSize = 36, 10
	state.config.CandidateSingleLine = false
	view.Frame()
	wrapped, _ := view.Find("候选预览窗口")
	state.config.CandidateSingleLine = true
	view.Frame()
	single, _ := view.Find("候选预览窗口")
	if wrapped.H <= single.H {
		test.Fatalf("关闭单行后应换行：%+v %+v", wrapped, single)
	}
}

func TestCandidatePreviewKeepsLargeCandidatesReadableAndScrollable(test *testing.T) {
	state, _ := newTestSettings()
	state.page = "candidates"
	state.config.FontSize, state.config.PageSize, state.config.Horizontal = 36, 10, true
	view := ui.NewTester(state.view, 780, 720)
	view.Frame()
	saveUIFrame(test, "candidate-large-before-scroll", view)
	first, found := view.Find("你好")
	if !found || first.W < 60 || first.X < 236 || first.X+first.W > 756 {
		test.Errorf("大字号候选不能被挤窄或画出页面：%+v，存在=%v", first, found)
	}
	preedit, found := view.Find("ni hao")
	if !found {
		test.Fatal("预览必须显示预编辑文字")
	}
	before, found := view.Find("›")
	if !found {
		test.Fatal("预览必须包含下一页箭头")
	}
	view.Scroll(700, preedit.Y+preedit.H+16, 10000, 0)
	view.Frame()
	after, found := view.Find("›")
	if !found || after.X >= before.X || after.X < 236 || after.X+after.W > 756 {
		test.Errorf("横向滚动后应能看到最后的翻页箭头：before=%+v after=%+v", before, after)
	}
	saveUIFrame(test, "candidate-large-after-scroll", view)
}

func TestSettingsExplicitHeadingsFollowWindowsTextScale(test *testing.T) {
	state, _ := newTestSettings()
	view := ui.NewTester(state.view, 1000, 720)
	before, found := view.Find("FreeType 输入法")
	if !found {
		test.Fatal("没有输入法状态标题")
	}
	view.SetPreferences(ui.Preferences{TextScale: 1.5})
	after, found := view.Find("FreeType 输入法")
	if !found || after.H < before.H*1.3 {
		test.Fatalf("系统文字放大时，显式标题也应放大：before=%+v after=%+v", before, after)
	}
}

func TestSettingsHighContrastKeepsVisibleSurfaceBoundaries(test *testing.T) {
	for _, dark := range []bool{false, true} {
		var actual palette
		view := ui.NewTester(func(context *ui.Context) {
			context.SetTheme(settingsTheme(context))
			actual = colors(context)
		}, 780, 540)
		view.SetDark(dark)
		view.SetPreferences(ui.Preferences{HighContrast: true})
		if contrast := colorContrast(actual.border, actual.card); contrast < 3 {
			test.Errorf("高对比度下不能继续使用浅灰面板边界：dark=%v contrast=%.2f:1", dark, contrast)
		}
	}
}

func TestSettingsNarrowActionsStayInsideThePage(test *testing.T) {
	cases := []struct {
		page, target string
		controls     []string
	}{
		{"features", "features/指定软件规则", []string{"切入时", "添加 / 更新", "刷新程序列表"}},
		{"features", "features/Vim 程序", []string{"Vim 程序名", "添加 Vim 程序", "移除 Vim 程序 code.exe"}},
		{"dicts", "dicts/词库词条", []string{"保存名称与说明", "搜索词库词条", "词库上一页", "词库下一页", "删除选中词库词条"}},
		{"about", "about/检查更新", []string{"检查软件更新", "立即更新"}},
		{"candidates", "candidates/字体", []string{"字体", "恢复默认"}},
		{"candidates", "candidates/候选间距", []string{"紧凑", "恢复默认间距"}},
		{"candidates", "candidates/窗口左右边距", []string{"窗口左右边距"}},
		{"candidates", "candidates/候选词上下留白", []string{"候选词上下留白"}},
		{"candidates", "candidates/自定义配色", []string{"窗口背景", "选中背景", "选中文字", "恢复默认配色"}},
		{"typing", "typing/翻页键", []string{"- =", "[ ]", ", .", "Tab"}},
		{"sync", "sync/同步计划", []string{"保存同步计划", "立即同步", "打开恢复前备份", "今日自动尝试"}},
	}
	for _, scale := range []float32{1, 1.5} {
		for _, item := range cases {
			test.Run(fmt.Sprintf("%s/%s/scale-%.1f", item.page, item.target, scale), func(test *testing.T) {
				state, backend := newTestSettings()
				state.syncDir = test.TempDir()
				state.loadSync()
				state.sync.Enabled, state.sync.Automatic = true, true
				state.config.AppPresets = true
				state.config.VimModeApps = []string{"code.exe", "gvim.exe"}
				state.config.FontFamily = "SimSun"
				if item.target == "candidates/自定义配色" {
					state.config.CandidateStyle = "custom"
				}
				backend.dicts = []Dictionary{
					{Name: "专业词库", Entries: 120, Enabled: true, Source: "Rime · 医学.dict.yaml", Description: "日常医学用词"},
					{Name: "停用词库", Entries: 45, Enabled: false},
				}
				state.dicts = backend.dicts
				state.dictionaryName, state.dictionaryRename, state.dictionaryDescription = "专业词库", "专业词库", "日常医学用词"
				state.dictionaryPage = &DictionaryPage{
					Dictionary: backend.dicts[0],
					Total:      120,
					Entries: []DictionaryEntry{
						{Word: "研究", Pinyin: "yan jiu", Weight: 1000},
						{Word: "临床试验", Pinyin: "lin chuang shi yan", Weight: 800},
					},
				}
				state.dictionarySelected = map[string]bool{}
				state.locateSetting(setting(item.target))
				view := ui.NewTester(state.view, 780, 1400)
				view.SetPreferences(ui.Preferences{TextScale: scale})
				state.locateSetting(setting(item.target))
				view.Frame()
				for _, control := range item.controls {
					bounds, found := view.Find(control)
					if !found || bounds.W <= 1 || bounds.X < 236 || bounds.X+bounds.W > 756 {
						test.Errorf("%s 在最小宽度下必须完整保留：%+v，存在=%v", control, bounds, found)
					}
				}
				saveUIFrame(test, fmt.Sprintf("%s-narrow-scale-%.1f", strings.ReplaceAll(item.target, "/", "-"), scale), view)
			})
		}
	}
}

func TestSettingsSyncFormsUseAvailableWidthWithoutRightSideBlankGap(test *testing.T) {
	for _, provider := range []string{"webdav", "s3"} {
		test.Run(provider, func(test *testing.T) {
			state, _ := newTestSettings()
			state.syncDir = test.TempDir()
			state.loadSync()
			state.sync.Enabled, state.sync.Provider = true, provider
			state.locateSetting(setting("sync/同步服务"))
			view := ui.NewTester(state.view, 1280, 1000)
			view.Frame()
			label := "地址"
			if provider == "s3" {
				label = "服务地址"
			}
			for _, node := range view.AccessAll() {
				if node.Name == label && node.Focusable {
					if node.Bounds.W < 680 {
						test.Fatalf("%s 宽屏输入框不能留出右侧大片空白：%+v", provider, node.Bounds)
					}
					return
				}
			}
			test.Fatalf("未找到 %s 输入框", label)
		})
	}
}

func TestSettingsSyncInputsKeepTheCaretInsideNarrowPages(test *testing.T) {
	state, _ := newTestSettings()
	state.syncDir = test.TempDir()
	state.loadSync()
	state.sync.Enabled, state.sync.Provider = true, "s3"
	state.locateSetting(setting("sync/同步服务"))
	view := ui.NewTester(state.view, 780, 1400)
	if err := view.Click("Secret Key"); err != nil {
		test.Fatal(err)
	}
	view.Type(strings.Repeat("x", 80))
	caret, found := view.TextCaret()
	if !found || caret.X < 236 || caret.X+caret.W > 756 {
		test.Fatalf("长密钥的插入光标必须留在页面内：%+v，存在=%v", caret, found)
	}
	saveUIFrame(test, "sync-s3-long-input", view)
}

func TestSyncRecoveryActionsStayInsideNarrowPage(test *testing.T) {
	for _, scale := range []float32{1, 1.5} {
		test.Run(fmt.Sprintf("scale-%.1f", scale), func(test *testing.T) {
			state, _ := newTestSettings()
			state.syncDir = test.TempDir()
			state.loadSync()
			state.sync.Enabled, state.sync.Automatic = true, true
			state.autoSyncStatus = autoSyncState{Failed: true, Message: "同步记录与备份正文不一致"}
			state.confirmSyncResetCloud = true
			state.locateSetting(setting("sync/同步计划"))
			view := ui.NewTester(state.view, 780, 1400)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			state.locateSetting(setting("sync/同步计划"))
			view.Frame()
			for _, label := range []string{"重建本机同步记录并重试", "查看云端备份", "以本机数据重置云端", "确认以本机重置云端"} {
				bounds, found := view.Find(label)
				if !found || bounds.W <= 1 || bounds.X < 236 || bounds.X+bounds.W > 756 {
					test.Errorf("%s 在窄屏同步故障恢复面板下越界：%+v，存在=%v", label, bounds, found)
				}
			}
		})
	}
}

func TestSettingsPageLayoutMatrix(test *testing.T) {
	for _, page := range pages {
		test.Run(page.ID, func(test *testing.T) {
			state, _ := newTestSettings()
			state.resources = os.Getenv("FREETYPE_UI_RESOURCES")
			state.syncDir = test.TempDir()
			state.loadSync()
			state.sync.Enabled, state.sync.Automatic, state.sync.Encrypt = true, true, true
			state.config.AppPresets, state.config.Fuzzy, state.config.Shuangpin, state.config.Autospace = true, true, true, true
			state.config.StatusBar, state.config.PredictNext, state.config.ClipboardHistory = true, true, true
			state.wordsLoaded = true
			state.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}, {Word: "霜频阁", Pinyin: "shuang pin ge", Freq: 30000}}
			state.page = page.ID
			view := ui.NewTester(state.view, 1000, 900)
			for _, dark := range []bool{false, true} {
				for _, size := range []struct {
					name            string
					width, height   int
					text, zoom, dpi float32
				}{
					{"normal", 1000, 900, 1, 1, 1},
					{"minimum", 780, 540, 1, 1, 1},
					{"large-text", 780, 720, 1.5, 1, 1},
					{"double-text", 780, 540, 2, 1, 1},
					{"contrast", 1000, 900, 1, 1, 1},
					{"zoom", 780, 720, 1, 1.25, 1},
					{"dpi", 1000, 900, 1, 1, 1.25},
				} {
					name := fmt.Sprintf("%s/%s/dark-%v", page.ID, size.name, dark)
					test.Run(fmt.Sprintf("%s/dark-%v", size.name, dark), func(test *testing.T) {
						scroll := state.scrollFor(state.page)
						scroll.X, scroll.Y = 0, 0
						view.SetSize(size.width, size.height)
						view.SetZoom(size.zoom)
						view.SetScale(size.dpi)
						view.SetDark(dark)
						view.SetPreferences(ui.Preferences{TextScale: size.text, HighContrast: size.name == "contrast"})
						view.Frame()
						search, found := view.Find("搜索全部设置")
						if !found || search.W < 1 || search.X < 0 || search.X+search.W > float32(size.width) || search.Y+search.H > float32(size.height)+1 {
							test.Errorf("缩放后必须保留完整的设置搜索入口：%s %+v", name, search)
						}
						if !view.HasText(page.Name) {
							test.Errorf("没有导航名称：%s", name)
						}
						saveUIFrame(test, strings.ReplaceAll(name, "/", "-"), view)
					})
				}
			}
		})
	}
}

func TestSyncPlanSettingsAlignAndIndentScheduleOption(test *testing.T) {
	state, _ := newTestSettings()
	state.syncDir = test.TempDir()
	state.loadSync()
	state.sync.Enabled, state.sync.Automatic = true, true
	state.page = "sync"

	for _, tc := range []struct {
		schedule string
		child    string
	}{
		{"interval", "同步间隔 / 分钟"},
		{"daily", "每天时间"},
	} {
		state.sync.Schedule = tc.schedule
		view := ui.NewTester(state.view, 1000, 1800)
		view.Frame()
		modeRow, ok := view.Find("同步方式")
		if !ok {
			test.Fatalf("同步方式设置项缺失")
		}
		childRow, ok := view.Find(tc.child)
		if !ok {
			test.Fatalf("%s 设置项缺失", tc.child)
		}
		if childRow.X <= modeRow.X+10 {
			test.Fatalf("%s 应作为三级子项相对「同步方式」缩进：mode.X=%.1f child.X=%.1f", tc.child, modeRow.X, childRow.X)
		}
		for _, sibling := range []string{"启动时同步", "每日最多次数", "失败重试次数", "每台电脑保留备份"} {
			rowBounds, found := view.Find(sibling)
			if !found {
				test.Fatalf("%s 设置项缺失", sibling)
			}
			if math.Abs(float64(rowBounds.X-modeRow.X)) > 1 {
				test.Fatalf("二级设置项 %s 与「同步方式」左边缘未对齐：got=%.1f want=%.1f", sibling, rowBounds.X, modeRow.X)
			}
		}
	}
}

func TestRestoreDialogLayoutAndCancel(test *testing.T) {
	cases := []struct {
		name      string
		width     int
		height    int
		dark      bool
		textScale float32
	}{
		{"restore-dialog-light", 1000, 760, false, 1},
		{"restore-dialog-dark", 1000, 760, true, 1},
		{"restore-dialog-small-large-text", 780, 540, false, 1.5},
	}
	for _, tc := range cases {
		test.Run(tc.name, func(t *testing.T) {
			state, _ := newTestSettings()
			state.page = "sync"
			state.confirmRestore = true
			state.restorePath = `C:\Backups\FreeType 全部设置.ftbackup`
			state.restoreNote = "全部设置、4 份词库（248 条）、18 条快捷短语、12 条常用语、120 条学习记录；含同步账号和计划"
			state.restoreHasSync = true
			state.restoreSummary = "文件：FreeType 全部设置.ftbackup"
			view := ui.NewTester(state.view, tc.width, tc.height)
			view.SetDark(tc.dark)
			if tc.textScale != 1 {
				view.SetPreferences(ui.Preferences{TextScale: tc.textScale})
			}
			view.Frame()
			for _, label := range []string{"导入全部设置", "备份文件", "备份内容", "同步账号和计划", "取消", "导入并替换"} {
				box, found := view.Find(label)
				if !found {
					t.Fatalf("弹窗缺少元素 %q；可见文本=%q", label, view.Texts())
				}
				if box.X < 0 || box.Y < 0 || box.X+box.W > float32(tc.width) || box.Y+box.H > float32(tc.height) {
					t.Fatalf("元素 %q 超出窗口范围：%+v (window %dx%d)", label, box, tc.width, tc.height)
				}
			}
			saveUIFrame(t, tc.name, view)
			if err := view.Click("取消"); err != nil {
				t.Fatal(err)
			}
			if state.confirmRestore || state.restorePath != "" || state.restoreNote != "" || state.restoreSummary != "" || state.restoreHasSync {
				t.Fatalf("点击取消后未清空恢复状态：confirm=%v path=%q note=%q summary=%q hasSync=%v",
					state.confirmRestore, state.restorePath, state.restoreNote, state.restoreSummary, state.restoreHasSync)
			}
		})
	}

	// Escape 关闭弹窗时也必须清空待恢复状态。
	state, _ := newTestSettings()
	state.page = "sync"
	state.confirmRestore = true
	state.restorePath = `C:\Backups\FreeType 全部设置.zip`
	state.restoreNote = "全部设置"
	state.restoreHasSync = true
	view := ui.NewTester(state.view, 1000, 760)
	view.Frame()
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if state.confirmRestore || state.restorePath != "" || state.restoreNote != "" || state.restoreHasSync {
		test.Fatalf("按 Esc 关闭后未清空恢复状态：confirm=%v path=%q note=%q hasSync=%v",
			state.confirmRestore, state.restorePath, state.restoreNote, state.restoreHasSync)
	}
}

func TestConfirmDialogLayout(test *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"confirm-dialog-light", false},
		{"confirm-dialog-dark", true},
	} {
		test.Run(tc.name, func(t *testing.T) {
			state, _ := newTestSettings()
			state.page = "general"
			state.confirmRestart = true
			view := ui.NewTester(state.view, 1000, 760)
			view.SetDark(tc.dark)
			view.Frame()
			title, okTitle := view.Find("重启输入法服务")
			cancelBtn, okCancel := view.Find("取消")
			confirmBtn, okConfirm := view.Find("确认重启")
			if !okTitle || !okCancel || !okConfirm {
				t.Fatalf("确认弹窗缺少元素：title=%v cancel=%v confirm=%v", okTitle, okCancel, okConfirm)
			}
			if title.W < 360 {
				t.Fatalf("确认弹窗宽度不应退化为过窄样式：title.W=%.1f", title.W)
			}
			for name, box := range map[string]ui.Rect{"取消": cancelBtn, "确认重启": confirmBtn} {
				if box.X < 0 || box.Y < 0 || box.X+box.W > 1000 || box.Y+box.H > 760 {
					t.Fatalf("按钮 %s 超出窗口：%+v", name, box)
				}
			}
			var confirmButton ui.Rect
			for _, control := range view.AccessAll() {
				if control.Name == "确认重启" && control.Focusable {
					confirmButton = control.Bounds
					break
				}
			}
			if confirmButton.W == 0 {
				t.Fatal("未找到可聚焦的确认重启按钮")
			}
			if diff := math.Abs(float64((confirmButton.X + confirmButton.W) - (title.X + title.W))); diff > 2 {
				t.Fatalf("确认按钮未与弹窗右边缘对齐：confirmRight=%.1f titleRight=%.1f", confirmButton.X+confirmButton.W, title.X+title.W)
			}
			saveUIFrame(t, tc.name, view)
		})
	}
}

func TestPinBadgeDefaultsToPushpinAndSupportsPaperclip(test *testing.T) {
	if got := defaultConfig().PinBadge; got != "pushpin" {
		test.Fatalf("默认固定排位角标应为 pushpin，实际为 %q", got)
	}
	state, _ := newTestSettings()
	state.page = "candidates"
	view := ui.NewTester(state.view, 1100, 1400)
	view.Frame()
	if _, ok := view.Find("固定排位图钉"); !ok || view.HasText("📌") || view.HasText("📎") {
		test.Fatalf("候选预览默认应显示 Solar 图钉而非 emoji：%q", view.Texts())
	}
	opened := false
	for _, control := range view.AccessAll() {
		if control.Name == "固定排位角标" && control.Focusable {
			r := control.Bounds
			view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			opened = true
			break
		}
	}
	if !opened {
		test.Fatal("找不到可聚焦的固定排位角标下拉框")
	}
	view.Frame()
	for _, option := range []string{"图钉", "回形针", "圆点", "不显示"} {
		if !view.HasText(option) {
			test.Fatalf("固定排位角标缺少选项 %q：%q", option, view.Texts())
		}
	}
	if err := view.Click("回形针"); err != nil {
		test.Fatal(err)
	}
	view.Frame()
	if state.config.PinBadge != "paperclip" {
		test.Fatalf("选择回形针后配置未更新：%q", state.config.PinBadge)
	}
	if _, ok := view.Find("固定排位回形针"); !ok || view.HasText("📎") {
		test.Fatalf("候选预览应显示 Solar 回形针图标而非 emoji：%q", view.Texts())
	}
}

func TestPinBadgeMatchesCandidateTextColorInPreview(test *testing.T) {
	for _, tc := range []struct {
		name  string
		badge string
		style string
		dark  bool
		label string
	}{
		{"candidate-pin-green", "pushpin", "green", false, "固定排位图钉"},
		{"candidate-paperclip-green", "paperclip", "green", false, "固定排位回形针"},
		{"candidate-pin-blue", "pushpin", "blue", false, "固定排位图钉"},
		{"candidate-pin-dark", "pushpin", "pink", true, "固定排位图钉"},
	} {
		state, _ := newTestSettings()
		state.page = "candidates"
		state.config.PinBadge = tc.badge
		state.config.CandidateStyle = tc.style
		view := ui.NewTester(state.view, 1100, 1000)
		view.SetDark(tc.dark)
		view.Frame()
		if _, ok := view.Find(tc.label); !ok || view.HasText("📌") || view.HasText("📎") {
			test.Fatalf("%s 预览应显示矢量角标 %q：%q", tc.name, tc.label, view.Texts())
		}
		saveUIFrame(test, tc.name, view)
	}
}

func TestSyncQuotaExhaustedSummaryAndRestorePreview(test *testing.T) {
	now := time.Now()
	today := now.Format("2006-01-02")
	for _, tc := range []struct {
		name  string
		width int
		dark  bool
	}{
		{"sync-quota-light", 1000, false},
		{"sync-quota-dark", 1000, true},
		{"sync-quota-narrow", 780, false},
	} {
		test.Run(tc.name, func(t *testing.T) {
			state, _ := newTestSettings()
			state.syncDir = t.TempDir()
			state.loadSync()
			state.sync.Enabled, state.sync.Automatic, state.sync.DailyLimit = true, true, 5
			state.autoSyncStatus = autoSyncState{
				Message: "今日自动同步次数已用完",
				Last:    now.Add(-15 * time.Minute),
				Next:    time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()),
				Day:     today,
				Count:   5,
			}
			state.locateSetting(setting("sync/同步计划"))
			view := ui.NewTester(state.view, tc.width, 1400)
			view.SetDark(tc.dark)
			view.Frame()

			for _, want := range []string{"今日自动同步次数已用完", "5 / 5 次", "已达今日上限", "次日恢复"} {
				if !view.HasText(want) {
					t.Fatalf("同步配额提示缺少 %q：%q", want, view.Texts())
				}
			}
			col1, ok1 := view.Find("最近同步")
			col2, ok2 := view.Find("下次同步")
			col3, ok3 := view.Find("今日自动尝试")
			if !ok1 || !ok2 || !ok3 {
				t.Fatalf("状态摘要三列缺失：%v %v %v", ok1, ok2, ok3)
			}
			if math.Abs(float64(col1.Y-col2.Y)) > 1 || math.Abs(float64(col2.Y-col3.Y)) > 1 {
				t.Fatalf("窄屏 1x 下三列状态应同一行排布：col1=%+v col2=%+v col3=%+v", col1, col2, col3)
			}
			if col3.X+col3.W > float32(tc.width)-24 {
				t.Fatalf("状态摘要越界：%d %+v", tc.width, col3)
			}
			saveUIFrame(t, tc.name, view)
		})
	}

	// 提高每日上限后，configure 应立即清理陈旧的「今日自动同步次数已用完」状态消息。
	dir := test.TempDir()
	c, _ := loadSyncSettings(dir)
	c.Enabled, c.Automatic, c.DailyLimit = true, true, 5
	a, err := newAutoSync(dir, &fakeBackend{})
	if err != nil {
		test.Fatal(err)
	}
	a.state.Count = 5
	a.state.Day = today
	a.state.Message = "今日自动同步次数已用完"
	c.DailyLimit = 10
	a.configure(c)
	if a.snapshot().Message != "" {
		test.Fatalf("调高每日最多次数后应清理已用完提示，实际=%q", a.snapshot().Message)
	}
}

func TestDependentSettingsIndentUnderParents(test *testing.T) {
	state, _ := newTestSettings()
	state.config.SentenceEditor = true
	state.page = "candidates"
	view := ui.NewTester(state.view, 1000, 1400)
	view.Frame()
	parent, ok1 := view.Find("整句编辑区")
	child, ok2 := view.Find("整句编辑区位置")
	if !ok1 || !ok2 || child.X <= parent.X+10 {
		test.Fatalf("整句编辑区位置应缩进在整句编辑区下：parent=%+v(%v) child=%+v(%v)", parent, ok1, child, ok2)
	}

	state.page = "general"
	state.config.UpdateProxy = "custom"
	state.proxySelection = "custom"
	view.Frame()
	proxyParent, ok3 := view.Find("更新与下载代理")
	proxyChild, ok4 := view.Find("自定义代理前缀")
	if !ok3 || !ok4 || proxyChild.X <= proxyParent.X+10 {
		test.Fatalf("自定义代理前缀应缩进在更新与下载代理下：parent=%+v(%v) child=%+v(%v)", proxyParent, ok3, proxyChild, ok4)
	}
}
