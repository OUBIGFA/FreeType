package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 语音识别模型的 ONNX 压缩包统一发布在 k2-fsa/sherpa-onnx 的 asr-models Release。
// 运行库（sherpa-onnx DLL）与 C ABI 布局绑定、随 FreeType 版本固定，不在这里独立更新；
// 识别模型按固定前缀与 YYYY-MM-DD 日期匹配，下载校验并通过试加载后才替换旧版。
const (
	voiceReleasesURL    = "https://api.github.com/repos/k2-fsa/sherpa-onnx/releases/tags/asr-models"
	voiceDownloadPrefix = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/"
	voiceCheckInterval  = 7 * 24 * time.Hour
	voiceRetryInterval  = 6 * time.Hour
	voiceReleaseMaxSize = 8 << 20
)

type voiceUpdateState struct {
	Available    map[string]voiceRelease
	Latest       map[string]voiceRelease
	Message      string
	Busy         bool
	AutoUpdating string
	AutoProgress modelProgress
}

func (s voiceUpdateState) clone() voiceUpdateState {
	copied := s
	if len(s.Available) > 0 {
		copied.Available = maps.Clone(s.Available)
	}
	if len(s.Latest) > 0 {
		copied.Latest = maps.Clone(s.Latest)
	}
	return copied
}

type voiceUpdates struct {
	http       *http.Client
	releaseURL string
	root       string
	checkModel func(context.Context, string) func(string) error
	now        func() time.Time

	mu               sync.Mutex
	state            voiceUpdateState
	automatic        bool
	autoCancel       context.CancelFunc
	timer            *time.Timer
	generation       uint64
	changed          func(voiceUpdateState)
	installedChanged func()
	operation        sync.Mutex
}

func newVoiceUpdates(client *http.Client, root string, checkModel func(context.Context, string) func(string) error) *voiceUpdates {
	return &voiceUpdates{
		http:       client,
		releaseURL: voiceReleasesURL,
		root:       root,
		checkModel: checkModel,
		now:        time.Now,
	}
}

func (m *voiceUpdates) httpClient() *http.Client {
	client := m.http
	if client == nil {
		client = &http.Client{Transport: newUpdateNetwork()}
	}
	copied := *client
	copied.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("模型下载跳转无效")
		}
		return nil
	}
	return &copied
}

func (m *voiceUpdates) snapshot() voiceUpdateState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.clone()
}

func (m *voiceUpdates) updateState(root string, edit func(*voiceUpdateState)) {
	m.mu.Lock()
	if m.root != root {
		m.mu.Unlock()
		return
	}
	edit(&m.state)
	snapshot := m.state.clone()
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback(snapshot)
	}
}

func (m *voiceUpdates) begin(root, message string) bool {
	m.mu.Lock()
	if m.root != root || m.state.Busy {
		m.mu.Unlock()
		return false
	}
	m.state.Busy = true
	m.state.Message = message
	snapshot := m.state.clone()
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback(snapshot)
	}
	return true
}

func (m *voiceUpdates) finish(root string, edit func(*voiceUpdateState)) {
	m.mu.Lock()
	if m.root != root {
		m.mu.Unlock()
		return
	}
	m.state.Busy = false
	m.state.AutoUpdating = ""
	m.state.AutoProgress = modelProgress{}
	if edit != nil {
		edit(&m.state)
	}
	snapshot := m.state.clone()
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback(snapshot)
	}
}

func voiceReleaseNewer(installed, candidate voiceRelease) bool {
	if candidate.Version == "" || !validVoiceSHA256(candidate.SHA256) {
		return false
	}
	if installed.Version != "" {
		if candidate.Version > installed.Version {
			return true
		}
		if candidate.Version < installed.Version {
			return false
		}
	}
	return candidate.SHA256 != installed.SHA256
}

func parseVoiceDateVersion(name, prefix string) (string, bool) {
	if prefix == "" || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".tar.bz2") {
		return "", false
	}
	date := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".tar.bz2")
	if len(date) != len("2006-01-02") {
		return "", false
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return "", false
	}
	return date, true
}

func parseVoiceReleases(body io.Reader) (map[string]voiceRelease, error) {
	var release struct {
		Assets []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(body, voiceReleaseMaxSize)).Decode(&release); err != nil {
		return nil, err
	}
	latest := map[string]voiceRelease{}
	for _, asset := range release.Assets {
		if filepath.Base(asset.Name) != asset.Name || asset.Size <= 0 || asset.Size > 3<<30 {
			continue
		}
		for _, model := range voiceCatalog.Models {
			version, ok := parseVoiceDateVersion(asset.Name, model.AssetPrefix)
			if !ok {
				continue
			}
			parsed, err := url.Parse(asset.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.User != nil || asset.URL != voiceDownloadPrefix+asset.Name {
				continue
			}
			digest, hasPrefix := strings.CutPrefix(asset.Digest, "sha256:")
			digest = strings.ToLower(digest)
			raw, err := hex.DecodeString(digest)
			if !hasPrefix || err != nil || len(raw) != sha256.Size {
				continue
			}
			candidate := voiceRelease{
				Version: version,
				Name:    asset.Name,
				URL:     asset.URL,
				Bytes:   asset.Size,
				SHA256:  digest,
				Root:    strings.TrimSuffix(asset.Name, ".tar.bz2"),
			}
			if prev, exists := latest[model.ID]; !exists || candidate.Version > prev.Version {
				latest[model.ID] = candidate
			}
		}
	}
	return latest, nil
}

func (m *voiceUpdates) fetchLatest(ctx context.Context) (map[string]voiceRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.releaseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回 %s", resp.Status)
	}
	return parseVoiceReleases(resp.Body)
}

func voiceInstalledModels(root string) map[string]voiceRelease {
	installed := map[string]voiceRelease{}
	if root != "" {
		for _, model := range voiceCatalog.Models {
			if release, ok := voiceInstalledRelease(root, model); ok {
				installed[model.ID] = release
			}
		}
	}
	return installed
}

func voiceAvailableUpdates(installed, latest map[string]voiceRelease) (map[string]voiceRelease, string, error) {
	available := map[string]voiceRelease{}
	checked, missing := 0, 0
	for _, model := range voiceCatalog.Models {
		current, ok := installed[model.ID]
		if !ok {
			continue
		}
		candidate, found := latest[model.ID]
		if !found {
			missing++
			continue
		}
		checked++
		if voiceReleaseNewer(current, candidate) {
			available[model.ID] = candidate
		}
	}
	switch {
	case missing > 0:
		err := fmt.Errorf("未获取到 %d 个已安装模型的版本信息", missing)
		return available, err.Error(), err
	case checked == 0:
		return available, "尚未下载识别模型，暂无可更新项", nil
	case len(available) == 0:
		return available, "已安装模型均为最新", nil
	default:
		return available, fmt.Sprintf("发现 %d 个模型可更新", len(available)), nil
	}
}

func (m *voiceUpdates) check(ctx context.Context) error {
	m.operation.Lock()
	defer m.operation.Unlock()
	m.mu.Lock()
	root := m.root
	m.mu.Unlock()
	if !m.begin(root, "正在检查模型更新") {
		return nil
	}
	latest, err := m.fetchLatest(ctx)
	if err != nil {
		m.finish(root, func(s *voiceUpdateState) {
			*s = voiceUpdateState{Message: "检查模型更新失败：" + err.Error()}
		})
		return err
	}
	available, message, err := voiceAvailableUpdates(voiceInstalledModels(root), latest)
	m.finish(root, func(s *voiceUpdateState) {
		s.Latest = latest
		s.Available = available
		s.Message = message
	})
	return err
}

func (m *voiceUpdates) refreshAvailable(root string, installed map[string]voiceRelease) {
	m.mu.Lock()
	if m.root != root || m.state.Latest == nil || m.state.Busy {
		m.mu.Unlock()
		return
	}
	m.state.Available, m.state.Message, _ = voiceAvailableUpdates(installed, m.state.Latest)
	snapshot := m.state.clone()
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback(snapshot)
	}
}

func (m *voiceUpdates) installRelease(ctx context.Context, root string, model voiceAsset, release voiceRelease, report modelReporter) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	staging := filepath.Join(root, ".downloads", model.ID)
	if err := os.MkdirAll(staging, 0700); err != nil {
		return err
	}
	updated := voiceAssetWithRelease(model, release)
	source := filepath.Join(staging, updated.Name)
	_ = os.Remove(source)
	if err := downloadEnhancement(ctx, m.httpClient(), updated.URL, source, updated.SHA256, updated.Bytes, report); err != nil {
		return fmt.Errorf("下载 %s 更新失败：%w", model.Title, err)
	}
	defer os.Remove(source)
	report.stage("正在安装")
	var check func(string) error
	if m.checkModel != nil {
		check = m.checkModel(ctx, model.ID)
	}
	return installVoiceAsset(ctx, root, updated, source, check)
}

func (m *voiceUpdates) runAutomatic(ctx context.Context) error {
	m.operation.Lock()
	defer m.operation.Unlock()
	m.mu.Lock()
	root := m.root
	m.mu.Unlock()
	if root == "" {
		return nil
	}
	// 尚未安装任何识别模型时不请求网络，避免无意义的后台流量。
	hasInstalled := false
	for _, model := range voiceCatalog.Models {
		if voiceAssetReady(root, model) {
			hasInstalled = true
			break
		}
	}
	if !hasInstalled {
		return nil
	}
	if last, ok := readVoiceChecked(root); ok && m.now().Sub(last) < voiceCheckInterval {
		return nil
	}
	if !m.begin(root, "正在自动检查模型更新") {
		return nil
	}
	latest, err := m.fetchLatest(ctx)
	if err != nil {
		m.finish(root, func(s *voiceUpdateState) {
			*s = voiceUpdateState{}
			if errors.Is(err, context.Canceled) {
				s.Message = "已停止自动更新模型"
			} else {
				s.Message = "自动更新模型失败：" + err.Error() + "；稍后重试"
			}
		})
		return err
	}
	available, _, incomplete := voiceAvailableUpdates(voiceInstalledModels(root), latest)
	m.updateState(root, func(s *voiceUpdateState) {
		s.Latest = latest
		s.Available = maps.Clone(available)
	})
	var firstErr error
	upgraded := 0
	for _, model := range voiceCatalog.Models {
		release, ok := available[model.ID]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			firstErr = err
			break
		}
		m.updateState(root, func(s *voiceUpdateState) {
			s.AutoUpdating = model.ID
			s.AutoProgress = modelProgress{stage: "正在准备更新"}
			s.Message = "正在更新 " + model.Title + " " + release.Version
		})
		report := modelReporter(func(p modelProgress) {
			m.updateState(root, func(s *voiceUpdateState) {
				s.AutoUpdating = model.ID
				s.AutoProgress = p
			})
		})
		if err := m.installRelease(ctx, root, model, release, report); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if errors.Is(err, context.Canceled) {
				break
			}
			continue
		}
		upgraded++
		delete(available, model.ID)
		m.updateState(root, func(s *voiceUpdateState) {
			s.Available = maps.Clone(available)
		})
		if m.installedChanged != nil {
			m.installedChanged()
		}
	}
	if firstErr == nil {
		firstErr = ctx.Err()
	}
	if firstErr == nil {
		firstErr = incomplete
	}
	if firstErr == nil {
		firstErr = writeVoiceChecked(root, m.now())
	}
	m.finish(root, func(s *voiceUpdateState) {
		s.Available = available
		switch {
		case errors.Is(firstErr, context.Canceled):
			s.Message = "已停止自动更新模型"
		case firstErr != nil:
			s.Message = "自动更新模型失败：" + firstErr.Error() + "；稍后重试"
		case upgraded > 0:
			s.Message = fmt.Sprintf("已自动更新 %d 个识别模型", upgraded)
		default:
			s.Message = "已安装模型均为最新"
		}
	})
	return firstErr
}

func readVoiceChecked(dir string) (time.Time, bool) {
	var record struct {
		LastSuccess time.Time `json:"lastSuccess"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "checked.json"))
	if err != nil || json.Unmarshal(data, &record) != nil || record.LastSuccess.IsZero() {
		return time.Time{}, false
	}
	return record.LastSuccess, true
}

func writeVoiceChecked(dir string, at time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]time.Time{"lastSuccess": at.UTC()})
	temp := filepath.Join(dir, "checked.json.tmp")
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(dir, "checked.json"))
}

func (m *voiceUpdates) configure(root string, on bool) {
	m.mu.Lock()
	if m.automatic == on && root == m.root {
		m.mu.Unlock()
		return
	}
	changed := root != m.root
	if changed {
		m.root = root
		m.state = voiceUpdateState{}
	}
	callback := m.changed
	m.automatic = on
	m.generation++
	if m.autoCancel != nil {
		m.autoCancel()
		m.autoCancel = nil
	}
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.mu.Unlock()
	if changed && callback != nil {
		callback(voiceUpdateState{})
	}
	if on {
		m.schedule(0)
	}
}

func (m *voiceUpdates) cancelAutomaticRun() {
	m.mu.Lock()
	cancel := m.autoCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *voiceUpdates) schedule(delay time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.automatic {
		return
	}
	generation := m.generation
	m.timer = time.AfterFunc(delay, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		m.mu.Lock()
		if generation != m.generation {
			m.mu.Unlock()
			cancel()
			return
		}
		m.autoCancel = cancel
		m.mu.Unlock()
		err := m.runAutomatic(ctx)
		cancel()
		m.mu.Lock()
		if generation != m.generation || !m.automatic {
			m.mu.Unlock()
			return
		}
		m.autoCancel = nil
		next := voiceCheckInterval
		if err != nil {
			next = voiceRetryInterval
		}
		m.mu.Unlock()
		m.schedule(next)
	})
}

func (m *voiceUpdates) close() {
	m.mu.Lock()
	m.automatic = false
	m.generation++
	if m.autoCancel != nil {
		m.autoCancel()
		m.autoCancel = nil
	}
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.mu.Unlock()
}
