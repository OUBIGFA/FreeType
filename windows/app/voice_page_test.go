package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// installFakeVoice writes the completion marker and non-empty files that
// voiceAssetReady accepts; the page only needs installation state.
func installFakeVoice(t *testing.T, root string, assets ...voiceAsset) {
	t.Helper()
	for _, a := range assets {
		for _, name := range append(append([]string{}, a.Files...), ".installed") {
			file := filepath.Join(root, a.ID, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			content := "model bytes"
			if name == ".installed" {
				content = a.SHA256 + "\n"
			}
			if err := os.WriteFile(file, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func voiceTestSettings(t *testing.T) (*settings, *fakeBackend) {
	s, b := newTestSettings()
	s.status.DataDir = t.TempDir()
	s.page = "voice"
	return s, b
}

func TestVoicePageGathersTriggersAndModels(t *testing.T) {
	s, b := voiceTestSettings(t)
	streaming, offline, sense := voiceCatalog.Models[0], voiceCatalog.Models[1], voiceCatalog.Models[2]
	installFakeVoice(t, s.voiceRoot(), voiceCatalog.Runtime, voiceCatalog.VAD, sense)
	s.config.VoiceModel = sense.ID
	s.voiceTasks = map[string]*voiceTask{streaming.ID: {progress: modelProgress{received: 40e6, total: 134e6}}}
	view := ui.NewTester(s.view, 1000, 2400)
	view.Frame()
	view.Frame()
	for _, label := range []string{"语音输入快捷键", "录入语音输入快捷键", "鼠标长按", "提示音", "麦克风",
		"麦克风热待命", "自动移除句末句号",
		"下载 " + offline.Title, "删除 " + sense.Title, "取消下载 " + streaming.Title, streaming.Title + " 下载进度",
		"检查语音模型更新", "自动更新模型", "导入语音模型文件"} {
		if _, ok := view.Find(label); !ok {
			t.Errorf("missing %s", label)
		}
	}
	for _, model := range voiceCatalog.Models {
		if model.Homepage == "" {
			t.Errorf("model %s missing homepage", model.ID)
		}
		if _, ok := view.Find("打开 " + model.Title + " 项目地址"); !ok {
			t.Errorf("missing homepage icon button for %s", model.Title)
		}
	}
	// A complete model is never offered for download again, and a model that is
	// downloading shows its progress instead of a second download button.
	for _, label := range []string{"下载 " + sense.Title, "下载 " + streaming.Title, "使用 " + sense.Title} {
		if _, ok := view.Find(label); ok {
			t.Errorf("unexpected %s", label)
		}
	}
	saveUIFrame(t, "voice-page", view)
	if _, ok := view.Find("长按时长（秒）"); ok {
		t.Fatal("hold duration shown while the trigger is off")
	}
	if err := view.Click("鼠标长按"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !b.config.VoiceMouseHold {
		t.Fatal("mouse trigger not saved")
	}
	if _, ok := view.Find("长按时长（秒）"); !ok {
		t.Fatal("hold duration missing after enabling the trigger")
	}
	saveUIFrame(t, "voice-page-mouse-hold", view)
}

func TestVoicePageHomepageIconsAndUpdateControls(t *testing.T) {
	s, b := voiceTestSettings(t)
	var opened []string
	s.openURL = func(url string) error { opened = append(opened, url); return nil }
	sense := voiceCatalog.Models[2]
	installFakeVoice(t, s.voiceRoot(), voiceCatalog.Runtime, voiceCatalog.VAD, sense)
	s.config.VoiceModel = sense.ID
	transport := &voiceStubTransport{
		release: map[string]any{
			"assets": []any{
				map[string]any{
					"name":                 "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
					"size":                 165783878,
					"digest":               "sha256:7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
					"browser_download_url": voiceDownloadPrefix + "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
				},
			},
		},
	}
	checked := make(chan voiceUpdateState, 4)
	manager := newVoiceUpdates(&http.Client{Transport: transport}, s.voiceRoot(), nil)
	manager.changed = func(state voiceUpdateState) {
		select {
		case checked <- state:
		default:
		}
	}
	defer manager.close()
	s.voiceUpdates = manager
	s.voiceUpdate = voiceUpdateState{
		Available: map[string]voiceRelease{
			sense.ID: {
				Version: "2025-09-09",
				Name:    "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
				URL:     voiceDownloadPrefix + "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
				Bytes:   165783878,
				SHA256:  "7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
				Root:    "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09",
			},
		},
		Message: "发现 1 个模型可更新",
	}
	view := ui.NewTester(s.view, 1000, 2400)
	view.Frame()
	view.Frame()

	if b.config.VoiceModelAutoUpdate {
		t.Fatal("自动更新模型应默认关闭")
	}
	for _, model := range voiceCatalog.Models {
		if err := view.Click("打开 " + model.Title + " 项目地址"); err != nil {
			t.Fatalf("click homepage icon for %s: %v", model.Title, err)
		}
		view.Frame()
	}
	if len(opened) != len(voiceCatalog.Models) {
		t.Fatalf("expected %d opened URLs, got %v", len(voiceCatalog.Models), opened)
	}
	for i, model := range voiceCatalog.Models {
		if opened[i] != model.Homepage {
			t.Errorf("model %s opened %q, want %q", model.ID, opened[i], model.Homepage)
		}
	}
	if _, ok := view.Find("更新 " + sense.Title); !ok {
		t.Fatal("missing upgrade button for SenseVoice")
	}
	if !view.HasText("可更新 2025-09-09") {
		t.Fatal("missing available update pill for SenseVoice")
	}
	saveUIFrame(t, "voice-page-update-available", view)

	if err := view.Click("检查语音模型更新"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case st := <-checked:
			if !st.Busy {
				if st.Available[sense.ID].Version != "2025-09-09" {
					t.Fatalf("check did not report SenseVoice 2025-09-09: %+v", st)
				}
				goto checkedOK
			}
		case <-deadline:
			t.Fatal("clicking check voice updates did not finish")
		}
	}
checkedOK:
	if err := view.Click("自动更新模型"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !b.config.VoiceModelAutoUpdate {
		t.Fatal("自动更新模型开关没有保存")
	}
}

func TestVoicePageSitsAboveFeatures(t *testing.T) {
	order := map[string]int{}
	for i, page := range pages {
		order[page.ID] = i
	}
	if order["voice"]+1 != order["features"] {
		t.Fatalf("voice page must come right before features: %v", order)
	}
}

func TestCancellingOneModelKeepsASharedRuntimeDownload(t *testing.T) {
	s, _ := voiceTestSettings(t)
	offline, sense := voiceCatalog.Models[1], voiceCatalog.Models[2]
	cancelled := map[string]bool{}
	s.voiceTasks = map[string]*voiceTask{}
	for _, id := range []string{voiceCatalog.Runtime.ID, voiceCatalog.VAD.ID, offline.ID, sense.ID} {
		id := id
		s.voiceTasks[id] = &voiceTask{cancel: func() { cancelled[id] = true }}
	}
	s.cancelVoice(offline)
	if !cancelled[offline.ID] || cancelled[sense.ID] {
		t.Fatalf("wrong model cancelled: %v", cancelled)
	}
	if cancelled[voiceCatalog.Runtime.ID] || cancelled[voiceCatalog.VAD.ID] {
		t.Fatalf("shared download cancelled while another model needs it: %v", cancelled)
	}
}

func TestVoiceImportRecognizesFilesByDigest(t *testing.T) {
	s, _ := voiceTestSettings(t)
	unknown := filepath.Join(t.TempDir(), "other.onnx")
	if err := os.WriteFile(unknown, []byte("not a catalog file"), 0600); err != nil {
		t.Fatal(err)
	}
	s.openModel = func(string) string { return unknown }
	s.importVoice()
	if !strings.Contains(s.notice, "无法识别") || s.voiceBusy() {
		t.Fatalf("unknown file: notice=%q busy=%v", s.notice, s.voiceBusy())
	}
	// The VAD is a single published file; its digest alone identifies it.
	vad := filepath.Join(t.TempDir(), "silero_vad.onnx")
	if err := os.WriteFile(vad, []byte("vad"), 0600); err != nil {
		t.Fatal(err)
	}
	digest, err := voiceDigest(vad)
	if err != nil {
		t.Fatal(err)
	}
	saved := voiceCatalog.VAD
	voiceCatalog.VAD.SHA256 = digest
	defer func() { voiceCatalog.VAD = saved }()
	s.openModel = func(string) string { return vad }
	s.notice = ""
	s.importVoice()
	if !voiceAssetReady(s.voiceRoot(), voiceCatalog.VAD) {
		t.Fatalf("VAD not imported: %q", s.notice)
	}
}

func TestShortcutsTakenByWindowsInputMethodHotkeysAreReported(t *testing.T) {
	// Values as stored on a machine whose on/off hotkey moved to Ctrl+Shift+Space.
	keys := []imeHotkey{{0x10, 6, 0x20}, {0x11, 4, 0x20}, {0x12, 2, 0xbe}, {0x104, 6, 0x30}, {0x105, 0, 0}}
	for _, item := range []struct {
		chord, want string
	}{
		{"ctrl+shift+space", ""}, // on/off toggle: the text service takes the press back
		{"ctrl+period", "中英文标点切换"},
		{"ctrl+shift+0", "切换到指定输入法"},
		{"f8", ""},
	} {
		mods, vk := shortcutVirtualKey(item.chord)
		if got := imeHotkeyConflict(keys, mods, vk); got != item.want {
			t.Errorf("%s: got %q, want %q", item.chord, got, item.want)
		}
	}
}

func TestVoiceAiAndVocabularyExpandedLayout(t *testing.T) {
	for _, dark := range []bool{false, true} {
		s, _ := voiceTestSettings(t)
		s.config.VoiceAiEnabled = true
		s.config.VoiceAiProvider = "openai"
		s.config.VoiceAiPreset = "custom"
		s.config.VoiceAiModel = "gpt-4o-mini"
		s.config.VoiceAiSelectionEdit = true
		s.config.VoiceAiAppRules = []VoiceAiAppRule{
			{App: "wechat.exe", Preset: "chat", Instruction: "简短自然"},
		}
		s.voiceAiKeyStatus = VoiceAiKeyStatus{
			HasKey:   true,
			Masked:   "sk-p…1234",
			Strategy: "failover",
			Keys: []VoiceAiKeyEntry{
				{ID: "key-1", Label: "主账号", Provider: "openai", Masked: "sk-p…1234", Enabled: true},
				{ID: "key-2", Label: "备用额度", Provider: "", Masked: "sk-b…5678", Enabled: true},
			},
		}
		s.voiceAiKeyLoaded = true
		s.voiceVocabLoaded = true
		s.voiceVocab = VoiceVocabulary{
			Terms: []VoiceTerm{{Term: "FreeType", Aliases: []string{"飞泰普"}}},
			Rules: []VoiceRule{{Pattern: "git hub", Replacement: "GitHub", Enabled: true}},
		}
		view := ui.NewTester(s.view, 1000, 3800)
		view.SetDark(dark)
		view.Frame()
		view.Frame()
		for _, label := range []string{
			"测试麦克风",
			"麦克风热待命",
			"添加词条",
			"搜索个人词典",
			"添加规则",
			"搜索替换规则",
			"AI 服务商",
			"AI 接口地址",
			"AI API 密钥",
			"搜索 AI 密钥",
			"多密钥策略",
			"AI 模型名",
			"获取模型",
			"测试连接",
			"AI 预设",
			"自定义 AI 提示词",
			"AI 接口形态",
			"选区 AI 改写快捷键",
			"从列表挑选程序",
			"添加应用 AI 规则",
			"搜索应用 AI 规则",
		} {
			r, ok := view.Find(label)
			if !ok || r.W <= 1 || r.X < 236 || r.X+r.W > 980 {
				t.Errorf("dark=%v missing or clipped %s: %+v (ok=%v)", dark, label, r, ok)
			}
		}
		saveUIFrame(t, "voice-ai-expanded-"+map[bool]string{false: "light", true: "dark"}[dark], view)
	}
}

func TestVoiceAiMultiKeyRevealCopyAndStrategy(t *testing.T) {
	s, b := voiceTestSettings(t)
	s.config.VoiceAiEnabled = true
	s.config.VoiceAiProvider = "openai"
	var copied string
	s.copyText = func(text string) error {
		copied = text
		return nil
	}
	// 批量添加两个密钥。
	s.upsertVoiceAiKey("", "主池", "openai", "sk-first-11112222, sk-second-33334444", true)
	if len(s.voiceAiKeyStatus.Keys) != 2 {
		t.Fatalf("应批量保存 2 个密钥：%+v", s.voiceAiKeyStatus)
	}
	view := ui.NewTester(s.view, 1000, 3800)
	view.Frame()
	view.Frame()

	// 默认仅显示脱敏摘要，不显示明文。
	if view.HasText("sk-first-11112222") {
		t.Fatal("未点击查看前不应显示密钥明文")
	}
	// 点击查看后立即显示明文，再次点击隐藏后清除明文。
	if err := view.Click("查看密钥 主池 #1"); err != nil {
		t.Fatalf("点击查看密钥失败：%v", err)
	}
	view.Frame()
	if !view.HasText("sk-first-11112222") {
		t.Fatal("点击查看后应显示完整密钥明文")
	}
	if err := view.Click("隐藏密钥 主池 #1"); err != nil {
		t.Fatalf("点击隐藏密钥失败：%v", err)
	}
	view.Frame()
	if view.HasText("sk-first-11112222") {
		t.Fatal("点击隐藏后不应继续显示密钥明文")
	}
	// 点击复制应通过剪贴板复制完整明文。
	if err := view.Click("复制密钥 主池 #2"); err != nil {
		t.Fatalf("点击复制密钥失败：%v", err)
	}
	if copied != "sk-second-33334444" {
		t.Fatalf("复制的密钥明文不对：%q", copied)
	}
	// 切换多密钥策略为轮询均衡并持久化到后端。
	s.setVoiceAiKeyStrategy("round_robin")
	if b.aiStrategy != "round_robin" || s.voiceAiKeyStatus.Strategy != "round_robin" {
		t.Fatalf("多密钥策略未保存：backend=%q ui=%q", b.aiStrategy, s.voiceAiKeyStatus.Strategy)
	}
	// 验证麦克风热待命默认开启且可正常关闭保存。
	if !s.config.VoiceKeepMicWarm {
		t.Fatal("麦克风热待命应默认开启")
	}
	if err := view.Click("麦克风热待命"); err != nil {
		t.Fatalf("切换麦克风热待命失败：%v", err)
	}
	view.Frame()
	if b.config.VoiceKeepMicWarm {
		t.Fatal("关闭麦克风热待命后未保存")
	}
	// 验证自动移除句末句号默认开启且可正常关闭并重新开启保存。
	if !s.config.VoiceStripTrailingPeriod {
		t.Fatal("自动移除句末句号应默认开启")
	}
	if err := view.Click("自动移除句末句号"); err != nil {
		t.Fatalf("关闭自动移除句末句号失败：%v", err)
	}
	view.Frame()
	if b.config.VoiceStripTrailingPeriod {
		t.Fatal("关闭自动移除句末句号后未保存")
	}
	if err := view.Click("自动移除句末句号"); err != nil {
		t.Fatalf("重新开启自动移除句末句号失败：%v", err)
	}
	view.Frame()
	if !b.config.VoiceStripTrailingPeriod {
		t.Fatal("重新开启自动移除句末句号后未保存")
	}
}
