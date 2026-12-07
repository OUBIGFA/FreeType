package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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
		"下载 " + offline.Title, "删除 " + sense.Title, "取消下载 " + streaming.Title, streaming.Title + " 下载进度", "导入语音模型文件"} {
		if _, ok := view.Find(label); !ok {
			t.Errorf("missing %s", label)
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
