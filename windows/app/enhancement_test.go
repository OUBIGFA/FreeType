package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnhancementDownloadRequiresCompleteVerifiedFile(t *testing.T) {
	data := []byte("test model bytes")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "nova.gguf")
	if err := downloadEnhancement(context.Background(), server.Client(), server.URL, path, digest, int64(len(data)), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(data) {
		t.Fatal("downloaded bytes differ")
	}
	if err := downloadEnhancement(context.Background(), server.Client(), server.URL, path, digest, int64(len(data)), nil); err == nil {
		t.Fatal("must not overwrite an installed model")
	}
	if got, _ := os.ReadFile(path); string(got) != string(data) {
		t.Fatal("existing model changed")
	}
}

func TestEnhancementControlsDistinguishDownloadAndEnable(t *testing.T) {
	for _, tc := range []struct {
		name                string
		downloaded, enabled bool
		button              string
	}{{"download", false, false, "下载"}, {"enable", true, false, "启用"}, {"active", true, true, "关闭"}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestSettings()
			s.enhancementChecked = time.Now()
			if tc.downloaded {
				s.models[0].installed = "vNext"
			}
			s.models[0].status = EnhancementStatus{Enabled: tc.enabled, State: "ready"}
			s.locateSetting(setting("features/Nova 增强模型"))
			v := ui.NewTester(s.view, 1100, 1400)
			v.Frame()
			if _, ok := v.Find(tc.button); !ok {
				t.Fatal("missing action", tc.button)
			}
			saveUIFrame(t, "enhancement-"+tc.name, v)
		})
	}
}

func TestEnhancementRejectsTruncatedCorruptAndCancelledDownloads(t *testing.T) {
	data := []byte("bytes")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer server.Close()
	for _, tc := range []struct {
		name, digest string
		size         int64
		cancel       bool
	}{{"truncated", digest, 6, false}, {"corrupt", "bad", 5, false}, {"cancel", digest, 5, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "model.gguf")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			if err := downloadEnhancement(ctx, server.Client(), server.URL, path, tc.digest, tc.size, nil); err == nil {
				t.Fatal("invalid download accepted")
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatal("incomplete model remained visible")
			}
		})
	}
}

type testModelTransport func(*http.Request) (*http.Response, error)

func (f testModelTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type modelSwitchBackend struct {
	enabled  bool
	failNext bool
}

func (b *modelSwitchBackend) Call(r Request) (Response, error) {
	state := "off"
	if on, ok := r["enabled"].(bool); ok {
		b.enabled = on
		if on && b.failNext {
			b.failNext = false
			return Response{Enhancement: &EnhancementStatus{Enabled: true, State: "error", Error: "simulated load failure"}}, nil
		}
	}
	if b.enabled {
		state = "ready"
	}
	return Response{Enhancement: &EnhancementStatus{Enabled: b.enabled, State: state}}, nil
}

// Tags, asset names and checksums may all change without shipping another app.
func TestBothModelsDiscoverReleasesAndRollBackFailedSwitch(t *testing.T) {
	ctx := context.Background()
	for _, m := range enhancementSources {
		t.Run(m.name, func(t *testing.T) {
			root := t.TempDir()
			b := &modelSwitchBackend{}
			tag := "future-r7"
			payload := "first weight"
			asset := "weights.gguf"
			client := &http.Client{Transport: testModelTransport(func(req *http.Request) (*http.Response, error) {
				data := []byte(payload)
				if req.URL.Host == "api.github.com" {
					if req.URL.Path != "/repos/"+m.repo+"/releases/latest" {
						t.Fatal(req.URL)
					}
					sum := sha256.Sum256(data)
					data, _ = json.Marshal(map[string]any{"tag_name": tag, "assets": []any{map[string]any{"name": asset, "size": len(data), "digest": "sha256:" + hex.EncodeToString(sum[:]), "browser_download_url": "https://github.com/" + m.repo + "/releases/download/" + tag + "/" + asset}}})
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
			})}
			r, err := m.latest(ctx, client)
			if err != nil {
				t.Fatal(err)
			}
			good := func(string) error { return nil }
			if _, err = m.install(ctx, client, root, r, good, b, nil); err != nil || b.enabled {
				t.Fatal(err, b.enabled)
			}
			old := r
			tag = "future-r8"
			asset = "renamed-next.gguf"
			payload = "next weight"
			r, err = m.latest(ctx, client)
			if err != nil || r.Version != tag {
				t.Fatal(err, r)
			}
			if _, err = m.install(ctx, client, root, r, func(string) error { return errors.New("incompatible") }, b, nil); err == nil {
				t.Fatal("trial must fail")
			}
			b.enabled = true
			b.failNext = true
			if _, err = m.install(ctx, client, root, r, good, b, nil); err == nil {
				t.Fatal("failed activation accepted")
			}
			got, err := m.installed(root)
			if err != nil || got != old || !b.enabled || !verifiedModel(m.weights(root, got), old) {
				t.Fatal("rollback", got, err)
			}
			if _, err = m.install(ctx, client, root, r, good, b, nil); err != nil {
				t.Fatal(err)
			}
			got, err = m.installed(root)
			if err != nil || got != r || !b.enabled {
				t.Fatal("updated", got, err)
			}
		})
	}
}

// Make the server wait for the first progress notification before sending the rest.
// A downloader that only reports after completion cannot pass this test.
func TestEnhancementReportsProgressDuringTransfer(t *testing.T) {
	data := []byte("firstsecond")
	sum := sha256.Sum256(data)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resume := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data[:5])
		w.(http.Flusher).Flush()
		select {
		case <-resume:
			w.Write(data[5:])
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	var progress []modelProgress
	path := filepath.Join(t.TempDir(), "weight.gguf")
	err := downloadEnhancement(ctx, server.Client(), server.URL, path, hex.EncodeToString(sum[:]), int64(len(data)), func(p modelProgress) {
		progress = append(progress, p)
		if p.received == 5 {
			close(resume)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(progress) != 4 || progress[0].received != 0 || progress[1].received != 5 || progress[2].received != 11 || progress[3].stage != "正在校验模型" {
		t.Fatal(progress)
	}
	for _, p := range progress[:3] {
		if p.total != 11 {
			t.Fatal(progress)
		}
	}
}

func TestActiveModelShowsDownloadProgress(t *testing.T) {
	for i, m := range enhancementSources {
		t.Run(m.id, func(t *testing.T) {
			s, _ := newTestSettings()
			s.enhancementBusy = true
			s.downloadingModel = m.id
			s.enhancementCancel = func() {}
			s.models[i].progress = modelProgress{received: 46_000_000, total: 100_000_000}
			s.locateSetting(setting("features/" + m.name + " 增强模型"))
			v := ui.NewTester(s.view, 980, 1300)
			v.Frame()
			for _, label := range []string{"正在下载 46%（46.0 / 100.0 MB）", m.name + " 下载进度", "取消下载"} {
				if _, ok := v.Find(label); !ok {
					t.Fatal("missing", label)
				}
			}
			saveUIFrame(t, "downloading-"+m.id, v)
		})
	}
}
