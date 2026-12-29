package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGeneralOffersSharedUpdateProxyAndConfirmedRestart(t *testing.T) {
	s, _ := newTestSettings()
	tt := open(t, s, "常规")
	if _, found := tt.Find("重启服务"); !found {
		t.Fatal("运行状态右侧缺少重启服务按钮")
	}
	s.settingQuery = "更新与下载代理"
	tt.Frame()
	if !tt.HasText("更新与下载代理") {
		t.Fatal("公共更新代理必须能从设置搜索找到")
	}
}

func TestCustomUpdateProxyPersistsOnlyAfterValidation(t *testing.T) {
	s, b := newTestSettings()
	var applied Config
	s.onUpdateNetwork = func(c Config) { applied = c }
	tt := open(t, s, "常规")
	if err := selectProxy(tt, "自定义代理"); err != nil {
		t.Fatal(err)
	}
	if b.last("set_config") != nil {
		t.Fatal("选择自定义时不能保存空前缀")
	}
	s.customProxyDraft = "http://example.invalid/"
	if err := tt.Click("保存代理"); err != nil {
		t.Fatal(err)
	}
	if b.last("set_config") != nil || s.proxyError == "" {
		t.Fatal("无效前缀必须保留可见错误")
	}
	s.customProxyDraft = " https://mirror.example/proxy "
	if err := tt.Click("保存代理"); err != nil {
		t.Fatal(err)
	}
	if b.config.UpdateProxy != "custom" || b.config.CustomUpdateProxy != "https://mirror.example/proxy/" || applied.UpdateProxy != b.config.UpdateProxy || applied.CustomUpdateProxy != b.config.CustomUpdateProxy {
		t.Fatal("自定义前缀没有保存并应用")
	}
	s.refresh()
	tt.Frame()
	if s.customProxyDraft != "https://mirror.example/proxy/" {
		t.Fatal("刷新丢失自定义前缀")
	}
	if err := selectProxy(tt, "gh-proxy.org"); err != nil {
		t.Fatal(err)
	}
	if b.config.UpdateProxy != "gh-proxy.org" || b.config.CustomUpdateProxy == "" {
		t.Fatal("切换内置代理应保留自定义地址")
	}
	b.failRequest = "set_config"
	s.statusErr = ""
	if err := selectProxy(tt, "ghfast.top"); err != nil {
		t.Fatal(err)
	}
	if s.config.UpdateProxy != "gh-proxy.org" || applied.UpdateProxy != "gh-proxy.org" {
		t.Fatal("保存失败不能改变生效线路")
	}
}

func TestRestartRequiresConfirmationSavesAndReportsFailure(t *testing.T) {
	s, b := newTestSettings()
	calls := 0
	s.onRestartService = func() error {
		calls++
		if b.last("set_config") == nil {
			t.Fatal("必须先保存设置")
		}
		return nil
	}
	tt := open(t, s, "常规")
	if err := tt.Click("重启服务"); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || !tt.HasText("重启期间暂时无法输入") {
		t.Fatal("必须先确认影响")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("取消不能重启")
	}
	if err := tt.Click("重启服务"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("确认重启"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || s.restarting {
		t.Fatal("确认后应完成重启")
	}
	s.onRestartService = func() error { return fmt.Errorf("词库不可读") }
	s.restartService()
	if !strings.Contains(s.statusErr, "词库不可读") {
		t.Fatal("失败不能显示运行正常")
	}
	b.failRequest = "set_config"
	s.onRestartService = func() error { calls++; return nil }
	s.statusErr = ""
	s.restartService()
	if calls != 1 {
		t.Fatal("保存失败不能重启")
	}
}

func TestUpdateProxyPrefixValidation(t *testing.T) {
	for _, raw := range []string{"", "http://mirror.example/", "https://user:pass@mirror.example/", "https://mirror.example/?url=", "https://mirror.example/#x", "https:///missing"} {
		if _, err := normalizeUpdateProxy(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for raw, want := range map[string]string{" https://mirror.example ": "https://mirror.example/", "https://mirror.example/gh/": "https://mirror.example/gh/"} {
		if got, err := normalizeUpdateProxy(raw); err != nil || got != want {
			t.Fatalf("%q: %q %v", raw, got, err)
		}
	}
}

func TestUpdateProxyKeepsDirectTrafficAndNeverForwardsCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	wire := &localProxyTransport{base: server.Client().Transport, target: u}
	n := &updateNetwork{base: wire}
	n.setProxy("https://mirror.example/")
	for _, target := range []string{"https://mirror.example/https://github.com/a/b", "https://backup.example/remote"} {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		resp, err := n.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if wire.seen[len(wire.seen)-1] != target {
			t.Fatal("重复套用代理或代理了云端备份")
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/a/b", nil)
	req.Header.Set("Authorization", "test-token")
	if _, err := n.RoundTrip(req); err == nil {
		t.Fatal("不得向公共代理转发凭据")
	}
	req.Header.Del("Authorization")
	n.setProxy("")
	resp, err := n.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if wire.seen[len(wire.seen)-1] != req.URL.String() {
		t.Fatal("关闭代理后应恢复直连")
	}
}

func TestNetworkAndRestartLayout(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 1.5} {
			s, _ := newTestSettings()
			s.config.UpdateProxy, s.config.CustomUpdateProxy = "custom", "https://mirror.example/proxy/"
			s.onRestartService = func() error { return nil }
			view := ui.NewTester(s.view, 780, 900)
			view.SetDark(dark)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			view.Frame()
			title, found := view.Find("FreeType 输入法")
			if !found || title.W < 150 || title.H > 70 {
				t.Fatalf("服务名称被按钮挤压：%+v", title)
			}
			if err := view.Click("重启服务"); err != nil {
				t.Fatal(err)
			}
			saveUIFrame(t, fmt.Sprintf("restart-dark-%t-scale-%.1f", dark, scale), view)
			if err := view.Click("取消"); err != nil {
				t.Fatal(err)
			}
			for _, item := range settingsItems {
				if item.ID == "general/自定义代理前缀" {
					s.locateSetting(item)
				}
			}
			view.Frame()
			for _, label := range []string{"自定义代理前缀", "保存代理"} {
				r, ok := view.Find(label)
				if !ok || r.X < 236 || r.X+r.W > 780 || r.W < 1 {
					t.Fatalf("%s clipped: %+v", label, r)
				}
			}
			saveUIFrame(t, fmt.Sprintf("network-dark-%t-scale-%.1f", dark, scale), view)
		}
	}
}

// The local server receives the actual rewritten path. A dial-only adapter maps
// its origin; all URL rewriting, library downloads and hashes remain production code.
type localProxyTransport struct {
	base   http.RoundTripper
	target *url.URL
	seen   []string
}

func (p *localProxyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.seen = append(p.seen, r.URL.String())
	c := r.Clone(r.Context())
	u := *r.URL
	u.Scheme, u.Host = p.target.Scheme, p.target.Host
	c.URL, c.Host = &u, ""
	return p.base.RoundTrip(c)
}

func proxyFixtureClient(t *testing.T, origin *httptest.Server, prefix string) (*http.Client, *localProxyTransport) {
	t.Helper()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.URL.RequestURI(), "/prefix/")
		u, err := url.Parse(raw)
		if err != nil || u.Host != "api.github.com" {
			http.Error(w, "wrong proxy path", 400)
			return
		}
		u.Scheme, u.Host = "http", strings.TrimPrefix(origin.URL, "http://")
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, u.String(), nil)
		req.Header = r.Header.Clone()
		resp, err := origin.Client().Do(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		for key, values := range resp.Header {
			w.Header()[key] = values
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	u, _ := url.Parse(proxy.URL)
	wire := &localProxyTransport{base: proxy.Client().Transport, target: u}
	n := &updateNetwork{base: wire}
	n.setProxy(prefix)
	return &http.Client{Transport: n}, wire
}

func TestUpdateProxyCoversSoftwareDictionaryAndModelDownloads(t *testing.T) {
	payload := []byte("MZ verified update fixture")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	origin := updateFeed(t, payload, "sha256:"+digest)
	client, wire := proxyFixtureClient(t, origin, "https://mirror.example/prefix/")
	manager, err := newUpdates(t.TempDir(), "0.0.1", client, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = manager.download(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !manager.snapshot().Ready || len(wire.seen) < 3 {
		t.Fatal("版本、校验摘要和安装器均应经过代理")
	}
	for _, u := range wire.seen {
		if !strings.HasPrefix(u, "https://mirror.example/prefix/https://api.github.com/") {
			t.Fatalf("unproxied %s", u)
		}
	}
	var requests atomic.Int32
	feed := dataFeed(t, &requests, map[string]builtPackage{"2026.12.01.1": buildPackage(t, "2026.12.01.1", "FTD2", nil)})
	dataClient, _ := proxyFixtureClient(t, feed, "https://mirror.example/prefix/")
	b := &fakeDataBackend{status: DictionaryUpdateStatus{Directory: t.TempDir(), Bundled: "2026-11-14.1"}}
	data, err := newDataUpdates(b, dataClient, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = data.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = data.downloadAvailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The asset URL discovered from the publisher uses the same proxy.
	const novaModelURL = "https://github.com/nova-ime/nova-model/releases/download/test/test.gguf"
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(payload) }))
	defer modelServer.Close()
	u, _ := url.Parse(modelServer.URL)
	modelWire := &localProxyTransport{base: modelServer.Client().Transport, target: u}
	n := &updateNetwork{base: modelWire}
	n.setProxy("https://mirror.example/prefix/")
	path := filepath.Join(t.TempDir(), "model.gguf")
	if err = downloadEnhancement(context.Background(), &http.Client{Transport: n}, novaModelURL, path, digest, int64(len(payload)), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(modelWire.seen[0], "https://mirror.example/prefix/"+novaModelURL) {
		t.Fatal(modelWire.seen)
	}
	if actual, _ := os.ReadFile(path); string(actual) != string(payload) {
		t.Fatal("model differs")
	}
}

func selectProxy(tt *ui.Tester, name string) error {
	for _, control := range tt.AccessAll() {
		if control.Name == "更新与下载代理" && control.Focusable {
			r := control.Bounds
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			return tt.Click(name)
		}
	}
	return fmt.Errorf("找不到代理下拉框")
}
