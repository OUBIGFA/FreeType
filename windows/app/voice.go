package main

// Model preparation belongs to the settings process. The input server only
// reads a completed installation; importing never enables microphone access.
import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo/ui"
)

type voiceAsset struct {
	ID, Name, URL, SHA256, Root, Title, Kind, Description, License string
	Bytes                                                          int64
	Files, Hashes                                                  []string
}

//go:embed voice_models.json
var voiceCatalogJSON []byte
var voiceCatalog = func() struct {
	Runtime, VAD voiceAsset
	Models       []voiceAsset
} {
	var c struct {
		Runtime, VAD voiceAsset
		Models       []voiceAsset
	}
	if err := json.Unmarshal(voiceCatalogJSON, &c); err != nil {
		panic(err)
	}
	return c
}()

func voiceAssetReady(root string, a voiceAsset) bool {
	marker, err := os.ReadFile(filepath.Join(root, a.ID, ".installed"))
	if err != nil || strings.TrimSpace(string(marker)) != a.SHA256 {
		return false
	}
	for _, name := range a.Files {
		info, err := os.Stat(filepath.Join(root, a.ID, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
	}
	return true
}

func voiceDigest(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyVoiceFile(ctx context.Context, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 3<<30 {
		return fmt.Errorf("模型文件无效：%s", filepath.Base(source))
	}
	if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, &voiceContextReader{ctx: ctx, r: in})
	closed := out.Close()
	if err != nil {
		return err
	}
	return closed
}

type voiceContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *voiceContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func extractVoiceArchive(ctx context.Context, a voiceAsset, source, target string) error {
	digest, err := voiceDigest(source)
	if err != nil {
		return err
	}
	if digest != a.SHA256 {
		return fmt.Errorf("压缩包校验失败；请选择对应模型的原始下载文件")
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := tar.NewReader(bzip2.NewReader(&voiceContextReader{ctx: ctx, r: f}))
	// Extract only named inputs. Symlinks and unrelated archive paths never
	// become executable content or escape the private staging directory.
	wanted := map[string]string{}
	for _, name := range a.Files {
		wanted[path.Join(a.Root, name)] = name
	}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, ok := wanted[strings.TrimPrefix(header.Name, "./")]
		if !ok {
			continue
		}
		if header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > 3<<30 {
			return fmt.Errorf("压缩包中的模型文件无效：%s", name)
		}
		file := filepath.Join(target, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, reader)
		closed := out.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	}
}

func installVoiceAsset(ctx context.Context, root string, a voiceAsset, source string, check func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := modelLock(root, "voice-"+a.ID)
	if err != nil {
		return err
	}
	defer unlock()
	workspace, err := os.MkdirTemp(root, a.ID+"-import-")
	if err != nil {
		return err
	}
	defer func() {
		if _, e := os.Stat(workspace); e == nil {
			_ = trashFile(workspace)
		}
	}()
	stage := filepath.Join(workspace, a.ID)
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		base := source
		for _, candidate := range []string{source, filepath.Join(source, filepath.FromSlash(a.Root)), filepath.Join(source, a.ID)} {
			if _, e := os.Stat(filepath.Join(candidate, filepath.FromSlash(a.Files[0]))); e == nil {
				base = candidate
				break
			}
		}
		for _, file := range a.Files {
			if err = copyVoiceFile(ctx, filepath.Join(base, filepath.FromSlash(file)), filepath.Join(stage, filepath.FromSlash(file))); err != nil {
				return err
			}
		}
	} else if strings.HasSuffix(strings.ToLower(source), ".tar.bz2") {
		if err = extractVoiceArchive(ctx, a, source, stage); err != nil {
			return err
		}
	} else if len(a.Files) == 1 {
		if err = copyVoiceFile(ctx, source, filepath.Join(stage, a.Files[0])); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("请选择模型原始压缩包或包含全部文件的目录")
	}
	for i, file := range a.Files {
		full := filepath.Join(stage, filepath.FromSlash(file))
		info, e := os.Stat(full)
		if e != nil || info.Size() == 0 {
			return fmt.Errorf("模型缺少文件：%s", file)
		}
		expected := ""
		if i < len(a.Hashes) {
			expected = a.Hashes[i]
		} else if a.ID == "vad" {
			expected = a.SHA256
		}
		if expected != "" {
			got, e := voiceDigest(full)
			if e != nil {
				return e
			}
			if got != expected {
				return fmt.Errorf("文件校验失败：%s", file)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, ".installed"), []byte(a.SHA256+"\n"), 0600); err != nil {
		return err
	}
	if check != nil {
		// The decoder sees a complete private model root. Same-volume hard links
		// let it reuse read-only dependencies without copying gigabytes or
		// exposing an unverified replacement to an active input session.
		for _, dependency := range append([]voiceAsset{voiceCatalog.Runtime, voiceCatalog.VAD}, voiceCatalog.Models...) {
			if dependency.ID == a.ID || !voiceAssetReady(root, dependency) {
				continue
			}
			for _, file := range append(append([]string{}, dependency.Files...), ".installed") {
				target := filepath.Join(workspace, dependency.ID, filepath.FromSlash(file))
				if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					return err
				}
				if err = os.Link(filepath.Join(root, dependency.ID, filepath.FromSlash(file)), target); err != nil {
					return err
				}
			}
		}
		if err = check(workspace); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	target := filepath.Join(root, a.ID)
	previous := filepath.Join(workspace, "previous")
	old := false
	if _, e := os.Stat(target); e == nil {
		if err = os.Rename(target, previous); err != nil {
			return err
		}
		old = true
	}
	if err = os.Rename(stage, target); err != nil {
		if old {
			_ = os.Rename(previous, target)
		}
		return err
	}
	if old {
		if err = trashFile(previous); err != nil {
			return fmt.Errorf("模型已导入；旧文件保留：%w", err)
		}
	}
	return nil
}

func (s *settings) refreshVoice() {
	if s.voiceBusy || s.voiceRefreshing || time.Since(s.voiceChecked) < time.Second {
		return
	}
	s.voiceRefreshing = true
	s.voiceChecked = time.Now()
	root := filepath.Join(s.status.DataDir, "voice")
	s.background(func() func() {
		installed := map[string]bool{}
		for _, a := range append([]voiceAsset{voiceCatalog.Runtime, voiceCatalog.VAD}, voiceCatalog.Models...) {
			installed[a.ID] = voiceAssetReady(root, a)
		}
		return func() { s.voiceInstalled = installed; s.voiceRefreshing = false }
	})
}

func (s *settings) voiceAction(a voiceAsset, action string) {
	if s.voiceBusy {
		return
	}
	s.voiceBusy = true
	s.voiceMessage = ""
	s.voiceProgress = modelProgress{stage: "正在准备模型"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	s.voiceCancel = cancel
	root := filepath.Join(s.status.DataDir, "voice")
	client := s.updateHTTP
	if client == nil {
		network := newUpdateNetwork()
		network.configure(s.config)
		client = &http.Client{Transport: network}
	}
	httpClient := *client
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return fmt.Errorf("模型下载跳转无效")
		}
		return nil
	}
	selected := s.config.VoiceModel
	report := func(p modelProgress) { s.apply(func() { s.voiceProgress = p }) }
	s.background(func() func() {
		defer cancel()
		source := ""
		var err error
		switch action {
		case "download":
			if err = os.MkdirAll(root, 0700); err == nil {
				var staging string
				staging, err = os.MkdirTemp(root, "download-")
				if err == nil {
					defer func() { _ = trashFile(staging) }()
					source = filepath.Join(staging, a.Name)
					err = downloadEnhancement(ctx, &httpClient, a.URL, source, a.SHA256, a.Bytes, report)
				}
			}
		case "archive":
			if s.openModel != nil {
				source = s.openModel("选择 " + a.Title + " 原始下载文件")
			}
		case "directory":
			if s.openVoiceFolder != nil {
				source = s.openVoiceFolder("选择 " + a.Title + " 模型目录")
			}
		}
		if source != "" && err == nil {
			report(modelProgress{stage: "正在导入并检查模型"})
			err = installVoiceAsset(ctx, root, a, source, func(root string) error {
				var model voiceAsset
				for _, m := range voiceCatalog.Models {
					if m.ID == selected {
						model = m
						break
					}
				}
				if model.ID == "" || !voiceAssetReady(root, voiceCatalog.Runtime) || !voiceAssetReady(root, model) || model.Kind != "online" && !voiceAssetReady(root, voiceCatalog.VAD) {
					return nil
				}
				cmd := exec.CommandContext(ctx, serverExe(s.resources), "--check-voice", model.ID, root)
				cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x4000}
				output, e := cmd.CombinedOutput()
				if e != nil {
					return fmt.Errorf("模型试加载失败：%s %w", strings.TrimSpace(string(output)), e)
				}
				return nil
			})
		}
		return func() {
			s.voiceBusy = false
			s.voiceCancel = nil
			s.voiceChecked = time.Time{}
			if err != nil {
				s.voiceMessage = err.Error()
			} else if source != "" {
				s.voiceMessage = "导入完成"
			}
		}
	})
}

func (s *settings) voiceSection(c *ui.Context) {
	s.refreshVoice()
	section(c, "离线语音", func() {
		if s.settingSwitch(c, "features/语音输入", false, &s.config.VoiceEnabled) {
			s.saveConfig()
		}
		options := make([]choice, 0, len(voiceCatalog.Models))
		var selected voiceAsset
		for _, m := range voiceCatalog.Models {
			options = append(options, choice{m.ID, m.Title})
			if m.ID == s.config.VoiceModel {
				selected = m
			}
		}
		s.settingRow(c, "features/语音模型", func() {
			if choose(c, "语音模型", options, &s.config.VoiceModel, 220) {
				s.saveConfig()
			}
		})
		for _, item := range []struct {
			id    string
			asset voiceAsset
		}{{"语音模型文件", selected}, {"语音运行库", voiceCatalog.Runtime}, {"语音分段模型", voiceCatalog.VAD}} {
			if item.asset.ID == "" {
				continue
			}
			label := "未安装"
			if s.voiceInstalled[item.asset.ID] {
				label = "已安装"
			}
			s.settingRowValue(c, "features/"+item.id, label, func() {
				if ui.Button(c, "下载").Disabled(s.voiceBusy).Label("下载" + item.id).Clicked() {
					s.voiceAction(item.asset, "download")
				}
				if ui.Button(c, "导入文件").Disabled(s.voiceBusy).Label("导入" + item.id + "文件").Clicked() {
					s.voiceAction(item.asset, "archive")
				}
				if item.asset.ID != "vad" && ui.Button(c, "导入目录").Disabled(s.voiceBusy).Label("导入"+item.id+"目录").Clicked() {
					s.voiceAction(item.asset, "directory")
				}
			})
		}
	})
	if selected := s.config.VoiceModel; selected != "" {
		for _, m := range voiceCatalog.Models {
			if m.ID == selected {
				hint(c, m.Description+"；许可："+m.License)
			}
		}
	}
	hint(c, "在「快捷键」设置语音输入按键；长按说话，松开结束；点按后再按结束，静音 1.5 秒自动结束；Esc、切换输入框或继续打字会取消；单次最长 120 秒")
	if s.voiceBusy {
		ui.Row(c).Gap(space2).Wrap().Children(func() {
			caption(c, s.voiceProgress.label())
			if ui.Button(c, "取消导入或下载").Clicked() && s.voiceCancel != nil {
				s.voiceCancel()
			}
		})
	}
	if s.voiceMessage != "" {
		hint(c, s.voiceMessage)
	}
}
