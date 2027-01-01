package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type voiceStubTransport struct {
	mu      sync.Mutex
	calls   int
	release map[string]any
	files   map[string][]byte
	block   chan struct{}
}

func (tr *voiceStubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	tr.calls++
	release := tr.release
	bodyBytes, hasFile := tr.files[req.URL.String()]
	block := tr.block
	tr.mu.Unlock()
	if req.URL.String() == voiceReleasesURL {
		data, err := json.Marshal(release)
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(data)),
			Request:    req,
		}, nil
	}
	if block != nil {
		select {
		case <-block:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	if hasFile {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/octet-stream"}},
			Body:       io.NopCloser(bytes.NewReader(bodyBytes)),
			Request:    req,
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusNotFound,
		Status:     "404 Not Found",
		Body:       io.NopCloser(strings.NewReader("not found")),
		Request:    req,
	}, nil
}

func TestParseVoiceReleasesSelectsLatestValidDateAndRejectsInvalidAssets(t *testing.T) {
	payload := map[string]any{
		"assets": []any{
			map[string]any{
				"name":                 "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2024-07-17.tar.bz2",
				"size":                 163002883,
				"digest":               "sha256:7d1efa2138a65b0b488df37f8b89e3d91a60676e416f515b952358d83dfd347e",
				"browser_download_url": voiceDownloadPrefix + "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2024-07-17.tar.bz2",
			},
			map[string]any{
				"name":                 "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
				"size":                 165783878,
				"digest":               "sha256:7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
				"browser_download_url": voiceDownloadPrefix + "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09.tar.bz2",
			},
			// Bad host must be ignored even with a newer date.
			map[string]any{
				"name":                 "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2026-12-01.tar.bz2",
				"size":                 165783878,
				"digest":               "sha256:7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
				"browser_download_url": "https://evil.example/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2026-12-01.tar.bz2",
			},
			// Missing sha256 digest must be ignored.
			map[string]any{
				"name":                 "sherpa-onnx-funasr-nano-int8-2026-12-01.tar.bz2",
				"size":                 841730611,
				"digest":               "",
				"browser_download_url": voiceDownloadPrefix + "sherpa-onnx-funasr-nano-int8-2026-12-01.tar.bz2",
			},
			// Unrelated NPU / non-matching variant must be ignored.
			map[string]any{
				"name":                 "sherpa-onnx-rk3588-30-seconds-sense-voice-zh-en-ja-ko-yue-2026-12-31.tar.bz2",
				"size":                 420000000,
				"digest":               "sha256:7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
				"browser_download_url": voiceDownloadPrefix + "sherpa-onnx-rk3588-30-seconds-sense-voice-zh-en-ja-ko-yue-2026-12-31.tar.bz2",
			},
		},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseVoiceReleases(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	sense, ok := got["sense-voice-small"]
	if !ok || sense.Version != "2025-09-09" {
		t.Fatalf("expected SenseVoice 2025-09-09, got %+v (ok=%v)", sense, ok)
	}
	if _, exists := got["fun-asr-nano"]; exists {
		t.Fatal("asset without sha256 digest should not be accepted")
	}
}

func TestVoiceUpdatesFollowSavedDirectory(t *testing.T) {
	s, _ := newTestSettings()
	s.status.DataDir = t.TempDir()
	root := s.voiceRoot()
	sense, _ := voiceModel("sense-voice-small")
	name := sense.AssetPrefix + "2026-10-01.tar.bz2"
	transport := &voiceStubTransport{release: map[string]any{"assets": []any{map[string]any{
		"name": name, "size": sense.Bytes, "digest": "sha256:" + sense.SHA256, "browser_download_url": voiceDownloadPrefix + name,
	}}}}
	manager := newVoiceUpdates(&http.Client{Transport: transport}, root, nil)
	s.voiceUpdates = manager
	s.config.VoiceModelDir = t.TempDir()
	installFakeVoice(t, s.voiceRoot(), sense)
	s.saveConfig()
	if err := manager.check(context.Background()); err != nil || manager.snapshot().Available[sense.ID].Name != name {
		t.Fatalf("custom directory update missing: %v, %+v", err, manager.snapshot())
	}
	if err := manager.runAutomatic(context.Background()); err == nil || transport.calls != 3 {
		t.Fatalf("expected an automatic check and missing test download in custom directory: %v, %d calls", err, transport.calls)
	}
	s.config.VoiceModelDir = ""
	s.saveConfig()
	if len(manager.snapshot().Available) != 0 {
		t.Fatal("previous directory updates retained")
	}
}

func TestVoiceRefreshIgnoresPreviousDirectory(t *testing.T) {
	s, _ := newTestSettings()
	s.status.DataDir = t.TempDir()
	sense, _ := voiceModel("sense-voice-small")
	installFakeVoice(t, s.voiceRoot(), sense)
	changes := make(chan func(), 1)
	s.inline = false
	s.apply = func(change func()) { changes <- change }
	s.refreshVoice()
	late := <-changes
	s.config.VoiceModelDir = t.TempDir()
	s.voiceChecked = time.Time{}
	s.inline = true
	late()
	if _, ok := s.voiceInstalled[sense.ID]; ok || s.voiceRefreshing {
		t.Fatal("stale model list after changing directory")
	}
}

func TestVoicePartialReleaseRetainsAvailableUpdates(t *testing.T) {
	sense, _ := voiceModel("sense-voice-small")
	installed := map[string]voiceRelease{sense.ID: {Version: sense.Version}, "fun-asr-nano": {}}
	latest := map[string]voiceRelease{sense.ID: {Version: "2026-10-01", SHA256: sense.SHA256}}
	available, _, err := voiceAvailableUpdates(installed, latest)
	if err == nil || len(available) != 1 || available[sense.ID].Version != "2026-10-01" {
		t.Fatalf("incomplete release: %v, %+v", err, available)
	}
}

func TestVoiceUpdatesDoNotReportMissingReleaseAsCurrent(t *testing.T) {
	root := t.TempDir()
	sense, _ := voiceModel("sense-voice-small")
	installFakeVoice(t, root, sense)
	transport := &voiceStubTransport{release: map[string]any{"assets": []any{}}}
	manager := newVoiceUpdates(&http.Client{Transport: transport}, root, nil)
	if err := manager.check(context.Background()); err == nil || strings.Contains(manager.snapshot().Message, "均为最新") {
		t.Errorf("missing release reported as current: %+v", manager.snapshot())
	}
	if err := manager.runAutomatic(context.Background()); err == nil {
		t.Error("incomplete automatic check succeeded")
	}
	if _, ok := readVoiceChecked(root); ok {
		t.Fatal("incomplete check postponed the retry")
	}
}

func TestVoiceAutomaticUpdateOnlyUpgradesInstalledModelsAndRespectsInterval(t *testing.T) {
	if defaultConfig().VoiceModelAutoUpdate {
		t.Fatal("语音模型自动更新必须默认关闭")
	}
	root := t.TempDir()
	sense, ok := voiceModel("sense-voice-small")
	if !ok {
		t.Fatal("missing sense-voice-small")
	}
	installFakeVoice(t, root, voiceCatalog.Runtime, voiceCatalog.VAD, sense)

	newRoot := "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09"
	archivePath, digest, size := makeVoiceTarBz2(t, newRoot, map[string]string{
		"model.int8.onnx": "upgraded-sense-model",
		"tokens.txt":      "upgraded-tokens",
	})
	archiveBytes, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	downloadURL := voiceDownloadPrefix + newRoot + ".tar.bz2"
	funRoot := "sherpa-onnx-funasr-nano-int8-2026-08-01"
	transport := &voiceStubTransport{
		release: map[string]any{
			"assets": []any{
				map[string]any{
					"name":                 newRoot + ".tar.bz2",
					"size":                 size,
					"digest":               "sha256:" + digest,
					"browser_download_url": downloadURL,
				},
				// Fun-ASR-Nano is NOT installed; auto-update must not download it.
				map[string]any{
					"name":                 funRoot + ".tar.bz2",
					"size":                 12345,
					"digest":               "sha256:" + digest,
					"browser_download_url": voiceDownloadPrefix + funRoot + ".tar.bz2",
				},
			},
		},
		files: map[string][]byte{downloadURL: archiveBytes},
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	checkedModels := []string{}
	manager := newVoiceUpdates(&http.Client{Transport: transport}, root, func(ctx context.Context, modelID string) func(string) error {
		return func(staged string) error {
			checkedModels = append(checkedModels, modelID)
			return nil
		}
	})
	manager.now = func() time.Time { return now }

	if err := manager.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := manager.snapshot()
	if len(snap.Available) != 1 || snap.Available[sense.ID].Version != "2025-09-09" {
		t.Fatalf("check should find only installed SenseVoice update: %+v", snap)
	}

	if err := manager.runAutomatic(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(checkedModels) != 1 || checkedModels[0] != sense.ID {
		t.Fatalf("expected trial load only for SenseVoice, got %v", checkedModels)
	}
	installed, ready := voiceInstalledRelease(root, sense)
	if !ready || installed.Version != "2025-09-09" || installed.SHA256 != digest {
		t.Fatalf("SenseVoice was not upgraded: ready=%v rel=%+v", ready, installed)
	}
	if voiceAssetReady(root, voiceCatalog.Models[3]) {
		t.Fatal("uninstalled Fun-ASR-Nano must not be downloaded by auto-update")
	}
	// Within 7 days, runAutomatic must skip network requests.
	callsAfterFirst := transport.calls
	if err := manager.runAutomatic(context.Background()); err != nil {
		t.Fatal(err)
	}
	if transport.calls != callsAfterFirst {
		t.Fatalf("auto-update re-queried within 7-day interval: %d -> %d", callsAfterFirst, transport.calls)
	}
}

func TestVoiceAutomaticUpdateKeepsExistingModelWhenTrialLoadFails(t *testing.T) {
	root := t.TempDir()
	sense, _ := voiceModel("sense-voice-small")
	installFakeVoice(t, root, voiceCatalog.Runtime, voiceCatalog.VAD, sense)

	newRoot := "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09"
	archivePath, digest, size := makeVoiceTarBz2(t, newRoot, map[string]string{
		"model.int8.onnx": "incompatible-onnx",
		"tokens.txt":      "tokens",
	})
	archiveBytes, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	downloadURL := voiceDownloadPrefix + newRoot + ".tar.bz2"
	transport := &voiceStubTransport{
		release: map[string]any{
			"assets": []any{
				map[string]any{
					"name":                 newRoot + ".tar.bz2",
					"size":                 size,
					"digest":               "sha256:" + digest,
					"browser_download_url": downloadURL,
				},
			},
		},
		files: map[string][]byte{downloadURL: archiveBytes},
	}
	manager := newVoiceUpdates(&http.Client{Transport: transport}, root, func(ctx context.Context, modelID string) func(string) error {
		return func(string) error { return errors.New("incompatible opset") }
	})
	if err := manager.runAutomatic(context.Background()); err == nil {
		t.Fatal("expected trial load failure")
	}
	installed, ready := voiceInstalledRelease(root, sense)
	if !ready || installed.SHA256 != sense.SHA256 {
		t.Fatalf("working model must remain intact after failed upgrade: ready=%v rel=%+v", ready, installed)
	}
}

func TestVoiceAutomaticUpdateCancelOnDisable(t *testing.T) {
	root := t.TempDir()
	sense, _ := voiceModel("sense-voice-small")
	installFakeVoice(t, root, voiceCatalog.Runtime, voiceCatalog.VAD, sense)
	newRoot := "sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09"
	downloadURL := voiceDownloadPrefix + newRoot + ".tar.bz2"
	transport := &voiceStubTransport{
		release: map[string]any{
			"assets": []any{
				map[string]any{
					"name":                 newRoot + ".tar.bz2",
					"size":                 1024,
					"digest":               "sha256:7305f7905bfcf77fa0b39388a313f3da35c68d971661a65475b56fb2162c8e63",
					"browser_download_url": downloadURL,
				},
			},
		},
		block: make(chan struct{}),
	}
	done := make(chan voiceUpdateState, 8)
	manager := newVoiceUpdates(&http.Client{Transport: transport}, root, nil)
	manager.changed = func(state voiceUpdateState) {
		select {
		case done <- state:
		default:
		}
	}
	manager.configure(root, true)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case st := <-done:
			if st.AutoUpdating == sense.ID {
				manager.configure(root, false)
				goto waitStopped
			}
		case <-deadline:
			manager.close()
			t.Fatal("auto-update did not start downloading")
		}
	}
waitStopped:
	deadline = time.After(5 * time.Second)
	for {
		if !manager.snapshot().Busy {
			break
		}
		select {
		case <-done:
		case <-deadline:
			manager.close()
			t.Fatal("disabling auto-update did not cancel active download")
		}
	}
	manager.close()
}
