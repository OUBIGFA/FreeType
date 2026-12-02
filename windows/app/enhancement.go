package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type modelSource struct{ id, name, repo string }

var enhancementSources = [...]modelSource{
	{"nova", "Nova", "nova-ime/nova-model"},
	{"supernova", "Supernova", "Ben-Daming/supernova-model"},
}

type modelRelease struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes"`
	URL     string `json:"url"`
}
type modelView struct {
	status            EnhancementStatus
	installed, latest string
	confirmDelete     bool
	progress          modelProgress
}
type EnhancementStatus struct {
	Enabled bool   `json:"enabled"`
	State   string `json:"state"`
	Error   string `json:"error"`
}

// Resolve one unambiguous GGUF from the publisher's latest non-prerelease release.
// The release asset digest identifies even a replacement carrying the same tag.
func (m modelSource) latest(ctx context.Context, client *http.Client) (modelRelease, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+m.repo+"/releases/latest", nil)
	if err != nil {
		return modelRelease{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return modelRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return modelRelease{}, fmt.Errorf("检查模型更新失败：%s", resp.Status)
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool
		Prerelease bool
		Assets     []struct {
			Name, Digest string
			Size         int64
			URL          string `json:"browser_download_url"`
		}
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return modelRelease{}, err
	}
	if release.Draft || release.Prerelease || strings.TrimSpace(release.Tag) == "" {
		return modelRelease{}, fmt.Errorf("上游没有可用的正式版")
	}
	var selected modelRelease
	for _, a := range release.Assets {
		if !strings.HasSuffix(strings.ToLower(a.Name), ".gguf") {
			continue
		}
		if selected.URL != "" {
			return modelRelease{}, fmt.Errorf("上游提供了多个模型文件；需要适配新的发布格式")
		}
		u, e := url.Parse(a.URL)
		if e != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.Path != "/"+m.repo+"/releases/download/"+release.Tag+"/"+a.Name || filepath.Base(a.Name) != a.Name {
			return modelRelease{}, fmt.Errorf("上游模型下载地址无效")
		}
		digest, ok := strings.CutPrefix(a.Digest, "sha256:")
		b, e := hex.DecodeString(digest)
		if !ok || e != nil || len(b) != sha256.Size || a.Size <= 0 || a.Size > 1<<30 {
			return modelRelease{}, fmt.Errorf("上游模型缺少有效的大小或 SHA-256")
		}
		selected = modelRelease{release.Tag, strings.ToLower(digest), a.Size, a.URL}
	}
	if selected.URL == "" {
		return selected, fmt.Errorf("上游正式版没有 GGUF 模型文件")
	}
	return selected, nil
}

type modelProgress struct {
	stage           string
	received, total int64
}

func (p modelProgress) label() string {
	if p.total == 0 {
		return p.stage
	}
	const mb = 1e6
	return fmt.Sprintf("正在下载 %d%%（%.1f / %.1f MB）", 100*p.received/p.total, float64(p.received)/mb, float64(p.total)/mb)
}

type modelReporter func(modelProgress)

func (report modelReporter) stage(text string) {
	if report != nil {
		report(modelProgress{stage: text})
	}
}

// Report the first chunk immediately, then throttle redraws on fast connections.
type modelTransfer struct {
	modelProgress
	report modelReporter
	last   time.Time
}

func (t *modelTransfer) Write(chunk []byte) (int, error) {
	t.received += int64(len(chunk))
	if t.received <= t.total && (t.received == t.total || time.Since(t.last) >= 200*time.Millisecond) {
		t.report(t.modelProgress)
		t.last = time.Now()
	}
	return len(chunk), nil
}

// Download to an exclusive sibling. A complete length and digest are required
// before the model becomes visible to the service. Downloading never enables it.
func downloadEnhancement(ctx context.Context, client *http.Client, url, target, digest string, size int64, report modelReporter) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	transfer := modelTransfer{modelProgress: modelProgress{total: size}, report: report}
	if report != nil {
		report(transfer.modelProgress)
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败：%s", response.Status)
	}
	file, err := os.CreateTemp(filepath.Dir(target), "model-*.partial")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer func() { file.Close(); os.Remove(temp) }()
	sum := sha256.New()
	var out io.Writer = io.MultiWriter(file, sum)
	if report != nil {
		out = io.MultiWriter(out, &transfer)
	}
	n, err := io.Copy(out, io.LimitReader(response.Body, size+1))
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("模型大小不正确：收到 %d 字节", n)
	}
	report.stage("正在校验模型")
	if hex.EncodeToString(sum.Sum(nil)) != digest {
		return fmt.Errorf("模型校验失败，请重新下载")
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	// A verified existing file needs no replacement and may be in use.
	if _, err = os.Stat(target); err == nil {
		return fmt.Errorf("模型已存在，请先删除后重新下载")
	}
	return os.Rename(temp, target)
}

func (m modelSource) pointer(root string) string { return filepath.Join(root, m.id+".json") }
func (m modelSource) weights(root string, r modelRelease) string {
	if r.URL == "" && m.id == "nova" {
		return filepath.Join(root, "nova-v1.gguf")
	}
	return filepath.Join(root, m.id, r.SHA256+".gguf")
}
func (m modelSource) installed(root string) (modelRelease, error) {
	data, err := os.ReadFile(m.pointer(root))
	if err == nil {
		var r modelRelease
		if e := json.Unmarshal(data, &r); e != nil {
			return r, e
		}
		b, e := hex.DecodeString(r.SHA256)
		if e != nil || len(b) != 32 || r.URL == "" || r.Version == "" || r.Bytes <= 0 {
			return r, fmt.Errorf("模型安装记录损坏")
		}
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return modelRelease{}, err
	}
	if m.id == "nova" {
		if _, e := os.Stat(filepath.Join(root, "nova-v1.gguf")); e == nil {
			return modelRelease{Version: "v1", SHA256: "b72e0c8728e05454677373c700aba7860c8595c589d73b39683e3de2671708e3", Bytes: 116198144}, nil
		} else if !errors.Is(e, os.ErrNotExist) {
			return modelRelease{}, e
		}
	}
	return modelRelease{}, nil
}

// Never publish a pointer before the verified artifact is loadable by this CPU/runtime.
func writeModelRecord(path string, r modelRelease) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "record-*.partial")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func modelLock(root string, id string) (func(), error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(root, id+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		file.Close()
		return nil, fmt.Errorf("另一个窗口正在处理此模型")
	}
	return func() { file.Close() }, nil
}
func modelState(b Backend, m modelSource, change *bool) (EnhancementStatus, error) {
	var req = op("enhancement_status", "model", m.id)
	if change != nil {
		req = op("set_enhancement", "model", m.id, "enabled", *change)
	}
	deadline := time.Now().Add(45 * time.Second)
	for {
		r, err := b.Call(req)
		if err != nil {
			return EnhancementStatus{}, err
		}
		if r.Enhancement == nil {
			return EnhancementStatus{}, fmt.Errorf("服务没有返回模型状态")
		}
		v := *r.Enhancement
		if v.State != "loading" && v.State != "stopping" {
			return v, nil
		}
		if time.Now().After(deadline) {
			return v, fmt.Errorf("等待模型状态超时")
		}
		time.Sleep(100 * time.Millisecond)
		req = op("enhancement_status", "model", m.id)
	}
}
func verifiedModel(path string, r modelRelease) bool {
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, r.Bytes+1))
	return e == nil && n == r.Bytes && hex.EncodeToString(h.Sum(nil)) == r.SHA256
}
func (m modelSource) install(ctx context.Context, client *http.Client, root string, r modelRelease, check func(string) error, backend Backend, report modelReporter) (string, error) {
	unlock, err := modelLock(root, m.id)
	if err != nil {
		return "", err
	}
	defer unlock()
	old, err := m.installed(root)
	if err != nil {
		return "", err
	}
	report.stage("正在检查本机模型")
	if old.SHA256 == r.SHA256 && verifiedModel(m.weights(root, old), r) {
		if old.Version != r.Version && old.URL != "" {
			if err = writeModelRecord(m.pointer(root), r); err != nil {
				return "", err
			}
		}
		if old.Version == r.Version || old.URL != "" {
			return "已是最新版本 " + r.Version, nil
		}
	}
	path := m.weights(root, r)
	if !verifiedModel(path, r) {
		if _, e := os.Stat(path); e == nil {
			if err = trashFile(path); err != nil {
				return "", err
			}
		}
		if err = downloadEnhancement(ctx, client, r.URL, path, r.SHA256, r.Bytes, report); err != nil {
			return "", err
		}
	}
	report.stage("正在试加载模型")
	if err = check(path); err != nil {
		return "", fmt.Errorf("新版模型试加载失败：%w", err)
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	report.stage("正在应用模型")
	state, err := modelState(backend, m, nil)
	if err != nil {
		return "", err
	}
	if err = writeModelRecord(m.pointer(root), r); err != nil {
		return "", err
	}
	if state.Enabled {
		on := true
		active, e := modelState(backend, m, &on)
		if e != nil || active.State != "ready" {
			var restore error
			if old.URL == "" {
				restore = os.Remove(m.pointer(root))
			} else {
				restore = writeModelRecord(m.pointer(root), old)
			}
			if restore != nil {
				return "", fmt.Errorf("切换失败；恢复安装记录失败：%w", restore)
			}
			on = old.Version != ""
			restored, reloadErr := modelState(backend, m, &on)
			if reloadErr != nil || on && restored.State != "ready" {
				return "", fmt.Errorf("已恢复安装记录；旧模型重新加载失败：%v %s", reloadErr, restored.Error)
			}
			return "", fmt.Errorf("切换失败，已恢复原状态：%v %s", e, active.Error)
		}
	}
	if old.Version != "" && m.weights(root, old) != path {
		if e := trashFile(m.weights(root, old)); e != nil {
			return "已更新至 " + r.Version + "；旧文件已保留", nil
		}
	}
	return "已安装 " + r.Version, nil
}

func (s *settings) refreshEnhancement() {
	if s.enhancementBusy || s.enhancementRefreshing || time.Since(s.enhancementChecked) < time.Second {
		return
	}
	s.enhancementRefreshing = true
	s.enhancementChecked = time.Now()
	generation := s.enhancementGeneration
	root := filepath.Join(s.status.DataDir, "enhancement")
	s.background(func() func() {
		var states [2]EnhancementStatus
		var versions [2]string
		for i, m := range enhancementSources {
			r, e := m.installed(root)
			versions[i] = r.Version
			st, err := modelState(s.backend, m, nil)
			if err != nil {
				st.Error = err.Error()
			}
			if e != nil {
				st.Error = e.Error()
			}
			states[i] = st
		}
		return func() {
			s.enhancementRefreshing = false
			if generation == s.enhancementGeneration {
				for i := range states {
					s.models[i].installed = versions[i]
					s.models[i].status = states[i]
				}
			}
		}
	})
}
func (s *settings) modelAction(i int, action string) {
	if s.enhancementBusy {
		return
	}
	s.enhancementBusy = true
	s.enhancementGeneration++
	m := enhancementSources[i]
	root := filepath.Join(s.status.DataDir, "enhancement")
	backend := s.backend
	client := s.updateHTTP
	if client == nil {
		n := newUpdateNetwork()
		n.configure(s.config)
		client = &http.Client{Transport: n}
	}
	httpClient := *client
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("模型下载跳转无效")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	generation := s.enhancementGeneration
	var report modelReporter
	if action == "download" {
		s.models[i].progress = modelProgress{stage: "正在查询最新版本"}
		report = func(p modelProgress) {
			s.apply(func() {
				if s.enhancementGeneration == generation && s.downloadingModel == m.id && s.enhancementCancel != nil {
					s.models[i].progress = p
				}
			})
		}
		s.enhancementCancel = cancel
		s.downloadingModel = m.id
	}
	exe := serverExe(s.resources)
	s.background(func() func() {
		defer cancel()
		var msg, latest string
		var err error
		switch action {
		case "check", "download":
			var r modelRelease
			r, err = m.latest(ctx, &httpClient)
			if err == nil {
				latest = r.Version
				if action == "download" {
					msg, err = m.install(ctx, &httpClient, root, r, func(path string) error { return exec.CommandContext(ctx, exe, "--check-enhancement", m.id, path).Run() }, backend, report)
				} else {
					msg = "上游最新正式版 " + r.Version
				}
			}
		default:
			unlock, e := modelLock(root, m.id)
			err = e
			if err == nil {
				defer unlock()
				on := action == "enable"
				var st EnhancementStatus
				st, err = modelState(backend, m, &on)
				if err == nil && st.State == "error" {
					err = fmt.Errorf("%s", st.Error)
				}
				if err == nil && action == "remove" {
					err = m.remove(root)
				}
			}
		}
		return func() {
			s.enhancementBusy = false
			s.enhancementCancel = nil
			s.downloadingModel = ""
			s.models[i].progress = modelProgress{}
			s.enhancementChecked = time.Time{}
			if latest != "" {
				s.models[i].latest = latest
			}
			if errors.Is(err, context.Canceled) {
				s.notice = "已取消下载"
			} else if err != nil {
				s.notice = err.Error()
			} else {
				s.notice = msg
			}
		}
	})
}
func (m modelSource) remove(root string) error {
	// Remove the legacy copy first so deleting the receipt cannot resurrect Nova v1.
	paths := []string{filepath.Join(root, m.id)}
	if m.id == "nova" {
		paths = append(paths, filepath.Join(root, "nova-v1.gguf"))
	}
	paths = append(paths, m.pointer(root))
	for _, p := range paths {
		if _, e := os.Stat(p); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			return e
		}
		if e := trashFile(p); e != nil {
			return e
		}
	}
	return nil
}
