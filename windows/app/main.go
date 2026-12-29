// FreeType.exe：托盘图标和设置窗口。
//
// 开机时以 --background 启动，只放托盘图标并确保输入法服务（bin\FreeTypeServer.exe）在跑；
// 从开始菜单打开时显示设置窗口，再次主动打开会把设置窗口带到前面；
// 安装完成后的启动按用户设置决定是否显示窗口，默认不显示。
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/oubigfa/freetype/windows/app/internal/ui"

	// 语言目录：安装器和 mygo 自己的控件文字按系统语言显示（简体中文、繁体中文、英文）
	_ "github.com/oubigfa/freetype/windows/app/locales"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

type app struct {
	client        Backend
	resources     string
	win           *mygo.Window
	settings      *settings
	themeMode     string
	tray          *mygo.Tray
	updates       *updates
	updateNetwork *updateNetwork
	// 词库更新包：检查、下载和校验在设置程序里进行，服务进程下次启动时切换。
	dataUpdates *dataUpdates
	// 语音识别模型更新：按 sherpa-onnx asr-models 检查已安装模型，校验兼容后替换。
	voiceUpdates *voiceUpdates
	voiceDataDir atomic.Value
	syncer       *autoSync
	syncError    string
	// 宠物：默认关闭，开启时由独立子进程承载，避免占用主进程资源或影响打字。
	mascot         *mascot.Manager
	mascotEnabled  bool
	mascotLanguage string
	// 图像只在外观改变时载入；窗口关闭后仍保留，供托盘及新窗口继续使用。
	iconConfig         Config
	iconLogo, iconTray []byte
	// 系统品牌资源的更新串行进行；失败保留可见结果，重新选择或打开设置时可重试。
	systemBrandConfig   Config
	systemBrandTail     chan struct{}
	systemBrandRevision uint64
	systemBrandError    string
}

func (a *app) openSettings() {
	a.openSettingsPage("")
}

// Keep native menus and window buttons in the saved appearance, including when
// a sync restore runs while the settings window is closed.
func (a *app) applyThemeMode(mode string) {
	source := mygo.ThemeSystem
	if mode == "light" {
		source = mygo.ThemeLight
	} else if mode == "dark" {
		source = mygo.ThemeDark
	}
	a.themeMode = string(source)
	if mygo.Theme.Source() != source {
		mygo.Theme.SetSource(source)
	}
}

func (a *app) openSettingsPage(page string) {
	if a.win != nil {
		a.win.Show()
		a.win.Restore()
		a.win.Focus()
		if page != "" && a.settings != nil {
			st := a.settings
			ui.Update(a.win, func() {
				st.page = page
				st.settingQuery, st.locatedSetting, st.revealSetting = "", "", false
				if page == "mascot" {
					st.loadMascot()
				}
			})
		}
		a.settings.refresh()
		return
	}
	s := newSettings(a.client, mygo.App.Version())
	read := s.prepareRefresh()
	initial := make(chan func(), 1)
	go func(result chan<- func()) { result <- read() }(initial)
	if a.themeMode != "" {
		s.config.ThemeMode = a.themeMode
	}
	if page != "" {
		s.page = page
	}
	s.checkShortcut = checkWindowsShortcut
	s.resources = a.resources
	s.loadFaces = func(family string) (familyFaces, error) {
		return readFamilyFaces(serverExe(a.resources), family)
	}
	s.onRestartService = func() error { return restartServer(a.client, a.resources, 60*time.Second) }
	if a.updateNetwork != nil {
		s.onUpdateNetwork = a.updateNetwork.configure
		s.updateHTTP = &http.Client{Transport: a.updateNetwork}
	}
	s.config.BrandIcon, s.config.CustomBrandIcon = a.iconConfig.BrandIcon, a.iconConfig.CustomBrandIcon
	if a.syncer != nil {
		s.autoSync = a.syncer
		s.autoSyncStatus = a.syncer.snapshot()
	} else if a.syncError != "" {
		s.autoSyncStatus = autoSyncState{Failed: true, Message: a.syncError}
	}
	s.onTray = a.showTray
	s.onBrandIcon = a.applyBrandIcon
	s.onTheme = a.applyThemeMode
	if a.mascot != nil {
		s.mascotDataDir = a.mascot.DataDir()
		s.mascotStatus = a.mascot.Status()
		s.onMascotChanged = a.applyMascotSettings
		s.onMascotRestartAdmin = a.mascot.RestartAsAdmin
	}
	s.openMascotPhoto = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   "选择猫咪照片（仅本机取色）",
			Filters: []mygo.FileFilter{{Name: "图像文件", Extensions: []string{"png", "jpg", "jpeg", "webp"}}},
		})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	s.copyText = func(text string) error {
		return mygo.Clipboard.Write(transfer.TextData(text))
	}
	s.loadMascot()
	s.notice = a.systemBrandError
	s.openIcon = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win, Title: "选择自定义品牌图标",
			Filters: []mygo.FileFilter{{Name: "图像文件", Extensions: []string{"png", "jpg", "jpeg", "webp"}}},
		})
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		return paths[0], nil
	}
	s.openFolder = func(path string) { _ = exec.Command("explorer.exe", path).Start() }
	s.pickDirectory = func(title string) string {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: title, Directory: true})
		if err != nil || len(paths) == 0 {
			return ""
		}
		return paths[0]
	}
	s.openURL = mygo.Shell.OpenExternal
	s.defaultTip = windowsDefaultTip
	s.openModel = func(title string) string {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: title})
		if err != nil || len(paths) == 0 {
			return ""
		}
		return paths[0]
	}
	if a.updates != nil {
		s.updateStatus = a.updates.snapshot()
		s.onAutomaticUpdate = a.updates.setAutomatic
		s.onCheckUpdates = func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_ = a.updates.check(ctx) // The manager exposes errors as a visible state.
			}()
		}
		s.onUpdateNow = func() {
			go func() {
				executable, err := os.Executable()
				if err == nil {
					err = a.updates.updateNow(filepath.Dir(executable))
				}
				if err != nil {
					log.Println("update now:", err)
					return
				}
				mygo.RunOnMain(func() { mygo.App.Quit() })
			}()
		}
	} else {
		s.updateStatus.Message = "更新检查暂不可用，请重启 FreeType 后重试"
	}
	if a.dataUpdates != nil {
		s.dataUpdates, s.dataUpdate = a.dataUpdates, a.dataUpdates.snapshot()
		go func() { _ = a.dataUpdates.refresh() }()
	}
	if a.voiceUpdates != nil {
		s.voiceUpdates, s.voiceUpdate = a.voiceUpdates, a.voiceUpdates.snapshot()
	}
	s.openTable = func(title string) string {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win,
			Title:  title,
			Filters: []mygo.FileFilter{
				{Name: "TSV 词库", Extensions: []string{"tsv"}},
				{Name: "制表符分隔的文本词库", Extensions: []string{"txt"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return ""
		}
		return paths[0]
	}
	dictFilters := []mygo.FileFilter{
		{Name: "词库、短语或备份文件", Extensions: []string{"txt", "tsv", "scel", "yaml", "yml", "csv", "json", "zip", "ftbackup"}},
		{Name: "所有文件", Extensions: []string{"*"}},
	}
	s.openFiles = func(title string) []string {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.win,
			Title:    title,
			Multiple: true,
			// Rime 词典是 *.dict.yaml；别的输入法导出的文件扩展名不固定，留一项「所有文件」
			Filters: dictFilters,
		})
		if err != nil {
			return nil
		}
		return paths
	}
	s.openFile = func(title string) string {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   title,
			Filters: dictFilters,
		})
		if err != nil || len(paths) == 0 {
			return ""
		}
		return paths[0]
	}
	s.saveFile = func(title, name string) string {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: title, DefaultPath: name})
		if err != nil {
			return ""
		}
		return path
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "FreeType 设置",
		Width:     1000,
		Height:    720,
		MinWidth:  780,
		MinHeight: 540,
		// 不画系统标题栏的图标和文字，只留右上角的窗口按钮
		TitleBarStyle: mygo.TitleBarHidden,
		StateKey:      "settings",
		Content: ui.View(func(c *ui.Context) {
			// 原生窗口创建后才画首帧。此时若服务已返回，直接画出实际设置。
			if pending := initial; pending != nil {
				initial = nil
				select {
				case apply := <-pending:
					apply()
				default:
					go func() { s.apply(<-pending) }()
				}
			}
			s.view(c)
		}),
	})
	s.apply = func(fn func()) {
		ui.Update(win, fn)
	}
	win.OnClosed(func() {
		s.stopMicTest()
		s.flushPendingSave()
		s.cancelSyncPreview()
		a.win, a.settings = nil, nil
	})
	win.OnFocus(func() {
		if a.settings == s && s.page == "mascot" && s.mascotDataDir != "" {
			ui.Update(win, func() { s.loadMascot() })
		}
	})
	a.win, a.settings = win, s
	if err := a.setBrandIcon(a.iconConfig); err != nil {
		s.notice = "更新图标失败：" + err.Error()
	} else if err := win.SetIcon(a.iconLogo); err != nil {
		s.notice = "更新窗口图标失败：" + err.Error()
	}
	s.refreshDefaultTip(false)
}

// 直接替换现有窗口、托盘的图像，不重启应用或重建托盘，保留菜单和窗口状态。
func (a *app) setBrandIcon(config Config) error {
	if a.iconLogo != nil && config.BrandIcon == a.iconConfig.BrandIcon && config.CustomBrandIcon == a.iconConfig.CustomBrandIcon {
		return nil
	}
	logo, err := loadBrandIcon(a.resources, config, "logo.png")
	if err != nil {
		return err
	}
	tray, err := loadBrandIcon(a.resources, config, "tray.png")
	if err != nil {
		return err
	}
	if a.win != nil {
		if err := a.win.SetIcon(logo); err != nil {
			return fmt.Errorf("窗口图标：%w", err)
		}
	}
	if a.tray != nil {
		if err := a.tray.SetIcon(tray, false); err != nil {
			return fmt.Errorf("托盘图标：%w", err)
		}
	}
	a.iconConfig = Config{BrandIcon: config.BrandIcon, CustomBrandIcon: config.CustomBrandIcon}
	a.iconLogo, a.iconTray = logo, tray
	return nil
}

// showTray 按设置建或拿掉托盘图标（在主线程上）。
func (a *app) showTray(show bool) {
	if show && a.tray == nil {
		a.makeTray()
	} else if !show && a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
}

func (a *app) makeTray() {
	if err := a.setBrandIcon(a.iconConfig); err != nil {
		log.Println("tray icon:", err)
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "freetype",
		Icon:    a.iconTray,
		ToolTip: "FreeType 输入法",
		Menu:    a.trayMenu(),
	})
	if err != nil {
		log.Println("tray:", err)
		return
	}
	// 左键单击或双击托盘图标都直接打开设置；窗口已打开时只切到前台，不重复创建。
	// 右键仍弹出菜单。mygo 在 Windows 上每次左键松开都会回调一次。
	tray.OnClick(a.openSettings)
	a.tray = tray
}

func (a *app) applyMascotSettings(next mascot.Settings) {
	languageChanged := a.mascotLanguage != next.Language
	a.mascotLanguage = next.Language
	if a.mascot != nil {
		go a.mascot.Sync(next)
	}
	if a.mascotEnabled != next.Enabled || languageChanged {
		a.mascotEnabled = next.Enabled
		if a.tray != nil {
			a.tray.SetMenu(a.trayMenu())
		}
	}
}

// syncMascotStateFromDisk reconciles tray items and an open settings window
// after the mascot subprocess disables itself from the desktop.
func (a *app) syncMascotStateFromDisk(status *mascot.RuntimeStatus) {
	if a.mascot == nil {
		return
	}
	latest := mascot.LoadSettings(a.mascot.DataDir())
	if a.mascotEnabled != latest.Enabled || a.mascotLanguage != latest.Language {
		a.mascotEnabled = latest.Enabled
		a.mascotLanguage = latest.Language
		if a.tray != nil {
			a.tray.SetMenu(a.trayMenu())
		}
	}
	if a.settings != nil && a.win != nil {
		st := a.settings
		current := a.mascot.Status()
		if status != nil {
			current = *status
		}
		ui.Update(a.win, func() {
			st.mascotStatus = current
			st.mascotSettings = latest
			st.mascotSavedSettings = latest
		})
	}
}

// runMascotCLI handles dedicated --mascot and --mascot-mcp subprocess invocations
// before the main settings/tray single-instance lock is acquired.
func runMascotCLI(args []string) (handled bool, err error) {
	flagValue := func(name string) string {
		for i := 0; i < len(args)-1; i++ {
			if args[i] == name {
				return args[i+1]
			}
		}
		return ""
	}
	if slices.Contains(args, "--mascot-mcp") {
		dataDir := flagValue("--data-dir")
		if dataDir == "" {
			dataDir = mascot.DefaultDataDir()
		}
		return true, mascot.RunMCPStdio(dataDir, mygo.App.Version(), os.Stdin, os.Stdout)
	}
	if slices.Contains(args, "--mascot") {
		opts := mascot.RunOptions{DataDir: flagValue("--data-dir")}
		if v, parseErr := strconv.ParseUint(flagValue("--parent-pid"), 10, 32); parseErr == nil {
			opts.ParentPID = uint32(v)
		}
		if v, parseErr := strconv.ParseUint(flagValue("--wait-pid"), 10, 32); parseErr == nil {
			opts.WaitPID = uint32(v)
		}
		return true, mascot.RunProcess(opts)
	}
	return false, nil
}

func main() {
	if handled, err := runMascotCLI(os.Args[1:]); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	args, err := consumeInstallerLaunch(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	os.Args = append(os.Args[:1], args...)
	afterInstall := slices.Contains(args, "--after-install")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	// Notification-only launch from an elevated mascot process; if no main
	// instance is running there is nothing to refresh.
	if slices.Contains(args, "--sync-mascot-state") {
		return
	}
	client, err := newPipeClient()
	if err != nil {
		log.Fatal(err)
	}
	a := &app{client: client, iconConfig: defaultConfig()}
	var mascotClosing atomic.Bool
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) { mascotClosing.Store(true) })
	a.mascot = mascot.NewManager("", func(status mascot.RuntimeStatus) {
		if mascotClosing.Load() {
			return
		}
		s := status
		mygo.RunOnMain(func() { a.syncMascotStateFromDisk(&s) })
	})
	initialMascot := mascot.LoadSettings(a.mascot.DataDir())
	a.mascotEnabled = initialMascot.Enabled
	a.mascotLanguage = initialMascot.Language
	mygo.App.OnSecondInstance(func(args []string, workingDir string) { a.handleLaunch(args) })
	// 关掉设置窗口后托盘图标还在
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		if initialMascot.Enabled && (initialMascot.Autostart || !slices.Contains(os.Args, "--background")) {
			go a.mascot.Sync(initialMascot)
		}
		a.resources, _ = mygo.App.Path(mygo.PathResources)
		if dir, err := mygo.App.Path(mygo.PathUserData); err == nil {
			a.updateNetwork = newUpdateNetwork()
			a.updates, err = newUpdates(dir, mygo.App.Version(), &http.Client{Transport: a.updateNetwork}, "")
			if err != nil {
				log.Println("initialize updates:", err)
			} else {
				a.updates.changed = func(state updateState) {
					mygo.RunOnMain(func() {
						if a.settings != nil && a.win != nil {
							settings := a.settings
							ui.Update(a.win, func() { settings.updateStatus = state })
						}
					})
				}
			}
		} else {
			log.Println("update data directory:", err)
		}
		if a.updateNetwork == nil {
			a.updateNetwork = newUpdateNetwork()
		}
		if manager, err := newDataUpdates(a.client, &http.Client{Transport: a.updateNetwork}, ""); err != nil {
			log.Println("initialize dictionary updates:", err)
		} else {
			a.dataUpdates = manager
			manager.changed = func(state dataUpdateState) {
				mygo.RunOnMain(func() {
					if a.settings != nil && a.win != nil {
						settings := a.settings
						ui.Update(a.win, func() { settings.dataUpdate = state })
					}
				})
			}
		}
		voiceManager := newVoiceUpdates(
			&http.Client{Transport: a.updateNetwork},
			func() string {
				dir, _ := a.voiceDataDir.Load().(string)
				if dir == "" {
					return ""
				}
				return filepath.Join(dir, "voice")
			},
			func(ctx context.Context, modelID string) func(string) error {
				return voiceCheckWithExe(serverExe(a.resources), ctx, modelID)
			},
		)
		voiceManager.changed = func(state voiceUpdateState) {
			mygo.RunOnMain(func() {
				if a.settings != nil && a.win != nil {
					st := a.settings
					ui.Update(a.win, func() { st.voiceUpdate = state })
				}
			})
		}
		voiceManager.installedChanged = func() {
			mygo.RunOnMain(func() {
				if a.settings != nil && a.win != nil {
					st := a.settings
					ui.Update(a.win, func() {
						st.voiceChecked = time.Time{}
						st.refreshVoice()
					})
				}
			})
		}
		a.voiceUpdates = voiceManager
		go func() {
			err := ensureServer(a.client, a.resources, 60*time.Second)
			// 窗口可以先显示；载入结束后重新读状态，修正首次连接失败或未就绪的画面。
			mygo.RunOnMain(func() {
				if a.settings != nil {
					a.settings.refresh()
				}
			})
			if err != nil {
				log.Println(err)
				return
			}
			if a.updates != nil {
				a.updates.restorePending()
			}
			// 同步跟随应用存活，关闭设置窗口也继续；目录以服务实际使用的位置为准。
			if status, err := a.client.Call(op("status")); err == nil && status.Status != nil {
				a.voiceDataDir.Store(status.Status.DataDir)
				syncer, syncErr := newAutoSync(status.Status.DataDir, a.client)
				mygo.RunOnMain(func() {
					if syncErr != nil {
						log.Println("initialize sync:", syncErr)
						a.syncError = syncErr.Error() + "；修正后请重新启动 FreeType 设置和托盘"
						if a.settings != nil {
							ui.Update(a.win, func() { a.settings.autoSyncStatus = autoSyncState{Failed: true, Message: a.syncError} })
						}
						return
					}
					a.syncer = syncer
					syncer.changed = func(state autoSyncState) {
						mygo.RunOnMain(func() {
							if a.settings != nil && a.win != nil {
								s := a.settings
								ui.Update(a.win, func() { s.autoSyncStatus = state })
							}
						})
					}
					syncer.restored = func(response Response) {
						mygo.RunOnMain(func() {
							if a.settings != nil && a.win != nil {
								s := a.settings
								ui.Update(a.win, func() { s.applyRestored(response) })
							} else if response.Config != nil {
								a.applyThemeMode(response.Config.ThemeMode)
								a.updateNetwork.configure(*response.Config)
								if err := a.applyBrandIcon(*response.Config); err != nil {
									log.Println("restore brand icon:", err)
								}
								a.showTray(response.Config.TrayIcon)
								if a.updates != nil {
									a.updates.setAutomatic(response.Config.AutoUpdate)
								}
								if a.dataUpdates != nil {
									a.dataUpdates.setAutomatic(response.Config.DictionaryAutoUpdate)
								}
								if a.voiceUpdates != nil {
									a.voiceUpdates.setAutomatic(response.Config.VoiceModelAutoUpdate)
								}
							}
						})
					}
					if a.settings != nil && a.win != nil {
						s := a.settings
						ui.Update(a.win, func() { s.autoSync = syncer; s.autoSyncStatus = syncer.snapshot() })
					}
					syncer.start()
				})
			}
			// 安装后先等服务可读，再决定是否创建设置窗口，默认关闭时不会闪现。
			if afterInstall {
				a.handleLaunch(args)
			}
			config, err := a.client.Call(op("get_config"))
			if err != nil || config.Config == nil {
				return
			}
			// 服务确认启动后再读取图标，开机时服务尚未就绪也能恢复已保存的外观。
			loadedConfig := *config.Config
			a.updateNetwork.configure(loadedConfig)
			mygo.RunOnMain(func() {
				a.applyThemeMode(loadedConfig.ThemeMode)
				if err := a.applyBrandIcon(loadedConfig); err != nil {
					log.Println("load brand icon:", err)
					if a.settings != nil {
						ui.Update(a.win, func() { a.settings.notice = "读取图标失败：" + err.Error() })
					}
				}
				a.showTray(loadedConfig.TrayIcon)
			})
			if a.dataUpdates != nil {
				_ = a.dataUpdates.refresh()
				a.dataUpdates.setAutomatic(loadedConfig.DictionaryAutoUpdate)
			}
			if a.voiceUpdates != nil {
				a.voiceUpdates.setAutomatic(loadedConfig.VoiceModelAutoUpdate)
			}
			if a.updates == nil {
				return
			}
			if config.Config.AutoUpdate && a.updates.snapshot().Ready {
				executable, err := os.Executable()
				if err == nil {
					err = a.updates.install(filepath.Dir(executable))
				}
				if err == nil {
					mygo.RunOnMain(func() { mygo.App.Quit() })
					return
				}
				log.Println("apply downloaded update:", err)
			}
			a.updates.setAutomatic(config.Config.AutoUpdate)
		}()
		// 先放托盘图标；读到设置里关掉了再拿掉
		a.makeTray()
		if !afterInstall {
			a.handleLaunch(args)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	if a.mascot != nil {
		a.mascot.Stop()
	}
	if a.updates != nil {
		a.updates.close()
	}
	if a.dataUpdates != nil {
		a.dataUpdates.close()
	}
	if a.voiceUpdates != nil {
		a.voiceUpdates.close()
	}
	if a.syncer != nil {
		a.syncer.close()
	}
}
