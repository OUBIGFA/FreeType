package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestSyncProxyUpgradeAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sync.json")
	old := []byte(`{"enabled":true,"provider":"webdav","webdav_url":"https://dav.example.invalid","device_id":"` + deviceA + `"}`)
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadSyncSettings(dir)
	if err != nil || !config.Enabled || config.DeviceID != deviceA || config.Proxy.Mode != "system" || defaultSyncSettings().Proxy.Mode != "system" {
		t.Fatalf("旧配置应保留状态与设备标识，默认使用系统代理：%v", err)
	}
	target := syncTarget(config)
	for _, proxy := range []syncProxy{
		{Mode: "unknown"}, {Mode: "http"}, {Mode: "socks5", Address: "localhost"},
		{Mode: "http", Address: "host:0"}, {Mode: "http", Address: "host:65536"},
		{Mode: "http", Address: "http://user:not-public@host:8080"},
		{Mode: "http", Address: "host:8080/path"}, {Mode: "http", Address: "host:8080?x=y"},
		{Mode: "http", Address: "host:8080#fragment"}, {Mode: "socks5", Address: "https://host:443"},
		{Mode: "http", Address: "socks5://host:1080"}, {Mode: "http", Address: "host:8080", Password: "not-public"},
	} {
		config.Proxy = proxy
		if err := saveSyncSettings(dir, config); err == nil || strings.Contains(err.Error(), "not-public") {
			t.Errorf("错误的代理配置未被安全拒绝：%v", err)
		}
		if _, err := openRemoteStore(config); err == nil {
			t.Error("无效代理不能回退到其他线路")
		}
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, old) {
		t.Fatal("无效草稿覆盖了已有配置")
	}
	for _, proxy := range []syncProxy{{Mode: "http", Address: "[::1]:8080"}, {Mode: "http", Address: "https://proxy.local:443/"}, {Mode: "socks5", Address: "localhost:1080"}} {
		config.Proxy = proxy
		if err := saveSyncSettings(dir, config); err != nil || syncTarget(config) != target {
			t.Fatalf("切换代理不应改变同步目标：%v", err)
		}
	}
	config.Proxy = syncProxy{Mode: "direct", Address: "user:not-public@host:8080", Password: "not-public"}
	if err := saveSyncSettings(dir, config); err != nil {
		t.Fatal(err)
	}
	if saved, err := loadSyncSettings(dir); err != nil || saved.Proxy != (syncProxy{Mode: "direct"}) {
		t.Fatal("直连不能保存隐藏的代理草稿")
	}
}

func TestSyncProxyAutomaticAndManualRoutes(t *testing.T) {
	for _, provider := range []string{"webdav", "s3"} {
		t.Run(provider, func(t *testing.T) {
			var service http.Handler = &fakeDAV{t: t, dirs: map[string]bool{"": true, "/dav": true}, files: map[string][]byte{}}
			if provider == "s3" {
				service = &fakeS3{t: t, objects: map[string][]byte{}}
			}
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if !req.URL.IsAbs() || req.Host != "storage.invalid" || req.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwYXNz" {
					t.Error("请求没有按指定代理地址和认证方式发出")
					w.WriteHeader(http.StatusProxyAuthRequired)
					return
				}
				service.ServeHTTP(w, req)
			}))
			defer proxy.Close()
			dir := t.TempDir()
			config := defaultSyncSettings()
			config.Provider, config.DeviceID, config.Enabled, config.Automatic = provider, deviceA, true, true
			config.WebDAVURL, config.WebDAVUser, config.WebDAVPassword = "http://storage.invalid/dav", "me", "secret"
			config.S3Endpoint, config.S3Region, config.S3Bucket = "http://storage.invalid", "auto", "bucket"
			config.S3AccessKey, config.S3SecretKey = "key", "secret"
			config.Proxy = syncProxy{Mode: "http", Address: proxy.URL, User: "user", Password: "pass"}
			if err := saveSyncSettings(dir, config); err != nil {
				t.Fatal(err)
			}
			backend := &syncBackendFixture{data: []byte(`{"format":"freetype-settings","value":"local"}`), modified: 100}
			manager, err := newAutoSync(dir, backend)
			if err != nil {
				t.Fatal(err)
			}
			defer manager.close()
			manager.run(time.Now().Add(time.Minute), false)
			if state := manager.snapshot(); state.Failed || state.Count != 1 {
				t.Fatalf("自动同步没有通过代理：%s", state.Message)
			}
			store, err := openRemoteStore(config)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Probe(); err != nil {
				t.Fatal(err)
			}
			devices, err := listDevices(store)
			if err != nil || len(devices) != 1 || devices[0].ID != deviceA {
				t.Fatalf("手动列举未找到自动备份：%v", err)
			}
			if err := downloadSnapshot(store, devices[0], filepath.Join(dir, "restored.json")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSyncProxySystemAndDirect(t *testing.T) {
	if os.Getenv("FREETYPE_TEST_SYNC_PROXY") == "1" {
		config := defaultSyncSettings()
		config.WebDAVURL = "http://storage.invalid/dav"
		store, err := newWebDAVStore(config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.List(""); err != nil {
			t.Fatal(err)
		}
		config.Proxy.Mode = "direct"
		store, err = newWebDAVStore(config)
		if err != nil || store.client.Transport.(*http.Transport).Proxy != nil {
			t.Fatal("直连必须同时绕过系统和环境代理")
		}
		return
	}
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Host == "storage.invalid" && req.Method == "PROPFIND" && req.URL.IsAbs() {
			requests.Add(1)
		}
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, "<multistatus/>")
	}))
	defer proxy.Close()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSyncProxySystemAndDirect$")
	child.Env = append(os.Environ(), "FREETYPE_TEST_SYNC_PROXY=1", "HTTP_PROXY="+proxy.URL, "NO_PROXY=", "REQUEST_METHOD=")
	if output, err := child.CombinedOutput(); err != nil || requests.Load() != 1 {
		t.Fatalf("系统模式未走进程指定的代理：%v %s", err, output)
	}
}

func TestSyncProxyHTTPSAndUnavailable(t *testing.T) {
	var direct atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		direct.Add(1)
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, "<multistatus/>")
	}))
	defer origin.Close()
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.TLS == nil || !req.URL.IsAbs() || req.Method != "PROPFIND" {
			t.Error("未通过 TLS 向指定代理发送请求")
		}
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, "<multistatus/>")
	}))
	defer proxy.Close()
	config := syncSettings{WebDAVURL: origin.URL, Proxy: syncProxy{Mode: "http", Address: proxy.URL}}
	store, err := newWebDAVStore(config)
	if err != nil {
		t.Fatal(err)
	}
	store.client.Transport.(*http.Transport).TLSClientConfig = proxy.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	if _, err := store.List(""); err != nil || direct.Load() != 0 {
		t.Fatalf("HTTPS 代理未生效：%v", err)
	}
	proxy.Close()
	if _, err := store.List(""); err == nil || direct.Load() != 0 {
		t.Fatal("代理不可用时不允许自动直连")
	}
	config.Proxy.Mode = "direct"
	store, err = newWebDAVStore(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(""); err != nil || direct.Load() != 1 {
		t.Fatalf("只有显式直连才能访问目标：%v", err)
	}
}

func TestSyncProxySOCKS5(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	store, err := newWebDAVStore(syncSettings{WebDAVURL: "http://storage.invalid/dav", Proxy: syncProxy{Mode: "socks5", Address: listener.Addr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	store.client.Timeout = 5 * time.Second
	defer store.client.CloseIdleConnections()
	result := make(chan error, 1)
	go func() {
		_, err := store.List("")
		result <- err
	}()
	listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	for _, exchange := range []struct{ want, reply string }{
		{"\x05\x01\x00", "\x05\x00"},
		{"\x05\x01\x00\x03\x0fstorage.invalid\x00\x50", "\x05\x00\x00\x01\x7f\x00\x00\x01\x00\x50"},
	} {
		data := make([]byte, len(exchange.want))
		if _, err := io.ReadFull(conn, data); err != nil || string(data) != exchange.want {
			t.Fatalf("SOCKS5 应把目标域名交给代理：%x %v", data, err)
		}
		if _, err := io.WriteString(conn, exchange.reply); err != nil {
			t.Fatal(err)
		}
	}
	request, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil || request.Host != "storage.invalid" || request.Method != "PROPFIND" {
		t.Fatalf("SOCKS5 隧道内请求错误：%v", err)
	}
	request.Body.Close()
	if _, err := io.WriteString(conn, "HTTP/1.1 207 Multi-Status\r\nConnection: close\r\nContent-Length: 14\r\n\r\n<multistatus/>"); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestSyncProxyForm(t *testing.T) {
	state, _ := newTestSettings()
	state.resources = os.Getenv("FREETYPE_UI_RESOURCES")
	state.syncDir = t.TempDir()
	state.loadSync()
	state.sync.Enabled = true
	state.locateSetting(setting("sync/同步代理"))
	view := ui.NewTester(state.view, 780, 720)
	view.Frame()
	if !view.HasText("坚果云使用应用密码") {
		t.Error("WebDAV 地址下方缺少说明")
	}
	var original ui.Rect
	for _, option := range []string{"HTTP(S)", "SOCKS5", "无（直连）", "系统"} {
		var bounds ui.Rect
		for _, control := range view.AccessAll() {
			if control.Name == "同步代理" && control.Focusable {
				bounds = control.Bounds
				bounds.Y = float32(math.Round(float64(bounds.Y)))
			}
		}
		if original.W == 0 {
			original = bounds
		}
		if bounds.H != controlHeight || bounds != original || bounds.X+bounds.W > 756 {
			t.Fatalf("切换时同步代理选择框位置或大小异常：%+v → %+v", original, bounds)
		}
		view.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		if option == "HTTP(S)" {
			saveUIFrame(t, "proxy-menu", view)
		}
		if err := view.Click(option); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		manual := option == "HTTP(S)" || option == "SOCKS5"
		if view.HasText("代理地址") != manual || view.HasText("代理密码") != manual || nameOf(syncProxyChoices, state.sync.Proxy.Mode) != option {
			t.Fatalf("%s 的代理字段不正确", option)
		}
		saveUIFrame(t, "proxy-"+state.sync.Proxy.Mode, view)
	}
	state.sync.Provider, state.sync.Proxy.Mode = "s3", "socks5"
	view.SetDark(true)
	for _, scale := range []float32{1, 1.5, 2} {
		view.SetPreferences(ui.Preferences{TextScale: scale})
		state.locateSetting(setting("sync/同步代理"))
		view.Frame()
		if !view.HasText("填写 S3 兼容服务地址") || !view.HasText("统一保存在此目录下") {
			t.Errorf("S3 地址或目录下方缺少说明，文字缩放 %.1f", scale)
		}
		for _, label := range []string{"同步代理", "代理地址", "代理账号", "代理密码", "保存并测试连接"} {
			bounds, found := view.Find(label)
			if !found || bounds.W < 1 || bounds.X < 236 || bounds.X+bounds.W > 756 {
				t.Errorf("%s %.1f 倍宽度异常：%+v", label, scale, bounds)
			}
		}
		saveUIFrame(t, fmt.Sprintf("proxy-s3-dark-%.1f", scale), view)
	}
}

func TestSyncProxyUnfinishedEditCanPauseSync(t *testing.T) {
	state, _ := newTestSettings()
	state.syncDir = t.TempDir()
	state.loadSync()
	state.sync.Enabled, state.sync.Automatic = true, true
	if !state.saveSync() {
		t.Fatal(state.syncMessage)
	}
	manager, err := newAutoSync(state.syncDir, state.backend)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.close()
	state.autoSync = manager
	view := open(t, state, "数据与同步")
	state.sync.Proxy = syncProxy{Mode: "http", Address: "127.0.0.1:"}
	view.Frame()
	if err := view.Click("保存并测试连接"); err != nil || !state.syncFailed {
		t.Fatalf("未填写端口必须阻止测试连接：%v", err)
	}
	for _, label := range []string{"自动同步", "启用同步"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		saved, err := loadSyncSettings(state.syncDir)
		if err != nil || saved.Automatic || saved.Enabled != (label == "自动同步") || saved.Proxy.Mode != "system" || manager.config != saved {
			t.Fatalf("未完成的代理编辑不应阻止关闭%s或覆盖上次的代理：%v", label, err)
		}
	}
}
