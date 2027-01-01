package main

// 「语音输入」页集中触发方式、提示音、麦克风和识别模型。下载、导入和删除都在后台进行；
// 每个文件单独记进度和取消，几个模型可以同时下载。输入服务只读取装好的文件。
import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// voiceTask 是一个正在下载、导入或删除的文件；键为文件 ID，导入用 voiceImportTask。
type voiceTask struct {
	progress  modelProgress
	cancel    context.CancelFunc
	upgrading bool
}

const voiceImportTask = "import"

// 鼠标长按时长的范围与服务进程 VOICE_MOUSE_HOLD_MS 一致。
const voiceHoldMinMS, voiceHoldMaxMS = 300, 5000

func (s *settings) voiceRoot() string {
	return voiceModelRoot(s.status.DataDir, s.config.VoiceModelDir)
}

func voiceModelRoot(dataDir, custom string) string {
	if custom = strings.TrimSpace(custom); filepath.IsAbs(custom) {
		return custom
	}
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "voice")
}

func (s *settings) voiceBusy() bool { return len(s.voiceTasks) > 0 }

func voiceModel(id string) (voiceAsset, bool) {
	for _, m := range voiceCatalog.Models {
		if m.ID == id {
			return m, true
		}
	}
	return voiceAsset{}, false
}

// voiceParts 是使用模型需要的全部文件：运行库、整句模型用的分段模型和模型本身。
func voiceParts(m voiceAsset) []voiceAsset {
	parts := []voiceAsset{voiceCatalog.Runtime}
	if m.Kind != "online" {
		parts = append(parts, voiceCatalog.VAD)
	}
	return append(parts, m)
}

func (s *settings) voiceModelReady(m voiceAsset) bool {
	for _, part := range voiceParts(m) {
		if _, ok := s.voiceInstalled[part.ID]; !ok {
			return false
		}
	}
	return true
}

func (s *settings) refreshVoice() {
	if s.voiceRefreshing || time.Since(s.voiceChecked) < time.Second || s.status.DataDir == "" {
		return
	}
	s.voiceRefreshing = true
	s.voiceChecked = time.Now()
	root := s.voiceRoot()
	s.background(func() func() {
		installed := map[string]voiceRelease{}
		for _, a := range append([]voiceAsset{voiceCatalog.Runtime, voiceCatalog.VAD}, voiceCatalog.Models...) {
			if rel, ok := voiceInstalledRelease(root, a); ok {
				installed[a.ID] = rel
			}
		}
		return func() {
			s.voiceRefreshing = false
			if root != s.voiceRoot() {
				s.refreshVoice()
				return
			}
			s.voiceInstalled = installed
			if s.voiceUpdates != nil {
				s.voiceUpdates.refreshAvailable(root, s.voiceInstalled)
			}
		}
	})
}

// runVoiceTask 在后台执行 work；界面按 key 显示进度。取消不算失败，其他错误用提示条报告。
func (s *settings) runVoiceTask(key, stage string, work func(context.Context, modelReporter) error, done func(error)) {
	if s.voiceTasks == nil {
		s.voiceTasks = map[string]*voiceTask{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	task := &voiceTask{progress: modelProgress{stage: stage}, cancel: cancel}
	s.voiceTasks[key] = task
	report := modelReporter(func(p modelProgress) { s.apply(func() { task.progress = p }) })
	s.background(func() func() {
		defer cancel()
		err := work(ctx, report)
		return func() {
			if s.voiceTasks[key] == task {
				delete(s.voiceTasks, key)
			}
			s.voiceChecked = time.Time{}
			if err != nil && !errors.Is(err, context.Canceled) {
				s.notice = err.Error()
			}
			if done != nil {
				done(err)
			}
		}
	})
}

func (s *settings) voiceHTTP() *http.Client {
	client := s.updateHTTP
	if client == nil {
		network := newUpdateNetwork()
		network.configure(s.config)
		client = &http.Client{Transport: network}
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

// voiceCheck 在新文件公开前试加载模型；所需文件还没齐时跳过，由最后装好的文件做检查。
func voiceCheckWithExe(exe string, ctx context.Context, modelID string) func(string) error {
	return func(root string) error {
		m, ok := voiceModel(modelID)
		if !ok {
			return nil
		}
		for _, part := range voiceParts(m) {
			if !voiceAssetReady(root, part) {
				return nil
			}
		}
		cmd := exec.CommandContext(ctx, exe, "--check-voice", m.ID, root)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x4000}
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("模型试加载失败：%s %w", strings.TrimSpace(string(output)), err)
		}
		return nil
	}
}

func (s *settings) voiceCheck(ctx context.Context, modelID string) func(string) error {
	return voiceCheckWithExe(serverExe(s.resources), ctx, modelID)
}

// downloadVoice 同时下载模型缺少的全部文件；已装好或正在下载的文件不重复下载。
func (s *settings) downloadVoice(m voiceAsset) {
	root, client := s.voiceRoot(), s.voiceHTTP()
	for _, part := range voiceParts(m) {
		if _, ok := s.voiceInstalled[part.ID]; ok || s.voiceTasks[part.ID] != nil {
			continue
		}
		part := part
		s.runVoiceTask(part.ID, "正在准备下载", func(ctx context.Context, report modelReporter) error {
			if err := os.MkdirAll(root, 0700); err != nil {
				return err
			}
			staging := filepath.Join(root, ".downloads", part.ID)
			if err := os.MkdirAll(staging, 0700); err != nil {
				return err
			}
			source := filepath.Join(staging, part.Name)
			_ = os.Remove(source)
			if err := downloadEnhancement(ctx, client, part.URL, source, part.SHA256, part.Bytes, report); err != nil {
				return fmt.Errorf("下载 %s 失败：%w", part.Title, err)
			}
			defer os.Remove(source)
			report.stage("正在安装")
			return installVoiceAsset(ctx, root, part, source, s.voiceCheck(ctx, m.ID))
		}, func(err error) {
			// 当前选中的模型还不能用时，改用刚装好的模型。
			if err != nil {
				return
			}
			if s.voiceInstalled == nil {
				s.voiceInstalled = map[string]voiceRelease{}
			}
			if rel, ok := voiceInstalledRelease(root, part); ok {
				s.voiceInstalled[part.ID] = rel
			} else {
				s.voiceInstalled[part.ID] = voiceRelease{Version: part.Version, Name: part.Name, URL: part.URL, Bytes: part.Bytes, SHA256: part.SHA256, Root: part.Root, Files: part.Files}
			}
			if s.voiceUpdates != nil {
				s.voiceUpdates.refreshAvailable(root, s.voiceInstalled)
			}
			if current, ok := voiceModel(s.config.VoiceModel); (!ok || !s.voiceModelReady(current)) && s.voiceModelReady(m) && s.config.VoiceModel != m.ID {
				s.config.VoiceModel = m.ID
				s.saveConfig()
			}
		})
	}
}

// upgradeVoice 下载并安装已安装识别模型的较新版本，试加载通过后才替换旧版。
func (s *settings) upgradeVoice(m voiceAsset, release voiceRelease) {
	if s.voiceTasks[m.ID] != nil {
		return
	}
	root, client := s.voiceRoot(), s.voiceHTTP()
	updated := voiceAssetWithRelease(m, release)
	s.runVoiceTask(m.ID, "正在准备更新", func(ctx context.Context, report modelReporter) error {
		if err := os.MkdirAll(root, 0700); err != nil {
			return err
		}
		staging := filepath.Join(root, ".downloads", m.ID)
		if err := os.MkdirAll(staging, 0700); err != nil {
			return err
		}
		source := filepath.Join(staging, updated.Name)
		_ = os.Remove(source)
		if err := downloadEnhancement(ctx, client, updated.URL, source, updated.SHA256, updated.Bytes, report); err != nil {
			return fmt.Errorf("下载 %s 更新失败：%w", m.Title, err)
		}
		defer os.Remove(source)
		report.stage("正在安装")
		return installVoiceAsset(ctx, root, updated, source, s.voiceCheck(ctx, m.ID))
	}, func(err error) {
		if err != nil {
			return
		}
		if s.voiceInstalled == nil {
			s.voiceInstalled = map[string]voiceRelease{}
		}
		if rel, ok := voiceInstalledRelease(root, m); ok {
			s.voiceInstalled[m.ID] = rel
		} else {
			s.voiceInstalled[m.ID] = release
		}
		if s.voiceUpdates != nil {
			s.voiceUpdates.refreshAvailable(root, s.voiceInstalled)
		}
		s.notice = "已更新 " + m.Title + " 至 " + release.Version
	})
	if task := s.voiceTasks[m.ID]; task != nil {
		task.upgrading = true
	}
}

// cancelVoice 停止模型和它独有文件的下载；运行库等共用文件若还有别的模型在下载则保留。
func (s *settings) cancelVoice(m voiceAsset) {
	for _, part := range voiceParts(m) {
		if task := s.voiceTasks[part.ID]; task != nil && task.cancel != nil {
			if part.ID != m.ID && s.voiceSharedDownload(part.ID, m.ID) {
				continue
			}
			task.cancel()
			task.progress = modelProgress{stage: "正在取消下载"}
		}
	}
}

func (s *settings) voiceSharedDownload(partID, except string) bool {
	for _, other := range voiceCatalog.Models {
		if other.ID == except || s.voiceTasks[other.ID] == nil {
			continue
		}
		for _, part := range voiceParts(other) {
			if part.ID == partID {
				return true
			}
		}
	}
	return false
}

// importVoice 按 SHA-256 认出所选文件属于哪个模型或组件，不需要用户先选类型。
func (s *settings) importVoice() {
	root, selected := s.voiceRoot(), s.config.VoiceModel
	latest := s.voiceUpdate.Latest
	s.runVoiceTask(voiceImportTask, "正在选择文件", func(ctx context.Context, report modelReporter) error {
		if s.openModel == nil {
			return nil
		}
		source := s.openModel("导入语音模型文件")
		if source == "" {
			return nil
		}
		report.stage("正在校验文件")
		digest, err := voiceDigest(source)
		if err != nil {
			return err
		}
		candidates := append([]voiceAsset{voiceCatalog.Runtime, voiceCatalog.VAD}, voiceCatalog.Models...)
		for _, model := range voiceCatalog.Models {
			if rel, ok := latest[model.ID]; ok && rel.SHA256 != model.SHA256 {
				candidates = append(candidates, voiceAssetWithRelease(model, rel))
			}
		}
		for _, a := range candidates {
			if a.SHA256 != digest {
				continue
			}
			report.stage("正在导入 " + a.Title)
			check := selected
			if _, ok := voiceModel(a.ID); ok {
				check = a.ID
			}
			if err = installVoiceAsset(ctx, root, a, source, s.voiceCheck(ctx, check)); err != nil {
				return err
			}
			s.apply(func() {
				s.notice = "已导入 " + a.Title
				s.voiceChecked = time.Time{}
				s.refreshVoice()
			})
			return nil
		}
		return fmt.Errorf("无法识别这个文件；请选择本页模型或语音组件的原始下载文件")
	}, nil)
}

// deleteVoice 把模型文件夹移到回收站；运行库和分段模型由其他模型共用，不在这里删除。
func (s *settings) deleteVoice(m voiceAsset) {
	root := s.voiceRoot()
	s.runVoiceTask(m.ID, "正在删除", func(context.Context, modelReporter) error {
		unlock, err := modelLock(root, "voice-"+m.ID)
		if err != nil {
			return err
		}
		defer unlock()
		if err = trashFile(filepath.Join(root, m.ID)); err != nil {
			return fmt.Errorf("删除失败；正在使用的模型需等语音输入结束后再删除")
		}
		return nil
	}, func(err error) {
		if err == nil {
			delete(s.voiceInstalled, m.ID)
			if s.voiceUpdates != nil {
				s.voiceUpdates.refreshAvailable(root, s.voiceInstalled)
			}
		}
	})
}

// loadMicrophones 由服务程序枚举录音设备；放在后台，失败时只保留「系统默认」。
func (s *settings) loadMicrophones() {
	if s.voiceMicsLoading || s.voiceMics != nil {
		return
	}
	s.voiceMicsLoading = true
	exe := serverExe(s.resources)
	s.background(func() func() {
		names := []string{}
		cmd := exec.Command(exe, "--list-microphones")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		if output, err := cmd.Output(); err == nil {
			_ = json.Unmarshal(output, &names)
		}
		return func() { s.voiceMics, s.voiceMicsLoading = names, false }
	})
}

func (s *settings) microphoneChoices() []choice {
	list := []choice{{"", "系统默认"}}
	found := s.config.VoiceMicrophone == ""
	for _, name := range s.voiceMics {
		list = append(list, choice{name, name})
		found = found || name == s.config.VoiceMicrophone
	}
	if !found {
		list = append(list, choice{s.config.VoiceMicrophone, s.config.VoiceMicrophone + "（未连接）"})
	}
	return list
}

var voiceTailChoices = []choice{
	{"0", "关闭（0 ms）"},
	{"100", "100 ms"},
	{"150", "150 ms（默认）"},
	{"250", "250 ms"},
	{"400", "400 ms"},
}

func (s *settings) stopMicTest() {
	if s.voiceMicTestCancel != nil {
		s.voiceMicTestCancel()
		s.voiceMicTestCancel = nil
	}
	s.voiceMicTesting = false
	s.voiceMicTestLevel = 0
}

func (s *settings) toggleMicTest() {
	if s.voiceMicTesting {
		s.stopMicTest()
		return
	}
	exe := serverExe(s.resources)
	mic := s.config.VoiceMicrophone
	ctx, cancel := context.WithCancel(context.Background())
	s.voiceMicTestCancel = cancel
	s.voiceMicTesting = true
	s.voiceMicTestLevel = 0
	go func() {
		defer cancel()
		args := []string{"--voice-mic-test"}
		if mic != "" {
			args = append(args, mic)
		}
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			s.apply(func() {
				s.stopMicTest()
				s.notice = "无法启动麦克风测试：" + err.Error()
			})
			return
		}
		if err := cmd.Start(); err != nil {
			s.apply(func() {
				s.stopMicTest()
				s.notice = "无法启动麦克风测试：" + err.Error()
			})
			return
		}
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			var ev struct {
				Level int    `json:"level"`
				Error string `json:"error"`
			}
			if json.Unmarshal(scanner.Bytes(), &ev) != nil {
				continue
			}
			if ev.Error != "" {
				msg := ev.Error
				s.apply(func() {
					s.stopMicTest()
					s.notice = msg
				})
				break
			}
			lv := ev.Level
			s.apply(func() {
				if s.voiceMicTesting {
					s.voiceMicTestLevel = lv
				}
			})
		}
		_ = cmd.Wait()
		s.apply(func() {
			if s.voiceMicTesting {
				s.voiceMicTesting = false
				s.voiceMicTestLevel = 0
				s.voiceMicTestCancel = nil
			}
		})
	}()
}

func (s *settings) voicePage(c *ui.Context) {
	if !s.loaded {
		s.servicePendingPanel(c)
		return
	}
	s.refreshVoice()
	s.loadMicrophones()
	s.loadVoiceVocabulary()
	s.loadVoiceAiKeyStatus()
	changed := false
	section(c, "", func() {
		changed = s.settingSwitch(c, "voice/语音输入", false, &s.config.VoiceEnabled) || changed
		items := s.shortcutSettings()
		width := shortcutSelectWidth(c, items)
		for _, item := range items {
			if item.id == voiceShortcut {
				s.settingRow(c, "voice/快捷键", func() { s.shortcutControl(c, item, width) })
			}
		}
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "voice/鼠标长按", false, &s.config.VoiceMouseHold) || changed
		}, s.config.VoiceMouseHold || s.showSetting("voice/长按时长"), func() {
			s.settingSubRow(c, "voice/长按时长", func() {
				seconds := float64(s.config.VoiceMouseHoldMS) / 1000
				if settingNumber(c, &seconds, voiceHoldMinMS/1000.0, voiceHoldMaxMS/1000.0, 0.1).Label("长按时长（秒）").Width(120).Changed() {
					s.config.VoiceMouseHoldMS = min(max(int(math.Round(seconds*1000)), voiceHoldMinMS), voiceHoldMaxMS)
					s.scheduleSaveConfig()
				}
			})
		})
		s.settingRow(c, "voice/松键延录", func() {
			tailStr := fmt.Sprintf("%d", s.config.VoiceTailMS)
			if choose(c, "松键延录", voiceTailChoices, &tailStr, 160) {
				var parsed int
				_, _ = fmt.Sscanf(tailStr, "%d", &parsed)
				s.config.VoiceTailMS = parsed
				changed = true
			}
		})
		changed = s.settingSwitch(c, "voice/提示音", false, &s.config.VoiceSound) || changed
		s.settingRow(c, "voice/麦克风", func() {
			ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
				if choose(c, "麦克风", s.microphoneChoices(), &s.config.VoiceMicrophone, 220) {
					changed = true
					if s.voiceMicTesting {
						s.stopMicTest()
					}
				}
				if s.voiceMicTesting {
					ui.Progress(c, float64(s.voiceMicTestLevel)/100.0).Width(textSize(c, 80)).Label("麦克风电平")
					if actionButton(c, "停止测试").Clicked() {
						s.stopMicTest()
					}
				} else if actionButton(c, "测试麦克风").Clicked() {
					s.toggleMicTest()
				}
			})
		})
		changed = s.settingSwitch(c, "voice/麦克风热待命", false, &s.config.VoiceKeepMicWarm) || changed
		changed = s.settingSwitch(c, "voice/流式实时预览", false, &s.config.VoiceStreamPreview) || changed
		changed = s.settingSwitch(c, "voice/自动移除句末句号", false, &s.config.VoiceStripTrailingPeriod) || changed
	})
	// 开启后还缺的前提只提示一条，缺什么写什么。
	if s.config.VoiceEnabled {
		if m, ok := voiceModel(s.config.VoiceModel); ok && s.voiceInstalled != nil && !s.voiceModelReady(m) && !s.voiceBusy() {
			hint(c, "请先下载识别模型")
		} else if s.config.HotkeyVoice == "off" && !s.config.VoiceMouseHold {
			hint(c, "请设置快捷键或开启鼠标长按")
		}
	}
	section(c, "识别模型", func() {
		s.settingBlock(c, "voice/识别模型", func() {
			ui.Column(c).FillWidth().Gap(1).Dividers(1, colors(c).border).Children(func() {
				for _, m := range voiceCatalog.Models {
					s.voiceModelRow(c, m)
				}
			})
		})
		s.settingBlock(c, "voice/检查模型更新", func() {
			message := s.voiceUpdate.Message
			if message == "" {
				message = setting("voice/检查模型更新").Description
			}
			rowWithMeta(c, setting("voice/检查模型更新").Title, func() {
				if count := len(s.voiceUpdate.Available); count > 0 {
					statusPill(c, fmt.Sprintf("可更新 %d 项", count), pillActive)
				}
			}, message, "", func() {
				if actionButton(c, "检查更新").Label("检查语音模型更新").Disabled(s.voiceUpdates == nil || s.voiceUpdate.Busy || s.voiceBusy()).Clicked() {
					manager := s.voiceUpdates
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
						defer cancel()
						_ = manager.check(ctx)
					}()
				}
			})
		})
		changed = s.settingSwitch(c, "voice/自动更新模型", false, &s.config.VoiceModelAutoUpdate) || changed
		s.settingRow(c, "voice/导入模型文件", func() {
			if task := s.voiceTasks[voiceImportTask]; task != nil {
				caption(c, task.progress.label())
				return
			}
			if actionButton(c, "导入").Label("导入语音模型文件").Clicked() {
				s.importVoice()
			}
		})
		s.settingBlock(c, "voice/模型保存位置", func() {
			row(c, setting("voice/模型保存位置").Title, s.voiceRoot(), func() {
				ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
					if actionButton(c, "选择目录").Disabled(s.voiceBusy() || s.voiceUpdate.Busy || s.pickDirectory == nil).Clicked() {
						if dir := s.pickDirectory("选择语音模型保存目录"); dir != "" {
							s.config.VoiceModelDir = dir
							s.voiceChecked = time.Time{}
							s.voiceInstalled = nil
							changed = true
						}
					}
					if s.config.VoiceModelDir != "" && actionButton(c, "恢复默认").Disabled(s.voiceBusy() || s.voiceUpdate.Busy).Clicked() {
						s.config.VoiceModelDir = ""
						s.voiceChecked = time.Time{}
						s.voiceInstalled = nil
						changed = true
					}
				})
			})
		})
	})
	s.voiceVocabularySection(c)
	s.voiceAiSection(c)
	if changed {
		s.saveConfig()
	}
	if m, ok := voiceModel(s.voiceConfirmDelete); ok {
		open := true
		if confirmDialog(c, &open, "删除 "+m.Title, "模型文件移到回收站；需要时可重新下载", "取消", "删除") == 1 {
			s.deleteVoice(m)
		}
		if !open {
			s.voiceConfirmDelete = ""
		}
	}
}

// voiceModelRow 与增强模型行一致：说明位置显示状态或下载进度，右侧只放当前能做的操作。
func (s *settings) voiceModelRow(c *ui.Context, m voiceAsset) {
	var tasks []*voiceTask
	for _, part := range voiceParts(m) {
		if task := s.voiceTasks[part.ID]; task != nil {
			tasks = append(tasks, task)
		}
	}
	installed, hasInstalled := s.voiceInstalled[m.ID]
	ready := s.voiceModelReady(m)
	selected := s.config.VoiceModel == m.ID
	update, hasUpdate := s.voiceUpdate.Available[m.ID]
	autoUpdating := len(tasks) == 0 && s.voiceUpdate.AutoUpdating == m.ID
	upgrading := s.voiceTasks[m.ID] != nil && s.voiceTasks[m.ID].upgrading
	detail := m.Description
	var total modelProgress
	if len(tasks) > 0 {
		// 正在传输的文件合成一条进度；都在准备、校验或安装时显示该阶段。
		for _, task := range tasks {
			if task.progress.total > 0 {
				total.received += task.progress.received
				total.total += task.progress.total
			} else if total.stage == "" {
				total.stage = task.progress.stage
			}
		}
		detail = total.label()
	} else if autoUpdating {
		total = s.voiceUpdate.AutoProgress
		if label := total.label(); label != "" {
			detail = label
		} else {
			detail = "正在自动更新"
		}
	}
	meta := func() {
		if m.Homepage != "" {
			if linkIconButton(c, githubIcon, "打开 "+m.Title+" 项目地址", "项目地址："+m.Homepage).Clicked() {
				s.openLink(m.Homepage)
			}
		}
		switch {
		case len(tasks) > 0 && upgrading, autoUpdating:
			statusPill(c, "更新中", pillNeutral)
		case len(tasks) > 0:
			statusPill(c, "下载中", pillNeutral)
		case ready && selected:
			statusPill(c, "使用中", pillActive)
		case ready:
			statusPill(c, "已就绪", pillNeutral)
		default:
			statusPill(c, fmt.Sprintf("%.0f MB", float64(m.Bytes)/1e6), pillNeutral)
		}
		if ready && hasInstalled && installed.Version != "" && len(tasks) == 0 && !autoUpdating {
			statusPill(c, installed.Version, pillNeutral)
		}
		if ready && hasUpdate && len(tasks) == 0 && !autoUpdating {
			statusPill(c, "可更新 "+update.Version, pillActive)
		}
		if m.License != "Apache-2.0" {
			statusPill(c, m.License, pillNeutral)
		}
	}
	rowWithMeta(c, m.Title, meta, detail, "", func() {
		switch {
		case len(tasks) > 0:
			if total.total > 0 {
				ui.Progress(c, float64(total.received)/float64(total.total)).Width(textSize(c, 80)).Label(m.Title + " 下载进度")
			}
			if s.voiceTasks[m.ID] == nil || s.voiceTasks[m.ID].progress.stage != "正在删除" {
				cancelLabel := "取消下载"
				if upgrading {
					cancelLabel = "取消更新"
				}
				if actionButton(c, cancelLabel).Label(cancelLabel + " " + m.Title).Clicked() {
					s.cancelVoice(m)
				}
			}
		case autoUpdating:
			if total.total > 0 {
				ui.Progress(c, float64(total.received)/float64(total.total)).Width(textSize(c, 80)).Label(m.Title + " 更新进度")
			}
			if s.voiceUpdates != nil && actionButton(c, "取消更新").Label("取消更新 "+m.Title).Clicked() {
				s.voiceUpdates.cancelAutomaticRun()
			}
		case ready:
			if hasUpdate && actionButton(c, "更新").Label("更新 "+m.Title).Disabled(s.voiceUpdate.Busy).Clicked() {
				s.upgradeVoice(m, update)
			}
			if !selected && actionButton(c, "使用").Label("使用 "+m.Title).Clicked() {
				s.config.VoiceModel = m.ID
				s.saveConfig()
			}
			if hasInstalled && actionButton(c, "删除").Label("删除 "+m.Title).Disabled(s.voiceUpdate.Busy).Clicked() {
				s.voiceConfirmDelete = m.ID
			}
		default:
			if actionButton(c, "下载").Label("下载 " + m.Title).Clicked() {
				s.downloadVoice(m)
			}
		}
	})
}
