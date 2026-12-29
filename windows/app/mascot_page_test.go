package main

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

func TestMascotPageDefaultsOffAndPersistsSettings(t *testing.T) {
	s, _ := newTestSettings()
	s.mascotDataDir = t.TempDir()
	s.loadMascot()
	var lastSynced *mascot.Settings
	s.onMascotChanged = func(next mascot.Settings) {
		copy := next
		lastSynced = &copy
	}
	s.page = "mascot"
	tt := ui.NewTester(s.view, 1000, 1400)
	tt.Frame()

	if s.mascotSettings.Enabled {
		t.Fatal("宠物默认必须关闭")
	}
	if !tt.HasText("启用宠物") || !tt.HasText("奶牛猫") || !tt.HasText("银渐层") {
		t.Fatalf("宠物页面缺少核心控件：%q", tt.Texts())
	}
	for _, appearance := range mascotAppearanceChoices() {
		if appearance.ID == "image" {
			t.Error("自定义图片入口应暂时隐藏")
		}
	}
	if tt.HasText("选择图片") || tt.HasText("自定义图片") {
		t.Error("页面不应展示自定义图片入口")
	}
	saveUIFrame(t, "mascot-default-off", tt)

	// 开启宠物并持久化
	if err := tt.Click("启用宠物"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !s.mascotSettings.Enabled || lastSynced == nil || !lastSynced.Enabled {
		t.Fatal("点击开关后应启用宠物并通知子进程管理器")
	}
	if !mascot.LoadSettings(s.mascotDataDir).Enabled {
		t.Fatal("启用状态应持久化到 settings.json")
	}
}

func TestMascotSharedModesAndNavigation(t *testing.T) {
	if pages[len(pages)-2].ID != "mascot" || pages[len(pages)-1].ID != "about" {
		t.Fatal("mascot must immediately precede about")
	}
	s, _ := newTestSettings()
	s.mascotDataDir = t.TempDir()
	s.loadMascot()
	s.page = "mascot"
	s.mascotSettings.DisplayMode = "candidate"
	tt := ui.NewTester(s.view, 1000, 1600)
	tt.Frame()
	for _, text := range []string{"实时预览", "显示模式", "候选窗方位", "候选窗尾部", "初始距离", "消失后等待（秒）", "重置跟随位置"} {
		if !tt.HasText(text) {
			t.Errorf("missing %s", text)
		}
	}
	next := s.mascotSettings
	next.DisplayMode = "both"
	next.FollowCorner = "bottom-left"
	next.FollowDistance = 30
	next.FollowDelayMS = 2300
	next.OutlineWidth = 2.4
	s.saveMascotSettings(next)
	loaded := mascot.LoadSettings(s.mascotDataDir)
	if loaded.DisplayMode != "both" || loaded.FollowCorner != "bottom-left" || loaded.FollowDistance != 30 || loaded.FollowDelayMS != 2300 || loaded.OutlineWidth != 2.4 {
		t.Fatalf("settings did not persist: %+v", loaded)
	}
	x, y := 190, 280
	loaded.X, loaded.Y = &x, &y
	loaded.FollowOffsetX, loaded.FollowOffsetY = 40, -20
	s.saveMascotSettings(loaded)
	s.resetMascotPosition(true)
	loaded = mascot.LoadSettings(s.mascotDataDir)
	if loaded.FollowCorner != "tail" || loaded.FollowDistance != 0 || loaded.FollowOffsetX != 0 || loaded.FollowOffsetY != 0 || loaded.X == nil || *loaded.X != x || loaded.Y == nil || *loaded.Y != y || loaded.FollowDelayMS != 2300 {
		t.Fatal("reset must restore the tail default while preserving resident position and delay")
	}
}

func TestMascotHiddenAppearanceCanReturnToBuiltin(t *testing.T) {
	state, _ := newTestSettings()
	state.mascotDataDir = t.TempDir()
	state.loadMascot()
	state.page = "mascot"
	state.mascotSettings.Appearance = "image"
	state.mascotSettings.ImageFile = "saved.png"
	view := ui.NewTester(state.view, 1000, 1400)
	view.Frame()
	for _, control := range view.AccessAll() {
		if control.Name == "形象" && control.Focusable {
			bounds := control.Bounds
			view.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
			if view.HasText("自定义图片") || view.HasText("选择图片") {
				t.Fatal("hidden appearance is still offered")
			}
			if err := view.Click("哈基米"); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if state.mascotSettings.Appearance != "7paws" || state.mascotSettings.ImageFile != "saved.png" {
				t.Fatal("selecting the builtin must work and retain the existing image data")
			}
			return
		}
	}
	t.Fatal("appearance selector missing")
}

func TestMascotBackupRoundTripIncludesImageAndCats(t *testing.T) {
	settings, _ := newTestSettings()
	settings.mascotDataDir = t.TempDir()
	settings.loadMascot()
	file, err := os.Create(filepath.Join(t.TempDir(), "mascot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewNRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	file.Close()
	name, err := mascot.ImportImage(settings.mascotDataDir, file.Name())
	if err != nil {
		t.Fatal(err)
	}
	next := settings.mascotSettings
	next.Appearance = "image"
	next.ImageFile = name
	next.DisplayMode = "both"
	next.FollowDistance = 24
	settings.saveMascotSettings(next)
	settings.saveCustomCat(mascot.DefaultCustomCat(), false)
	raw, err := settings.exportMascotBackup()
	if err != nil {
		t.Fatal(err)
	}
	document, err := json.Marshal(map[string]json.RawMessage{"mascot": raw})
	if err != nil {
		t.Fatal(err)
	}
	restored, _ := newTestSettings()
	restored.mascotDataDir = filepath.Join(t.TempDir(), "new")
	if err := restored.restoreMascotBackup(document); err != nil {
		t.Fatal(err)
	}
	restored.loadMascot()
	if restored.mascotSettings.DisplayMode != "both" || restored.mascotSettings.FollowDistance != 24 || len(restored.mascotCats) != 1 {
		t.Fatal("mascot backup lost data")
	}
	if _, err := mascot.ImageSource(restored.mascotDataDir, restored.mascotSettings.ImageFile); err != nil {
		t.Fatal(err)
	}
}

func TestMascotCustomCatPhotoExtractCoatCodeAndDelete(t *testing.T) {
	s, _ := newTestSettings()
	s.mascotDataDir = t.TempDir()
	s.loadMascot()
	var copied string
	s.copyText = func(text string) error {
		copied = text
		return nil
	}

	// 生成一张本地三色测试照片供照片取色使用
	photoPath := filepath.Join(t.TempDir(), "cat.png")
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := 0; y < 96; y++ {
		col := color.RGBA{248, 246, 239, 255}
		if y >= 32 && y < 64 {
			col = color.RGBA{233, 151, 63, 255}
		} else if y >= 64 {
			col = color.RGBA{20, 20, 20, 255}
		}
		for x := 0; x < 96; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	f, err := os.Create(photoPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	s.openMascotPhoto = func() (string, error) { return photoPath, nil }

	s.page = "mascot"
	s.mascotSettings.Enabled = true
	s.mascotSettings.StreamGreenScreen = true
	s.mascotSettings.ReminderEnabled = true
	tt := ui.NewTester(s.view, 1000, 1800)
	tt.Frame()

	if err := tt.Click("新建我的猫"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.mascotCats) != 1 || s.mascotSettings.Coat != s.mascotCats[0].ID {
		t.Fatalf("新建我的猫失败：cats=%+v coat=%q", s.mascotCats, s.mascotSettings.Coat)
	}
	saveUIFrame(t, "mascot-custom-cat-expanded", tt)

	if err := tt.Click("从照片取色"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.mascotCats[0].Pattern != "calico" {
		t.Fatalf("三色照片应提取为 calico，实际=%q", s.mascotCats[0].Pattern)
	}

	if err := tt.Click("复制毛色码"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(copied, `"pattern":"calico"`) {
		t.Fatalf("复制的毛色码不正确：%q", copied)
	}

	// 删除这只猫：弹出确认框并切回奶牛猫
	if err := tt.Click("删除这只猫"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !s.confirmMascotDelete {
		t.Fatal("应弹出删除自定义猫确认框")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.mascotCats) != 0 || s.mascotSettings.Coat != "tuxedo" {
		t.Fatalf("删除后应清空并回退到 tuxedo：cats=%+v coat=%q", s.mascotCats, s.mascotSettings.Coat)
	}

	// 滚动定位到 MCP 配置区并复制配置
	s.locateSetting(setting("mascot/MCP 客户端"))
	tt.Frame()
	if err := tt.Click("复制配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(copied, "--mascot-mcp") {
		t.Fatalf("复制的 MCP 配置缺少 --mascot-mcp：%q", copied)
	}
}

func TestTrayMenuAddsMascotItemsOnlyWhenEnabled(t *testing.T) {
	disabled := (&app{mascotEnabled: false}).trayMenu().Items()
	if len(disabled) != 9 {
		t.Fatalf("关闭宠物时托盘菜单应保持原 9 项，实际 %d", len(disabled))
	}
	enabled := (&app{mascotEnabled: true}).trayMenu().Items()
	if len(enabled) != 12 {
		t.Fatalf("启用宠物时托盘菜单应增加显示与穿透项共 12 项，实际 %d", len(enabled))
	}
	var labels []string
	for _, item := range enabled {
		if item.Type != mygo.MenuItemSeparator {
			labels = append(labels, item.Label)
		}
	}
	joined := strings.Join(labels, "|")
	if !strings.Contains(joined, "显示 / 隐藏宠物") || !strings.Contains(joined, "锁定宠物鼠标穿透") {
		t.Fatalf("托盘菜单缺少宠物快捷项：%s", joined)
	}
}

func TestMascotSettingTitlesFollowMascotLanguage(t *testing.T) {
	s, _ := newTestSettings()
	s.mascotDataDir = t.TempDir()
	s.loadMascot()
	s.page = "mascot"
	s.mascotSettings.Language = "en"
	tt := ui.NewTester(s.view, 1000, 1400)
	tt.Frame()
	for _, text := range []string{"Enable pet", "Appearance"} {
		if !tt.HasText(text) {
			t.Errorf("宠物语言为英文时设置项应显示 %q：%q", text, tt.Texts())
		}
	}
	if tt.HasText("启用宠物") {
		t.Error("宠物语言为英文时不应保留中文设置名")
	}
	for _, item := range settingsItems {
		if !strings.HasPrefix(item.ID, "mascot/") {
			continue
		}
		for _, text := range []string{item.Title, item.Description} {
			if text != "" && mascotText("en", text) == text {
				t.Errorf("宠物设置缺少英文翻译：%s", text)
			}
		}
	}
}

func TestMascotRightClickActionSettingAndSyncFromDisk(t *testing.T) {
	s, _ := newTestSettings()
	s.mascotDataDir = t.TempDir()
	s.loadMascot()
	s.page = "mascot"
	tt := ui.NewTester(s.view, 1000, 1400)
	tt.Frame()
	if s.mascotSettings.RightClickAction != mascot.RightClickSettings {
		t.Fatalf("默认常驻右键操作应为打开设置，实际=%q", s.mascotSettings.RightClickAction)
	}
	if !tt.HasText("常驻右键操作") || !tt.HasText("打开设置") || !tt.HasText("直接隐藏") || !tt.HasText("弹出菜单") {
		t.Fatalf("常驻模式下应显示常驻右键操作三项：%q", tt.Texts())
	}
	if err := tt.Click("弹出菜单"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := mascot.LoadSettings(s.mascotDataDir).RightClickAction; got != mascot.RightClickMenu {
		t.Fatalf("选择弹出菜单后应持久化 menu，实际=%q", got)
	}
	if err := tt.Click("直接隐藏"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := mascot.LoadSettings(s.mascotDataDir).RightClickAction; got != mascot.RightClickHide {
		t.Fatalf("选择直接隐藏后应持久化 hide，实际=%q", got)
	}

	// 切到仅随候选窗出现模式时，常驻右键操作应渐进隐藏；通过搜索定位时以禁用态显示原因。
	next := s.mascotSettings
	next.DisplayMode = "candidate"
	s.saveMascotSettings(next)
	tt.Frame()
	if tt.HasText("常驻右键操作") {
		t.Fatal("仅随候选窗出现模式不应展示常驻右键操作")
	}
	s.locateSetting(setting("mascot/常驻右键操作"))
	tt.Frame()
	if !tt.HasText("仅常驻桌面或随候选窗出现＋常驻模式可用") {
		t.Fatalf("搜索定位常驻右键操作时应说明前提：%q", tt.Texts())
	}

	// 桌面右键隐藏关闭宠物后，主进程从磁盘同步应同步更新托盘状态。
	mgr := mascot.NewManager(s.mascotDataDir, nil)
	enabled := mascot.LoadSettings(s.mascotDataDir)
	enabled.Enabled = true
	if err := mascot.SaveSettings(s.mascotDataDir, enabled); err != nil {
		t.Fatal(err)
	}
	a := &app{mascot: mgr, mascotEnabled: true, mascotLanguage: enabled.Language}
	if len(a.trayMenu().Items()) != 12 {
		t.Fatalf("启用态托盘应有 12 项，实际=%d", len(a.trayMenu().Items()))
	}
	enabled.Enabled = false
	if err := mascot.SaveSettings(s.mascotDataDir, enabled); err != nil {
		t.Fatal(err)
	}
	a.syncMascotStateFromDisk(nil)
	if a.mascotEnabled {
		t.Fatal("syncMascotStateFromDisk 应同步 mascotEnabled=false")
	}
	if len(a.trayMenu().Items()) != 9 {
		t.Fatalf("关闭宠物后托盘应恢复 9 项，实际=%d", len(a.trayMenu().Items()))
	}
}
