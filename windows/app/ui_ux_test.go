package main

import (
	"testing"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestKeyboardCommandPaletteAndUndoShortcut(t *testing.T) {
	s, _ := newTestSettings()
	tt := ui.NewTester(s.view, 1000, 900)
	tt.Frame()

	// Ctrl+K 聚焦搜索框，输入指令关键词后按 Enter 直接执行。
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("深色")
	tt.Frame()
	if !tt.HasText("切换到深色主题") || !tt.HasText("快捷指令") {
		t.Fatalf("搜索栏应列出匹配的快捷指令：%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if s.config.ThemeMode != "dark" {
		t.Fatalf("执行快捷指令后应切到深色主题，实际=%q", s.config.ThemeMode)
	}
	if s.settingQuery != "" {
		t.Fatalf("执行指令后应清空搜索词，实际=%q", s.settingQuery)
	}
	if !tt.HasText("撤销") {
		t.Fatalf("执行主题切换指令后应提供撤销操作：%q", tt.Texts())
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("点击撤销按钮失败：%v", err)
	}
	tt.Frame()
	if s.config.ThemeMode != "system" {
		t.Fatalf("点击撤销应恢复原主题 system，实际=%q", s.config.ThemeMode)
	}

	// 非文本焦点下，窗口级 Ctrl+Z 直接撤销最近一次可撤销操作。
	s.page = "candidates"
	tt.Frame()
	if err := tt.Click("紧凑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.config.CandidateSpacing == defaultCandidateSpacing() {
		t.Fatal("点击紧凑后应切换为紧凑间距")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if s.config.CandidateSpacing != defaultCandidateSpacing() {
		t.Fatalf("Ctrl+Z 应恢复默认候选间距：%+v", s.config.CandidateSpacing)
	}
}

func TestSearchKeyboardArrowsNavigateResults(t *testing.T) {
	s, _ := newTestSettings()
	tt := ui.NewTester(s.view, 1000, 720)
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("模糊音")
	tt.Frame()
	found := findSettings("模糊音")
	if len(found) < 2 {
		t.Fatalf("预期至少匹配 2 个模糊音设置项，实际=%d", len(found))
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if s.locatedSetting != found[1].ID {
		t.Fatalf("按 ↓ 再按 Enter 应定位第二条结果 %q，实际=%q", found[1].ID, s.locatedSetting)
	}
}

func TestUndoOverConfirmForReversibleDeletionsAndPresets(t *testing.T) {
	s, b := newTestSettings()
	s.phrases = []QuickPhrase{
		{Code: "dz", Text: "北京市海淀区", Weight: 10},
		{Code: "yx", Text: "user@example.com", Weight: 5},
	}
	s.page = "phrases"
	tt := ui.NewTester(s.view, 1000, 900)
	tt.Frame()

	// 单条删除快捷短语：即时移除，点击「撤销」恢复到原位。
	if err := tt.Click("删除 dz 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.phrases) != 1 || s.phrases[0].Code != "yx" {
		t.Fatalf("删除后应立即移除 dz：%+v", s.phrases)
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("删除短语后应可点击撤销：%v", err)
	}
	tt.Frame()
	if len(s.phrases) != 2 || s.phrases[0].Code != "dz" {
		t.Fatalf("撤销后应恢复 dz 到原位：%+v", s.phrases)
	}

	// 单条删除常用语：即时移除并支持撤销。
	s.common = []string{"您好，欢迎使用 FreeType", "稍后回复"}
	s.page = "common"
	tt.Frame()
	if err := tt.Click("删除常用语 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.common) != 1 {
		t.Fatalf("删除常用语后应剩余 1 条：%+v", s.common)
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("删除常用语后应可撤销：%v", err)
	}
	tt.Frame()
	if len(s.common) != 2 || s.common[0] != "您好，欢迎使用 FreeType" {
		t.Fatalf("撤销后应恢复常用语：%+v", s.common)
	}

	// 单条删除学到的词：即时移除并支持撤销重新写入。
	s.page = "learned"
	s.wordsLoaded = true
	b.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}}
	s.words = []UserWord{{Word: "输入法", Pinyin: "shu ru fa", Freq: 3000}}
	tt.Frame()
	if err := tt.Click("删除 输入法"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.words) != 0 {
		t.Fatalf("删除学习词后应立即清空：%+v", s.words)
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("删除学习词后应可撤销：%v", err)
	}
	tt.Frame()
	if len(s.words) != 1 || s.words[0].Word != "输入法" {
		t.Fatalf("撤销后应重新恢复学习词：%+v", s.words)
	}

	// 候选间距预设：一键紧凑并可撤销。
	s.page = "candidates"
	tt.Frame()
	if err := tt.Click("紧凑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.config.CandidateSpacing != (CandidateSpacing{WindowX: 4, WindowY: 4, ItemX: 3, ItemY: 1}) {
		t.Fatalf("点击紧凑应切到紧凑间距：%+v", s.config.CandidateSpacing)
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("切换紧凑间距后应可撤销：%v", err)
	}
	tt.Frame()
	if s.config.CandidateSpacing != defaultCandidateSpacing() {
		t.Fatalf("撤销后应恢复默认间距：%+v", s.config.CandidateSpacing)
	}
}

func TestOptimisticStatusAndPhraseRollbackOnError(t *testing.T) {
	s, b := newTestSettings()
	b.failRequest = "toggle_mode"
	tt := ui.NewTester(s.view, 1000, 720)
	tt.Frame()

	if err := tt.Click("英文"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.status.Mode != "chinese" {
		t.Fatalf("后端失败时乐观切换应回滚为 chinese，实际=%q", s.status.Mode)
	}

	// 快捷短语写回失败时回滚列表。
	s.phrases = []QuickPhrase{{Code: "dz", Text: "地址", Weight: 10}}
	b.failRequest = "set_quick_phrases"
	s.removePhrase(0)
	if len(s.phrases) != 1 || s.phrases[0].Code != "dz" {
		t.Fatalf("保存失败时快捷短语列表应回滚：%+v", s.phrases)
	}
}

func TestSpatialContinuityScrollAndContextAwareBanners(t *testing.T) {
	s, _ := newTestSettings()
	s.page = "typing"
	s.scrollFor("typing").Y = 240
	tt := ui.NewTester(s.view, 1000, 720)
	tt.Frame()

	// 切到另一页再切回时保留原页滚动位置。
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("拼音与按键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.scrollFor("typing").Y != 240 {
		t.Fatalf("切换页面后应保留原页滚动位置，实际=%.1f", s.scrollFor("typing").Y)
	}
	// 再次点击当前已选导航项应回到顶部。
	if err := tt.Click("拼音与按键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.scrollFor("typing").Y != 0 {
		t.Fatalf("点击当前页导航应回到顶部，实际=%.1f", s.scrollFor("typing").Y)
	}

	// 渐进披露：关闭两个状态提示开关后隐藏「提示位置」。
	s.page = "general"
	s.config.HintOnToggle = false
	s.config.HintOnFocus = false
	tt.Frame()
	if tt.HasText("提示位置") {
		t.Fatal("关闭全部状态提示后应隐藏提示位置")
	}
	s.locateSetting(setting("general/提示位置"))
	tt.Frame()
	if !tt.HasText("请先开启切换状态或切换输入框提示") {
		t.Fatalf("搜索定位提示位置时应给出前提说明：%q", tt.Texts())
	}

	// 上下文感知：快捷短语关闭时显示快捷开启引导。
	s.page = "phrases"
	s.config.QuickPhrases = false
	tt.Frame()
	if !tt.HasText("快捷短语候选当前已关闭") {
		t.Fatalf("快捷短语关闭时应提示当前状态：%q", tt.Texts())
	}
	if err := tt.Click("立即开启"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !s.config.QuickPhrases {
		t.Fatal("点击立即开启后应打开快捷短语候选")
	}

	// 常用语关闭工具栏时显示快捷开启引导，并展示筛选计数与一键清空。
	s.page = "common"
	s.config.Toolbar = false
	s.common = []string{"你好", "再见"}
	s.commonQuery = "不存在"
	tt.Frame()
	if !tt.HasText("工具栏当前已关闭") || !tt.HasText("常用语 0 / 2 条") || !tt.HasText("清空搜索") {
		t.Fatalf("常用语页上下文提示或筛选空态缺失：%q", tt.Texts())
	}
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.commonQuery != "" {
		t.Fatalf("点击清空搜索应清空筛选词，实际=%q", s.commonQuery)
	}
}

func TestEdgeStatesPendingServiceAndWordsError(t *testing.T) {
	s, b := newTestSettings()
	s.loaded = false
	s.statusErr = "服务未启动"
	s.page = "typing"
	tt := ui.NewTester(s.view, 1000, 720)
	tt.Frame()
	if !tt.HasText("无法连接输入法服务") || !tt.HasText("重试连接") {
		t.Fatalf("服务未就绪时页面不应留白：%q", tt.Texts())
	}

	// 学到的词读取失败应显示错误与重试，而不是误报「没有学到的词」。
	s.loaded = true
	s.statusErr = ""
	s.page = "learned"
	b.failRequest = "list_user_words"
	s.loadWords()
	tt.Frame()
	if !tt.HasText("读取学习词条失败") || !tt.HasText("重试") || tt.HasText("没有学到的词") {
		t.Fatalf("读取学习词失败时应展示错误与重试按钮：%q", tt.Texts())
	}
}

func TestFormKeyboardSubmitAndEditClearsError(t *testing.T) {
	s, _ := newTestSettings()
	s.page = "learned"
	s.wordsLoaded = true
	tt := ui.NewTester(s.view, 1000, 900)
	tt.Frame()

	// 空提交触发校验错误，随后开始输入时自动清除旧错误并支持 Enter 提交。
	var addButton ui.Rect
	for _, control := range tt.AccessAll() {
		if control.Name == "添加词" && control.Focusable {
			addButton = control.Bounds
			break
		}
	}
	if addButton.W == 0 {
		t.Fatal("未找到添加词按钮")
	}
	tt.ClickAt(addButton.X+addButton.W/2, addButton.Y+addButton.H/2)
	tt.Frame()
	if s.wordError == "" {
		t.Fatal("空词语提交应触发错误提示")
	}
	var wordInput ui.Rect
	for _, control := range tt.AccessAll() {
		if control.Name == "词语" && control.Focusable {
			wordInput = control.Bounds
			break
		}
	}
	if wordInput.W == 0 {
		t.Fatal("未找到词语输入框")
	}
	tt.ClickAt(wordInput.X+wordInput.W/2, wordInput.Y+wordInput.H/2)
	tt.Type("霜频阁")
	tt.Frame()
	if s.wordError != "" {
		t.Fatalf("编辑输入框后应清除过期错误，实际=%q", s.wordError)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(s.words) == 0 || s.words[0].Word != "霜频阁" {
		t.Fatalf("在词语输入框按 Enter 应直接添加词：%+v", s.words)
	}
}
